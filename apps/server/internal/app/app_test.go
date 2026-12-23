package app

import (
	"database/sql"
	"encoding/base64"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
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
