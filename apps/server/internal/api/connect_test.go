package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

type fakeConnector struct {
	got    connect.Fields
	reject bool
}

func (f *fakeConnector) Verify(_ context.Context, fields connect.Fields) (connect.Account, error) {
	f.got = fields
	if f.reject {
		return connect.Account{}, connect.Refused("GitHub refused the token")
	}
	return connect.Account{ID: "42", Name: "octocat"}, nil
}

func (f *fakeConnector) Poll(context.Context, sources.Source, []byte, string) (syncer.Batch, error) {
	return syncer.Batch{}, nil
}

func TestATokenSourceConnectsWithTheFieldsTheOwnerPasted(t *testing.T) {
	fake := &fakeConnector{}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	res := decode[ConnectResponse](t, h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "ghp_secret"}}))
	if res.Step != "connected" || fake.got["token"] != "ghp_secret" {
		t.Fatalf("connect %+v, fields %v", res, fake.got)
	}
	var status, account string
	var stored []byte
	h.db.QueryRow(`SELECT status, account, credentials FROM sources WHERE id = ?`, src.ID).Scan(&status, &account, &stored)
	if status != "connected" || account != "octocat" {
		t.Fatalf("status %q account %q", status, account)
	}
	if len(stored) == 0 || strings.Contains(string(stored), "ghp_secret") {
		t.Fatal("the token is stored, and only sealed")
	}
}

func TestATokenTheServiceRefusesLeavesTheSourceDisconnected(t *testing.T) {
	fake := &fakeConnector{reject: true}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "bad"}})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "GitHub refused the token") {
		t.Fatalf("refused: %d %s", rec.Code, rec.Body.String())
	}
	var status string
	h.db.QueryRow(`SELECT status FROM sources WHERE id = ?`, src.ID).Scan(&status)
	if status != "disconnected" {
		t.Fatalf("status %q", status)
	}
	if rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("connecting a token source needs its fields: %d", rec.Code)
	}
}

func TestPastedFieldsAreTrimmedBeforeTheyAreCheckedAndKept(t *testing.T) {
	fake := &fakeConnector{}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindSlack: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Slack", "kind": "slack"}))
	h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "  xoxp-1\n"}})
	if fake.got["token"] != "xoxp-1" {
		t.Fatalf("checked %q", fake.got["token"])
	}
	var sealed []byte
	h.db.QueryRow(`SELECT credentials FROM sources WHERE id = ?`, src.ID).Scan(&sealed)
	raw, err := syncer.Open(h.box, src.ID, sealed)
	if err != nil || string(raw) != `{"token":"xoxp-1"}` {
		t.Fatalf("kept %q %v", raw, err)
	}
}

type scopedConnector struct{ fakeConnector }

func (s *scopedConnector) Verify(_ context.Context, fields connect.Fields) (connect.Account, error) {
	return connect.Account{ID: "same-person", Name: "Owner", Scope: fields["site"]}, nil
}

func TestTheSameAccountCanBeReadOnTwoSites(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindJira: &scopedConnector{}} })
	h.login()
	connectTo := func(name, site string) int {
		src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": name, "kind": "jira"}))
		return h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"site": site}}).Code
	}
	if code := connectTo("Team A", "team-a.atlassian.net"); code != http.StatusOK {
		t.Fatalf("first site: %d", code)
	}
	if code := connectTo("Team B", "team-b.atlassian.net"); code != http.StatusOK {
		t.Fatalf("the same person on another site: %d", code)
	}
	if code := connectTo("Team A again", "team-a.atlassian.net"); code != http.StatusConflict {
		t.Fatalf("the same site twice: %d", code)
	}
}

type manifestConnector struct{ fakeConnector }

func (manifestConnector) Manifest() string { return "oauth_config: {}" }

func TestASourceThatNeedsAnAppManifestServesIt(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) {
		d.Connectors = map[sources.Kind]connect.Connector{sources.KindSlack: &manifestConnector{}, sources.KindGitHub: &fakeConnector{}}
	})
	h.login()
	slack := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Slack", "kind": "slack"}))
	got := decode[ManifestResponse](t, h.do("GET", "/api/sources/"+itoa(slack.ID)+"/manifest", nil))
	if got.Manifest != "oauth_config: {}" {
		t.Fatalf("manifest %+v", got)
	}
	github := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	if rec := h.do("GET", "/api/sources/"+itoa(github.ID)+"/manifest", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a source without a manifest: %d", rec.Code)
	}
}

type listingConnector struct {
	fakeConnector
	mu    sync.Mutex
	asked int
	with  connect.Fields
	fail  bool
}

func (f *listingConnector) Chats(_ context.Context, fields connect.Fields) ([]sources.Chat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	f.with = fields
	if f.fail {
		return nil, errors.New("github is down")
	}
	return []sources.Chat{{Ref: "octo/api", Name: "octo/api", Kind: sources.ChatGroup}, {Ref: "octo/web", Name: "octo/web", Kind: sources.ChatGroup}}, nil
}

func (f *listingConnector) seen() (int, connect.Fields) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked, f.with
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestATokenSourceListsWhatItCanReadBeforeAnyMessageArrives(t *testing.T) {
	fake := &listingConnector{}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	path := "/api/sources/" + itoa(src.ID) + "/chats"
	if got := decode[ChatList](t, h.do("GET", path, nil)); len(got.Chats) != 0 {
		t.Fatalf("a source that is not connected lists nothing: %+v", got)
	}
	if asked, _ := fake.seen(); asked != 0 {
		t.Fatalf("a source that is not connected asked the service %d times", asked)
	}
	h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "ghp_secret"}})

	var got ChatList
	eventually(t, "the listing never reached the chat list", func() bool {
		got = decode[ChatList](t, h.do("GET", path, nil))
		return len(got.Chats) == 2
	})
	if asked, with := fake.seen(); got.Chats[0].Ref != "octo/api" || with["token"] != "ghp_secret" || asked != 1 {
		t.Fatalf("listed %+v with %v, asked %d: the dialog polls, so the service is asked once in a while, not on every poll", got, with, asked)
	}
}

