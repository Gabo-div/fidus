package outputs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

const token = "123456:ABCdef"

type fakeTelegram struct {
	mu       sync.Mutex
	updates  []map[string]any
	sent     []map[string]any
	calls    []string
	webhook  bool
	failSend int
	attempts int
	srv      *httptest.Server
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !strings.HasPrefix(r.URL.Path, "/bot"+token+"/") {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		switch strings.TrimPrefix(r.URL.Path, "/bot"+token+"/") {
		case "getMe":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1, "is_bot": true, "username": "fidus_test_bot"}})
		case "getUpdates":
			if f.webhook {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 409, "description": "Conflict: can't use getUpdates method while webhook is active"})
				return
			}
			offset, _ := body["offset"].(float64)
			pending := []map[string]any{}
			for _, u := range f.updates {
				if u["update_id"].(int) >= int(offset) {
					pending = append(pending, u)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": pending})
		case "answerCallbackQuery", "editMessageText":
			f.calls = append(f.calls, strings.TrimPrefix(r.URL.Path, "/bot"+token+"/"))
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		case "sendMessage":
			f.attempts++
			if f.failSend > 0 {
				f.failSend--
				w.WriteHeader(http.StatusBadGateway)
				json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 502, "description": "Bad Gateway"})
				return
			}
			f.sent = append(f.sent, body)
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": len(f.sent)}})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTelegram) start(chatID int64, chatType, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, map[string]any{"update_id": len(f.updates) + 1, "message": map[string]any{
		"message_id": 1, "text": text, "chat": map[string]any{"id": chatID, "type": chatType},
	}})
}

func (f *fakeTelegram) callback(chatID, fromID int64, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, map[string]any{"update_id": len(f.updates) + 1, "callback_query": map[string]any{
		"id": "cb", "data": data, "from": map[string]any{"id": fromID},
		"message": map[string]any{"message_id": 5, "text": "old", "chat": map[string]any{"id": chatID, "type": "private"}},
	}})
}

func (f *fakeTelegram) messages() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.sent...)
}

type rig struct {
	svc   *Service
	store *Store
	tg    *fakeTelegram
	clock *testutil.Clock
	tasks *tasks.Store
}

func setup(t *testing.T) *rig {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{5}, secretbox.KeySize))
	tg := newFakeTelegram(t)
	store := NewStore(conn, clock.Now)
	ts := tasks.NewStore(conn, clock.Now)
	svc := NewService(store, box, Bot{HTTP: tg.srv.Client(), Base: tg.srv.URL}, ts, memory.NewStore(conn, clock.Now), time.UTC, "https://fidus.example", clock.Now)
	return &rig{svc: svc, store: store, tg: tg, clock: clock, tasks: ts}
}

var daily = []int{0, 1, 2, 3, 4, 5, 6}

// A token has one form, so that the number before its ":" says whose it is. "%31" is "1" in an address: Telegram
// would know these two as the token, and Fidus would not know whose they are.
func TestATokenHasOneForm(t *testing.T) {
	r := setup(t)
	for _, odd := range []string{"%3123456:ABCdef", "123456:ABC%64ef"} {
		if _, err := r.svc.Create(context.Background(), Create{Name: "Phone", Token: odd, Times: []string{"08:00"}, Days: daily}); !errors.Is(err, ErrBadToken) {
			t.Errorf("%s: %v", odd, err)
		}
	}
}

