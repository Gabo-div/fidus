package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/db"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
	"github.com/Gabo-div/n8n-assistant/server/internal/whatsapp"
)

func setEnv(t *testing.T) {
	t.Setenv("ASSISTANT_SECRET_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	t.Setenv("ASSISTANT_DATA_DIR", t.TempDir())
	t.Setenv("ASSISTANT_ADDR", "127.0.0.1:0")
}

func TestServeStartsAndAnswers(t *testing.T) {
	setEnv(t)
	var ln net.Listener
	app := fxtest.New(t, Serve(), fx.Populate(&ln))
	app.RequireStart()
	defer app.RequireStop()

	res, err := http.Get("http://" + ln.Addr().String() + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("health: %d", res.StatusCode)
	}

	res, err = http.Post("http://"+ln.Addr().String()+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/mcp without a token: %d", res.StatusCode)
	}
}

func TestServeIntegrationsSwitch(t *testing.T) {
	for value, status := range map[string]int{"": http.StatusNotFound, "true": http.StatusUnauthorized} {
		setEnv(t)
		t.Setenv("ASSISTANT_INTEGRATIONS", value)
		var ln net.Listener
		app := fxtest.New(t, Serve(), fx.Populate(&ln))
		app.RequireStart()
		res, err := http.Get("http://" + ln.Addr().String() + "/integrations/v1/me")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != status {
			t.Errorf("switch %q: %d, want %d", value, res.StatusCode, status)
		}
		app.RequireStop()
	}
}

func TestServeIntegrationsReceive(t *testing.T) {
	// handed tells whether a manager was handed something, a typed nil included.
	handed := func(manager any, field string) bool {
		return !reflect.ValueOf(manager).Elem().FieldByName(field).IsNil()
	}
	for value, on := range map[string]bool{"": false, "true": true} {
		setEnv(t)
		t.Setenv("ASSISTANT_INTEGRATIONS", value)
		t.Setenv("TELEGRAM_APP_ID", "12345")
		t.Setenv("TELEGRAM_APP_HASH", "hash")
		var wa *whatsapp.Manager
		var tg *telegram.Manager
		var outbox *integrations.Outbox
		var history *integrations.History
		var readers map[sources.Kind]transport.Historian
		var checker *health.Checker
		app := fxtest.New(t, Serve(), fx.Populate(&wa, &tg, &outbox, &history, &readers, &checker))
		app.RequireStart()
		if handed(wa, "publisher") != on || handed(tg, "publisher") != on || handed(tg, "resolver") != on || (outbox != nil) != on {
			t.Errorf("switch %q: whatsapp has a publisher %v, telegram %v and a resolver %v, outbox %v",
				value, handed(wa, "publisher"), handed(tg, "publisher"), handed(tg, "resolver"), outbox != nil)
		}
		if (history != nil) != on || len(readers) != 2 || (checker.Integrations != nil) != on || checker.WrongCodes == nil {
			t.Errorf("switch %q: history %v of %d transports, health told of integrations %v and of wrong codes %v",
				value, history != nil, len(readers), checker.Integrations != nil, checker.WrongCodes != nil)
		}
		app.RequireStop()
	}

	// Without Telegram, so that no connection looks after the account made here.
	setEnv(t)
	t.Setenv("ASSISTANT_INTEGRATIONS", "true")
	t.Setenv("TELEGRAM_APP_ID", "")
	t.Setenv("TELEGRAM_APP_HASH", "")
	var ln net.Listener
	var conn *sql.DB
	var accounts *sources.Store
	var store *integrations.Store
	var hub *integrations.Hub
	app := fxtest.New(t, Serve(), fx.Populate(&ln, &conn, &accounts, &store, &hub))
	app.RequireStart()
	defer app.RequireStop()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	src, err := accounts.Create(ctx, sources.New{Name: "Personal", Kind: sources.KindTelegram})
	check(err)
	check(accounts.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "chat:1", Name: "Team", Kind: sources.ChatGroup}}))
	_, err = conn.Exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`)
	check(err)
	_, err = conn.Exec(`UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
	check(err)
	manifest := integrations.Manifest{Capabilities: []integrations.Capability{integrations.EventsMessages}}
	in, err := store.Create(ctx, "Helper", manifest)
	check(err)
	_, err = store.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: src.ID, AllChats: true,
		Capabilities: manifest.Capabilities}, integrations.WithCode)
	check(err)
	_, key, err := store.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	check(err)
	_, err = hub.Publish(ctx, transport.Message{SourceID: src.ID, ChatRef: "chat:1", ChatName: "Team",
		ChatKind: sources.ChatGroup, ID: "1", SentAt: time.Now(), Text: "lunch at one"})
	check(err)

	req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/integrations/v1/events/poll",
		strings.NewReader(`{"wait": 5}`))
	check(err)
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	check(err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	check(err)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "lunch at one") {
		t.Fatalf("poll: %d %s", res.StatusCode, body)
	}
}

