package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const secret = "s3cr3t-key-value"

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

type request struct {
	method string
	path   string
	query  url.Values
	header http.Header
	body   string
}

type server struct {
	srv    *httptest.Server
	mu     sync.Mutex
	got    []request
	answer func(w http.ResponseWriter, r *http.Request)
}

func newServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *server {
	s := &server{answer: answer}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.got = append(s.got, request{method: r.Method, path: r.URL.Path, query: r.URL.Query(), header: r.Header.Clone(), body: string(body)})
		s.mu.Unlock()
		s.answer(w, r)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *server) last() request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got[len(s.got)-1]
}

func jsonAnswer(v any) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}

func text(body string) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) }
}

func connector() *Connector {
	return New(&http.Client{Timeout: 5 * time.Second}, func() time.Time { return now })
}

func credentials(t *testing.T, f connect.Fields) []byte {
	t.Helper()
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func poll(t *testing.T, f connect.Fields, cursor string) ([]string, string) {
	t.Helper()
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, f), cursor)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(b.Messages))
	for i, m := range b.Messages {
		ids[i] = m.ExternalID
	}
	return ids, b.Cursor
}

func TestVerifyNamesTheAPIByItsAddressWithoutTheQueryAndSendsEveryHeader(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	acc, err := connector().Verify(context.Background(), connect.Fields{
		FieldURL:     s.srv.URL + "/hooks/fidus?key=" + secret,
		FieldHeaders: "X-Api-Key: " + secret + "\n\nX-Team: ops\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(s.srv.URL, "http://")
	if acc.Name != host+"/hooks/fidus" {
		t.Fatalf("name %q", acc.Name)
	}
	if acc.ID == "" || strings.Contains(acc.ID, secret) || strings.Contains(acc.Name, secret) {
		t.Fatalf("account %+v must not hold the query", acc)
	}
	r := s.last()
	if r.header.Get("X-Api-Key") != secret || r.header.Get("X-Team") != "ops" || r.method != http.MethodGet {
		t.Fatalf("request %+v", r)
	}
}

func TestTwoRequestsThatDifferOnlyInTheirQueryOrBodyAreDifferentAccounts(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	verify := func(f connect.Fields) string {
		acc, err := connector().Verify(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		return acc.Identity()
	}
	a := verify(connect.Fields{FieldURL: s.srv.URL + "/feed?team=a"})
	b := verify(connect.Fields{FieldURL: s.srv.URL + "/feed?team=b"})
	c := verify(connect.Fields{FieldURL: s.srv.URL + "/feed", FieldMethod: "POST", FieldUnsafe: AllowUnsafe, FieldBody: `{"team":"a"}`})
	d := verify(connect.Fields{FieldURL: s.srv.URL + "/feed", FieldMethod: "POST", FieldUnsafe: AllowUnsafe, FieldBody: `{"team":"b"}`})
	if a == b || c == d || a == c {
		t.Fatal("two different requests got the same identity")
	}
}

func TestVerifyRefusesWhatTheOwnerCanFixWithoutRepeatingTheSecret(t *testing.T) {
	ok := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	denied := newServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	html := newServer(t, text("<html><body>hi</body></html>"))
	shape := newServer(t, jsonAnswer(map[string]any{"items": []any{}}))
	for name, f := range map[string]connect.Fields{
		"no url":          {},
		"not http":        {FieldURL: "ftp://example.com/feed"},
		"no host":         {FieldURL: "https:///feed"},
		"user in url":     {FieldURL: "https://me:" + secret + "@example.com/feed"},
		"bad header":      {FieldURL: ok.srv.URL, FieldHeaders: secret},
		"bad header name": {FieldURL: ok.srv.URL, FieldHeaders: "X Key: " + secret},
		"header newline":  {FieldURL: ok.srv.URL, FieldHeaders: "X-Key: a\r: " + secret},
		"bad method":      {FieldURL: ok.srv.URL, FieldMethod: "GE T"},
		"script syntax":   {FieldURL: ok.srv.URL, FieldScript: "function transform( {"},
		"no transform":    {FieldURL: ok.srv.URL, FieldScript: "var x = 1"},
		"script throws":   {FieldURL: ok.srv.URL, FieldScript: "function transform() { throw new Error('bad shape') }"},
		"refused":         {FieldURL: denied.srv.URL + "?key=" + secret, FieldHeaders: "Authorization: Bearer " + secret},
		"not a feed":      {FieldURL: html.srv.URL + "?key=" + secret},
		"no list there":   {FieldURL: shape.srv.URL + "?key=" + secret},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := connector().Verify(context.Background(), f)
			if !connect.IsRefused(err) {
				t.Fatalf("got %v, want a refusal", err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("refusal %q repeats the secret", err)
			}
		})
	}
}

func TestWithoutAScriptTheDefaultShapeIsReadAndTheCursorGoesWhereTheOwnerPutsIt(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") == "" {
			jsonAnswer(map[string]any{
				"messages": []map[string]any{
					{"id": "m1", "chat": "invoices", "chat_name": "Invoices", "from": "Billing bot", "subject": "Invoice #123", "text": "Due Friday", "link": "https://example.com/i/123", "at": "2026-12-14T10:00:00Z"},
					{"id": 2, "text": "Noted"},
				},
				"cursor": "after-m2",
			})(w, r)
			return
		}
		jsonAnswer(map[string]any{"messages": []any{}})(w, r)
	})
	c := connector()
	creds := credentials(t, connect.Fields{FieldURL: s.srv.URL + "/feed?team=a&after={{cursor}}"})
	b, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds, "")
	if err != nil {
		t.Fatal(err)
	}
	if st := parseState(b.Cursor); st.Cursor != "after-m2" || st.Since != "2026-12-14T10:00:00Z" || len(b.Messages) != 2 {
		t.Fatalf("batch %+v", b)
	}
	m := b.Messages[0]
	if m.ExternalID != "m1" || m.ChatRef != "invoices" || m.ChatName != "Invoices" || m.ChatKind != sources.ChatGroup ||
		m.Author != "Billing bot" || m.Subject != "Invoice #123" || m.Body != "Due Friday" || m.Link != "https://example.com/i/123" ||
		!m.SentAt.Equal(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)) || m.Kind != tasks.ContextMessage || m.FromOwner {
		t.Fatalf("first message %+v", m)
	}
	m = b.Messages[1]
	if m.ExternalID != "2" || m.ChatRef != defaultChat || !m.SentAt.Equal(now) {
		t.Fatalf("second message %+v", m)
	}
	if q := s.got[0].query; q.Get("team") != "a" || q.Get("after") != "" {
		t.Fatalf("first query %v", q)
	}

	b, err = c.Poll(context.Background(), sources.Source{ID: 1}, creds, "after-m2")
	if err != nil {
		t.Fatal(err)
	}
	if parseState(b.Cursor).Cursor != "after-m2" || len(b.Messages) != 0 {
		t.Fatalf("an answer without a cursor must keep the last one: %+v", b)
	}
	if q := s.last().query; q.Get("after") != "after-m2" || q.Get("team") != "a" {
		t.Fatalf("second query %v", q)
	}
}

