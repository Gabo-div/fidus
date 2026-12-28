package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// writing is a platform that takes whatever it is given.
type writing struct{}

func (writing) NewSendID(int64) (string, bool, error) { return "out-1", true, nil }
func (writing) Send(_ context.Context, _ int64, m transport.Outgoing) (string, error) {
	return m.SendID, nil
}
func (writing) React(context.Context, int64, string, transport.Target, string) error { return nil }
func (writing) Edit(context.Context, int64, string, transport.Own, string) error     { return nil }
func (writing) Delete(context.Context, int64, string, transport.Own) error           { return nil }
func (writing) Takes(transport.Kind, bool) bool                                      { return true }
func (writing) Kinds() []transport.Kind {
	return []transport.Kind{transport.KindImage, transport.KindDocument}
}

// holding is the API with one integration that may start conversations, asking the owner first.
type holding struct {
	*harness
	hub    *integrations.Hub
	outbox *integrations.Outbox
	id     int64
	key    string
	source int64
	chat   string
}

func newHolding(t *testing.T) holding {
	t.Helper()
	r := holding{}
	var accounts *sources.Store
	r.harness = newHarnessWithDB(t, func(d *Deps, _ *sql.DB) {
		now := func() time.Time { return r.clock.Now() }
		gate := integrations.NewGate(d.Integrations, now)
		r.hub = integrations.NewHub(d.Integrations, gate, d.Box, now)
		accounts = d.Sources
		r.outbox = integrations.NewOutbox(d.Integrations, gate, r.hub, d.Box,
			map[sources.Kind]transport.Sender{sources.KindWhatsApp: writing{}}, d.Sources, now)
		d.Outbox = r.outbox
		d.IntegrationsAPI = gateway.New(gateway.Deps{Store: d.Integrations, Gate: gate, Hub: r.hub, Sources: d.Sources, Outbox: r.outbox}).Handler()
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
	manifest := integrations.Manifest{Capabilities: []integrations.Capability{integrations.EventsMessages,
		integrations.SendStart, integrations.SendMedia}}
	in, err := r.integrations.Create(ctx, "Helper", manifest)
	check(err)
	r.id = in.ID
	_, err = r.integrations.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: src.ID, AllChats: true,
		Capabilities: manifest.Capabilities}, integrations.WithCode)
	check(err)
	_, r.key, err = r.integrations.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	check(err)
	r.chat, err = r.hub.PublicID(ctx, in.ID, integrations.RefChat, src.ID, "1@g.us")
	check(err)
	return r
}

// asks calls the integrations API with the program's key and returns the id of what it made.
func (r holding) asks(path, kind string, body []byte, idempotency string, want int) string {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/integrations/v1"+path, bytes.NewReader(body))
	req.RemoteAddr = programAddr
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("Idempotency-Key", idempotency)
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	wantStatus(r.t, path, rec, want)
	return decode[struct{ ID string }](r.t, rec).ID
}

func (r holding) upload(name, kind string, data []byte) string {
	r.t.Helper()
	return r.asks("/files?name="+url.QueryEscape(name), kind, data, "", http.StatusCreated)
}

// heard is a picture without words that someone else sends to the chat, and the program's id for it.
func (r holding) heard() string {
	r.t.Helper()
	_, err := r.hub.Publish(context.Background(), transport.Message{SourceID: r.source, ChatRef: "1@g.us",
		ChatName: "Team", ChatKind: sources.ChatGroup, ID: "m1", SentAt: r.clock.Now(),
		Files: []transport.File{{Kind: transport.KindImage, MIME: "image/jpeg", Size: 12, Ref: []byte("f")}}})
	if err != nil {
		r.t.Fatal(err)
	}
	rec := r.doFrom(programAddr, "POST", "/integrations/v1/events/poll", map[string]int{"wait": 0},
		"Authorization", "Bearer "+r.key)
	wantStatus(r.t, "poll", rec, http.StatusOK)
	page := decode[struct {
		Events []struct {
			MessageID string `json:"message_id"`
		} `json:"events"`
	}](r.t, rec)
	if len(page.Events) != 1 {
		r.t.Fatalf("polled: %s", rec.Body)
	}
	return page.Events[0].MessageID
}

// sends asks for a message that has to wait; file is "" for a text alone.
func (r holding) sends(idempotency, text, file string, kind transport.Kind) {
	r.t.Helper()
	body, err := json.Marshal(map[string]any{"chat": r.chat, "text": text, "file": file, "kind": kind})
	if err != nil {
		r.t.Fatal(err)
	}
	r.asks("/messages", "application/json", body, idempotency, http.StatusAccepted)
}

func (r holding) waiting() []Approval {
	r.t.Helper()
	rec := r.do("GET", "/api/integrations/approvals", nil)
	wantStatus(r.t, "approvals", rec, http.StatusOK)
	return decode[ApprovalList](r.t, rec).Approvals
}

func approvalPath(id int64, what string) string {
	return "/api/integrations/approvals/" + strconv.FormatInt(id, 10) + "/" + what
}

