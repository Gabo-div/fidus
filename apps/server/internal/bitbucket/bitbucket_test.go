package bitbucket

import (
	"context"
	"encoding/json"
	"fmt"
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

const (
	testEmail = "ana@example.com"
	testToken = "ATATT-secret-token"
	meUUID    = "{11111111-aaaa}"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func at(h, m int) string {
	return time.Date(2026, 12, 14, h, m, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000000+00:00")
}

func user(uuid, name string) map[string]any {
	return map[string]any{"uuid": uuid, "display_name": name, "nickname": strings.ToLower(name), "type": "user"}
}

var (
	me    = user(meUUID, "Ana")
	bob   = user("{bob}", "Bob")
	carol = user("{carol}", "Carol")
)

func pr(repo string, id int, title string, author map[string]any, created, updated string) map[string]any {
	return map[string]any{
		"id": id, "title": title, "state": "OPEN", "author": author,
		"created_on": created, "updated_on": updated,
		"description": "Adds the " + title + " feature",
		"destination": map[string]any{"repository": map[string]any{"full_name": repo}, "branch": map[string]any{"name": "main"}},
		"source":      map[string]any{"branch": map[string]any{"name": "feature"}},
		"links":       map[string]any{"html": map[string]any{"href": "https://bitbucket.org/" + repo + "/pull-requests/" + fmt.Sprint(id)}},
	}
}

func comment(id int, by map[string]any, text, created string) map[string]any {
	return map[string]any{"comment": map[string]any{
		"id": id, "user": by, "created_on": created, "updated_on": created, "deleted": false,
		"content": map[string]any{"raw": text},
		"links":   map[string]any{"html": map[string]any{"href": fmt.Sprintf("https://bitbucket.org/x/pull-requests/1/_/diff#comment-%d", id)}},
	}}
}

type fake struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	queries map[string][]url.Values
	routes  map[string]func(q url.Values) (int, any)
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, queries: map[string][]url.Values{}, routes: map[string]func(url.Values) (int, any){}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("connector sent %s %s; it must only read", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		email, token, ok := r.BasicAuth()
		if !ok || email != testEmail || token != testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.queries[r.URL.Path] = append(f.queries[r.URL.Path], r.URL.Query())
		route, ok := f.routes[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			t.Errorf("unexpected request %s", r.URL.String())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		status, body := route(r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(f.srv.Close)
	f.routes["/user"] = func(url.Values) (int, any) { return 200, me }
	return f
}

func (f *fake) handle(path string, h func(q url.Values) (int, any)) {
	f.routes[path] = h
}

func (f *fake) page(values ...any) map[string]any {
	return map[string]any{"pagelen": 50, "values": values}
}

func (f *fake) connector() *Connector {
	c := New(f.srv.Client(), func() time.Time { return now })
	c.Base = f.srv.URL
	return c
}

func creds(t *testing.T) []byte {
	b, err := json.Marshal(connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var src = sources.Source{ID: 1, Kind: sources.KindBitbucket}

var _ connect.Connector = (*Connector)(nil)

func TestNewDefaultsToBitbucketCloud(t *testing.T) {
	c := New(nil, nil)
	if c.base() != "https://api.bitbucket.org/2.0" {
		t.Fatalf("base = %q", c.base())
	}
}

func TestVerifyNamesMissingField(t *testing.T) {
	f := newFake(t)
	full := connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"}
	for _, name := range []string{"email", "token", "workspace"} {
		fields := connect.Fields{}
		for k, v := range full {
			if k != name {
				fields[k] = v
			}
		}
		fields[name] = "  "
		_, err := f.connector().Verify(context.Background(), fields)
		if !connect.IsRefused(err) || !strings.Contains(err.Error(), name) {
			t.Fatalf("missing %s: err = %v", name, err)
		}
	}
	if len(f.queries) != 0 {
		t.Fatalf("made requests with missing fields: %v", f.queries)
	}
}

func TestVerifyReturnsAccount(t *testing.T) {
	f := newFake(t)
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) { return 200, f.page() })
	acc, err := f.connector().Verify(context.Background(), connect.Fields{"email": " " + testEmail + " ", "token": testToken, "workspace": "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != meUUID || acc.Name != "Ana (acme)" {
		t.Fatalf("account = %+v", acc)
	}
}

func TestVerifyRefusesBadToken(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Verify(context.Background(), connect.Fields{"email": testEmail, "token": "wrong-token", "workspace": "acme"})
	if !connect.IsRefused(err) {
		t.Fatalf("err = %v, want refused", err)
	}
	if strings.Contains(err.Error(), "wrong-token") || strings.Contains(err.Error(), testEmail) {
		t.Fatalf("refusal leaks credentials: %q", err)
	}
}

func TestVerifyNamesMissingScope(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) {
		return 403, map[string]any{"type": "error", "error": map[string]any{
			"message": "Your credentials lack one or more required privilege scopes.",
			"detail":  map[string]any{"required": []string{"read:pullrequest:bitbucket"}, "granted": []string{"read:user:bitbucket"}},
		}}
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	_, err := f.connector().Verify(context.Background(), connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "read:pullrequest:bitbucket") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyRefusesUnknownWorkspace(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/nope/pullrequests/"+meUUID, func(url.Values) (int, any) {
		return 404, map[string]any{"type": "error", "error": map[string]any{"message": "No workspace"}}
	})
	f.handle("/repositories/nope", func(url.Values) (int, any) { return 404, map[string]any{} })
	_, err := f.connector().Verify(context.Background(), connect.Fields{"email": testEmail, "token": testToken, "workspace": "nope"})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyServerErrorIsNotRefused(t *testing.T) {
	f := newFake(t)
	f.handle("/user", func(url.Values) (int, any) { return 500, map[string]any{} })
	_, err := f.connector().Verify(context.Background(), connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"})
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v, want plain error", err)
	}
}

// workspace serves: PR acme/api#7 authored by the owner (opened 09:00), PR acme/web#3 authored by the owner on the
// second page and merged at 10:00, and PR acme/api#9 by Bob where the owner reviews.
func workspace(f *fake) {
	authored := "/workspaces/acme/pullrequests/" + meUUID
	f.handle(authored, func(q url.Values) (int, any) {
		if q.Get("page") == "2" {
			return 200, f.page(pr("acme/web", 3, "Dark mode", me, at(1, 0), at(10, 0)))
		}
		p := f.page(pr("acme/api", 7, "Login", me, at(9, 0), at(11, 0)))
		p["next"] = f.srv.URL + authored + "?page=2"
		return 200, p
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) {
		return 200, f.page(map[string]any{"full_name": "acme/api", "slug": "api"}, map[string]any{"full_name": "acme/web", "slug": "web"})
	})
	f.handle("/repositories/acme/api/pullrequests", func(url.Values) (int, any) {
		return 200, f.page(pr("acme/api", 9, "Billing", bob, at(7, 0), at(10, 30)))
	})
	f.handle("/repositories/acme/web/pullrequests", func(url.Values) (int, any) { return 200, f.page() })
	f.handle("/repositories/acme/api/pullrequests/7/activity", func(url.Values) (int, any) {
		return 200, f.page(
			comment(501, bob, "Looks good, but fix the tests", at(9, 30)),
			map[string]any{"update": map[string]any{"state": "OPEN", "date": at(9, 0), "author": me}},
		)
	})
	f.handle("/repositories/acme/api/pullrequests/9/activity", func(url.Values) (int, any) {
		return 200, f.page(
			map[string]any{"approval": map[string]any{"date": at(10, 30), "user": me}},
			map[string]any{"changes_request": map[string]any{"date": at(9, 45), "user": carol}},
			comment(400, bob, "old comment", at(7, 30)),
		)
	})
	activity3 := "/repositories/acme/web/pullrequests/3/activity"
	f.handle(activity3, func(q url.Values) (int, any) {
		switch q.Get("page") {
		case "2":
			p := f.page(comment(300, bob, "ancient", at(6, 0)))
			p["next"] = f.srv.URL + activity3 + "?page=3"
			return 200, p
		case "3":
			return 200, f.page(comment(200, bob, "older still", at(5, 0)))
		}
		p := f.page(map[string]any{"update": map[string]any{"state": "MERGED", "date": at(10, 0), "author": bob}})
		p["next"] = f.srv.URL + activity3 + "?page=2"
		return 200, p
	})
}

func TestPollReturnsEventsOfPullRequestsInvolvingTheOwner(t *testing.T) {
	f := newFake(t)
	workspace(f)
	batch, err := f.connector().Poll(context.Background(), src, creds(t), "2026-12-14T08:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		id, author, subject, body string
		owner                     bool
	}
	wants := []want{
		{"pr:acme/api#7:opened", "Ana", "[acme/api] PR #7 Login", "Adds the Login feature", true},
		{"pr:acme/api#7:comment:501", "Bob", "[acme/api] PR #7 Login", "Looks good, but fix the tests", false},
		{"pr:acme/api#9:changes_request:{carol}:" + at(9, 45), "Carol", "[acme/api] PR #9 Billing", "Requested changes", false},
		{"pr:acme/web#3:update:" + at(10, 0), "Bob", "[acme/web] PR #3 Dark mode", "Merged", false},
		{"pr:acme/api#9:approval:" + meUUID + ":" + at(10, 30), "Ana", "[acme/api] PR #9 Billing", "Approved", true},
	}
	if len(batch.Messages) != len(wants) {
		for _, m := range batch.Messages {
			t.Logf("%s %s", m.SentAt, m.ExternalID)
		}
		t.Fatalf("got %d messages, want %d", len(batch.Messages), len(wants))
	}
	for i, w := range wants {
		m := batch.Messages[i]
		if m.ExternalID != w.id || m.Author != w.author || m.Subject != w.subject || !strings.Contains(m.Body, w.body) || m.FromOwner != w.owner {
			t.Errorf("message %d = %+v, want %+v", i, m, w)
		}
		repo := strings.TrimPrefix(strings.Split(w.subject, "]")[0], "[")
		if m.ChatRef != repo || m.ChatName != repo || m.ChatKind != sources.ChatGroup || m.Kind != tasks.ContextMessage {
			t.Errorf("message %d chat = %q %q %q %q", i, m.ChatRef, m.ChatName, m.ChatKind, m.Kind)
		}
		if !strings.HasPrefix(m.Link, "https://bitbucket.org/") {
			t.Errorf("message %d link = %q", i, m.Link)
		}
	}
	if batch.Messages[1].Link != "https://bitbucket.org/x/pull-requests/1/_/diff#comment-501" {
		t.Errorf("comment link = %q", batch.Messages[1].Link)
	}
	if !batch.Messages[0].SentAt.Equal(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("sent at = %s", batch.Messages[0].SentAt)
	}
	if batch.Cursor != "2026-12-14T10:30:00Z" {
		t.Errorf("cursor = %q", batch.Cursor)
	}
	if batch.Credentials != nil {
		t.Errorf("credentials changed")
	}

	reviewQ := f.queries["/repositories/acme/api/pullrequests"][0]
	if q := reviewQ.Get("q"); !strings.Contains(q, `reviewers.uuid="`+meUUID+`"`) || !strings.Contains(q, "updated_on > 2026-12-14T08:00:00Z") {
		t.Errorf("reviewer query = %q", q)
	}
	authoredQ := f.queries["/workspaces/acme/pullrequests/"+meUUID][0]
	if states := authoredQ["state"]; len(states) != 3 {
		t.Errorf("authored states = %v", states)
	}
	if q := authoredQ.Get("q"); !strings.Contains(q, "updated_on > 2026-12-14T08:00:00Z") {
		t.Errorf("authored query = %q", q)
	}
	if n := len(f.queries["/repositories/acme/web/pullrequests/3/activity"]); n != 2 {
		t.Errorf("read %d activity pages of web#3, want to stop after the first page that reaches the cursor", n)
	}
}

func TestPollEmptyCursorLooksBackADay(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) { return 200, f.page() })
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	batch, err := f.connector().Poll(context.Background(), src, creds(t), "")
	if err != nil {
		t.Fatal(err)
	}
	q := f.queries["/workspaces/acme/pullrequests/"+meUUID][0].Get("q")
	if !strings.Contains(q, "updated_on > 2026-12-13T12:00:00Z") {
		t.Errorf("query = %q", q)
	}
	if len(batch.Messages) != 0 || batch.Messages == nil {
		t.Errorf("messages = %v", batch.Messages)
	}
	if batch.Cursor != "2026-12-13T12:00:00Z" {
		t.Errorf("cursor = %q", batch.Cursor)
	}
}

func TestPollReturnsOldestHundredAndContinues(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) {
		return 200, f.page(pr("acme/api", 1, "Big", me, at(1, 0), at(11, 59)))
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	var all []any
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	for i := 149; i >= 0; i-- {
		// Comments 99 and 100 share a timestamp, so the cut falls inside a second.
		sec := i
		if i == 100 {
			sec = 99
		}
		all = append(all, comment(1000+i, bob, fmt.Sprint("comment ", i), base.Add(time.Duration(sec)*time.Second).Format(time.RFC3339Nano)))
	}
	f.handle("/repositories/acme/api/pullrequests/1/activity", func(q url.Values) (int, any) {
		page := 0
		fmt.Sscan(q.Get("page"), &page)
		if page == 0 {
			page = 1
		}
		lo, hi := (page-1)*50, page*50
		p := f.page(all[lo:min(hi, len(all))]...)
		if hi < len(all) {
			p["next"] = fmt.Sprintf("%s/repositories/acme/api/pullrequests/1/activity?page=%d", f.srv.URL, page+1)
		}
		return 200, p
	})
	c := f.connector()
	seen := map[string]bool{}
	first, err := c.Poll(context.Background(), src, creds(t), "2026-12-14T08:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != 100 || first.Messages[0].Body != "comment 0" {
		t.Fatalf("first poll: %d messages, first %q", len(first.Messages), first.Messages[0].Body)
	}
	for _, m := range first.Messages {
		seen[m.ExternalID] = true
	}
	second, err := c.Poll(context.Background(), src, creds(t), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range second.Messages {
		seen[m.ExternalID] = true
	}
	if len(seen) != 150 {
		t.Fatalf("two polls saw %d distinct comments, want 150 (cursor %q)", len(seen), first.Cursor)
	}
}

func TestPollClipsLongBodies(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) {
		return 200, f.page(pr("acme/api", 1, "Long", me, at(1, 0), at(11, 0)))
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	f.handle("/repositories/acme/api/pullrequests/1/activity", func(url.Values) (int, any) {
		return 200, f.page(comment(1, bob, strings.Repeat("ñ", 5000), at(10, 0)))
	})
	batch, err := f.connector().Poll(context.Background(), src, creds(t), "2026-12-14T08:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(batch.Messages[0].Body)); n > 4000 {
		t.Fatalf("body has %d characters", n)
	}
}

func TestPollRefusesRevokedToken(t *testing.T) {
	f := newFake(t)
	bad, _ := json.Marshal(connect.Fields{"email": testEmail, "token": "revoked", "workspace": "acme"})
	_, err := f.connector().Poll(context.Background(), src, bad, "")
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollDoesNotFollowLinksToOtherHosts(t *testing.T) {
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(200)
	}))
	defer other.Close()
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) {
		p := f.page()
		p["next"] = other.URL + "/steal"
		return 200, p
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	_, err := f.connector().Poll(context.Background(), src, creds(t), "")
	if err == nil || hit {
		t.Fatalf("err = %v, other host hit = %v", err, hit)
	}
}

// commitsOnly serves n pull requests the owner wrote, created before 08:00 and updated at 08:01, 08:02, … only by
// pushed commits, so their activity holds no event that becomes a message. The listing honors the updated_on filter.
func commitsOnly(f *fake, n int) {
	updated := func(i int) time.Time { return time.Date(2026, 12, 14, 8, i, 0, 0, time.UTC) }
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(q url.Values) (int, any) {
		_, after, _ := strings.Cut(q.Get("q"), "updated_on > ")
		since, err := time.Parse(time.RFC3339Nano, after)
		if err != nil {
			f.t.Errorf("authored query = %q", q.Get("q"))
		}
		var values []any
		for i := 1; i <= n; i++ {
			if updated(i).After(since) {
				values = append(values, pr("acme/api", i, fmt.Sprint("Change ", i), me, at(1, 0), updated(i).Format(time.RFC3339Nano)))
			}
		}
		return 200, f.page(values...)
	})
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	for i := 1; i <= n; i++ {
		f.handle(fmt.Sprintf("/repositories/acme/api/pullrequests/%d/activity", i), func(url.Values) (int, any) {
			return 200, f.page(
				map[string]any{"update": map[string]any{"state": "OPEN", "date": updated(i).Format(time.RFC3339Nano), "author": me}},
				map[string]any{"update": map[string]any{"state": "OPEN", "date": at(1, 0), "author": me}},
			)
		})
	}
}

func TestPollAdvancesPastPullRequestsWithoutMessages(t *testing.T) {
	f := newFake(t)
	commitsOnly(f, 40)
	c := f.connector()
	cursor := "2026-12-14T08:00:00Z"
	for range 3 {
		batch, err := c.Poll(context.Background(), src, creds(t), cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Messages) != 0 {
			t.Fatalf("messages = %v", batch.Messages)
		}
		if batch.Cursor <= cursor && batch.Cursor != "2026-12-14T08:40:00Z" {
			t.Fatalf("cursor did not move: %q after %q", batch.Cursor, cursor)
		}
		cursor = batch.Cursor
	}
	if cursor != "2026-12-14T08:40:00Z" {
		t.Errorf("cursor = %q, want the last pull request's update", cursor)
	}
	if n := len(f.queries["/repositories/acme/api/pullrequests/40/activity"]); n == 0 {
		t.Errorf("never read the 40th pull request")
	}
}

func (f *fake) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, qs := range f.queries {
		n += len(qs)
	}
	return n
}

func repo(name, updated string) map[string]any {
	return map[string]any{"full_name": name, "slug": strings.Split(name, "/")[1], "updated_on": updated}
}

func floor(t *testing.T, q url.Values) time.Time {
	_, after, _ := strings.Cut(q.Get("q"), "updated_on > ")
	since, err := time.Parse(time.RFC3339Nano, after)
	if err != nil {
		t.Errorf("query = %q", q.Get("q"))
	}
	return since
}

func TestPollQuietPollMakesFewRequests(t *testing.T) {
	f := newFake(t)
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) { return 200, f.page() })
	repos := []any{repo("acme/hot", at(9, 0))}
	for i := range 25 {
		name := fmt.Sprintf("acme/cold%d", i)
		repos = append(repos, repo(name, at(7, 0)))
		f.handle("/repositories/"+name+"/pullrequests", func(url.Values) (int, any) { return 200, f.page() })
	}
	f.handle("/repositories/acme", func(q url.Values) (int, any) {
		if q.Get("sort") != "-updated_on" {
			t.Errorf("repositories sort = %q", q.Get("sort"))
		}
		return 200, f.page(repos[:min(len(repos), 20)]...)
	})
	f.handle("/repositories/acme/hot/pullrequests", func(url.Values) (int, any) { return 200, f.page() })
	c := f.connector()
	first, err := c.Poll(context.Background(), src, creds(t), "2026-12-14T08:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	before := f.requests()
	hot := len(f.queries["/repositories/acme/hot/pullrequests"])
	if _, err := c.Poll(context.Background(), src, creds(t), first.Cursor); err != nil {
		t.Fatal(err)
	}
	if n := f.requests() - before; n > 4 {
		t.Errorf("quiet poll made %d requests, want at most 4", n)
	}
	if len(f.queries["/repositories/acme/hot/pullrequests"]) != hot+1 {
		t.Errorf("did not check reviews in the repository pushed after the cursor")
	}
}