func TestAnyMethodIsSentWithItsBodyAndTheCursorAndSinceFilledIn(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	f := connect.Fields{
		FieldURL:    s.srv.URL + "/graphql",
		FieldMethod: "report",
		FieldUnsafe: AllowUnsafe,
		FieldBody:   `{"query":"{ items(after: \"{{cursor}}\", since: \"{{since}}\") { id } }"}`,
	}
	poll(t, f, "")
	r := s.last()
	if r.method != "REPORT" || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("request %+v", r)
	}
	if !strings.Contains(r.body, `after: \"\"`) || !strings.Contains(r.body, `since: \"2026-12-13T12:00:00Z\"`) {
		t.Fatalf("first body %s", r.body)
	}
	poll(t, f, "2026-12-14T11:00:00Z")
	if body := s.last().body; !strings.Contains(body, `after: \"2026-12-14T11:00:00Z\"`) || !strings.Contains(body, `since: \"2026-12-14T11:00:00Z\"`) {
		t.Fatalf("a cursor that is a time is also the since: %s", body)
	}

	for _, method := range []string{"PUT", "PATCH", "DELETE", "POST"} {
		poll(t, connect.Fields{FieldURL: s.srv.URL, FieldMethod: method, FieldUnsafe: AllowUnsafe, FieldBody: "a=1", FieldHeaders: "Content-Type: application/x-www-form-urlencoded"}, "")
		if r := s.last(); r.method != method || r.body != "a=1" || r.header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatalf("%s: %+v", method, r)
		}
	}
	poll(t, connect.Fields{FieldURL: s.srv.URL, FieldBody: "plain words"}, "")
	if r := s.last(); r.method != http.MethodGet || r.body != "plain words" || r.header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("a body goes even with GET: %+v", r)
	}
}