func TestApprovals(t *testing.T) {
	r := newHolding(t)
	_, token, err := r.tokens.Create(context.Background(), "MCP", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range [][2]string{{"GET", "/api/integrations/approvals"}, {"GET", approvalPath(1, "file")},
		{"POST", approvalPath(1, "approve")}, {"POST", approvalPath(1, "reject")}} {
		name := route[0] + " " + route[1]
		wantStatus(t, name, r.do(route[0], route[1], nil), http.StatusUnauthorized)
		wantStatus(t, name+" with a key", r.do(route[0], route[1], nil, "Authorization", "Bearer "+r.key), http.StatusUnauthorized)
		wantStatus(t, name+" with a token", r.do(route[0], route[1], nil, "Authorization", "Bearer "+token), http.StatusUnauthorized)
	}
	r.login()
	if got := r.do("GET", "/api/integrations/approvals", nil).Body.String(); got != `{"approvals":[]}` {
		t.Errorf("nothing waiting: %s", got)
	}

	png := []byte("\x89PNG\r\n\x1a\n the picture")
	page := []byte("<!DOCTYPE html><script>alert(1)</script>")
	r.sends("k1", "see this", r.upload("cat.png", "image/png", png), transport.KindImage)
	r.sends("k2", "", r.upload("<img>.html", "text/html", page), transport.KindDocument)
	r.sends("k3", "", r.upload("fake.png", "image/png", page), transport.KindImage)
	r.asks("/confirmations", "application/json", []byte(`{"description": "Delete the old backups"}`), "", http.StatusCreated)
	// Without send.reply an answer starts a conversation too, and this one quotes what it answers.
	quoting, err := json.Marshal(map[string]any{"reply_to": r.heard(), "quote": true, "text": "just words"})
	if err != nil {
		t.Fatal(err)
	}
	r.asks("/messages", "application/json", quoting, "k4", http.StatusAccepted)

	list := r.waiting()
	if len(list) != 5 {
		t.Fatalf("waiting: %+v", list)
	}
	asked := r.clock.Now().UTC().Truncate(time.Second)
	expires := asked.Add(10 * time.Minute)
	raw := r.do("GET", "/api/integrations/approvals", nil).Body.String()
	var shown struct{ Approvals []map[string]any }
	if err := json.Unmarshal([]byte(raw), &shown); err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int]string{
		0: `{"kind":"send","source_name":"Personal","chat_name":"Team","chat_kind":"group","text":"see this","quoted":null,
			"file":{"kind":"image","mime":"image/png","name":"cat.png","preview":true,"size":` + strconv.Itoa(len(png)) + `}}`,
		3: `{"kind":"confirmation","source_name":"","chat_name":"","chat_kind":"","text":"Delete the old backups",
			"quoted":null,"file":null}`,
		4: `{"kind":"send","source_name":"Personal","chat_name":"Team","chat_kind":"group","text":"just words",
			"quoted":{"by":"other","text":"","files":["image"]},"file":null}`,
	} {
		var fields map[string]any
		if err := json.Unmarshal([]byte(want), &fields); err != nil {
			t.Fatal(err)
		}
		fields["id"], fields["integration_id"], fields["integration_name"] = float64(list[i].ID), float64(r.id), "Helper"
		fields["asked_at"], fields["expires_at"] = asked.Format(time.RFC3339), expires.Format(time.RFC3339)
		got, wanted := marshalled(t, shown.Approvals[i]), marshalled(t, fields)
		if got != wanted {
			t.Errorf("entry %d: got %s\nwant %s", i, got, wanted)
		}
	}

	for _, c := range []struct {
		name, kind, disposition, file string
		id                            int64
		data                          []byte
	}{
		{"a picture", "image/png", "inline", "cat.png", list[0].ID, png},
		{"a page", "application/octet-stream", "attachment", "<img>.html", list[1].ID, page},
		{"a page called a picture", "application/octet-stream", "attachment", "fake.png", list[2].ID, page},
	} {
		rec := r.do("GET", approvalPath(c.id, "file"), nil)
		wantStatus(t, c.name, rec, http.StatusOK)
		disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if err != nil || disposition != c.disposition || params["filename"] != c.file ||
			rec.Header().Get("Content-Type") != c.kind || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v %v", c.name, rec.Header(), err)
		}
		if body, _ := io.ReadAll(rec.Body); !bytes.Equal(body, c.data) {
			t.Errorf("%s: %q", c.name, body)
		}
	}
	for name, path := range map[string]string{
		"of a confirmation": approvalPath(list[3].ID, "file"), "of a text": approvalPath(list[4].ID, "file"),
		"of nothing": approvalPath(999, "file"), "of no number": "/api/integrations/approvals/x/file",
	} {
		wantJSONError(t, "the file "+name, r.do("GET", path, nil), http.StatusNotFound)
	}

	approve := approvalPath(list[0].ID, "approve")
	for _, headers := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://evil.example"}} {
		wantStatus(t, "from another site", r.do("POST", approve, nil, headers...), http.StatusForbidden)
	}
	if n := len(r.waiting()); n != 5 {
		t.Fatalf("decided from another site: %d wait", n)
	}

	decide := func(name string, id int64, what string, status int, said string) {
		t.Helper()
		rec := r.do("POST", approvalPath(id, what), nil)
		wantStatus(t, name, rec, status)
		if status == http.StatusNoContent {
			return
		}
		if got := decode[ErrorResponse](t, rec); got.Error == "" || got.CodeRequired || (said != "" && got.Error != said) {
			t.Errorf("%s: %s", name, rec.Body)
		}
	}
	decide("approve", list[0].ID, "approve", http.StatusNoContent, "")
	decide("approve twice", list[0].ID, "approve", http.StatusConflict, "")
	decide("reject what was approved", list[0].ID, "reject", http.StatusConflict, "")
	decide("reject", list[1].ID, "reject", http.StatusNoContent, "")
	decide("approve what was rejected", list[1].ID, "approve", http.StatusConflict, "")
	decide("approve nothing", 999, "approve", http.StatusNotFound, "")
	decide("reject nothing", 999, "reject", http.StatusNotFound, "")
	decide("approve a confirmation", list[3].ID, "approve", http.StatusNoContent, "")

	// The account stopped working since the program asked.
	if _, err := r.db.Exec(`UPDATE sources SET status = 'error'`); err != nil {
		t.Fatal(err)
	}
	decide("no longer allowed", list[4].ID, "approve", http.StatusForbidden, "the account is off or not connected")
	if _, err := r.db.Exec(`UPDATE sources SET status = 'connected'`); err != nil {
		t.Fatal(err)
	}

	r.sends("k5", "too late", "", "")
	late := r.waiting()
	r.clock.Advance(11 * time.Minute)
	decide("expired", late[len(late)-1].ID, "approve", http.StatusConflict, "")

	// The other pictures a browser may show, told by their bytes whatever the program calls them.
	for kind, data := range map[string]string{"image/jpeg": "\xff\xd8\xff and more", "image/gif": "GIF89a and more",
		"image/webp": "RIFF\x00\x00\x00\x00WEBPVP8 "} {
		r.sends(kind, "", r.upload("file", "application/pdf", []byte(data)), transport.KindDocument)
		list := r.waiting()
		if len(list) == 0 || list[len(list)-1].File == nil || !list[len(list)-1].File.Preview {
			t.Fatalf("%s: listed %+v", kind, list)
		}
		rec := r.do("GET", approvalPath(list[len(list)-1].ID, "file"), nil)
		disposition, _, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if err != nil || disposition != "inline" || rec.Header().Get("Content-Type") != kind {
			t.Errorf("%s: %v %v", kind, rec.Header(), err)
		}
	}
	for _, a := range r.waiting() {
		if a.File.MIME != "application/pdf" {
			t.Errorf("declared type %q", a.File.MIME)
		}
	}
}

