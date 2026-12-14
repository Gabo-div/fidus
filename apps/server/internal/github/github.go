// Package github reads the owner's GitHub notifications, and the comment or issue behind each one, for ingest.
// It only sends GET requests: notifications are never marked read or done.
//
// The notifications endpoints accept only a classic personal access token. The minimum is the
// "notifications" scope for public repositories, or "repo" to also read issues and comments in private ones.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	API        = "https://api.github.com"
	FieldToken = "token"

	maxMessages = 100
	maxBody     = 4000
	perPage     = 50
	// Pages walked back from the last one; three always hold the oldest 101 at 50 per page.
	maxTailPages = 3
	maxResponse  = 16 << 20
	lookBack     = 24 * time.Hour
	repoPerPage  = 100
	maxRepoPages = 3
)

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Lister    = (*Connector)(nil)
)

type Connector struct {
	HTTP *http.Client
	// Base is the API root; empty means https://api.github.com.
	Base string
	Now  func() time.Time
}

func New(client *http.Client, now func() time.Time) *Connector {
	return &Connector{HTTP: client, Now: now}
}

func (c *Connector) base() string {
	if c.Base == "" {
		return API
	}
	return strings.TrimRight(c.Base, "/")
}

func (c *Connector) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

func (c *Connector) client() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}
	return c.HTTP
}

// ours reports whether a URL GitHub handed back points at the API root, so the token is never sent elsewhere.
func (c *Connector) ours(raw string) bool {
	b, err := url.Parse(c.base())
	if err != nil {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	return u.Scheme == b.Scheme && u.Host == b.Host && strings.HasPrefix(u.Path, strings.TrimRight(b.Path, "/")+"/")
}

var errRefusedToken = connect.Refused("GitHub refused the token")

// statusError is an answer other than 2xx; its text never holds the token or the URL.
type statusError struct {
	code  int
	retry time.Time
}

func (e statusError) Error() string {
	if !e.retry.IsZero() {
		return "github: rate limited; retry after " + e.retry.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("github answered %d", e.code)
}

func (e statusError) limited() bool { return !e.retry.IsZero() }

func (c *Connector) rateLimit(resp *http.Response) time.Time {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return time.Time{}
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
		return c.now().Add(time.Duration(s) * time.Second)
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if r, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return time.Unix(r, 0)
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return c.now().Add(time.Minute)
	}
	return time.Time{}
}

type reply struct {
	header http.Header
	body   []byte
}

func (c *Connector) get(ctx context.Context, token, rawURL string) (reply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return reply{}, errors.New("github: bad request url")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.client().Do(req)
	if err != nil {
		return reply{}, fmt.Errorf("github: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return reply{}, fmt.Errorf("github: read: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return reply{}, statusError{code: resp.StatusCode, retry: c.rateLimit(resp)}
	}
	if len(body) > maxResponse {
		return reply{}, errors.New("github: response too large")
	}
	return reply{header: resp.Header, body: body}, nil
}

func (c *Connector) getJSON(ctx context.Context, token, rawURL string, out any) (reply, error) {
	r, err := c.get(ctx, token, rawURL)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(r.body, out); err != nil {
		return r, errors.New("github: unreadable response")
	}
	return r, nil
}

func refuseAuth(err error, forbidden string) error {
	var s statusError
	if !errors.As(err, &s) || s.limited() {
		return err
	}
	switch s.code {
	case http.StatusUnauthorized:
		return errRefusedToken
	case http.StatusForbidden:
		return connect.Refused(forbidden)
	}
	return err
}

const needClassic = "GitHub would not list notifications with this token: use a classic token with the notifications scope (and repo for private repositories)"

type user struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

func (c *Connector) user(ctx context.Context, token string) (user, http.Header, error) {
	var u user
	r, err := c.getJSON(ctx, token, c.base()+"/user", &u)
	if err != nil {
		return u, nil, refuseAuth(err, "GitHub refused the token")
	}
	if u.Login == "" {
		return u, nil, errors.New("github: /user returned no login")
	}
	return u, r.header, nil
}

func hasScope(header string, want ...string) bool {
	for s := range strings.SplitSeq(header, ",") {
		for _, w := range want {
			if strings.TrimSpace(s) == w {
				return true
			}
		}
	}
	return false
}

func (c *Connector) Verify(ctx context.Context, fields connect.Fields) (connect.Account, error) {
	token := strings.TrimSpace(fields[FieldToken])
	if token == "" {
		return connect.Account{}, connect.Refused("Paste a GitHub token")
	}
	u, h, err := c.user(ctx, token)
	if err != nil {
		return connect.Account{}, err
	}
	// Classic tokens list their scopes; fine-grained ones send no header and are judged by the probe below.
	if scopes, ok := h["X-Oauth-Scopes"]; ok && !hasScope(strings.Join(scopes, ","), "notifications", "repo") {
		return connect.Account{}, connect.Refused("The token is missing the notifications scope (add repo too for private repositories)")
	}
	q := url.Values{"all": {"true"}, "per_page": {"1"}}
	if _, err := c.get(ctx, token, c.base()+"/notifications?"+q.Encode()); err != nil {
		return connect.Account{}, refuseAuth(err, needClassic)
	}
	return connect.Account{ID: strconv.FormatInt(u.ID, 10), Name: u.Login}, nil
}

type thread struct {
	ID        string `json:"id"`
	Reason    string `json:"reason"`
	UpdatedAt string `json:"updated_at"`
	Subject   struct {
		Title            string `json:"title"`
		URL              string `json:"url"`
		LatestCommentURL string `json:"latest_comment_url"`
	} `json:"subject"`
	Repository struct {
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
	} `json:"repository"`
	updated time.Time
}

// item is a comment, issue, pull request, release or commit: the fields they share, by either author key.
type item struct {
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	User    *struct {
		Login string `json:"login"`
	} `json:"user"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	Commit *struct {
		Message string `json:"message"`
	} `json:"commit"`
}

func nextLinks(h http.Header) map[string]string {
	out := map[string]string{}
	for _, v := range h.Values("Link") {
		for part := range strings.SplitSeq(v, ",") {
			segs := strings.Split(part, ";")
			if len(segs) < 2 {
				continue
			}
			u := strings.TrimSpace(segs[0])
			if !strings.HasPrefix(u, "<") || !strings.HasSuffix(u, ">") {
				continue
			}
			for _, p := range segs[1:] {
				p = strings.TrimSpace(p)
				if rel, ok := strings.CutPrefix(p, "rel="); ok {
					out[strings.Trim(rel, `"`)] = u[1 : len(u)-1]
				}
			}
		}
	}
	return out
}