func TestACursorWithQuotesCannotBreakOutOfTheBodyOrTheQuery(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	f := connect.Fields{FieldURL: s.srv.URL + "/x?after={{cursor}}&team=a", FieldMethod: "POST", FieldUnsafe: AllowUnsafe, FieldBody: `{"after":"{{cursor}}"}`}
	poll(t, f, `a"&team=b`)
	r := s.last()
	if r.query.Get("after") != `a"&team=b` || r.query.Get("team") != "a" {
		t.Fatalf("query %v", r.query)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(r.body), &body); err != nil || body["after"] != `a"&team=b` {
		t.Fatalf("body %s: %v", r.body, err)
	}
}

const jiraLike = `function transform(response, context) {
  if (response.status !== 200) throw new Error("status " + response.status);
  var issues = response.json.data.results.filter(function (r) { return r.created > 0 });
  return {
    messages: issues.map(function (r) {
      return { id: String(r.key), text: r.fields.description.trim(), subject: r.title, chat: r.project.id,
               chat_name: r.project.name, from: r.user.name, link: r.url, at: new Date(r.created * 1000).toISOString() };
    }),
    cursor: response.headers["x-next"] + "|" + context.cursor + "|" + context.since
  };
}`

func TestAScriptTurnsAnyAnswerIntoMessages(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Next", "page-2")
		jsonAnswer(map[string]any{"data": map[string]any{"results": []map[string]any{
			{"key": 12345, "title": "Server down", "fields": map[string]any{"description": "  Disk full  "}, "project": map[string]any{"id": "OPS", "name": "Operations"},
				"user": map[string]any{"name": "Ana"}, "url": "https://tracker.example.com/12345", "created": 1765706400},
			{"key": 1, "created": 0},
		}}})(w, r)
	})
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: jiraLike}), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || parseState(b.Cursor).Cursor != "page-2|c1|2026-12-13T12:00:00Z" {
		t.Fatalf("batch %+v", b)
	}
	m := b.Messages[0]
	if m.ExternalID != "12345" || m.Body != "Disk full" || m.Subject != "Server down" || m.ChatRef != "OPS" || m.ChatName != "Operations" ||
		m.Author != "Ana" || m.Link != "https://tracker.example.com/12345" || !m.SentAt.Equal(time.Unix(1765706400, 0)) {
		t.Fatalf("message %+v", m)
	}
}

func TestAScriptGetsTheRawBodyWhenItIsNotJSON(t *testing.T) {
	s := newServer(t, text("alpha\nbeta\n"))
	script := `function transform(r) {
  return { messages: r.body.trim().split("\n").map(function (line, i) { return { id: line, text: "line " + (i + 1) + ": " + line } }), json: r.json };
}`
	ids, _ := poll(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: script}, "")
	if strings.Join(ids, ",") != "alpha,beta" {
		t.Fatalf("ids %v", ids)
	}
}

func TestAScriptCannotReachTheNetworkTheFilesOrTheHost(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{}))
	script := `function transform() {
  var missing = ["require", "fetch", "XMLHttpRequest", "process", "setTimeout", "setInterval", "module", "Deno", "Bun"].filter(function (n) { return typeof globalThis[n] !== "undefined" });
  return { messages: [{ id: "1", text: "reachable: " + missing.join(",") }] };
}`
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: script}), "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Messages[0].Body != "reachable:" {
		t.Fatalf("the script could see %q", b.Messages[0].Body)
	}
}