func marshalled(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApprovalsSwitchedOff(t *testing.T) {
	h := newHarnessWith(t, func(d *Deps) { d.IntegrationsAPI = nil })
	wantStatus(t, "without a session", h.do("GET", "/api/integrations/approvals", nil), http.StatusUnauthorized)
	h.login()
	rec := h.do("GET", "/api/integrations/approvals", nil)
	wantStatus(t, "list", rec, http.StatusOK)
	if got := rec.Body.String(); got != `{"approvals":[]}` {
		t.Errorf("list: %s", got)
	}
	for _, route := range [][2]string{{"GET", approvalPath(1, "file")}, {"POST", approvalPath(1, "approve")},
		{"POST", approvalPath(1, "reject")}} {
		wantJSONError(t, route[0]+" "+route[1], h.do(route[0], route[1], nil), http.StatusNotFound)
	}
}

// The list of an account's chats says which of them no integration may be given.
func TestChatListNamesClosedChats(t *testing.T) {
	var accounts *sources.Store
	h := newHarnessWith(t, func(d *Deps) { accounts = d.Sources })
	h.login()
	ctx := context.Background()
	for kind, want := range map[sources.Kind][]string{sources.KindTelegram: {"user:777000"}, sources.KindWhatsApp: nil} {
		src, err := accounts.Create(ctx, sources.New{Name: string(kind), Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		if err := accounts.UpsertChats(ctx, src.ID, []sources.Chat{
			{Ref: "user:777000", Name: "Telegram", Kind: sources.ChatPerson}, {Ref: "user:1", Name: "Ana", Kind: sources.ChatPerson},
		}); err != nil {
			t.Fatal(err)
		}
		rec := h.do("GET", "/api/sources/"+strconv.FormatInt(src.ID, 10)+"/chats", nil)
		wantStatus(t, "chats", rec, http.StatusOK)
		got := decode[ChatList](t, rec)
		if len(got.Chats) != 2 || !slices.Equal(got.Closed, want) {
			t.Errorf("%s: %s", kind, rec.Body)
		}
	}
}