func TestPollStillReadsReviewsInRepositoriesWithoutPushes(t *testing.T) {
	f := newFake(t)
	phase := 1
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page(repo("acme/api", at(7, 0))) })
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) {
		if phase == 1 {
			return 200, f.page()
		}
		return 200, f.page(pr("acme/web", 3, "Dark mode", me, at(1, 0), at(11, 0)))
	})
	f.handle("/repositories/acme/web/pullrequests/3/activity", func(url.Values) (int, any) {
		return 200, f.page(comment(30, bob, "newer", at(11, 0)))
	})
	f.handle("/repositories/acme/api/pullrequests", func(q url.Values) (int, any) {
		if phase == 1 || !time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC).After(floor(t, q)) {
			return 200, f.page()
		}
		return 200, f.page(pr("acme/api", 9, "Billing", bob, at(7, 0), at(10, 0)))
	})
	f.handle("/repositories/acme/api/pullrequests/9/activity", func(url.Values) (int, any) {
		return 200, f.page(comment(90, bob, "please review", at(10, 0)))
	})
	clock := now
	c := f.connector()
	c.Now = func() time.Time { return clock }
	seen := map[string]bool{}
	cursor := "2026-12-14T08:00:00Z"
	for _, step := range []time.Duration{0, 5 * time.Minute, time.Hour} {
		clock = clock.Add(step)
		batch, err := c.Poll(context.Background(), src, creds(t), cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range batch.Messages {
			seen[m.ExternalID] = true
		}
		cursor = batch.Cursor
		phase = 2
	}
	if !seen["pr:acme/api#9:comment:90"] || !seen["pr:acme/web#3:comment:30"] {
		t.Errorf("seen = %v", seen)
	}
}

