package api

import (
	"context"
	"database/sql"
	"net/http"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/config"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestHealthChecksNeedASessionAndListIssues(t *testing.T) {
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		clock := testutil.NewClock()
		d.Health = &health.Checker{
			Config:    config.Config{SecureCookies: true},
			Sources:   sources.NewStore(conn, clock.Now),
			Providers: providers.NewStore(conn, d.Box, clock.Now),
			Outputs:   func(context.Context) ([]outputs.Output, error) { return nil, nil },
			Reach: func(context.Context, int64) (providers.CheckResult, error) {
				return providers.CheckResult{OK: true}, nil
			},
			Ping: func(context.Context, string) error { return nil },
			Now:  clock.Now,
		}
	})
	if rec := h.do("GET", "/api/health/checks", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	h.login()
	r := decode[health.Report](t, h.do("GET", "/api/health/checks", nil))
	if r.Errors == 0 || len(r.Issues) == 0 {
		t.Fatalf("an empty Fidus has problems to report: %+v", r)
	}
	if rec := h.do("GET", "/api/health", nil); rec.Code != http.StatusOK {
		t.Fatalf("the liveness check still answers: %d", rec.Code)
	}
}
