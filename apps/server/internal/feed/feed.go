// Package feed reads whatever address the owner points it at, with the request they write: any method, headers and
// body. Fidus never builds a request from message text; only {{cursor}} and {{since}} are filled in, escaped.
//
// The answer is read as one of:
//   - RSS, Atom or JSON Feed, read by date;
//   - JSON shaped {"messages": [{"id", "text", "chat", "chat_name", "from", "subject", "link", "at"}], "cursor": "..."},
//     where only id and text are required;
//   - anything else, through the owner's script: function transform(response, context) returning that same shape.
//
// The script runs in an embedded interpreter with no network, files, timers or modules, under a time and stack limit.
package feed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"golang.org/x/text/encoding/htmlindex"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	FieldURL     = "url"
	FieldMethod  = "method"
	FieldHeaders = "headers"
	FieldBody    = "body"
	FieldScript  = "script"
	// FieldUnsafe must be AllowUnsafe for a method that may write; the owner ticks it in the form.
	FieldUnsafe = "unsafe"
	AllowUnsafe = "allow"

	maxMessages  = 100
	maxBody      = 4000
	maxResponse  = 4 << 20
	maxShown     = 64 << 10
	maxRedirects = 5
	maxLogs      = 50
	maxLogLine   = 500
	maxStack     = 500
	lookBack     = 24 * time.Hour
	// overlap is how far back a feed is read again, so an item that shows up late with an older date still arrives;
	// ingest drops the ones it already saw.
	overlap = 24 * time.Hour

	defaultTimeout = 2 * time.Second

	defaultChat = "main"
	// rssChat is the one chat a feed has: the feed itself.
	rssChat = "feed"
)

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Lister    = (*Connector)(nil)
	_ connect.Tester    = (*Connector)(nil)
)

type Connector struct {
	HTTP *http.Client
	Now  func() time.Time
	// ScriptTimeout bounds the owner's script; zero means two seconds.
	ScriptTimeout time.Duration
	// Runner is the command that runs a script job; empty means this binary with RunScriptCommand.
	Runner []string
}

func New(client *http.Client, now func() time.Time) *Connector {
	return &Connector{HTTP: client, Now: now}
}

func (c *Connector) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

func (c *Connector) timeout() time.Duration {
	if c.ScriptTimeout <= 0 {
		return defaultTimeout
	}
	return c.ScriptTimeout
}

var errOtherHost = connect.Refused("The address redirected to another host; paste the address it ends up at")

// client follows redirects only within the same host, and only from http to https, never back, so the owner's
// headers never reach anyone else.
func (c *Connector) client() *http.Client {
	cl := http.Client{}
	if c.HTTP != nil {
		cl = *c.HTTP
	}
	cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return connect.Refused("The address redirected too many times")
		}
		from := via[len(via)-1].URL
		if req.URL.Host != from.Host || (req.URL.Scheme != from.Scheme && (from.Scheme != "http" || req.URL.Scheme != "https")) {
			return errOtherHost
		}
		return nil
	}
	return &cl
}

type target struct {
	rawURL  string
	method  string
	headers [][2]string
	body    string
	script  string
}

func (t target) header(name string) string {
	for _, h := range t.headers {
		if strings.EqualFold(h[0], name) {
			return h[1]
		}
	}
	return ""
}

func parseTarget(fields connect.Fields) (target, error) {
	t := target{rawURL: strings.TrimSpace(fields[FieldURL]), method: strings.ToUpper(strings.TrimSpace(fields[FieldMethod])), body: fields[FieldBody]}
	if t.rawURL == "" {
		return target{}, connect.Refused("Paste the address Fidus should read")
	}
	u, err := url.Parse(fill(t.rawURL, "", ""))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return target{}, connect.Refused("The address must start with http:// or https:// and name a host")
	}
	if u.User != nil {
		return target{}, connect.Refused("Put credentials in a header, not in the address")
	}
	if t.method == "" {
		t.method = http.MethodGet
	}
	if !token(t.method) {
		return target{}, connect.Refused("The method must be one word, like GET or POST")
	}
	if !safe(t.method) && fields[FieldUnsafe] != AllowUnsafe {
		return target{}, connect.Refused(fmt.Sprintf("A %s request may change data in that service; confirm that this one only reads to send it", t.method))
	}
	for line := range strings.SplitSeq(fields[FieldHeaders], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || !token(name) || value == "" || strings.ContainsAny(value, "\r\n") {
			return target{}, connect.Refused(`Write each header on its own line as "Name: value", for example "Authorization: Bearer …"`)
		}
		t.headers = append(t.headers, [2]string{name, value})
	}
	if src := fields[FieldScript]; strings.TrimSpace(src) != "" {
		if _, err := goja.Compile("script.js", src, true); err != nil {
			return target{}, connect.Refused("The script does not compile: " + firstLine(err.Error()))
		}
		t.script = src
	}
	return t, nil
}