func TestAListingThatFailsStillShowsTheChatsAlreadyKnown(t *testing.T) {
	fake := &listingConnector{fail: true}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "ghp_secret"}})
	h.db.Exec(`INSERT INTO source_chats (source_id, ref, name, kind) VALUES (?, 'octo/old', 'octo/old', 'group')`, src.ID)
	path := "/api/sources/" + itoa(src.ID) + "/chats"
	rec := h.do("GET", path, nil)
	eventually(t, "the service was never asked", func() bool { asked, _ := fake.seen(); return asked == 1 })
	for _, rec := range []*httptest.ResponseRecorder{rec, h.do("GET", path, nil)} {
		got := decode[ChatList](t, rec)
		if rec.Code != http.StatusOK || len(got.Chats) != 1 || got.Chats[0].Ref != "octo/old" {
			t.Fatalf("%d %+v", rec.Code, got)
		}
	}
	if asked, _ := fake.seen(); asked != 1 {
		t.Fatalf("a failed listing waits for its turn too: asked %d", asked)
	}
}

func TestASourceCanReadAnyAddress(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindFeed: &fakeConnector{}} })
	h.login()
	rec := h.do("POST", "/api/sources", map[string]any{"name": "Billing API", "kind": "feed"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	src := decode[sources.Source](t, rec)
	if code := h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"url": "https://example.com/feed"}}).Code; code != http.StatusOK {
		t.Fatalf("connect: %d", code)
	}
}

type testerConnector struct {
	fakeConnector
	cursor string
}

func (f *testerConnector) Test(_ context.Context, fields connect.Fields, cursor string) (connect.Probe, error) {
	f.got, f.cursor = fields, cursor
	if fields["url"] == "bad" {
		return connect.Probe{}, connect.Refused("The address must start with http:// or https:// and name a host")
	}
	return connect.Probe{
		Status: 200, Duration: 1500 * time.Microsecond, ContentType: "application/json", Size: 42,
		Headers: map[string]string{"X-Request-Id": "r-1"}, Body: `{"messages":[]}`, Clipped: true,
		Messages: []ingest.Message{{ExternalID: "1", ChatRef: "billing", ChatName: "Billing", Author: "Bot", Subject: "Invoice", Body: "Due Friday",
			Link: "https://example.com/1", SentAt: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}},
		Cursor: "c2", Logs: []string{"got 200"},
	}, nil
}

func TestTheOwnerCanTryARequestBeforeConnectingAndNothingIsKept(t *testing.T) {
	fake := &testerConnector{}
	h := newHarnessWith(t, func(d *Deps) {
		d.Connectors = map[sources.Kind]connect.Connector{sources.KindFeed: fake, sources.KindGitHub: &fakeConnector{}}
	})
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Billing API", "kind": "feed"}))
	script := strings.Repeat("// long script\n", 2000)
	rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/test", map[string]any{"fields": map[string]string{"url": "https://example.com", "script": script}, "cursor": "c1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("test: %d %s", rec.Code, rec.Body)
	}
	res := decode[TestResponse](t, rec)
	if res.Status != 200 || res.DurationMS != 1.5 || res.ContentType != "application/json" || res.Size != 42 || res.Headers["X-Request-Id"] != "r-1" ||
		res.Body != `{"messages":[]}` || !res.Clipped || res.Cursor != "c2" || len(res.Logs) != 1 || res.Error != "" {
		t.Fatalf("response %+v", res)
	}
	if len(res.Messages) != 1 || res.Messages[0] != (TestMessage{ID: "1", Chat: "billing", ChatName: "Billing", From: "Bot", Subject: "Invoice", Text: "Due Friday",
		Link: "https://example.com/1", At: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}) {
		t.Fatalf("messages %+v", res.Messages)
	}
	if fake.got["script"] != script || fake.cursor != "c1" {
		t.Fatal("the test did not get what the owner wrote")
	}
	var status string
	var credentials []byte
	h.db.QueryRow(`SELECT status, credentials FROM sources WHERE id = ?`, src.ID).Scan(&status, &credentials)
	if status != "disconnected" || credentials != nil {
		t.Fatalf("a test keeps nothing: %s %v", status, credentials)
	}

	if rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/test", map[string]any{"fields": map[string]string{"url": "bad"}}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("fields it cannot use: %d", rec.Code)
	}
	github := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	if rec := h.do("POST", "/api/sources/"+itoa(github.ID)+"/test", map[string]any{"fields": map[string]string{"token": "x"}}); rec.Code != http.StatusNotFound {
		t.Fatalf("a source whose request is fixed: %d", rec.Code)
	}
}

func TestALongScriptCanBeConnected(t *testing.T) {
	fake := &fakeConnector{}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindFeed: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "API", "kind": "feed"}))
	script := strings.Repeat("x", 30000)
	if code := h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"url": "https://example.com", "script": script}}).Code; code != http.StatusOK {
		t.Fatalf("connect: %d", code)
	}
	if code := h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"url": "https://example.com", "script": script + strings.Repeat("x", 40000)}}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("a script over the limit: %d", code)
	}
}