// platform stands for a connected account: it takes what it is told to send.
type platform struct {
	mu   sync.Mutex
	sent []transport.Outgoing
}

func (p *platform) NewSendID(int64) (string, bool, error) { return "out-1", true, nil }

func (p *platform) Send(_ context.Context, _ int64, m transport.Outgoing) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, m)
	return m.SendID, nil
}

func (p *platform) React(context.Context, int64, string, transport.Target, string) error { return nil }
func (p *platform) Edit(context.Context, int64, string, transport.Own, string) error     { return nil }
func (p *platform) Delete(context.Context, int64, string, transport.Own) error           { return nil }
func (p *platform) Kinds() []transport.Kind                                              { return nil }
func (p *platform) Takes(transport.Kind, bool) bool                                      { return true }

func TestServeIntegrationsSend(t *testing.T) {
	setEnv(t)
	t.Setenv("ASSISTANT_INTEGRATIONS", "true")
	t.Setenv("TELEGRAM_APP_ID", "")
	t.Setenv("TELEGRAM_APP_HASH", "")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// An earlier run of Fidus stopped in the middle of a send.
	old, err := db.Open(filepath.Join(os.Getenv("ASSISTANT_DATA_DIR"), "assistant.db"))
	check(err)
	for _, query := range []string{
		`INSERT INTO sources (id, name, kind, enabled, created_at, updated_at) VALUES (100, 'Old', 'telegram', 0, 0, 0)`,
		`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (100, 'Old', '{}', 0, 0)`,
		`INSERT INTO integration_messages (public_id, integration_id, source_id, chat_ref, idempotency_key, state,
			fingerprint, created_at, updated_at) VALUES ('msg_old', 100, 100, 'chat:9', 'k', 'sending', x'00', unixepoch(), unixepoch())`,
	} {
		_, err := old.Exec(query)
		check(err)
	}
	check(old.Close())

	fake := &platform{}
	var ln net.Listener
	var conn *sql.DB
	var accounts *sources.Store
	var store *integrations.Store
	var hub *integrations.Hub
	app := fxtest.New(t, Serve(), fx.Populate(&ln, &conn, &accounts, &store, &hub),
		fx.Decorate(func(map[sources.Kind]transport.Sender) map[sources.Kind]transport.Sender {
			return map[sources.Kind]transport.Sender{sources.KindTelegram: fake}
		}))
	app.RequireStart()
	defer app.RequireStop()
	var left string
	check(conn.QueryRow(`SELECT state FROM integration_messages WHERE public_id = 'msg_old'`).Scan(&left))
	if left != "unknown" {
		t.Errorf("the send of the earlier run is %q once the server answers", left)
	}

	ctx := context.Background()
	src, err := accounts.Create(ctx, sources.New{Name: "Personal", Kind: sources.KindTelegram})
	check(err)
	check(accounts.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "chat:1", Name: "Team", Kind: sources.ChatGroup}}))
	_, err = conn.Exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`)
	check(err)
	_, err = conn.Exec(`UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected' WHERE id = ?`, src.ID)
	check(err)
	manifest := integrations.Manifest{Commands: []integrations.Command{{Name: "!ping", Help: "Answer"}},
		// It reads what the owner writes, so the answer coming back would reach it were it not recognised.
		Capabilities: []integrations.Capability{integrations.EventsCommands, integrations.EventsMine, integrations.SendReply}}
	in, err := store.Create(ctx, "Helper", manifest)
	check(err)
	_, err = store.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: src.ID, AllChats: true,
		Capabilities: manifest.Capabilities}, integrations.WithCode)
	check(err)
	_, key, err := store.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	check(err)
	written := transport.Message{SourceID: src.ID, ChatRef: "chat:1", ChatName: "Team", ChatKind: sources.ChatGroup,
		ID: "1", FromOwner: true, SentAt: time.Now(), Text: "!ping"}
	claimed, err := hub.Publish(ctx, written)
	check(err)
	if !claimed {
		t.Fatal("the command was not taken")
	}

	call := func(path, body string, out any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://"+ln.Addr().String()+"/integrations/v1"+path, strings.NewReader(body))
		check(err)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Idempotency-Key", "answer-1")
		res, err := http.DefaultClient.Do(req)
		check(err)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			said, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %d %s", path, res.StatusCode, said)
		}
		check(json.NewDecoder(res.Body).Decode(out))
	}
	type page struct {
		Events []struct {
			MessageID string `json:"message_id"`
			Chat      struct {
				ID string `json:"id"`
			} `json:"chat"`
		} `json:"events"`
		Cursor string `json:"cursor"`
	}
	var got page
	call("/events/poll", `{"wait": 5}`, &got)
	if len(got.Events) != 1 {
		t.Fatalf("poll: %+v", got)
	}
	var answer struct{ Status string }
	call("/messages", `{"chat": "`+got.Events[0].Chat.ID+`", "reply_to": "`+got.Events[0].MessageID+`", "text": "pong"}`, &answer)
	if answer.Status != "sent" || len(fake.sent) != 1 || fake.sent[0].Text != "pong" || fake.sent[0].ChatRef != "chat:1" {
		t.Fatalf("answer %+v, the platform got %+v", answer, fake.sent)
	}

	// The platform hands the answer back as a message of the owner, and one the owner may well have typed.
	back := written
	back.ID, back.Text = fake.sent[0].SendID, "pong"
	claimed, err = hub.Publish(ctx, back)
	check(err)
	// Claimed is what keeps a transport from writing it to the inbox.
	if !claimed {
		t.Error("the returning message goes to ingest")
	}
	var more page
	call("/events/poll", `{"cursor": "`+got.Cursor+`", "wait": 0}`, &more)
	if len(more.Events) != 0 {
		t.Errorf("the returning message reached the program: %+v", more)
	}
}

