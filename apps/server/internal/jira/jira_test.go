package jira

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	ownerID    = "owner-1"
	testEmail  = "me@example.com"
	testToken  = "secret-token-123"
	jiraLayout = "2006-01-02T15:04:05.000-0700"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

type fakeComment struct {
	ID      string
	Author  string
	Name    string
	Text    string
	Created time.Time
}

type fakeIssue struct {
	ID       string
	Key      string
	Summary  string
	Updated  time.Time
	Project  string
	Comments []fakeComment
}

type fake struct {
	t        *testing.T
	tz       string
	status   int
	issues   []fakeIssue
	pageSize int
	projects []fakeProject

	mu       sync.Mutex
	jqls     []string
	projectQ []url.Values
	paths    []string
	notGET   []string
	badAuth  bool
	searched int
}

func (f *fake) server() *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	f.t.Cleanup(srv.Close)
	return srv
}

func (f *fake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	if r.Method != http.MethodGet {
		f.notGET = append(f.notGET, r.Method+" "+r.URL.Path)
	}
	f.mu.Unlock()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(testEmail+":"+testToken))
	if r.Header.Get("Authorization") != want {
		f.mu.Lock()
		f.badAuth = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	switch {
	case r.URL.Path == "/rest/api/3/myself":
		writeJSON(w, map[string]any{"accountId": ownerID, "displayName": "Owner Name", "timeZone": f.tz})
	case r.URL.Path == "/rest/api/3/search/jql":
		f.search(w, r)
	case r.URL.Path == "/rest/api/3/project/search":
		f.projectSearch(w, r)
	case strings.HasPrefix(r.URL.Path, "/rest/api/3/issue/") && strings.HasSuffix(r.URL.Path, "/comment"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/api/3/issue/"), "/comment")
		f.comments(w, r, id)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

var jqlSince = regexp.MustCompile(`updated >= "(\d{4}/\d{2}/\d{2} \d{2}:\d{2})"`)

func (f *fake) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	jql := q.Get("jql")
	f.mu.Lock()
	f.jqls = append(f.jqls, jql)
	f.searched++
	f.mu.Unlock()
	m := jqlSince.FindStringSubmatch(jql)
	if m == nil {
		f.t.Errorf("jql has no updated bound: %q", jql)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	loc, err := time.LoadLocation(f.tz)
	if err != nil {
		f.t.Fatal(err)
	}
	since, err := time.ParseInLocation("2006/01/02 15:04", m[1], loc)
	if err != nil {
		f.t.Fatal(err)
	}
	var match []fakeIssue
	for _, is := range f.issues {
		if !is.Updated.Before(since) {
			match = append(match, is)
		}
	}
	sort.SliceStable(match, func(i, j int) bool { return match[i].Updated.Before(match[j].Updated) })
	start := 0
	if tok := q.Get("nextPageToken"); tok != "" {
		start, _ = strconv.Atoi(strings.TrimPrefix(tok, "tok-"))
	}
	size := f.pageSize
	if size == 0 {
		size = 50
	}
	end := min(start+size, len(match))
	issues := []any{}
	for _, is := range match[start:end] {
		issues = append(issues, map[string]any{
			"id":  is.ID,
			"key": is.Key,
			"fields": map[string]any{
				"summary":  is.Summary,
				"status":   map[string]any{"name": "In Progress"},
				"assignee": map[string]any{"accountId": ownerID, "displayName": "Owner Name"},
				"reporter": map[string]any{"accountId": "other", "displayName": "Ana"},
				"priority": map[string]any{"name": "High"},
				"duedate":  "2026-12-20",
				"updated":  is.Updated.Format(jiraLayout),
				"created":  is.Updated.Add(-48 * time.Hour).Format(jiraLayout),
				"project":  map[string]any{"key": is.Project, "name": "Project " + is.Project},
			},
		})
	}
	resp := map[string]any{"issues": issues, "isLast": end >= len(match)}
	if end < len(match) {
		resp["nextPageToken"] = "tok-" + strconv.Itoa(end)
	}
	writeJSON(w, resp)
}

func (f *fake) comments(w http.ResponseWriter, r *http.Request, id string) {
	var issue *fakeIssue
	for i := range f.issues {
		if f.issues[i].ID == id || f.issues[i].Key == id {
			issue = &f.issues[i]
		}
	}
	if issue == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	list := append([]fakeComment(nil), issue.Comments...)
	desc := q.Get("orderBy") == "-created"
	sort.SliceStable(list, func(i, j int) bool {
		if desc {
			return list[i].Created.After(list[j].Created)
		}
		return list[i].Created.Before(list[j].Created)
	})
	start, _ := strconv.Atoi(q.Get("startAt"))
	size, _ := strconv.Atoi(q.Get("maxResults"))
	if size == 0 || size > 5 {
		size = 5
	}
	start = min(start, len(list))
	end := min(start+size, len(list))
	out := []any{}
	for _, c := range list[start:end] {
		out = append(out, map[string]any{
			"id":     c.ID,
			"author": map[string]any{"accountId": c.Author, "displayName": c.Name},
			"body": map[string]any{"type": "doc", "version": 1, "content": []any{
				map[string]any{"type": "paragraph", "content": []any{
					map[string]any{"type": "text", "text": c.Text},
					map[string]any{"type": "text", "text": " cc "},
					map[string]any{"type": "mention", "attrs": map[string]any{"id": ownerID, "text": "@Owner Name"}},
				}},
			}},
			"created": c.Created.Format(jiraLayout),
			"updated": c.Created.Format(jiraLayout),
		})
	}
	writeJSON(w, map[string]any{"comments": out, "startAt": start, "maxResults": size, "total": len(list)})
}

func fields(site string) connect.Fields {
	return connect.Fields{"site": site, "email": testEmail, "token": testToken}
}

func creds(t *testing.T, site string) []byte {
	t.Helper()
	b, err := json.Marshal(fields(site))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newConnector() *Connector {
	return New(http.DefaultClient, func() time.Time { return now })
}

func source() sources.Source { return sources.Source{ID: 1} }

func TestVerifyReturnsAccount(t *testing.T) {
	f := &fake{t: t, tz: "UTC"}
	srv := f.server()
	acc, err := newConnector().Verify(context.Background(), fields(srv.URL+"/jira/your-work/"))
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimPrefix(srv.URL, "http://")
	if acc.ID != ownerID || acc.Name != "Owner Name ("+host+")" {
		t.Fatalf("account = %+v", acc)
	}
	if len(f.notGET) > 0 {
		t.Fatalf("non-GET requests: %v", f.notGET)
	}
}

func TestVerifyRefusesMissingFields(t *testing.T) {
	for _, name := range []string{"site", "email", "token"} {
		fl := fields("https://team.atlassian.net")
		fl[name] = "  "
		_, err := newConnector().Verify(context.Background(), fl)
		if !connect.IsRefused(err) || !strings.Contains(strings.ToLower(err.Error()), name) {
			t.Fatalf("missing %s: err = %v", name, err)
		}
	}
}

func TestVerifyRefusesBadToken(t *testing.T) {
	f := &fake{t: t, tz: "UTC"}
	srv := f.server()
	fl := fields(srv.URL)
	fl["token"] = "wrong-token-456"
	_, err := newConnector().Verify(context.Background(), fl)
	if !connect.IsRefused(err) || err.Error() != "Jira refused the email or token" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "wrong-token-456") {
		t.Fatal("error leaks the token")
	}
}

func TestVerifyRefusesForbidden(t *testing.T) {
	f := &fake{t: t, tz: "UTC", status: http.StatusForbidden}
	_, err := newConnector().Verify(context.Background(), fields(f.server().URL))
	if !connect.IsRefused(err) || err.Error() != "Jira refused the email or token" {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyRefusesSiteThatIsNotJira(t *testing.T) {
	f := &fake{t: t, tz: "UTC", status: http.StatusNotFound}
	_, err := newConnector().Verify(context.Background(), fields(f.server().URL))
	if !connect.IsRefused(err) || err.Error() != "That address is not a Jira Cloud site" {
		t.Fatalf("err = %v", err)
	}

	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>hello</html>"))
	}))
	defer html.Close()
	_, err = newConnector().Verify(context.Background(), fields(html.URL))
	if !connect.IsRefused(err) || err.Error() != "That address is not a Jira Cloud site" {
		t.Fatalf("html site: err = %v", err)
	}
}

func TestVerifyServerErrorIsNotRefused(t *testing.T) {
	f := &fake{t: t, tz: "UTC", status: http.StatusBadGateway}
	_, err := newConnector().Verify(context.Background(), fields(f.server().URL))
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("error leaks the token")
	}
}

func TestVerifyRefusesPlainHTTPForRemoteSites(t *testing.T) {
	_, err := newConnector().Verify(context.Background(), fields("http://team.atlassian.net"))
	if !connect.IsRefused(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestNormalizeSite(t *testing.T) {
	cases := map[string]string{
		"team.atlassian.net":                        "https://team.atlassian.net",
		"  https://team.atlassian.net/  ":           "https://team.atlassian.net",
		"https://team.atlassian.net/jira/your-work": "https://team.atlassian.net",
		"HTTPS://Team.Atlassian.net/browse/ABC-1?x": "https://team.atlassian.net",
		"http://127.0.0.1:8080/x":                   "http://127.0.0.1:8080",
		"http://localhost:9000":                     "http://localhost:9000",
	}
	for in, want := range cases {
		got, err := normalizeSite(in)
		if err != nil || got != want {
			t.Errorf("normalizeSite(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "http://team.atlassian.net", "ftp://team.atlassian.net", "https://", "https://user:pw@team.atlassian.net"} {
		if _, err := normalizeSite(bad); !connect.IsRefused(err) {
			t.Errorf("normalizeSite(%q) err = %v, want refusal", bad, err)
		}
	}
}

func byID(msgs []ingest.Message) map[string]ingest.Message {
	out := map[string]ingest.Message{}
	for _, m := range msgs {
		out[m.ExternalID] = m
	}
	return out
}

func TestPollReadsIssuesAndCommentsAcrossPages(t *testing.T) {
	cursor := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	f := &fake{t: t, tz: "America/Caracas", pageSize: 1, issues: []fakeIssue{
		{ID: "100", Key: "ABC-1", Summary: "Fix login", Project: "ABC", Updated: cursor.Add(30 * time.Minute), Comments: []fakeComment{
			{ID: "900", Author: "other", Name: "Ana", Text: "old one", Created: cursor.Add(-time.Hour)},
			{ID: "901", Author: "other", Name: "Ana", Text: "Can you look at this?", Created: cursor.Add(20 * time.Minute)},
			{ID: "902", Author: ownerID, Name: "Owner Name", Text: "On it", Created: cursor.Add(30 * time.Minute)},
		}},
		{ID: "200", Key: "OPS-7", Summary: "Rotate keys", Project: "OPS", Updated: cursor.Add(time.Hour)},
		{ID: "50", Key: "ABC-0", Summary: "Already read", Project: "ABC", Updated: cursor.Add(-2 * time.Hour)},
	}}
	srv := f.server()
	batch, err := newConnector().Poll(context.Background(), source(), creds(t, srv.URL), cursor.Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.notGET) > 0 {
		t.Fatalf("non-GET requests: %v", f.notGET)
	}
	if len(f.jqls) != 2 {
		t.Fatalf("expected 2 search pages, got %d", len(f.jqls))
	}
	jql := f.jqls[0]
	for _, want := range []string{"assignee = currentUser()", "reporter = currentUser()", "watcher = currentUser()", "ORDER BY updated ASC", `updated >= "2026/12/14 04:59"`} {
		if !strings.Contains(jql, want) {
			t.Errorf("jql %q lacks %q", jql, want)
		}
	}
	msgs := byID(batch.Messages)
	if len(batch.Messages) != 4 {
		t.Fatalf("got %d messages: %+v", len(batch.Messages), batch.Messages)
	}
	for i := 1; i < len(batch.Messages); i++ {
		if batch.Messages[i].SentAt.Before(batch.Messages[i-1].SentAt) {
			t.Fatal("messages are not oldest first")
		}
	}
	issueID := "issue:100:" + strconv.FormatInt(cursor.Add(30*time.Minute).UnixMilli(), 10)
	issue, ok := msgs[issueID]
	if !ok {
		t.Fatalf("no issue message %s in %v", issueID, keys(msgs))
	}
	if issue.Subject != "[ABC-1] Fix login" || issue.ChatRef != "ABC" || issue.ChatName != "Project ABC" || issue.ChatKind != sources.ChatGroup {
		t.Fatalf("issue message = %+v", issue)
	}
	if issue.Kind != tasks.ContextMessage || issue.Link != srv.URL+"/browse/ABC-1" || !issue.SentAt.Equal(cursor.Add(30*time.Minute)) || issue.FromOwner {
		t.Fatalf("issue message = %+v", issue)
	}
	for _, want := range []string{"Status: In Progress", "Assignee: Owner Name", "Priority: High", "Due: 2026-12-20"} {
		if !strings.Contains(issue.Body, want) {
			t.Errorf("issue body %q lacks %q", issue.Body, want)
		}
	}
	if _, ok := msgs["comment:900"]; ok {
		t.Fatal("comment older than the cursor was returned")
	}
	c := msgs["comment:901"]
	if c.Author != "Ana" || c.FromOwner || c.Body != "Can you look at this? cc @Owner Name" || c.Subject != "[ABC-1] Fix login" {
		t.Fatalf("comment 901 = %+v", c)
	}
	if c.Link != srv.URL+"/browse/ABC-1?focusedCommentId=901" || !c.SentAt.Equal(cursor.Add(20*time.Minute)) || c.ChatRef != "ABC" || c.Kind != tasks.ContextMessage {
		t.Fatalf("comment 901 = %+v", c)
	}
	if own := msgs["comment:902"]; !own.FromOwner {
		t.Fatalf("own comment = %+v", own)
	}
	if ops := msgs["issue:200:"+strconv.FormatInt(cursor.Add(time.Hour).UnixMilli(), 10)]; ops.ChatRef != "OPS" {
		t.Fatalf("second page issue missing: %v", keys(msgs))
	}
	if batch.Cursor != cursor.Add(time.Hour).Format(time.RFC3339Nano) || batch.Credentials != nil {
		t.Fatalf("cursor = %q", batch.Cursor)
	}
}

func keys(m map[string]ingest.Message) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestPollEmptyCursorLooksBackADay(t *testing.T) {
	f := &fake{t: t, tz: "UTC", issues: []fakeIssue{
		{ID: "1", Key: "A-1", Summary: "recent", Project: "A", Updated: now.Add(-23 * time.Hour)},
		{ID: "2", Key: "A-2", Summary: "too old", Project: "A", Updated: now.Add(-25 * time.Hour)},
	}}
	batch, err := newConnector().Poll(context.Background(), source(), creds(t, f.server().URL), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 1 || batch.Messages[0].Subject != "[A-1] recent" {
		t.Fatalf("messages = %+v", batch.Messages)
	}
	if !strings.Contains(f.jqls[0], `updated >= "2026/12/13 11:59"`) {
		t.Fatalf("jql = %q", f.jqls[0])
	}
}

func TestPollNothingNewKeepsCursor(t *testing.T) {
	f := &fake{t: t, tz: "UTC"}
	cursor := now.Add(-time.Hour).Format(time.RFC3339Nano)
	batch, err := newConnector().Poll(context.Background(), source(), creds(t, f.server().URL), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 0 || batch.Cursor != cursor {
		t.Fatalf("batch = %+v", batch)
	}
}

func TestPollCapsAtMaxAndContinuesWithoutGaps(t *testing.T) {
	start := now.Add(-10 * time.Hour)
	var issues []fakeIssue
	want := map[string]bool{}
	for i := range 70 {
		at := start.Add(time.Duration(i) * time.Minute)
		is := fakeIssue{ID: strconv.Itoa(1000 + i), Key: fmt.Sprintf("BIG-%d", i), Summary: "s", Project: "BIG", Updated: at}
		want["issue:"+is.ID+":"+strconv.FormatInt(at.UnixMilli(), 10)] = true
		if i%2 == 0 {
			id := strconv.Itoa(5000 + i)
			is.Comments = append(is.Comments, fakeComment{ID: id, Author: "x", Name: "X", Text: "hi", Created: at.Add(-30 * time.Second)})
			want["comment:"+id] = true
		}
		issues = append(issues, is)
	}
	// Updated last, but commented early: its comment must not be skipped when the first run stops before it.
	late := fakeIssue{ID: "9999", Key: "BIG-999", Summary: "late", Project: "BIG", Updated: now.Add(-time.Minute), Comments: []fakeComment{
		{ID: "7777", Author: "x", Name: "X", Text: "early", Created: start.Add(time.Minute)},
	}}
	want["issue:9999:"+strconv.FormatInt(late.Updated.UnixMilli(), 10)] = true
	want["comment:7777"] = true
	issues = append(issues, late)

	f := &fake{t: t, tz: "Asia/Kolkata", issues: issues}
	srv := f.server()
	c := newConnector()
	cursor := start.Add(-time.Minute).Format(time.RFC3339)
	seen := map[string]bool{}
	for run := 0; run < 5 && len(seen) < len(want); run++ {
		batch, err := c.Poll(context.Background(), source(), creds(t, srv.URL), cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Messages) > maxPerPoll {
			t.Fatalf("run %d returned %d messages", run, len(batch.Messages))
		}
		if run == 0 && len(batch.Messages) < 90 {
			t.Fatalf("first run returned only %d messages", len(batch.Messages))
		}
		for _, m := range batch.Messages {
			seen[m.ExternalID] = true
		}
		if batch.Cursor == "" {
			t.Fatal("empty cursor")
		}
		cursor = batch.Cursor
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("never returned %s", id)
		}
	}
	if len(seen) != len(want) {
		t.Errorf("returned %d distinct ids, want %d", len(seen), len(want))
	}
}

func TestPollCutsLongBodies(t *testing.T) {
	long := strings.Repeat("é", 5000)
	f := &fake{t: t, tz: "UTC", issues: []fakeIssue{
		{ID: "1", Key: "A-1", Summary: "s", Project: "A", Updated: now.Add(-time.Minute), Comments: []fakeComment{
			{ID: "2", Author: "x", Name: "X", Text: long, Created: now.Add(-time.Minute)},
		}},
	}}
	batch, err := newConnector().Poll(context.Background(), source(), creds(t, f.server().URL), now.Add(-time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	m := byID(batch.Messages)["comment:2"]
	if n := len([]rune(m.Body)); n > maxBody || n < maxBody-10 {
		t.Fatalf("body has %d runes", n)
	}
}

func TestPollRefusedCredentials(t *testing.T) {
	f := &fake{t: t, tz: "UTC"}
	srv := f.server()
	b, _ := json.Marshal(connect.Fields{"site": srv.URL, "email": testEmail, "token": "stale-token-789"})
	_, err := newConnector().Poll(context.Background(), source(), b, "")
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "stale-token-789") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollRejectsUnreadableCredentials(t *testing.T) {
	if _, err := newConnector().Poll(context.Background(), source(), []byte("nope"), ""); err == nil {
		t.Fatal("expected an error")
	}
}

func TestADFToText(t *testing.T) {
	raw := `{"type":"doc","version":1,"content":[
		{"type":"heading","content":[{"type":"text","text":"Title"}]},
		{"type":"paragraph","content":[{"type":"text","text":"line one"},{"type":"hardBreak"},{"type":"text","text":"line two"}]},
		{"type":"bulletList","content":[
			{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"first"}]}]},
			{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"second"}]}]}]},
		{"type":"paragraph","content":[{"type":"inlineCard","attrs":{"url":"https://example.com/x"}},{"type":"text","text":" "},{"type":"emoji","attrs":{"shortName":":smile:","text":"😄"}}]},
		{"type":"codeBlock","content":[{"type":"text","text":"go test"}]}
	]}`
	var n adfNode
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatal(err)
	}
	want := "Title\nline one\nline two\n- first\n- second\nhttps://example.com/x 😄\ngo test"
	if got := adfText(n); got != want {
		t.Fatalf("adfText =\n%q\nwant\n%q", got, want)
	}
}

var _ connect.Connector = (*Connector)(nil)

func TestVerifyScopesTheAccountToItsSite(t *testing.T) {
	f := &fake{t: t, tz: "UTC"}
	srv := f.server()
	acc, err := newConnector().Verify(context.Background(), fields(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimPrefix(srv.URL, "http://"); acc.Scope != want {
		t.Fatalf("scope %q, want %q", acc.Scope, want)
	}
}

type fakeProject struct {
	Key, Name  string
	LastUpdate string
}

func (f *fake) projectSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	f.projectQ = append(f.projectQ, q)
	f.mu.Unlock()
	start, _ := strconv.Atoi(q.Get("startAt"))
	size, _ := strconv.Atoi(q.Get("maxResults"))
	if size <= 0 || size > 100 {
		size = 100
	}
	start = min(start, len(f.projects))
	end := min(start+size, len(f.projects))
	values := []any{}
	for i, p := range f.projects[start:end] {
		v := map[string]any{"id": strconv.Itoa(10000 + start + i), "key": p.Key, "name": p.Name}
		if p.LastUpdate != "" {
			v["insight"] = map[string]any{"lastIssueUpdateTime": p.LastUpdate, "totalIssueCount": 3}
		}
		values = append(values, v)
	}
	writeJSON(w, map[string]any{"values": values, "startAt": start, "maxResults": size, "total": len(f.projects), "isLast": end >= len(f.projects)})
}

var _ connect.Lister = (*Connector)(nil)

func TestChatsListsBrowsableProjectsAcrossPages(t *testing.T) {
	var projects []fakeProject
	for i := range 120 {
		projects = append(projects, fakeProject{Key: fmt.Sprintf("P%d", i), Name: fmt.Sprintf("Project %d", i)})
	}
	projects[0] = fakeProject{Key: "ABC", Name: "Alpha", LastUpdate: "2026-12-14T09:30:00.000+0000"}
	projects[119] = fakeProject{Key: "OPS", Name: "Operations", LastUpdate: "2026-12-13T08:00:00.000-0400"}
	f := &fake{t: t, tz: "UTC", projects: projects}
	chats, err := newConnector().Chats(context.Background(), fields(f.server().URL))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.notGET) > 0 {
		t.Fatalf("non-GET requests: %v", f.notGET)
	}
	if len(chats) != 120 {
		t.Fatalf("got %d chats", len(chats))
	}
	if len(f.projectQ) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(f.projectQ))
	}
	q := f.projectQ[0]
	if q.Get("action") != "browse" || q.Get("orderBy") != "-lastIssueUpdatedDate" || q.Get("expand") != "insight" || q.Get("startAt") != "0" {
		t.Fatalf("query = %v", q)
	}
	if f.projectQ[1].Get("startAt") != "100" {
		t.Fatalf("second page query = %v", f.projectQ[1])
	}
	abc := chats[0]
	if abc.Ref != "ABC" || abc.Name != "Alpha" || abc.Kind != sources.ChatGroup || abc.Selected {
		t.Fatalf("first chat = %+v", abc)
	}
	if abc.LastMessageAt == nil || !abc.LastMessageAt.Equal(time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("first chat last message = %v", abc.LastMessageAt)
	}
	ops := chats[119]
	if ops.Ref != "OPS" || ops.LastMessageAt == nil || !ops.LastMessageAt.Equal(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("last chat = %+v", ops)
	}
	if mid := chats[50]; mid.Ref != "P50" || mid.Name != "Project 50" || mid.LastMessageAt != nil {
		t.Fatalf("project without insight = %+v", mid)
	}
}

func TestChatsStopsAtTheCap(t *testing.T) {
	var projects []fakeProject
	for i := range 450 {
		projects = append(projects, fakeProject{Key: fmt.Sprintf("P%d", i), Name: "p"})
	}
	f := &fake{t: t, tz: "UTC", projects: projects}
	chats, err := newConnector().Chats(context.Background(), fields(f.server().URL))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 300 || len(f.projectQ) != 3 {
		t.Fatalf("got %d chats in %d requests", len(chats), len(f.projectQ))
	}
}

func TestChatsIgnoresUnreadableInsightTime(t *testing.T) {
	f := &fake{t: t, tz: "UTC", projects: []fakeProject{{Key: "A", Name: "A", LastUpdate: "yesterday"}}}
	chats, err := newConnector().Chats(context.Background(), fields(f.server().URL))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || chats[0].LastMessageAt != nil {
		t.Fatalf("chats = %+v", chats)
	}
}

func TestChatsRefMatchesPollChatRef(t *testing.T) {
	f := &fake{t: t, tz: "UTC",
		issues:   []fakeIssue{{ID: "1", Key: "ABC-1", Summary: "s", Project: "ABC", Updated: now.Add(-time.Minute)}},
		projects: []fakeProject{{Key: "ABC", Name: "Project ABC"}},
	}
	srv := f.server()
	batch, err := newConnector().Poll(context.Background(), source(), creds(t, srv.URL), now.Add(-time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	chats, err := newConnector().Chats(context.Background(), fields(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) == 0 || len(chats) != 1 {
		t.Fatalf("messages %d, chats %d", len(batch.Messages), len(chats))
	}
	m := batch.Messages[0]
	if chats[0].Ref != m.ChatRef || chats[0].Name != m.ChatName || chats[0].Kind != m.ChatKind {
		t.Fatalf("chat %+v does not match message %+v", chats[0], m)
	}
}

func TestChatsRefusesBadCredentials(t *testing.T) {
	f := &fake{t: t, tz: "UTC", projects: []fakeProject{{Key: "A", Name: "A"}}}
	fl := fields(f.server().URL)
	fl["token"] = "wrong-token-456"
	_, err := newConnector().Chats(context.Background(), fl)
	if !connect.IsRefused(err) || err.Error() != "Jira refused the email or token" || strings.Contains(err.Error(), "wrong-token-456") {
		t.Fatalf("err = %v", err)
	}

	fl = fields("https://team.atlassian.net")
	fl["email"] = ""
	if _, err := newConnector().Chats(context.Background(), fl); !connect.IsRefused(err) {
		t.Fatalf("missing email: err = %v", err)
	}
}

func TestChatsServerErrorIsNotRefused(t *testing.T) {
	f := &fake{t: t, tz: "UTC", status: http.StatusBadGateway}
	_, err := newConnector().Chats(context.Background(), fields(f.server().URL))
	if err == nil || connect.IsRefused(err) || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
}
