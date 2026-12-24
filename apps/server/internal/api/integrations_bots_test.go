package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegrambot"
)

// botIdentities is the Bot API's getMe: a token is "<bot id>:<secret>", and one ending in "revoked" is nobody's.
func botIdentities(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
		number, _, _ := strings.Cut(token, ":")
		id, _ := strconv.ParseInt(number, 10, 64)
		if method != "getMe" || strings.HasSuffix(token, "revoked") {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
			return
		}
		name := map[int64]string{555: "helper_bot", 666: "fidus_bot"}[id]
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true,
			"result": map[string]any{"id": id, "is_bot": true, "username": name}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// restarts is the bots' transport, noting which accounts it was told to read afresh.
type restarts struct {
	*telegrambot.Manager
	told []int64
}

func (r *restarts) Restart(sourceID int64) { r.told = append(r.told, sourceID) }

func TestBot(t *testing.T) {
	const (
		unknown = "Telegram does not know this token"
		taken   = "Another integration or an output already uses this bot"
		good    = "555:secret-one"
	)
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })

	telegram := botIdentities(t)
	bots := &restarts{}
	var codes *auth.CodeLimiter
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		bots.Manager = telegrambot.NewManager(telegram.Client(), telegram.URL, d.Sources, d.Box, nil, nil)
		d.Bots = bots
		d.Outputs = outputs.NewService(outputs.NewStore(conn, time.Now), d.Box, outputs.Bot{HTTP: telegram.Client(), Base: telegram.URL},
			d.Tasks, d.Memory, time.UTC, "", time.Now)
		codes = d.CodeLimiter
	})
	h.login()
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	manifest := integrations.Manifest{Commands: []integrations.Command{{Name: "!ping", Help: "Answer"}},
		Capabilities: []integrations.Capability{integrations.EventsCommands, integrations.SendReply}}
	in, err := h.integrations.Create(ctx, "Helper", manifest)
	check(err)
	other, err := h.integrations.Create(ctx, "Other", integrations.Manifest{
		Capabilities: []integrations.Capability{integrations.EventsMessages}})
	check(err)

	// Every answer is kept, to look for tokens in them at the end.
	var answered strings.Builder
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		rec := h.do(method, path, body)
		answered.WriteString(rec.Body.String())
		return rec
	}
	of := func(id int64) string { return "/api/integrations/" + itoa(id) + "/bot" }
	path := of(in.ID)
	shown := func() *IntegrationBot {
		t.Helper()
		for _, i := range h.list().Integrations {
			if i.ID == in.ID {
				return i.Bot
			}
		}
		t.Fatal("the integration is not listed")
		return nil
	}
	set := func(token, code string) SetBotAnswer {
		t.Helper()
		rec := do("PUT", path, map[string]any{"token": token, "code": code})
		wantStatus(t, "set", rec, http.StatusOK)
		return decode[SetBotAnswer](t, rec)
	}
	startOf := func(link *BotStartLink) string {
		t.Helper()
		if link == nil || !strings.HasPrefix(link.URL, "https://t.me/helper_bot?start=") || !link.ExpiresAt.Equal(h.clock.Now().Add(time.Hour)) {
			t.Fatalf("start %+v", link)
		}
		u, err := url.Parse(link.URL)
		check(err)
		return u.Query().Get("start")
	}

	wantRefusal(t, "without a code", do("PUT", path, map[string]any{"token": good}), http.StatusForbidden, needsCode)
	code := h.freshCode()
	wantRefusal(t, "a token of nobody", do("PUT", path, map[string]any{"token": "555:secret-revoked", "code": code}),
		http.StatusUnprocessableEntity, unknown)
	wantRefusal(t, "a wrong code", do("PUT", path, map[string]any{"token": good, "code": "12345"}), http.StatusForbidden, "")
	if n, _ := codes.Wrong(); n != 1 {
		t.Errorf("%d wrong codes counted", n)
	}
	wantStatus(t, "output", do("POST", "/api/outputs", map[string]any{"name": "Phone", "token": "666:secret-output",
		"times": []string{"08:00"}, "days": []int{1}}), http.StatusCreated)
	// The same bot under another token.
	wantRefusal(t, "an output's bot", do("PUT", path, map[string]any{"token": "666:secret-two", "code": code}),
		http.StatusConflict, taken)
	if shown() != nil || len(bots.told) != 0 {
		t.Fatalf("after refusals: %+v, told %v", shown(), bots.told)
	}

	// None of the refusals spent the code.
	made := set(good, code)
	if made.ID != in.ID || made.Bot == nil || made.Bot.Username != "@helper_bot" || made.Bot.OwnerName != "" ||
		made.Bot.Status != sources.StatusConnected || made.Bot.LastError != "" {
		t.Fatalf("made %+v", made.Bot)
	}
	source := made.Bot.SourceID
	startOf(made.Start)
	if got := shown(); got == nil || *got != *made.Bot || !slices.Equal(bots.told, []int64{source}) {
		t.Fatalf("listed %+v, told %v", got, bots.told)
	}
	if rec := do("GET", "/api/sources", nil); strings.Contains(rec.Body.String(), "helper_bot") {
		t.Errorf("a bot among the sources: %s", rec.Body)
	}
	wantRefusal(t, "an integration's bot as an output", do("POST", "/api/outputs", map[string]any{"name": "Too",
		"token": "555:secret-three", "times": []string{"08:00"}, "days": []int{1}}), http.StatusConflict, taken)
	wantRefusal(t, "another integration's bot", do("PUT", of(other.ID), map[string]any{"token": "555:secret-four"}),
		http.StatusConflict, taken)

	wantRefusal(t, "a new token without a code", do("PUT", path, map[string]any{"token": good}), http.StatusForbidden, needsCode)
	first := startOf(set(good, h.freshCode()).Start) // nobody owns it yet
	if ok, err := h.integrations.LinkBotOwner(ctx, source, first, 7, "Ana"); err != nil || !ok {
		t.Fatalf("link: %v %v", ok, err)
	}
	if again := set("555:secret-five", h.freshCode()); again.Start != nil || again.Bot.OwnerName != "Ana" {
		t.Errorf("the same bot again: %+v %+v", again.Start, again.Bot)
	}
	if !slices.Equal(bots.told, []int64{source, source, source}) {
		t.Errorf("told %v", bots.told)
	}

	chats := decode[ChatList](t, do("GET", path+"/chats", nil))
	if len(chats.Chats) != 1 || chats.Chats[0].Ref != "user:7" || chats.Chats[0].Name != "Ana" {
		t.Errorf("chats %+v", chats)
	}

	wantRefusal(t, "a link without a code", do("POST", path+"/start", map[string]any{}), http.StatusForbidden, needsCode)
	rec := do("POST", path+"/start", map[string]any{"code": h.freshCode()})
	wantStatus(t, "start", rec, http.StatusOK)
	link := decode[BotStartLink](t, rec)
	if startOf(&link) == first {
		t.Error("the same start code again")
	}

	for _, r := range [][2]string{{"DELETE", of(other.ID)}, {"GET", of(other.ID) + "/chats"}, {"POST", of(other.ID) + "/start"},
		{"DELETE", of(999)}, {"PUT", of(999)}} {
		body := map[string]any{}
		if r[0] == "PUT" {
			body["token"] = "777:secret-six"
		}
		wantStatus(t, r[0]+" "+r[1], do(r[0], r[1], body), http.StatusNotFound)
	}

	bots.told = nil
	wantStatus(t, "remove", do("DELETE", path, nil), http.StatusNoContent)
	if shown() != nil || !slices.Equal(bots.told, []int64{source}) {
		t.Errorf("after removing: %+v, told %v", shown(), bots.told)
	}

	source = set(good, h.freshCode()).Bot.SourceID
	bots.told = nil
	wantStatus(t, "delete the integration", do("DELETE", "/api/integrations/"+itoa(in.ID), nil), http.StatusNoContent)
	if !slices.Equal(bots.told, []int64{source}) {
		t.Errorf("after deleting: told %v", bots.told)
	}

	telegram.Close()
	wantStatus(t, "Telegram out of reach", do("PUT", of(other.ID), map[string]any{"token": "555:secret-seven"}), http.StatusBadGateway)
	if strings.Contains(answered.String(), "secret-") || strings.Contains(logged.String(), "secret-") {
		t.Errorf("a token got out:\n%s\n%s", &answered, &logged)
	}
}