func TestAScriptThatRunsTooLongOrTooDeepIsStopped(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{}))
	for name, script := range map[string]string{
		"loop":      "function transform() { for (;;) {} }",
		"recursion": "function f(n) { return f(n + 1) + 1 } function transform() { return f(0) }",
		"top level": "for (;;) {} function transform() {}",
	} {
		t.Run(name, func(t *testing.T) {
			c := connector()
			c.ScriptTimeout = 100 * time.Millisecond
			start := time.Now()
			_, err := c.Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: script}), "")
			if !connect.IsRefused(err) {
				t.Fatalf("got %v, want a refusal", err)
			}
			if time.Since(start) > 3*time.Second {
				t.Fatal("the script was not stopped in time")
			}
		})
	}
}

func TestAScriptThatReturnsTheWrongShapeIsRefused(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{}))
	for name, script := range map[string]string{
		"nothing":    "function transform() {}",
		"a string":   "function transform() { return 'hi' }",
		"no list":    "function transform() { return { cursor: 'x' } }",
		"bad cursor": "function transform() { return { messages: [], cursor: { a: 1 } } }",
		"no id":      "function transform() { return { messages: [{ text: 'hi' }] } }",
		"cycle":      "function transform() { var a = {}; a.a = a; return a }",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: script}), "")
			if !connect.IsRefused(err) {
				t.Fatalf("got %v, want a refusal", err)
			}
		})
	}
}

func TestAnAnswerItCouldNotReadWholeIsRefusedNotCut(t *testing.T) {
	many := make([]map[string]any, maxMessages+1)
	for i := range many {
		many[i] = map[string]any{"id": fmt.Sprint(i), "text": "x"}
	}
	for name, body := range map[string]any{
		"too many":    map[string]any{"messages": many, "cursor": "next"},
		"too long":    map[string]any{"messages": []map[string]any{{"id": "1", "text": strings.Repeat("é", maxBody+1)}}},
		"no id":       map[string]any{"messages": []map[string]any{{"text": "hello"}}},
		"no text":     map[string]any{"messages": []map[string]any{{"id": "1", "text": "  "}}},
		"object text": map[string]any{"messages": []map[string]any{{"id": "1", "text": map[string]any{"a": 1}}}},
		"bad date":    map[string]any{"messages": []map[string]any{{"id": "1", "text": "hi", "at": "yesterday"}}},
		"not a list":  map[string]any{"messages": "none"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, jsonAnswer(body))
			_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "c0")
			if !connect.IsRefused(err) {
				t.Fatalf("got %v, want a refusal", err)
			}
		})
	}
	s := newServer(t, text(`{"messages": [], "pad": "`+strings.Repeat("x", maxResponse)+`"}`))
	if _, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), ""); !connect.IsRefused(err) {
		t.Fatalf("a large answer: got %v, want a refusal", err)
	}
	ok := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{{"id": "1", "text": strings.Repeat("é", maxBody)}}}))
	if _, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: ok.srv.URL}), ""); err != nil {
		t.Fatalf("exactly the limit is fine: %v", err)
	}
}

func TestTheTestButtonShowsTheWholeExchange(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "r-1")
		fmt.Fprint(w, `{"messages": [{"id": "1", "text": "hello"}], "cursor": "c2"}`)
	})
	f := connect.Fields{FieldURL: s.srv.URL, FieldHeaders: "X-Api-Key: " + secret, FieldScript: `function transform(r) { console.log("got", r.status, r.json.messages.length); return r.json }`}
	p, err := connector().Test(context.Background(), f, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != 200 || p.Duration < 20*time.Millisecond || p.ContentType != "application/json" || p.Size == 0 ||
		!strings.Contains(p.Body, `"hello"`) || p.Headers["X-Request-Id"] != "r-1" || p.Error != "" {
		t.Fatalf("probe %+v", p)
	}
	if len(p.Messages) != 1 || p.Messages[0].Body != "hello" || p.Cursor != "c2" || len(p.Logs) != 1 || p.Logs[0] != "got 200 1" {
		t.Fatalf("probe result %+v", p)
	}
	if strings.Contains(fmt.Sprint(p), secret) {
		t.Fatal("the probe repeats the secret")
	}
}

