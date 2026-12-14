package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const testToken = "ghp_secretvalue123"

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

type note struct {
	ID          string
	Repo        string
	Title       string
	Reason      string
	Updated     time.Time
	SubjectURL  string
	LatestURL   string
	SubjectType string
}

type fake struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	notes   []note
	docs    map[string]any
	scopes  string
	paths   []string
	methods []string
	user    func(w http.ResponseWriter)
	notify  func(w http.ResponseWriter) bool
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, docs: map[string]any{}, scopes: "notifications, repo"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	f.methods = append(f.methods, r.Method)
	f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.t.Errorf("connector sent %s %s; it must only read", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testToken {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
		return
	}
	switch r.URL.Path {
	case "/user":
		if f.user != nil {
			f.user(w)
			return
		}
		if f.scopes != "" {
			w.Header().Set("X-OAuth-Scopes", f.scopes)
		}
		fmt.Fprint(w, `{"id":42,"login":"octo"}`)
	case "/notifications":
		if f.notify != nil && f.notify(w) {
			return
		}
		f.listNotifications(w, r)
	default:
		doc, ok := f.docs[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
			return
		}
		json.NewEncoder(w).Encode(doc)
	}
}

func (f *fake) listNotifications(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("all") != "true" {
		f.t.Errorf("all = %q, want true", q.Get("all"))
	}
	var since time.Time
	if s := q.Get("since"); s != "" {
		var err error
		since, err = time.Parse(time.RFC3339, s)
		if err != nil {
			f.t.Errorf("since %q is not RFC3339", s)
		}
	}
	var list []note
	for _, n := range f.notes {
		if n.Updated.After(since) {
			list = append(list, n)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per <= 0 || per > 50 {
		per = 50
	}
	page, _ := strconv.Atoi(q.Get("page"))
	if page <= 0 {
		page = 1
	}
	last := (len(list) + per - 1) / per
	if last == 0 {
		last = 1
	}
	link := func(p int, rel string) string {
		u := *r.URL
		qq := u.Query()
		qq.Set("page", strconv.Itoa(p))
		u.RawQuery = qq.Encode()
		return fmt.Sprintf(`<%s%s>; rel="%s"`, f.srv.URL, u.RequestURI(), rel)
	}
	var links []string
	if page > 1 {
		links = append(links, link(page-1, "prev"), link(1, "first"))
	}
	if page < last {
		links = append(links, link(page+1, "next"), link(last, "last"))
	}
	if len(links) > 0 {
		w.Header().Set("Link", strings.Join(links, ", "))
	}
	start, end := (page-1)*per, page*per
	if start > len(list) {
		start = len(list)
	}
	if end > len(list) {
		end = len(list)
	}
	out := []map[string]any{}
	for _, n := range list[start:end] {
		subj := map[string]any{"title": n.Title, "type": n.SubjectType, "url": nil, "latest_comment_url": nil}
		if n.SubjectURL != "" {
			subj["url"] = n.SubjectURL
		}
		if n.LatestURL != "" {
			subj["latest_comment_url"] = n.LatestURL
		}
		out = append(out, map[string]any{
			"id":         n.ID,
			"reason":     n.Reason,
			"unread":     true,
			"updated_at": n.Updated.Format(time.RFC3339),
			"subject":    subj,
			"repository": map[string]any{"full_name": n.Repo, "html_url": "https://github.com/" + n.Repo},
		})
	}
	json.NewEncoder(w).Encode(out)
}

func (f *fake) connector() *Connector {
	c := New(f.srv.Client(), func() time.Time { return now })
	c.Base = f.srv.URL
	return c
}

func creds(t *testing.T) []byte {
	t.Helper()
	b, err := json.Marshal(connect.Fields{"token": testToken})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestImplementsConnector(t *testing.T) {
	var _ connect.Connector = New(nil, time.Now)
	if c := New(nil, time.Now); c.base() != "https://api.github.com" {
		t.Fatalf("default base = %q", c.base())
	}
}

func TestVerifyReturnsAccount(t *testing.T) {
	f := newFake(t)
	acc, err := f.connector().Verify(context.Background(), connect.Fields{"token": "  " + testToken + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "42" || acc.Name != "octo" {
		t.Fatalf("account = %+v", acc)
	}
	if f.count("/notifications") != 1 {
		t.Fatal("verify should check that the token can read notifications")
	}
}

func TestVerifyEmptyToken(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "   "})
	if !connect.IsRefused(err) || err.Error() != "Paste a GitHub token" {
		t.Fatalf("err = %v", err)
	}
	if len(f.paths) != 0 {
		t.Fatal("an empty token must not reach GitHub")
	}
}

func TestVerifyUnauthorized(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "ghp_wrong"})
	if !connect.IsRefused(err) || err.Error() != "GitHub refused the token" {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyMissingScope(t *testing.T) {
	f := newFake(t)
	f.scopes = "read:user, gist"
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": testToken})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "notifications") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("refusal leaks the token")
	}
}

func TestVerifyNotificationsForbidden(t *testing.T) {
	f := newFake(t)
	f.scopes = ""
	f.notify = func(w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"Resource not accessible by personal access token"}`)
		return true
	}
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": testToken})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "classic") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyServerErrorIsNotRefused(t *testing.T) {
	f := newFake(t)
	f.user = func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) }
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": testToken})
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("error leaks the token")
	}
}

func TestPollReadsLatestCommentAndSubject(t *testing.T) {
	f := newFake(t)
	base := f.srv.URL
	cursor := now.Add(-2 * time.Hour)
	f.notes = []note{
		{ID: "1", Repo: "acme/api", Title: "Crash on start", Reason: "mention", SubjectType: "Issue",
			Updated:    cursor.Add(10 * time.Minute),
			SubjectURL: base + "/repos/acme/api/issues/7", LatestURL: base + "/repos/acme/api/issues/comments/99"},
		{ID: "2", Repo: "acme/web", Title: "Add login", Reason: "review_requested", SubjectType: "PullRequest",
			Updated:    cursor.Add(20 * time.Minute),
			SubjectURL: base + "/repos/acme/web/pulls/3"},
		{ID: "3", Repo: "acme/web", Title: "v1.0", Reason: "subscribed", SubjectType: "Release",
			Updated: cursor.Add(-time.Minute)},
	}
	f.docs["/repos/acme/api/issues/comments/99"] = map[string]any{
		"body": "Can you look at this by Friday?", "html_url": "https://github.com/acme/api/issues/7#issuecomment-99",
		"user": map[string]any{"login": "alice"}, "updated_at": cursor.Add(10 * time.Minute).Format(time.RFC3339),
	}
	f.docs["/repos/acme/web/pulls/3"] = map[string]any{
		"body": "Please review the login flow", "html_url": "https://github.com/acme/web/pull/3",
		"user": map[string]any{"login": "octo"},
	}

	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), cursor.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 2 {
		t.Fatalf("got %d messages, want 2: %+v", len(b.Messages), b.Messages)
	}
	m := b.Messages[0]
	if m.ExternalID != "1:"+cursor.Add(10*time.Minute).Format(time.RFC3339) {
		t.Errorf("ExternalID = %q", m.ExternalID)
	}
	if m.ChatRef != "acme/api" || m.ChatName != "acme/api" || m.ChatKind != sources.ChatGroup {
		t.Errorf("chat = %q %q %q", m.ChatRef, m.ChatName, m.ChatKind)
	}
	if m.Author != "alice" || m.FromOwner {
		t.Errorf("author = %q fromOwner = %v", m.Author, m.FromOwner)
	}
	if m.Subject != "[acme/api] Crash on start (mention)" {
		t.Errorf("subject = %q", m.Subject)
	}
	if m.Body != "Can you look at this by Friday?" || m.Link != "https://github.com/acme/api/issues/7#issuecomment-99" {
		t.Errorf("body/link = %q %q", m.Body, m.Link)
	}
	if !m.SentAt.Equal(cursor.Add(10*time.Minute)) || m.Kind != tasks.ContextMessage {
		t.Errorf("sentAt/kind = %v %q", m.SentAt, m.Kind)
	}
	pr := b.Messages[1]
	if pr.Author != "octo" || !pr.FromOwner || pr.Body != "Please review the login flow" || pr.Link != "https://github.com/acme/web/pull/3" {
		t.Errorf("pr message = %+v", pr)
	}
	if b.Cursor != cursor.Add(20*time.Minute).Format(time.RFC3339) {
		t.Errorf("cursor = %q", b.Cursor)
	}
	if b.Credentials != nil {
		t.Error("credentials must stay nil")
	}
	if f.count("/user") != 1 {
		t.Errorf("/user called %d times, want 1", f.count("/user"))
	}
}

func TestPollEmptyCursorLooksBackOneDay(t *testing.T) {
	f := newFake(t)
	f.notes = []note{
		{ID: "old", Repo: "a/b", Title: "old", Reason: "mention", Updated: now.Add(-25 * time.Hour)},
		{ID: "new", Repo: "a/b", Title: "new", Reason: "mention", Updated: now.Add(-23 * time.Hour)},
	}
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || !strings.HasPrefix(b.Messages[0].ExternalID, "new:") {
		t.Fatalf("messages = %+v", b.Messages)
	}
	if b.Messages[0].Body != "new" || b.Messages[0].Link != "https://github.com/a/b" {
		t.Errorf("a subject with no url falls back to its title and the repo: %+v", b.Messages[0])
	}
}

func TestPollNothingNewKeepsCursorAndSkipsUser(t *testing.T) {
	f := newFake(t)
	cursor := now.Add(-time.Hour).Format(time.RFC3339)
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 0 || b.Cursor != cursor {
		t.Fatalf("batch = %+v", b)
	}
	if f.count("/user") != 0 {
		t.Fatal("no notifications should not cost a /user call")
	}
}

func TestPollPaginatesOldestFirstWithoutGaps(t *testing.T) {
	f := newFake(t)
	start := now.Add(-10 * time.Hour)
	for i := range 130 {
		f.notes = append(f.notes, note{ID: strconv.Itoa(i), Repo: "a/b", Title: "t" + strconv.Itoa(i), Reason: "mention",
			Updated: start.Add(time.Duration(i) * time.Minute)})
	}
	c := f.connector()
	b, err := c.Poll(context.Background(), sources.Source{}, creds(t), start.Add(-time.Second).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 100 {
		t.Fatalf("got %d messages, want 100", len(b.Messages))
	}
	for i, m := range b.Messages {
		if !strings.HasPrefix(m.ExternalID, strconv.Itoa(i)+":") {
			t.Fatalf("message %d = %q, want the oldest first", i, m.ExternalID)
		}
	}
	if b.Cursor != start.Add(99*time.Minute).Format(time.RFC3339) {
		t.Fatalf("cursor = %q", b.Cursor)
	}
	if n := f.count("/notifications"); n > 4 {
		t.Errorf("%d notification pages fetched, want at most 4", n)
	}
	b2, err := c.Poll(context.Background(), sources.Source{}, creds(t), b.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(b2.Messages) != 30 || !strings.HasPrefix(b2.Messages[0].ExternalID, "100:") {
		t.Fatalf("second poll got %d, first %+v", len(b2.Messages), b2.Messages[:1])
	}
}

func TestPollDoesNotSplitASecondAtTheCut(t *testing.T) {
	f := newFake(t)
	start := now.Add(-5 * time.Hour)
	for i := range 99 {
		f.notes = append(f.notes, note{ID: strconv.Itoa(i), Repo: "a/b", Title: "t", Reason: "mention", Updated: start.Add(time.Duration(i) * time.Minute)})
	}
	same := start.Add(200 * time.Minute)
	f.notes = append(f.notes,
		note{ID: "x", Repo: "a/b", Title: "t", Reason: "mention", Updated: same},
		note{ID: "y", Repo: "a/b", Title: "t", Reason: "mention", Updated: same})
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), start.Add(-time.Second).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 99 || b.Cursor != start.Add(98*time.Minute).Format(time.RFC3339) {
		t.Fatalf("got %d messages, cursor %q", len(b.Messages), b.Cursor)
	}
}

func TestPollTruncatesBody(t *testing.T) {
	f := newFake(t)
	f.notes = []note{{ID: "1", Repo: "a/b", Title: "t", Reason: "mention", Updated: now.Add(-time.Hour),
		SubjectURL: f.srv.URL + "/repos/a/b/issues/1"}}
	f.docs["/repos/a/b/issues/1"] = map[string]any{"body": strings.Repeat("é", 5000), "html_url": "https://github.com/a/b/issues/1", "user": map[string]any{"login": "bob"}}
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(b.Messages[0].Body)); n != 4000 {
		t.Fatalf("body has %d characters, want 4000", n)
	}
}

func TestPollDoesNotSendTokenElsewhere(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request to a foreign host %s with auth %q", r.URL, r.Header.Get("Authorization"))
	}))
	defer other.Close()
	f := newFake(t)
	f.notes = []note{{ID: "1", Repo: "a/b", Title: "title", Reason: "mention", Updated: now.Add(-time.Hour),
		SubjectURL: other.URL + "/repos/a/b/issues/1", LatestURL: other.URL + "/x"}}
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if b.Messages[0].Body != "title" {
		t.Fatalf("body = %q", b.Messages[0].Body)
	}
}

func TestPollMissingSubjectFallsBackToTitle(t *testing.T) {
	f := newFake(t)
	f.notes = []note{{ID: "1", Repo: "a/b", Title: "gone", Reason: "mention", Updated: now.Add(-time.Hour),
		SubjectURL: f.srv.URL + "/repos/a/b/issues/404"}}
	b, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || b.Messages[0].Body != "gone" {
		t.Fatalf("messages = %+v", b.Messages)
	}
}

func TestPollUnauthorizedIsRefused(t *testing.T) {
	f := newFake(t)
	bad, _ := json.Marshal(connect.Fields{"token": "ghp_revoked"})
	_, err := f.connector().Poll(context.Background(), sources.Source{}, bad, "")
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "ghp_revoked") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollRateLimitedSaysWhenToRetry(t *testing.T) {
	f := newFake(t)
	reset := now.Add(17 * time.Minute)
	f.notify = func(w http.ResponseWriter) bool {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		return true
	}
	_, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err == nil || connect.IsRefused(err) || !strings.Contains(err.Error(), reset.Format(time.RFC3339)) {
		t.Fatalf("err = %v", err)
	}
	if f.count("/notifications") != 1 {
		t.Fatal("a rate-limited poll must not retry")
	}
}

func TestPollRetryAfter(t *testing.T) {
	f := newFake(t)
	f.notify = func(w http.ResponseWriter) bool {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}
	_, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err == nil || !strings.Contains(err.Error(), now.Add(2*time.Minute).Format(time.RFC3339)) {
		t.Fatalf("err = %v", err)
	}
}

func TestPollRejectsUnreadableCredentials(t *testing.T) {
	f := newFake(t)
	if _, err := f.connector().Poll(context.Background(), sources.Source{}, []byte("nope"), ""); err == nil {
		t.Fatal("want an error")
	}
	if _, err := f.connector().Poll(context.Background(), sources.Source{}, []byte(`{"token":""}`), ""); !connect.IsRefused(err) {
		t.Fatalf("empty stored token: err = %v", err)
	}
}

func TestLinkFollowsOnlyBase(t *testing.T) {
	c := &Connector{Base: "https://api.github.com"}
	for raw, want := range map[string]bool{
		"https://api.github.com/notifications?page=2": true,
		"https://api.github.com.evil.io/x":            false,
		"http://api.github.com/x":                     false,
		"https://evil.io/https://api.github.com/x":    false,
	} {
		if got := c.ours(raw); got != want {
			t.Errorf("ours(%q) = %v, want %v", raw, got, want)
		}
	}
}

var _ connect.Lister = (*Connector)(nil)

func repo(name string, pushed string) map[string]any {
	r := map[string]any{"full_name": name, "name": name[strings.Index(name, "/")+1:], "pushed_at": nil}
	if pushed != "" {
		r["pushed_at"] = pushed
	}
	return r
}

// repoPages serves /user/repos as the given pages, linking each to the next, and records every query.
func repoPages(t *testing.T, pages ...[]map[string]any) (*Connector, *[]url.Values) {
	t.Helper()
	var mu sync.Mutex
	var queries []url.Values
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("connector sent %s %s; it must only read", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/user/repos" {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		queries = append(queries, r.URL.Query())
		mu.Unlock()
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if n <= 0 {
			n = 1
		}
		if n < len(pages) {
			u := *r.URL
			q := u.Query()
			q.Set("page", strconv.Itoa(n+1))
			u.RawQuery = q.Encode()
			w.Header().Set("Link", fmt.Sprintf(`<%s%s>; rel="next"`, srv.URL, u.RequestURI()))
		}
		json.NewEncoder(w).Encode(pages[n-1])
	}))
	t.Cleanup(srv.Close)
	c := New(srv.Client(), func() time.Time { return now })
	c.Base = srv.URL
	return c, &queries
}

func TestChatsListsRepositoriesTheTokenSees(t *testing.T) {
	c, queries := repoPages(t, []map[string]any{
		repo("acme/api", "2026-12-13T10:00:00Z"),
		repo("octo/empty", ""),
	})
	chats, err := c.Chats(context.Background(), connect.Fields{"token": " " + testToken + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 {
		t.Fatalf("chats = %+v", chats)
	}
	pushed := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	api := chats[0]
	if api.Ref != "acme/api" || api.Name != "acme/api" || api.Kind != sources.ChatGroup || api.LastMessageAt == nil || !api.LastMessageAt.Equal(pushed) {
		t.Fatalf("first chat = %+v", api)
	}
	if chats[1].Ref != "octo/empty" || chats[1].LastMessageAt != nil {
		t.Fatalf("second chat = %+v", chats[1])
	}
	q := (*queries)[0]
	if q.Get("sort") != "pushed" || q.Get("direction") != "desc" || q.Get("per_page") != "100" || q.Get("affiliation") != "owner,collaborator,organization_member" {
		t.Fatalf("query = %v", q)
	}
}

func TestChatsReadsAtMostThreePages(t *testing.T) {
	var pages [][]map[string]any
	for p := range 5 {
		var page []map[string]any
		for i := range 100 {
			page = append(page, repo(fmt.Sprintf("acme/r%d-%d", p, i), ""))
		}
		pages = append(pages, page)
	}
	c, queries := repoPages(t, pages...)
	chats, err := c.Chats(context.Background(), connect.Fields{"token": testToken})
	if err != nil {
		t.Fatal(err)
	}
	if len(*queries) != 3 || len(chats) != 300 {
		t.Fatalf("requests = %d, chats = %d; want 3 and 300", len(*queries), len(chats))
	}
}

func TestChatsDoesNotFollowLinksElsewhere(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("token sent to another host: %s", r.Header.Get("Authorization"))
	}))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", fmt.Sprintf(`<%s/user/repos?page=2>; rel="next"`, other.URL))
		json.NewEncoder(w).Encode([]map[string]any{repo("acme/api", "")})
	}))
	t.Cleanup(srv.Close)
	c := New(srv.Client(), func() time.Time { return now })
	c.Base = srv.URL
	chats, err := c.Chats(context.Background(), connect.Fields{"token": testToken})
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats = %+v, err = %v", chats, err)
	}
}

func TestChatsRefusals(t *testing.T) {
	f := newFake(t)
	if _, err := f.connector().Chats(context.Background(), connect.Fields{"token": "  "}); !connect.IsRefused(err) {
		t.Fatalf("empty token: err = %v", err)
	}
	if len(f.paths) != 0 {
		t.Fatal("an empty token must not reach GitHub")
	}
	_, err := f.connector().Chats(context.Background(), connect.Fields{"token": "wrong"})
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("bad token: err = %v", err)
	}
}

func TestChatsServerErrorIsNotRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.Client(), func() time.Time { return now })
	c.Base = srv.URL
	if _, err := c.Chats(context.Background(), connect.Fields{"token": testToken}); err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v, want plain error", err)
	}
}

func TestChatsRefsMatchPolledMessages(t *testing.T) {
	f := newFake(t)
	f.notes = []note{{ID: "1", Repo: "acme/api", Title: "Fix login", Reason: "mention", Updated: now.Add(-time.Hour)}}
	f.docs["/user/repos"] = []map[string]any{repo("acme/api", "2026-12-14T11:00:00Z")}
	batch, err := f.connector().Poll(context.Background(), sources.Source{}, creds(t), "")
	if err != nil || len(batch.Messages) != 1 {
		t.Fatalf("poll: %+v, %v", batch, err)
	}
	chats, err := f.connector().Chats(context.Background(), connect.Fields{"token": testToken})
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats = %+v, err = %v", chats, err)
	}
	if chats[0].Ref != batch.Messages[0].ChatRef {
		t.Fatalf("chat ref %q, message ChatRef %q", chats[0].Ref, batch.Messages[0].ChatRef)
	}
}