// token reports whether s is a valid header name or method (RFC 9110 token).
func token(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool {
		alnum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		return !alnum && !strings.ContainsRune("!#$%&'*+-.^_`|~", r)
	}) < 0
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// safe methods only read (RFC 9110 and the QUERY method).
func safe(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, "QUERY":
		return true
	}
	return false
}

// state is what the source keeps between reads: the API's own cursor and the date of the newest message read.
type state struct {
	Cursor string `json:"cursor,omitempty"`
	Since  string `json:"since,omitempty"`
}

func isTime(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

// parseState reads a stored cursor. A plain value is the API's cursor, and also the since when it is a time.
func parseState(raw string) state {
	if strings.HasPrefix(raw, "{") {
		var st state
		if json.Unmarshal([]byte(raw), &st) == nil {
			return st
		}
	}
	st := state{Cursor: raw}
	if isTime(raw) {
		st.Since = raw
	}
	return st
}

// String keeps a plain cursor when parseState would read it back the same, and JSON otherwise.
func (s state) String() string {
	if parseState(s.Cursor) == s && !strings.HasPrefix(s.Cursor, "{") {
		return s.Cursor
	}
	raw, _ := json.Marshal(s)
	return string(raw)
}

// sinceFor is the date of the newest message read so far, or a day ago before the first one.
func (c *Connector) sinceFor(st state) string {
	if t, err := time.Parse(time.RFC3339, st.Since); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return c.now().Add(-lookBack).UTC().Format(time.RFC3339)
}

// fill puts the cursor and the since into the address, query-escaped, so a cursor the API made up cannot add
// parameters of its own.
func fill(raw, cursor, since string) string {
	return strings.NewReplacer("{{cursor}}", url.QueryEscape(cursor), "{{since}}", url.QueryEscape(since)).Replace(raw)
}

func looksJSON(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")
}

// fillBody escapes the values for the body's own format, so they cannot close a string or add a field.
func fillBody(t target, cursor, since string) string {
	if !strings.Contains(t.body, "{{") {
		return t.body
	}
	escape := func(s string) string { return s }
	switch {
	case looksJSON(t.body):
		escape = func(s string) string {
			b, _ := json.Marshal(s)
			return string(b[1 : len(b)-1])
		}
	case strings.HasPrefix(strings.ToLower(t.header("Content-Type")), "application/x-www-form-urlencoded"):
		escape = url.QueryEscape
	}
	return strings.NewReplacer("{{cursor}}", escape(cursor), "{{since}}", escape(since)).Replace(t.body)
}

// exchange is one request and its answer, as far as it got.
type exchange struct {
	status   int
	header   http.Header
	body     []byte
	size     int
	duration time.Duration
}

// fetch never returns an error holding the address or a header, which may carry a key.
func (c *Connector) fetch(ctx context.Context, t target, st state) (exchange, error) {
	cursor, since := st.Cursor, c.sinceFor(st)
	var body io.Reader
	if t.body != "" {
		body = strings.NewReader(fillBody(t, cursor, since))
	}
	req, err := http.NewRequestWithContext(ctx, t.method, fill(t.rawURL, cursor, since), body)
	if err != nil {
		return exchange{}, connect.Refused("The address or method could not be used")
	}
	req.Header.Set("Accept", "application/json, application/feed+json, application/rss+xml, application/atom+xml;q=0.9, */*;q=0.1")
	if t.body != "" {
		if looksJSON(t.body) {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	for _, h := range t.headers {
		req.Header.Set(h[0], h[1])
	}
	start := time.Now()
	resp, err := c.client().Do(req)
	if err != nil {
		var refused connect.RefusedError
		if errors.As(err, &refused) {
			return exchange{duration: time.Since(start)}, refused
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return exchange{duration: time.Since(start)}, fmt.Errorf("feed: %w", err)
	}
	defer resp.Body.Close()
	ex := exchange{status: resp.StatusCode, header: resp.Header}
	ex.body, err = io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	ex.duration = time.Since(start)
	ex.size = len(ex.body)
	if err != nil {
		return ex, errors.New("feed: could not read the answer")
	}
	return ex, nil
}

// answer is one read: the messages in the order the address gave them, its own cursor, and its name.
type answer struct {
	messages []ingest.Message
	// dates holds each message's own date, zero when it had none it could trust.
	dates  []time.Time
	cursor string
	title  string
	isFeed bool
	logs   []string
}

var errNotReadable = connect.Refused(`The address did not answer with RSS, Atom, JSON Feed or JSON like {"messages": [{"id": "…", "text": "…"}]}; add a script to read it`)

func (c *Connector) interpret(ctx context.Context, t target, ex exchange, st state) (answer, error) {
	if ex.size > maxResponse {
		return answer{}, connect.Refused("The answer is larger than 4 MB")
	}
	if t.script != "" {
		return c.runScript(ctx, t.script, ex, st)
	}
	switch {
	case ex.status == http.StatusUnauthorized || ex.status == http.StatusForbidden:
		return answer{}, connect.Refused(fmt.Sprintf("The address refused the request (%d); check the headers", ex.status))
	case ex.status == http.StatusNotFound || ex.status == http.StatusGone:
		return answer{}, connect.Refused(fmt.Sprintf("Nothing answers at this address (%d)", ex.status))
	case ex.status/100 != 2:
		return answer{}, fmt.Errorf("feed: the address answered %d", ex.status)
	}
	trimmed := bytes.TrimLeft(ex.body, " \t\r\n\xef\xbb\xbf")
	switch {
	case bytes.HasPrefix(trimmed, []byte("{")):
		return c.readJSON(trimmed)
	case bytes.HasPrefix(trimmed, []byte("<")):
		return c.readXML(trimmed)
	}
	return answer{}, errNotReadable
}

func (c *Connector) read(ctx context.Context, t target, st state) (answer, error) {
	ex, err := c.fetch(ctx, t, st)
	if err != nil {
		return answer{}, err
	}
	return c.interpret(ctx, t, ex, st)
}

func (c *Connector) readJSON(body []byte) (answer, error) {
	var probe struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &probe); err == nil && strings.HasPrefix(probe.Version, "https://jsonfeed.org/version/") {
		return c.readJSONFeed(body)
	}
	return c.readContract(body)
}

func (c *Connector) readContract(body []byte) (answer, error) {
	var a struct {
		Messages json.RawMessage `json:"messages"`
		Cursor   *string         `json:"cursor"`
	}
	if err := json.Unmarshal(body, &a); err != nil || len(a.Messages) == 0 || string(a.Messages) == "null" {
		return answer{}, errNotReadable
	}
	dec := json.NewDecoder(bytes.NewReader(a.Messages))
	dec.UseNumber()
	var list []map[string]any
	if err := dec.Decode(&list); err != nil {
		return answer{}, connect.Refused(`"messages" must be a list of objects`)
	}
	if len(list) > maxMessages {
		return answer{}, connect.Refused(fmt.Sprintf("The answer has %d messages; give at most %d and a cursor for the rest (a script can return messages.slice(0, %d))", len(list), maxMessages, maxMessages))
	}
	out := answer{messages: make([]ingest.Message, 0, len(list))}
	if a.Cursor != nil {
		out.cursor = *a.Cursor
	}
	for i, m := range list {
		msg, dated, err := c.message(m)
		if err != nil {
			return answer{}, connect.Refused(fmt.Sprintf("Message %d: %s", i+1, err))
		}
		out.messages = append(out.messages, msg)
		out.dates = append(out.dates, dated)
	}
	return out, nil
}

// scalar is a string or a number as text; anything else is not one.
func scalar(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return strings.TrimSpace(x), true
	case json.Number:
		return x.String(), true
	}
	return "", false
}

func (c *Connector) message(m map[string]any) (ingest.Message, time.Time, error) {
	values := map[string]string{}
	for _, key := range []string{"id", "text", "chat", "chat_name", "from", "subject", "link"} {
		s, ok := scalar(m[key])
		if !ok {
			return ingest.Message{}, time.Time{}, fmt.Errorf("%q must be text", key)
		}
		values[key] = s
	}
	if values["id"] == "" {
		return ingest.Message{}, time.Time{}, errors.New("it has no id")
	}
	if values["text"] == "" {
		return ingest.Message{}, time.Time{}, errors.New("it has no text")
	}
	if n := utf8.RuneCountInString(values["text"]); n > maxBody {
		return ingest.Message{}, time.Time{}, fmt.Errorf("its text has %d characters; at most %d (a script can trim it: text.slice(0, %d))", n, maxBody, maxBody)
	}
	var dated time.Time
	if raw, ok := m["at"]; ok && raw != nil {
		t, err := when(raw)
		if err != nil {
			return ingest.Message{}, time.Time{}, err
		}
		dated = t
	}
	sent := dated
	if sent.IsZero() {
		sent = c.now()
	}
	chat := values["chat"]
	if chat == "" {
		chat = defaultChat
	}
	return ingest.Message{
		ExternalID: values["id"],
		ChatRef:    chat,
		ChatName:   first(values["chat_name"], chat),
		ChatKind:   sources.ChatGroup,
		Author:     values["from"],
		Subject:    values["subject"],
		Body:       values["text"],
		Link:       values["link"],
		SentAt:     sent,
		Kind:       tasks.ContextMessage,
	}, dated, nil
}

var errDate = errors.New(`"at" must be an RFC 3339 time, like 2026-12-14T10:00:00Z, or Unix seconds or milliseconds`)

func when(v any) (time.Time, error) {
	s, ok := scalar(v)
	if !ok || s == "" {
		return time.Time{}, errDate
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, errDate
	}
	if n > 1e12 {
		return time.UnixMilli(n), nil
	}
	return time.Unix(n, 0), nil
}

func (c *Connector) readJSONFeed(body []byte) (answer, error) {
	var f struct {
		Title string `json:"title"`
		Items []struct {
			ID            any    `json:"id"`
			Title         string `json:"title"`
			ContentText   string `json:"content_text"`
			ContentHTML   string `json:"content_html"`
			Summary       string `json:"summary"`
			URL           string `json:"url"`
			DatePublished string `json:"date_published"`
			DateModified  string `json:"date_modified"`
			Author        struct {
				Name string `json:"name"`
			} `json:"author"`
			Authors []struct {
				Name string `json:"name"`
			} `json:"authors"`
		} `json:"items"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&f); err != nil {
		return answer{}, errNotReadable
	}
	out := answer{isFeed: true, title: strings.TrimSpace(f.Title)}
	for _, it := range f.Items {
		id, _ := scalar(it.ID)
		author := it.Author.Name
		if len(it.Authors) > 0 {
			author = it.Authors[0].Name
		}
		text := first(it.ContentText, it.ContentHTML, it.Summary)
		at, ok := c.parseDate(first(it.DatePublished, it.DateModified))
		out.add(c.feedMessage(out.title, first(id, it.URL, it.Title), it.Title, text, it.URL, author), at, ok)
	}
	return out, nil
}

type xmlDoc struct {
	XMLName xml.Name
	Channel struct {
		Title string    `xml:"title"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	Title   string      `xml:"title"`
	Entries []atomEntry `xml:"entry"`
}

type rssItem struct {
	GUID        string `xml:"guid"`
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	Content     string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	PubDate     string `xml:"pubDate"`
	Author      string `xml:"author"`
	Creator     string `xml:"http://purl.org/dc/elements/1.1/ creator"`
}

type atomEntry struct {
	ID    string `xml:"id"`
	Title string `xml:"title"`
	Links []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
	Updated   string `xml:"updated"`
	Published string `xml:"published"`
	Summary   string `xml:"summary"`
	Content   string `xml:"content"`
	Author    struct {
		Name string `xml:"name"`
	} `xml:"author"`
}

var dateLayouts = []string{
	time.RFC1123Z, time.RFC3339Nano, time.RFC822Z,
	"Mon, 2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04 -0700",
	"2006-01-02T15:04:05.999999999-0700", "2006-01-02T15:04:05-0700",
}

// zones are the names RFC 822 dates use. Go reads an unknown name as UTC, so a name not here leaves the date untrusted.
var zones = map[string]string{
	"UT": "+0000", "UTC": "+0000", "GMT": "+0000", "Z": "+0000",
	"EST": "-0500", "EDT": "-0400", "CST": "-0600", "CDT": "-0500",
	"MST": "-0700", "MDT": "-0600", "PST": "-0800", "PDT": "-0700",
	"CET": "+0100", "CEST": "+0200",
}

func (c *Connector) parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		if name := s[i+1:]; strings.IndexFunc(name, func(r rune) bool { return r < 'A' || r > 'Z' }) < 0 {
			offset, ok := zones[name]
			if !ok {
				return time.Time{}, false
			}
			s = s[:i+1] + offset
		}
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (c *Connector) readXML(body []byte) (answer, error) {
	var d xmlDoc
	dec := xml.NewDecoder(bytes.NewReader(body))
	dec.CharsetReader = func(label string, input io.Reader) (io.Reader, error) {
		enc, err := htmlindex.Get(label)
		if err != nil {
			return nil, err
		}
		return enc.NewDecoder().Reader(input), nil
	}
	if err := dec.Decode(&d); err != nil {
		return answer{}, errNotReadable
	}
	out := answer{isFeed: true}
	switch d.XMLName.Local {
	case "rss":
		out.title = strings.TrimSpace(d.Channel.Title)
		for _, it := range d.Channel.Items {
			at, ok := c.parseDate(it.PubDate)
			out.add(c.feedMessage(out.title, first(it.GUID, it.Link, it.Title), it.Title, first(it.Content, it.Description), it.Link, first(it.Creator, it.Author)), at, ok)
		}
	case "feed":
		out.title = strings.TrimSpace(d.Title)
		for _, e := range d.Entries {
			link := ""
			for _, l := range e.Links {
				if l.Rel == "" || l.Rel == "alternate" {
					link = l.Href
					break
				}
			}
			at, ok := c.parseDate(first(e.Updated, e.Published))
			out.add(c.feedMessage(out.title, first(e.ID, link, e.Title), e.Title, first(e.Content, e.Summary), link, e.Author.Name), at, ok)
		}
	default:
		return answer{}, errNotReadable
	}
	return out, nil
}

// feedMessage cuts long posts instead of refusing them: a feed has no script to trim them, so one long post
// would stop it for good.
func (c *Connector) feedMessage(feedTitle, id, title, text, link, author string) ingest.Message {
	title = plain(title)
	body := plain(text)
	if body == "" {
		body = title
	}
	if r := []rune(body); len(r) > maxBody {
		body = string(r[:maxBody])
	}
	return ingest.Message{
		ExternalID: strings.TrimSpace(id),
		ChatRef:    rssChat,
		ChatName:   first(feedTitle, "Feed"),
		ChatKind:   sources.ChatChannel,
		Author:     strings.TrimSpace(author),
		Subject:    title,
		Body:       body,
		Link:       strings.TrimSpace(link),
		Kind:       tasks.ContextMessage,
	}
}

// add keeps a feed item with its own date; one without a date it can trust is read as of now and dated zero.
func (a *answer) add(m ingest.Message, at time.Time, ok bool) {
	if !ok {
		at = time.Time{}
	}
	m.SentAt = at
	a.messages = append(a.messages, m)
	a.dates = append(a.dates, at)
}

func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// plain turns a feed's HTML into text: tags dropped, entities decoded, whitespace collapsed.
func plain(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>' && inTag:
			inTag = false
			b.WriteByte(' ')
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(html.UnescapeString(b.String())), " ")
}

func (c *Connector) Verify(ctx context.Context, fields connect.Fields) (connect.Account, error) {
	t, err := parseTarget(fields)
	if err != nil {
		return connect.Account{}, err
	}
	a, err := c.read(ctx, t, state{})
	if err != nil {
		return connect.Account{}, err
	}
	u, _ := url.Parse(fill(t.rawURL, "", ""))
	return connect.Account{ID: t.identity(), Name: first(a.title, strings.TrimRight(u.Host+u.Path, "/"))}, nil
}

// identity tells requests apart by everything that changes what they read, credentials included; it is a hash, so
// the stored account holds no header.
func (t target) identity() string {
	headers := make([]string, len(t.headers))
	for i, h := range t.headers {
		headers[i] = strings.ToLower(h[0]) + ":" + h[1]
	}
	sort.Strings(headers)
	sum := sha256.Sum256([]byte(strings.Join([]string{t.method, t.rawURL, t.body, strings.Join(headers, "\n")}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (c *Connector) Poll(ctx context.Context, _ sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	fields, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	t, err := parseTarget(fields)
	if err != nil {
		return syncer.Batch{}, err
	}
	st := parseState(cursor)
	a, err := c.read(ctx, t, st)
	if err != nil {
		return syncer.Batch{}, err
	}
	return c.batch(a, st), nil
}

func (c *Connector) batch(a answer, st state) syncer.Batch {
	if a.isFeed {
		return c.feedBatch(a, st)
	}
	next := st
	if a.cursor != "" {
		next.Cursor = a.cursor
	}
	newest, _ := time.Parse(time.RFC3339, st.Since)
	for _, d := range a.dates {
		if d.After(newest) {
			newest = d
		}
	}
	if !newest.IsZero() {
		next.Since = newest.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	return syncer.Batch{Messages: a.messages, Cursor: next.String()}
}

// feedBatch takes a feed's items newer than the cursor, oldest first and never splitting one second across two polls,
// since the next poll only counts what is newer than the cursor as new. Items without a trusted date, and ones dated
// up to a day before the cursor, are read again in the room left: ingest drops those it already saw, and the cursor
// only follows the new ones, so neither can hide what comes later.
func (c *Connector) feedBatch(a answer, st state) syncer.Batch {
	from, _ := time.Parse(time.RFC3339, c.sinceFor(st))
	again := from
	if st.Since != "" {
		again = from.Add(-overlap)
	}
	var fresh, recheck []ingest.Message
	for i, m := range a.messages {
		at := a.dates[i].Truncate(time.Second)
		switch {
		case m.ExternalID == "":
		case at.IsZero():
			m.SentAt = c.now()
			recheck = append(recheck, m)
		case at.After(from):
			fresh = append(fresh, m)
		case at.After(again):
			recheck = append(recheck, m)
		}
	}
	sort.SliceStable(fresh, func(i, j int) bool {
		if !fresh[i].SentAt.Equal(fresh[j].SentAt) {
			return fresh[i].SentAt.Before(fresh[j].SentAt)
		}
		return fresh[i].ExternalID < fresh[j].ExternalID
	})
	if len(fresh) > maxMessages {
		boundary := fresh[maxMessages].SentAt.Truncate(time.Second)
		n := maxMessages
		for n > 0 && fresh[n-1].SentAt.Truncate(time.Second).Equal(boundary) {
			n--
		}
		if n == 0 {
			n = maxMessages
		}
		fresh = fresh[:n]
	}
	next := st
	if len(fresh) > 0 {
		since := fresh[len(fresh)-1].SentAt.UTC().Truncate(time.Second).Format(time.RFC3339)
		next = state{Cursor: since, Since: since}
	}
	if room := maxMessages - len(fresh); len(recheck) > room {
		recheck = recheck[:room]
	}
	return syncer.Batch{Messages: append(recheck, fresh...), Cursor: next.String()}
}

func (c *Connector) Test(ctx context.Context, fields connect.Fields, cursor string) (connect.Probe, error) {
	t, err := parseTarget(fields)
	if err != nil {
		return connect.Probe{}, err
	}
	st := parseState(cursor)
	ex, err := c.fetch(ctx, t, st)
	p := connect.Probe{Status: ex.status, Duration: ex.duration, Size: ex.size, Headers: map[string]string{}}
	for name, values := range ex.header {
		p.Headers[name] = strings.Join(values, ", ")
	}
	p.ContentType = ex.header.Get("Content-Type")
	shown := ex.body
	if len(shown) > maxShown {
		shown, p.Clipped = shown[:maxShown], true
	}
	p.Body = strings.ToValidUTF8(string(shown), "\uFFFD")
	if err == nil {
		var a answer
		a, err = c.interpret(ctx, t, ex, st)
		p.Logs = a.logs
		if err == nil {
			p.Messages = a.messages
			p.Cursor = a.cursor
			if a.isFeed {
				p.Cursor = parseState(c.batch(a, st).Cursor).Since
			}
		}
	}
	if err != nil {
		p.Error = err.Error()
	}
	return p, nil
}

// Chats names the chats in the address's first answer, as Poll names their messages.
// A request that may write is only sent when the owner asks or on a sync, never just to list chats.
func (c *Connector) Chats(ctx context.Context, fields connect.Fields) ([]sources.Chat, error) {
	t, err := parseTarget(fields)
	if err != nil || !safe(t.method) {
		return nil, err
	}
	a, err := c.read(ctx, t, state{})
	if err != nil {
		return nil, err
	}
	index := map[string]int{}
	var out []sources.Chat
	for _, m := range a.messages {
		at := m.SentAt
		if at.IsZero() {
			at = c.now()
		}
		i, ok := index[m.ChatRef]
		if !ok {
			index[m.ChatRef] = len(out)
			out = append(out, sources.Chat{Ref: m.ChatRef, Name: m.ChatName, Kind: m.ChatKind, LastMessageAt: &at})
			continue
		}
		if at.After(*out[i].LastMessageAt) {
			out[i].LastMessageAt = &at
		}
	}
	if len(out) == 0 && a.isFeed {
		out = append(out, sources.Chat{Ref: rssChat, Name: first(a.title, "Feed"), Kind: sources.ChatChannel})
	}
	return out, nil
}