// Creating an output and setting an integration's bot each check the other before storing, so they take turns.
func TestOneBotOneReader(t *testing.T) {
	asked, release := make(chan struct{}), make(chan struct{})
	identities := botIdentities(t)
	// Telegram is slow to say whose the output's token is.
	telegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "slow") {
			close(asked)
			<-release
		}
		identities.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(telegram.Close)
	open := sync.OnceFunc(func() { close(release) })
	t.Cleanup(open)
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		d.Bots = &restarts{Manager: telegrambot.NewManager(telegram.Client(), telegram.URL, d.Sources, d.Box, nil, nil)}
		d.Outputs = outputs.NewService(outputs.NewStore(conn, time.Now), d.Box, outputs.Bot{HTTP: telegram.Client(), Base: telegram.URL},
			d.Tasks, d.Memory, time.UTC, "", time.Now)
	})
	h.login()
	in, err := h.integrations.Create(context.Background(), "Helper",
		integrations.Manifest{Capabilities: []integrations.Capability{integrations.EventsMessages}})
	if err != nil {
		t.Fatal(err)
	}
	code := h.freshCode()

	created, set := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		created <- h.do("POST", "/api/outputs", map[string]any{"name": "Phone", "token": "555:slow", "times": []string{"08:00"},
			"days": []int{1}})
	}()
	<-asked
	go func() {
		set <- h.do("PUT", "/api/integrations/"+itoa(in.ID)+"/bot", map[string]any{"token": "555:other", "code": code})
	}()
	var bot *httptest.ResponseRecorder
	select {
	case bot = <-set:
	case <-time.After(300 * time.Millisecond):
	}
	open()
	wantStatus(t, "the output", <-created, http.StatusCreated)
	if bot == nil {
		bot = <-set
	}
	wantRefusal(t, "the integration's bot", bot, http.StatusConflict, "Another integration or an output already uses this bot")
}