func TestTheTestButtonStillShowsTheAnswerWhenReadingItFails(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "boom")
	})
	p, err := connector().Test(context.Background(), connect.Fields{FieldURL: s.srv.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != 500 || p.Body != "boom" || p.Error == "" {
		t.Fatalf("probe %+v", p)
	}

	big := newServer(t, text(strings.Repeat("y", maxShown+10)))
	p, err = connector().Test(context.Background(), connect.Fields{FieldURL: big.srv.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Clipped || len(p.Body) != maxShown || p.Size != maxShown+10 || p.Error == "" {
		t.Fatalf("a long answer is shown clipped, with its real size: clipped %v len %d size %d err %q", p.Clipped, len(p.Body), p.Size, p.Error)
	}

	down := newServer(t, text(""))
	addr := down.srv.URL
	down.srv.Close()
	p, err = connector().Test(context.Background(), connect.Fields{FieldURL: addr}, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != 0 || p.Error == "" {
		t.Fatalf("an address that does not answer: %+v", p)
	}
	if _, err := connector().Test(context.Background(), connect.Fields{FieldURL: "nope"}, ""); !connect.IsRefused(err) {
		t.Fatalf("got %v, want a refusal", err)
	}
}

func TestAFeedKeepsCuttingLongPostsBecauseItHasNoScriptToTrimThem(t *testing.T) {
	long := strings.Repeat("word ", maxBody)
	s := newServer(t, text(`<rss version="2.0"><channel><title>Blog</title><item><guid>1</guid><title>Long</title><description>`+long+`</description><pubDate>Mon, 14 Dec 2026 11:00:00 GMT</pubDate></item></channel></rss>`))
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(b.Messages[0].Body)); n != maxBody {
		t.Fatalf("body has %d runes", n)
	}
}

const rss = `<?xml version="1.0"?>
<rss version="2.0"><channel><title>Status page</title>
<item><guid>old</guid><title>Old incident</title><description>long ago</description><pubDate>Fri, 11 Dec 2026 09:00:00 GMT</pubDate></item>
<item><guid>b</guid><title>Second</title><link>https://status.example.com/b</link><description>&lt;p&gt;Database &lt;b&gt;slow&lt;/b&gt; &amp;amp; retrying&lt;/p&gt;</description><pubDate>Mon, 14 Dec 2026 11:00:00 GMT</pubDate><author>ops@example.com</author></item>
<item><guid>a</guid><title>First</title><link>https://status.example.com/a</link><description>API down</description><pubDate>Mon, 14 Dec 2026 10:00:00 GMT</pubDate></item>
</channel></rss>`

func TestRSSIsReadNewestSinceTheCursorOldestFirstAndFetchedAsGiven(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, rss)
	})
	c := connector()
	f := connect.Fields{FieldURL: s.srv.URL + "/rss?lang=en"}
	acc, err := c.Verify(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Name != "Status page" {
		t.Fatalf("a feed is named after its title, got %q", acc.Name)
	}
	b, err := c.Poll(context.Background(), sources.Source{ID: 1}, credentials(t, f), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 2 || b.Messages[0].ExternalID != "a" || b.Messages[1].ExternalID != "b" {
		t.Fatalf("first poll reads the last day only, oldest first: %+v", b.Messages)
	}
	m := b.Messages[1]
	if m.ChatRef != rssChat || m.ChatName != "Status page" || m.ChatKind != sources.ChatChannel || m.Subject != "Second" ||
		m.Body != "Database slow & retrying" || m.Link != "https://status.example.com/b" || m.Author != "ops@example.com" ||
		!m.SentAt.Equal(time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("message %+v", m)
	}
	if b.Cursor != "2026-12-14T11:00:00Z" {
		t.Fatalf("cursor %q", b.Cursor)
	}
	if q := s.last().query; len(q) != 1 || q.Get("lang") != "en" {
		t.Fatalf("a feed is fetched as given: %v", q)
	}
	ids, cursor := poll(t, f, b.Cursor)
	if cursor != "2026-12-14T11:00:00Z" || strings.Contains(strings.Join(ids, ","), "old") {
		t.Fatalf("nothing new moves the cursor, and only the last day is read again: %v %q", ids, cursor)
	}
}

const atom = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Releases</title>
<entry><id>tag:r1</id><title>v1.2.0</title><link rel="alternate" href="https://example.com/r/1.2.0"/><updated>2026-12-14T09:30:00Z</updated><author><name>Ana</name></author><summary>Fixes</summary></entry>
<entry><id>tag:r2</id><title>v1.3.0</title><link href="https://example.com/r/1.3.0"/><updated>2026-12-14T11:30:00Z</updated><content type="html">&lt;p&gt;New things&lt;/p&gt;</content></entry>
</feed>`

func TestAtomIsRead(t *testing.T) {
	s := newServer(t, text(atom))
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "2026-12-14T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 2 || b.Messages[0].ExternalID != "tag:r1" || b.Cursor != "2026-12-14T11:30:00Z" {
		t.Fatalf("the new entry, after the last day's one read again: %+v %q", b.Messages, b.Cursor)
	}
	m := b.Messages[1]
	if m.ExternalID != "tag:r2" || m.Subject != "v1.3.0" || m.Body != "New things" || m.Link != "https://example.com/r/1.3.0" || m.ChatName != "Releases" {
		t.Fatalf("message %+v", m)
	}
}

func TestAFeedInAnotherEncodingIsRead(t *testing.T) {
	latin1 := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><rss version=\"2.0\"><channel><title>Caf\xe9</title>" +
		"<item><guid>1</guid><title>Ma\xf1ana</title><pubDate>Mon, 14 Dec 2026 11:00:00 GMT</pubDate></item></channel></rss>"
	s := newServer(t, text(latin1))
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || b.Messages[0].Subject != "Mañana" || b.Messages[0].ChatName != "Café" {
		t.Fatalf("batch %+v", b.Messages)
	}
}

func TestAJSONFeedIsReadWithoutAMapping(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{
		"version": "https://jsonfeed.org/version/1.1",
		"title":   "Blog",
		"items": []map[string]any{
			{"id": "p1", "title": "Hello", "content_html": "<p>Hi <i>all</i></p>", "url": "https://blog.example.com/p1", "date_published": "2026-12-14T11:00:00Z", "authors": []map[string]any{{"name": "Ana"}}},
			{"id": "p0", "content_text": "Old", "date_published": "2026-12-01T00:00:00Z"},
		},
	}))
	f := connect.Fields{FieldURL: s.srv.URL}
	acc, err := connector().Verify(context.Background(), f)
	if err != nil || acc.Name != "Blog" {
		t.Fatalf("account %+v %v", acc, err)
	}
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, f), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 {
		t.Fatalf("batch %+v", b.Messages)
	}
	m := b.Messages[0]
	if m.ExternalID != "p1" || m.Subject != "Hello" || m.Body != "Hi all" || m.Author != "Ana" || m.ChatName != "Blog" || m.Link != "https://blog.example.com/p1" {
		t.Fatalf("message %+v", m)
	}
}

func TestAFeedPollStopsAtAHundredWithoutSplittingASecond(t *testing.T) {
	var items strings.Builder
	for i := range maxMessages + 5 {
		at := now.Add(-time.Hour).Add(time.Duration(i/2) * time.Second)
		fmt.Fprintf(&items, "<item><guid>%d</guid><title>t</title><pubDate>%s</pubDate></item>", i, at.Format(time.RFC1123Z))
	}
	s := newServer(t, text(`<rss version="2.0"><channel><title>Busy</title>`+items.String()+`</channel></rss>`))
	b, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != maxMessages {
		t.Fatalf("read %d", len(b.Messages))
	}
	if b.Cursor != b.Messages[len(b.Messages)-1].SentAt.UTC().Format(time.RFC3339) {
		t.Fatalf("cursor %q", b.Cursor)
	}
}

func TestTheHeadersNeverFollowARedirectToAnotherHost(t *testing.T) {
	other := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	s := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.srv.URL+"/stolen", http.StatusFound)
	})
	_, err := connector().Verify(context.Background(), connect.Fields{FieldURL: s.srv.URL, FieldHeaders: "X-Api-Key: " + secret})
	if !connect.IsRefused(err) {
		t.Fatalf("got %v, want a refusal", err)
	}
	for _, r := range other.got {
		if r.header.Get("X-Api-Key") != "" {
			t.Fatal("the header reached another host")
		}
	}
}

func TestARedirectOnTheSameHostIsFollowed(t *testing.T) {
	var s *server
	s = newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, s.srv.URL+"/new", http.StatusMovedPermanently)
			return
		}
		jsonAnswer(map[string]any{"messages": []any{}})(w, r)
	})
	if _, err := connector().Verify(context.Background(), connect.Fields{FieldURL: s.srv.URL + "/old"}); err != nil {
		t.Fatal(err)
	}
}

func TestRedirectsMayMoveFromHTTPToHTTPSOnTheSameHostButNeverBack(t *testing.T) {
	cl := connector().client()
	via := func(raw string) []*http.Request {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		return []*http.Request{r}
	}
	next := func(raw string) *http.Request {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		return r
	}
	if err := cl.CheckRedirect(next("https://example.com/feed"), via("http://example.com/feed")); err != nil {
		t.Fatalf("http to https: %v", err)
	}
	if err := cl.CheckRedirect(next("http://example.com/feed"), via("https://example.com/feed")); err == nil {
		t.Fatal("https to http was allowed")
	}
	if err := cl.CheckRedirect(next("https://example.org/feed"), via("http://example.com/feed")); err == nil {
		t.Fatal("another host was allowed")
	}
}

func TestChatsNamesWhatTheFirstAnswerHolds(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{
		{"id": "1", "chat": "invoices", "chat_name": "Invoices", "text": "a", "at": "2026-12-14T09:00:00Z"},
		{"id": "2", "chat": "invoices", "chat_name": "Invoices", "text": "b", "at": "2026-12-14T10:00:00Z"},
		{"id": "3", "text": "c"},
	}}))
	chats, err := connector().Chats(context.Background(), connect.Fields{FieldURL: s.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 || chats[0].Ref != "invoices" || chats[0].Name != "Invoices" || chats[1].Ref != defaultChat {
		t.Fatalf("chats %+v", chats)
	}
	if chats[0].LastMessageAt == nil || !chats[0].LastMessageAt.Equal(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("last message %v", chats[0].LastMessageAt)
	}

	f := newServer(t, text(rss))
	chats, err = connector().Chats(context.Background(), connect.Fields{FieldURL: f.srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || chats[0].Ref != rssChat || chats[0].Name != "Status page" || chats[0].Kind != sources.ChatChannel {
		t.Fatalf("feed chats %+v", chats)
	}
}

func TestAScriptThatFailsOnAMissingJSONSaysWhyThereIsNone(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"not json": {"<?xml version=\"1.0\"?><feed>&quot;x&quot;</feed>", `the answer is not JSON; it starts with "<?xml version=\"1.0\"?><feed>&quot;x&quot;</feed>"`},
		"broken":   {`[{"id": 1,}]`, "the answer is not valid JSON: "},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, text(tc.body))
			_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: "function transform(r) { return { messages: r.json.filter(Boolean) } }"}), "")
			if !connect.IsRefused(err) || !strings.Contains(err.Error(), "response.json is null: "+tc.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
	s := newServer(t, text(strings.Repeat("x", 500)))
	_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: "function transform(r) { return r.json.x }"}), "")
	if err == nil || len(err.Error()) > 400 {
		t.Fatalf("the start of the answer is short: %v", err)
	}
	ok := newServer(t, text("plain"))
	_, err = connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: ok.srv.URL, FieldScript: "function transform(r) { throw new Error('mine') }"}), "")
	if err == nil || !strings.Contains(err.Error(), "mine") || strings.Contains(err.Error(), "response.json") {
		t.Fatalf("an error unrelated to json stays as it is: %v", err)
	}
}