func (c *Connector) page(ctx context.Context, token, rawURL string) ([]thread, map[string]string, error) {
	var list []thread
	r, err := c.getJSON(ctx, token, rawURL, &list)
	if err != nil {
		return nil, nil, refuseAuth(err, needClassic)
	}
	return list, nextLinks(r.header), nil
}

// threads lists notifications updated after since. GitHub sorts them newest first, so when there are
// more than one poll takes, the oldest are read from the last page backwards.
func (c *Connector) threads(ctx context.Context, token string, since time.Time) ([]thread, error) {
	q := url.Values{"all": {"true"}, "since": {since.UTC().Format(time.RFC3339)}, "per_page": {strconv.Itoa(perPage)}}
	first := c.base() + "/notifications?" + q.Encode()
	list, links, err := c.page(ctx, token, first)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{first: true}
	if last, ok := links["last"]; ok && c.ours(last) {
		var tail []thread
		next := last
		for range maxTailPages {
			if next == "" || seen[next] || !c.ours(next) || len(tail) > maxMessages {
				break
			}
			seen[next] = true
			got, l, err := c.page(ctx, token, next)
			if err != nil {
				return nil, err
			}
			tail = append(tail, got...)
			next = l["prev"]
		}
		list = append(list, tail...)
	}
	out := make([]thread, 0, len(list))
	dup := map[string]bool{}
	for _, t := range list {
		u, err := time.Parse(time.RFC3339, t.UpdatedAt)
		if err != nil || t.ID == "" || dup[t.ID+":"+t.UpdatedAt] {
			continue
		}
		dup[t.ID+":"+t.UpdatedAt] = true
		t.updated = u
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].updated.Equal(out[j].updated) {
			return out[i].updated.Before(out[j].updated)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// cut keeps the oldest maxMessages without splitting one second across two polls: since only returns what
// was updated after the cursor, a second cut in half would lose its other half.
func cut(list []thread) []thread {
	if len(list) <= maxMessages {
		return list
	}
	boundary := list[maxMessages].updated
	n := maxMessages
	for n > 0 && list[n-1].updated.Equal(boundary) {
		n--
	}
	if n == 0 {
		return list[:maxMessages]
	}
	return list[:n]
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) <= maxBody {
		return s
	}
	return string(r[:maxBody])
}

func (c *Connector) detail(ctx context.Context, token string, t thread) (item, error) {
	target := t.Subject.LatestCommentURL
	if target == "" {
		target = t.Subject.URL
	}
	var it item
	if target == "" || !c.ours(target) {
		return it, nil
	}
	if _, err := c.getJSON(ctx, token, target, &it); err != nil {
		var s statusError
		if errors.As(err, &s) && !s.limited() && (s.code == http.StatusNotFound || s.code == http.StatusGone || s.code == http.StatusForbidden) {
			return item{}, nil
		}
		return item{}, err
	}
	return it, nil
}

func (c *Connector) Poll(ctx context.Context, _ sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	fields, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	token := strings.TrimSpace(fields[FieldToken])
	if token == "" {
		return syncer.Batch{}, connect.Refused("Paste a GitHub token")
	}
	since, err := time.Parse(time.RFC3339, cursor)
	if err != nil {
		since = c.now().Add(-lookBack)
	}
	list, err := c.threads(ctx, token, since)
	if err != nil {
		return syncer.Batch{}, err
	}
	list = cut(list)
	if len(list) == 0 {
		return syncer.Batch{Cursor: cursor}, nil
	}
	owner, _, err := c.user(ctx, token)
	if err != nil {
		return syncer.Batch{}, err
	}
	msgs := make([]ingest.Message, 0, len(list))
	for _, t := range list {
		it, err := c.detail(ctx, token, t)
		if err != nil {
			return syncer.Batch{}, err
		}
		msgs = append(msgs, message(t, it, owner.Login))
	}
	return syncer.Batch{Messages: msgs, Cursor: list[len(list)-1].updated.UTC().Format(time.RFC3339)}, nil
}

// Chats lists the repositories the token can open, most recently pushed first, named as Poll names their messages.
func (c *Connector) Chats(ctx context.Context, fields connect.Fields) ([]sources.Chat, error) {
	token := strings.TrimSpace(fields[FieldToken])
	if token == "" {
		return nil, connect.Refused("Paste a GitHub token")
	}
	q := url.Values{
		"affiliation": {"owner,collaborator,organization_member"},
		"sort":        {"pushed"},
		"direction":   {"desc"},
		"per_page":    {strconv.Itoa(repoPerPage)},
	}
	next := c.base() + "/user/repos?" + q.Encode()
	seen := map[string]bool{}
	var out []sources.Chat
	for range maxRepoPages {
		if next == "" || !c.ours(next) {
			break
		}
		var repos []struct {
			FullName string `json:"full_name"`
			PushedAt string `json:"pushed_at"`
		}
		r, err := c.getJSON(ctx, token, next, &repos)
		if err != nil {
			return nil, refuseAuth(err, "GitHub would not list repositories with this token")
		}
		for _, repo := range repos {
			if repo.FullName == "" || seen[repo.FullName] {
				continue
			}
			seen[repo.FullName] = true
			chat := sources.Chat{Ref: repo.FullName, Name: repo.FullName, Kind: sources.ChatGroup}
			if t, err := time.Parse(time.RFC3339, repo.PushedAt); err == nil {
				chat.LastMessageAt = &t
			}
			out = append(out, chat)
		}
		next = nextLinks(r.header)["next"]
	}
	return out, nil
}

func message(t thread, it item, owner string) ingest.Message {
	author := ""
	switch {
	case it.User != nil:
		author = it.User.Login
	case it.Author != nil:
		author = it.Author.Login
	}
	body := it.Body
	if body == "" && it.Commit != nil {
		body = it.Commit.Message
	}
	if strings.TrimSpace(body) == "" {
		body = t.Subject.Title
	}
	link := it.HTMLURL
	if link == "" {
		link = t.Repository.HTMLURL
	}
	repo := t.Repository.FullName
	return ingest.Message{
		ExternalID: t.ID + ":" + t.UpdatedAt,
		ChatRef:    repo,
		ChatName:   repo,
		ChatKind:   sources.ChatGroup,
		Author:     author,
		Subject:    "[" + repo + "] " + t.Subject.Title + " (" + t.Reason + ")",
		Body:       truncate(body),
		Link:       link,
		SentAt:     t.updated,
		Kind:       tasks.ContextMessage,
		FromOwner:  author != "" && strings.EqualFold(author, owner),
	}
}