func TestVerifyScopesTheAccountToItsWorkspace(t *testing.T) {
	f := newFake(t)
	f.handle("/repositories/acme", func(url.Values) (int, any) { return 200, f.page() })
	f.handle("/workspaces/acme/pullrequests/"+meUUID, func(url.Values) (int, any) { return 200, f.page() })
	acc, err := f.connector().Verify(context.Background(), connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"})
	if err != nil || acc.Scope != "acme" {
		t.Fatalf("account = %+v, err %v", acc, err)
	}
}

var _ connect.Lister = (*Connector)(nil)

var fields = connect.Fields{"email": testEmail, "token": testToken, "workspace": "acme"}

func TestChatsListsWorkspaceRepositories(t *testing.T) {
	f := newFake(t)
	f.handle("/repositories/acme", func(url.Values) (int, any) {
		return 200, f.page(
			map[string]any{"full_name": "acme/api", "slug": "api", "name": "API", "updated_on": at(11, 0)},
			map[string]any{"full_name": "acme/web", "slug": "web", "name": "Web"},
		)
	})
	chats, err := f.connector().Chats(context.Background(), fields)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 {
		t.Fatalf("chats = %+v", chats)
	}
	updated := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	if c := chats[0]; c.Ref != "acme/api" || c.Name != "acme/api" || c.Kind != sources.ChatGroup || c.LastMessageAt == nil || !c.LastMessageAt.Equal(updated) {
		t.Fatalf("first chat = %+v", c)
	}
	if c := chats[1]; c.Ref != "acme/web" || c.LastMessageAt != nil {
		t.Fatalf("second chat = %+v", c)
	}
	q := f.queries["/repositories/acme"][0]
	if q.Get("sort") != "-updated_on" || q.Get("pagelen") != "100" {
		t.Fatalf("query = %v", q)
	}
}

func TestChatsReadsAtMostThreePages(t *testing.T) {
	f := newFake(t)
	f.handle("/repositories/acme", func(q url.Values) (int, any) {
		n := 1
		if p := q.Get("page"); p != "" {
			fmt.Sscan(p, &n)
		}
		p := f.page(map[string]any{"full_name": fmt.Sprintf("acme/r%d", n)})
		p["next"] = fmt.Sprintf("%s/repositories/acme?page=%d", f.srv.URL, n+1)
		return 200, p
	})
	chats, err := f.connector().Chats(context.Background(), fields)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(f.queries["/repositories/acme"]); got != 3 || len(chats) != 3 {
		t.Fatalf("requests = %d, chats = %d; want 3 and 3", got, len(chats))
	}
}

func TestChatsDoesNotFollowLinksOutsideTheAPI(t *testing.T) {
	f := newFake(t)
	f.handle("/repositories/acme", func(url.Values) (int, any) {
		p := f.page(map[string]any{"full_name": "acme/api"})
		p["next"] = "https://evil.example/repositories/acme?page=2"
		return 200, p
	})
	if _, err := f.connector().Chats(context.Background(), fields); err == nil {
		t.Fatal("followed a next link outside the API")
	}
}

func TestChatsRefusals(t *testing.T) {
	f := newFake(t)
	if _, err := f.connector().Chats(context.Background(), connect.Fields{"email": testEmail, "token": testToken}); !connect.IsRefused(err) {
		t.Fatalf("missing workspace: err = %v", err)
	}
	if len(f.queries) != 0 {
		t.Fatalf("made requests with missing fields: %v", f.queries)
	}
	_, err := f.connector().Chats(context.Background(), connect.Fields{"email": testEmail, "token": "wrong-token", "workspace": "acme"})
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "wrong-token") {
		t.Fatalf("bad token: err = %v", err)
	}
	f.handle("/repositories/nope", func(url.Values) (int, any) { return 404, map[string]any{} })
	_, err = f.connector().Chats(context.Background(), connect.Fields{"email": testEmail, "token": testToken, "workspace": "nope"})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown workspace: err = %v", err)
	}
}

func TestChatsRefsMatchPolledMessages(t *testing.T) {
	f := newFake(t)
	workspace(f)
	batch, err := f.connector().Poll(context.Background(), src, creds(t), "2026-12-14T08:00:00Z")
	if err != nil || len(batch.Messages) == 0 {
		t.Fatalf("poll: %+v, %v", batch, err)
	}
	chats, err := f.connector().Chats(context.Background(), fields)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{}
	for _, c := range chats {
		refs[c.Ref] = true
	}
	for _, m := range batch.Messages {
		if !refs[m.ChatRef] {
			t.Fatalf("message ChatRef %q is not among the listed chats %v", m.ChatRef, refs)
		}
	}
}