// A conversation a program starts waits for the owner's click, and goes out once.
func TestServeIntegrationsAskFirst(t *testing.T) {
	setEnv(t)
	t.Setenv("ASSISTANT_INTEGRATIONS", "true")
	t.Setenv("TELEGRAM_APP_ID", "")
	t.Setenv("TELEGRAM_APP_HASH", "")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fake := &platform{}
	var ln net.Listener
	var conn *sql.DB
	var accounts *sources.Store
	var store *integrations.Store
	var hub *integrations.Hub
	var owner *auth.Service
	app := fxtest.New(t, Serve(), fx.Populate(&ln, &conn, &accounts, &store, &hub, &owner),
		fx.Decorate(func(map[sources.Kind]transport.Sender) map[sources.Kind]transport.Sender {
			return map[sources.Kind]transport.Sender{sources.KindTelegram: fake}
		}))
	app.RequireStart()
	defer app.RequireStop()

	ctx := context.Background()
	// First, since a new owner ends every key there is.
	enrolled, err := owner.SetOwner(ctx, "owner", "correct horse battery")
	check(err)
	src, err := accounts.Create(ctx, sources.New{Name: "Personal", Kind: sources.KindTelegram})
	check(err)
	check(accounts.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "chat:1", Name: "Team", Kind: sources.ChatGroup}}))
	_, err = conn.Exec(`INSERT INTO ai_providers (id, name, kind, base_url, model, created_at, updated_at)
		VALUES (1, 'p', 'openai', 'https://x.example/v1', 'm', 0, 0)`)
	check(err)
	_, err = conn.Exec(`UPDATE sources SET provider_id = 1, enabled = 1, status = 'connected'`)
	check(err)
	manifest := integrations.Manifest{Capabilities: []integrations.Capability{
		integrations.EventsMessages, integrations.SendStart, integrations.HistoryRead}}
	in, err := store.Create(ctx, "Helper", manifest)
	check(err)
	_, err = store.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: src.ID, AllChats: true,
		Capabilities: manifest.Capabilities}, integrations.WithCode)
	check(err)
	_, key, err := store.IssueKey(ctx, in.ID, 0, integrations.WithCode)
	check(err)
	chat, err := hub.PublicID(ctx, in.ID, integrations.RefChat, src.ID, "chat:1")
	check(err)

	var session *http.Cookie
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+ln.Addr().String()+path, strings.NewReader(body))
		check(err)
		if strings.HasPrefix(path, "/api/") {
			req.Header.Set("Content-Type", "application/json")
			if session != nil {
				req.AddCookie(session)
			}
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Idempotency-Key", "first")
		}
		res, err := http.DefaultClient.Do(req)
		check(err)
		defer res.Body.Close()
		said, err := io.ReadAll(res.Body)
		check(err)
		if res.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, said)
		}
		if cookies := res.Cookies(); len(cookies) == 1 {
			session = cookies[0]
		}
		return said
	}
	sent := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.sent)
	}

	// The history is wired, and a transport that is not set up is only not connected.
	call("GET", "/integrations/v1/chats/"+chat+"/messages", "", http.StatusServiceUnavailable)

	var held struct{ ID, Status string }
	check(json.Unmarshal(call("POST", "/integrations/v1/messages", `{"chat": "`+chat+`", "text": "hello"}`, http.StatusAccepted), &held))
	if held.Status != "waiting_approval" || sent() != 0 {
		t.Fatalf("%+v, the platform got %d", held, sent())
	}

	code, err := totp.GenerateCode(enrolled.Secret, time.Now())
	check(err)
	call("POST", "/api/auth/login",
		`{"username": "owner", "password": "correct horse battery", "code": "`+code+`"}`, http.StatusNoContent)
	var list struct{ Approvals []struct{ ID int64 } }
	check(json.Unmarshal(call("GET", "/api/integrations/approvals", "", http.StatusOK), &list))
	if len(list.Approvals) != 1 || sent() != 0 {
		t.Fatalf("waiting %+v, the platform got %d", list, sent())
	}
	approve := "/api/integrations/approvals/" + strconv.FormatInt(list.Approvals[0].ID, 10) + "/approve"
	call("POST", approve, "", http.StatusNoContent)
	for end := time.Now().Add(10 * time.Second); held.Status != "sent"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("still %q", held.Status)
		}
		check(json.Unmarshal(call("GET", "/integrations/v1/messages/"+held.ID, "", http.StatusOK), &held))
	}
	call("POST", approve, "", http.StatusConflict)
	if sent() != 1 || fake.sent[0].Text != "hello" || fake.sent[0].ChatRef != "chat:1" {
		t.Fatalf("the platform got %+v", fake.sent)
	}
}

