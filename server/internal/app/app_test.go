package app

import (
	"database/sql"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"testing"

	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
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
