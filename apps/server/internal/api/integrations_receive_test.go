package api

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// receiving is the API with one integration that receives everything written on one WhatsApp account.
type receiving struct {
	*harness
	hub    *integrations.Hub
	id     int64
	key    string
	source int64
	// looked is signalled when the hub reads its clock, which a poll does at every look at its queue.
	looked chan struct{}
}

func newReceiving(t *testing.T, files transport.Downloader) receiving {
	t.Helper()
	r := receiving{looked: make(chan struct{}, 1)}
	var accounts *sources.Store
	r.harness = newHarnessWithDB(t, func(d *Deps, _ *sql.DB) {
		now := func() time.Time { return r.clock.Now() }
		gate := integrations.NewGate(d.Integrations, now)
		r.hub = integrations.NewHub(d.Integrations, gate, d.Box, func() time.Time {
			select {
			case r.looked <- struct{}{}:
			default:
			}
			return now()
		})
		accounts = d.Sources
		outbox := integrations.NewOutbox(d.Integrations, gate, r.hub, d.Box, nil, d.Sources, now)
		d.IntegrationsAPI = gateway.New(gateway.Deps{Store: d.Integrations, Gate: gate, Hub: r.hub, Sources: d.Sources, Outbox: outbox,
			Files: map[sources.Kind]transport.Downloader{sources.KindWhatsApp: files}}).Handler()
	})
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	src, err := accounts.Create(ctx, sources.New{Name: "Personal", Kind: sources.KindWhatsApp})
	check(err)
	r.source = src.ID
	check(accounts.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "1@g.us", Name: "Team", Kind: sources.ChatGroup}}))
	_, err = r.db.Exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`)
	check(err)
	_, err = r.db.Exec(`UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
	check(err)
	manifest := integrations.Manifest{Capabilities: []integrations.Capability{
		integrations.EventsMessages, integrations.MediaRead, integrations.SendReply}}
	in, err := r.integrations.Create(ctx, "Helper", manifest)
	check(err)
	r.id = in.ID
	_, err = r.integrations.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: src.ID, AllChats: true,
		Capabilities: manifest.Capabilities[:2]}, integrations.WithCode)
	check(err)
	_, r.key, err = r.integrations.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	check(err)
	return r
}

func (r receiving) publish(t *testing.T, files ...transport.File) {
	t.Helper()
	_, err := r.hub.Publish(context.Background(), transport.Message{SourceID: r.source, ChatRef: "1@g.us", ChatName: "Team",
		ChatKind: sources.ChatGroup, ID: "m1", SentAt: r.clock.Now(), Text: "lunch at one", Files: files})
	if err != nil {
		t.Fatal(err)
	}
}

// waiting starts a poll with key that finds nothing, and returns once it has looked.
func (r receiving) waiting(key string, wait int) chan *httptest.ResponseRecorder {
	for len(r.looked) > 0 {
		<-r.looked
	}
	answer := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		answer <- r.doFrom(programAddr, "POST", "/integrations/v1/events/poll", map[string]int{"wait": wait},
			"Authorization", "Bearer "+key)
	}()
	<-r.looked
	return answer
}

func TestIntegrationPollStopsWithItsKey(t *testing.T) {
	r := newReceiving(t, nil)
	ctx := context.Background()

	answer := r.waiting(r.key, 1)
	if err := r.integrations.RevokeKeys(ctx, r.id); err != nil {
		t.Fatal(err)
	}
	wantJSONError(t, "revoked, and nothing arrives", <-answer, http.StatusUnauthorized)

	_, old, err := r.integrations.IssueKey(ctx, r.id, 0, integrations.WithCode)
	if err != nil {
		t.Fatal(err)
	}
	answer = r.waiting(old, 25)
	if _, _, err := r.integrations.IssueKey(ctx, r.id, 0, integrations.WithCode); err != nil {
		t.Fatal(err)
	}
	r.publish(t)
	wantJSONError(t, "replaced, then a message", <-answer, http.StatusUnauthorized)
	var state string
	if err := r.db.QueryRow(`SELECT state FROM integration_events`).Scan(&state); err != nil || state != "queued" {
		t.Errorf("the event is %q, %v", state, err)
	}
}

// slow is a download that takes longer than the server gives an answer.
type slow time.Duration

func (s slow) Download(context.Context, int64, transport.File, int64) ([]byte, error) {
	time.Sleep(time.Duration(s))
	return []byte("the file"), nil
}

func TestIntegrationSlowFile(t *testing.T) {
	r := newReceiving(t, slow(600*time.Millisecond))
	r.publish(t, transport.File{Kind: transport.KindDocument, Size: 8, Ref: []byte("f")})
	rec := r.doFrom(programAddr, "POST", "/integrations/v1/events/poll", map[string]int{"wait": 0},
		"Authorization", "Bearer "+r.key)
	page := decode[struct {
		Events []struct {
			Content struct {
				Files []struct {
					ID string `json:"id"`
				} `json:"files"`
			} `json:"content"`
		} `json:"events"`
	}](t, rec)
	if len(page.Events) != 1 || len(page.Events[0].Content.Files) != 1 {
		t.Fatalf("poll: %d %s", rec.Code, rec.Body)
	}

	server := httptest.NewUnstartedServer(r.h)
	server.Config.WriteTimeout = 300 * time.Millisecond
	server.Start()
	defer server.Close()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/integrations/v1/files/"+page.Events[0].Content.Files[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatalf("the server cut the answer: %v", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || string(body) != "the file" {
		t.Errorf("%d %q %v", res.StatusCode, body, err)
	}
}