func TestCreateChecksTheTokenAndLinksWithTheStartCode(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.svc.Create(ctx, Create{Name: "Phone", Token: "bad", Times: []string{"08:00"}, Days: daily}); !errors.Is(err, ErrBadToken) {
		t.Fatalf("bad token: %v", err)
	}
	out, err := r.svc.Create(ctx, Create{Name: "Phone", Token: token, Times: []string{"08:00"}, Days: daily})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusPending || out.Account != "@fidus_test_bot" || out.Enabled {
		t.Fatalf("created %+v", out)
	}
	link, _ := r.svc.Link(ctx, out.ID)
	if link.Status != StatusPending || !strings.HasPrefix(link.URL, "https://t.me/fidus_test_bot?start=") {
		t.Fatalf("pending link %+v", link)
	}
	code := strings.TrimPrefix(link.URL, "https://t.me/fidus_test_bot?start=")

	r.tg.start(99, "private", "/start wrong-code")
	r.tg.start(77, "group", "/start "+code)
	if link, _ := r.svc.Link(ctx, out.ID); link.Status != StatusPending {
		t.Fatal("a wrong code or a group must not link the output")
	}
	r.tg.start(42, "private", "/start "+code)
	link, err = r.svc.Link(ctx, out.ID)
	if err != nil || link.Status != StatusConnected {
		t.Fatalf("linked %+v %v", link, err)
	}
	got, _ := r.store.Get(ctx, out.ID)
	if got.Status != StatusConnected || !got.Enabled {
		t.Fatalf("stored %+v", got)
	}
	sent := r.tg.messages()
	if len(sent) != 1 || sent[0]["chat_id"] != float64(42) {
		t.Fatalf("a welcome goes to the linked chat only: %v", sent)
	}
	if raw, _ := r.store.credentials(ctx, out.ID); bytes.Contains(raw, []byte(token)) {
		t.Fatal("the bot token must be stored encrypted")
	}
}

func TestAWebhookBotExplainsWhyItCannotLink(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	out, _ := r.svc.Create(ctx, Create{Name: "Phone", Token: token, Times: []string{"08:00"}, Days: daily})
	r.tg.webhook = true
	if _, err := r.svc.Link(ctx, out.ID); err == nil || !strings.Contains(err.Error(), "webhook") {
		t.Fatalf("got %v", err)
	}
}

func linked(t *testing.T, r *rig) Output {
	t.Helper()
	ctx := context.Background()
	out, _ := r.svc.Create(ctx, Create{Name: "Phone", Token: token, Times: []string{"12:30"}, Days: daily})
	link, _ := r.svc.Link(ctx, out.ID)
	r.tg.start(42, "private", "/start "+strings.TrimPrefix(link.URL, "https://t.me/fidus_test_bot?start="))
	r.svc.Link(ctx, out.ID)
	got, _ := r.store.Get(ctx, out.ID)
	return got
}

func TestSendDueSendsOncePerSlot(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	out := linked(t, r)
	r.tasks.Create(ctx, tasks.New{Title: "Reply Ana", Status: tasks.StatusReview})
	before := len(r.tg.messages())

	r.svc.SendDue(ctx)
	if len(r.tg.messages()) != before {
		t.Fatal("12:00 is before the 12:30 slot")
	}
	r.clock.Advance(31 * time.Minute)
	r.svc.SendDue(ctx)
	r.svc.SendDue(ctx)
	sent := r.tg.messages()
	if len(sent) != before+1 {
		t.Fatalf("one summary per slot, got %d", len(sent)-before)
	}
	if text, _ := sent[len(sent)-1]["text"].(string); !strings.Contains(text, "Reply Ana") || sent[len(sent)-1]["parse_mode"] != "HTML" {
		t.Fatalf("summary %v", sent[len(sent)-1])
	}
	got, _ := r.store.Get(ctx, out.ID)
	if got.LastSentAt == nil {
		t.Fatal("last sent not recorded")
	}

	r.store.Update(ctx, out.ID, Patch{Enabled: ptr(false)})
	r.clock.Advance(24 * time.Hour)
	r.svc.SendDue(ctx)
	if len(r.tg.messages()) != before+1 {
		t.Fatal("a paused output sends nothing")
	}
}

func TestSendNowAndFailures(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	out := linked(t, r)
	before := len(r.tg.messages())
	if err := r.svc.SendNow(ctx, out.ID); err != nil || len(r.tg.messages()) != before+1 {
		t.Fatalf("send now: %v", err)
	}
	r.tg.srv.Close()
	if err := r.svc.SendNow(ctx, out.ID); err == nil {
		t.Fatal("a failed send must be reported")
	}
	got, _ := r.store.Get(ctx, out.ID)
	if got.Status != StatusError || got.LastError == "" || strings.Contains(got.LastError, token) {
		t.Fatalf("failure must be recorded without the token: %+v", got)
	}
}

func ptr[T any](v T) *T { return &v }