func TestShutdownEndsAWaitingPoll(t *testing.T) {
	ctx := context.Background()
	conn := testutil.DB(t)
	store := integrations.NewStore(conn, time.Now)
	in, err := store.Create(ctx, "Helper", integrations.Manifest{Capabilities: []integrations.Capability{integrations.EventsMessages}})
	if err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(make([]byte, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	// The hub reads its clock when a poll looks at its queue.
	looked := make(chan struct{}, 1)
	hub := integrations.NewHub(store, integrations.NewGate(store, time.Now), box, func() time.Time {
		select {
		case looked <- struct{}{}:
		default:
		}
		return time.Now()
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lc := fxtest.NewLifecycle(t)
	runServer(lc, nil, ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := hub.Wait(r.Context(), in.ID, "", 1, time.Minute, nil); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}), hub)
	lc.RequireStart()
	answered := make(chan int, 1)
	go func() {
		res, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			answered <- 0
			return
		}
		res.Body.Close()
		answered <- res.StatusCode
	}()
	<-looked

	stop, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := lc.Stop(stop); err != nil {
		t.Fatalf("stopping with a poll waiting: %v", err)
	}
	if status := <-answered; status != http.StatusOK {
		t.Errorf("the poll: %d", status)
	}
}

// What was kept while integrations were on does not stay once they are off.
func TestStartupTidiesTheQueueWithIntegrationsOff(t *testing.T) {
	setEnv(t)
	t.Setenv("ASSISTANT_INTEGRATIONS", "")
	old, err := db.Open(filepath.Join(os.Getenv("ASSISTANT_DATA_DIR"), "assistant.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (1, 'A', '{}', 0, 0)`,
		`INSERT INTO integration_events (public_id, integration_id, type, created_at, expires_at, payload)
			VALUES ('evt_old', 1, 'message', 0, 0, x'00')`,
	} {
		if _, err := old.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	var conn *sql.DB
	app := fxtest.New(t, Serve(), fx.Populate(&conn))
	app.RequireStart()
	defer app.RequireStop()
	var sealed int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM integration_events WHERE payload IS NOT NULL`).Scan(&sealed); err != nil || sealed != 0 {
		t.Fatalf("%d expired events still hold their text, %v", sealed, err)
	}
}

// A file on its way to a program that stopped reading must not hold up the shutdown.
func TestShutdownDoesNotWaitForAStuckAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	began, ended := make(chan struct{}), make(chan struct{})
	lc := fxtest.NewLifecycle(t)
	runServer(lc, nil, ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defer close(ended)
		close(began)
		for chunk := make([]byte, 1<<20); ; {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}), nil)
	lc.RequireStart()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: fidus\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	<-began

	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := lc.Stop(stop); err != nil {
		t.Fatalf("stopping with an answer stuck: %v", err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the answer is still being sent")
	}
}

func TestCoreBuildsWithoutTheServer(t *testing.T) {
	setEnv(t)
	var svc *auth.Service
	var ln net.Listener
	app := fx.New(Core(), fx.NopLogger, fx.Populate(&svc))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	if svc == nil {
		t.Fatal("auth service not built")
	}
	if err := fx.New(Core(), fx.NopLogger, fx.Populate(&ln)).Err(); err == nil {
		t.Fatal("core should not open a listener")
	}
}

func TestStartupFailsWithoutSecretKey(t *testing.T) {
	setEnv(t)
	t.Setenv("ASSISTANT_SECRET_KEY", "")
	app := fx.New(Core(), fx.NopLogger, fx.Invoke(func(*sql.DB) {}))
	if app.Err() == nil {
		t.Fatal("started without a secret key")
	}
}

func TestServeRunsTheLiveConnectors(t *testing.T) {
	setEnv(t)
	t.Setenv("TELEGRAM_APP_ID", "12345")
	t.Setenv("TELEGRAM_APP_HASH", "hash")
	var wa *whatsapp.Manager
	var tg *telegram.Manager
	app := fxtest.New(t, Serve(), fx.Populate(&wa, &tg))
	app.RequireStart()
	defer app.RequireStop()
	if wa == nil || tg == nil {
		t.Fatalf("whatsapp %v telegram %v", wa, tg)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("ASSISTANT_DATA_DIR"), "whatsapp.db")); err != nil {
		t.Fatalf("whatsapp store: %v", err)
	}
}

func TestTelegramIsOffWithoutAppCredentials(t *testing.T) {
	setEnv(t)
	var tg *telegram.Manager
	app := fxtest.New(t, Serve(), fx.Populate(&tg))
	app.RequireStart()
	defer app.RequireStop()
	if tg != nil {
		t.Fatal("telegram must stay off until TELEGRAM_APP_ID and TELEGRAM_APP_HASH are set")
	}
}

func TestServeRunsTheOutputs(t *testing.T) {
	setEnv(t)
	var svc *outputs.Service
	app := fxtest.New(t, Serve(), fx.Populate(&svc))
	app.RequireStart()
	defer app.RequireStop()
	if svc == nil {
		t.Fatal("outputs service not built")
	}
}
