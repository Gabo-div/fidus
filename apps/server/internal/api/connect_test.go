package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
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
