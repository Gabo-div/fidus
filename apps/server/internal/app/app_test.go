package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/db"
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
	// published tells whether a manager was handed a publisher, a typed nil included.
	published := func(manager any) bool { return !reflect.ValueOf(manager).Elem().FieldByName("publisher").IsNil() }
	for value, on := range map[string]bool{"": false, "true": true} {
		setEnv(t)
		t.Setenv("ASSISTANT_INTEGRATIONS", value)
		t.Setenv("TELEGRAM_APP_ID", "12345")
		t.Setenv("TELEGRAM_APP_HASH", "hash")
		var wa *whatsapp.Manager
		var tg *telegram.Manager
		app := fxtest.New(t, Serve(), fx.Populate(&wa, &tg))
		app.RequireStart()
		if published(wa) != on || published(tg) != on {
			t.Errorf("switch %q: whatsapp has a publisher %v, telegram %v", value, published(wa), published(tg))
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
