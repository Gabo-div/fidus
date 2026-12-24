package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

type shownConfirmation struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Description string `json:"description"`
	ExpiresAt   string `json:"expires_at"`
}

// asking is a bench with one integration that may ask the owner.
type asking struct {
	*bench
	id int64
}

func newAsking(t *testing.T) asking {
	t.Helper()
	b := newBench(t)
	return asking{b, b.integration("Helper", nil, integrations.EventsMessages)}
}

func (a asking) confirmation(step string, rec *httptest.ResponseRecorder, code int, status string) shownConfirmation {
	a.t.Helper()
	var out shownConfirmation
	var fields map[string]any
	a.check(json.Unmarshal(rec.Body.Bytes(), &out))
	a.check(json.Unmarshal(rec.Body.Bytes(), &fields))
	if rec.Code != code || len(fields) != 4 || !strings.HasPrefix(out.ID, "conf_") || out.Status != status {
		a.t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
	}
	return out
}

func (a asking) ask(description string) shownConfirmation {
	a.t.Helper()
	body, err := json.Marshal(map[string]string{"description": description})
	a.check(err)
	return a.confirmation("ask", a.call(a.id, http.MethodPost, "/confirmations", string(body), nil), http.StatusCreated, "waiting")
}

func (a asking) read(id, query string) *httptest.ResponseRecorder {
	return a.call(a.id, http.MethodGet, "/confirmations/"+id+query, "", nil)
}

// waiting starts a read of the confirmation that stays, with a key that again checks.
func (a asking) waiting(id string, again func(context.Context) error) <-chan *httptest.ResponseRecorder {
	a.t.Helper()
	before := a.server.waits.count(a.id)
	answer := make(chan *httptest.ResponseRecorder, 1)
	in, err := a.store.Get(context.Background(), a.id)
	a.check(err)
	go func() {
		req := httptest.NewRequest(http.MethodGet, Prefix+"/confirmations/"+id+"?wait=25", nil)
		rec := httptest.NewRecorder()
		a.server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), in, again)))
		answer <- rec
	}()
	for end := time.Now().Add(5 * time.Second); a.server.waits.count(a.id) == before; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			a.t.Fatal("never waited")
		}
	}
	return answer
}

func (a asking) answered(answer <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	a.t.Helper()
	select {
	case rec := <-answer:
		return rec
	case <-time.After(5 * time.Second):
		a.t.Fatal("the wait did not end")
		return nil
	}
}

// decide answers the one request that waits, as the owner.
func (a asking) decide(how func(context.Context, int64) error) {
	a.t.Helper()
	waiting, err := a.outbox.Approvals(context.Background())
	a.check(err)
	if len(waiting) != 1 {
		a.t.Fatalf("%d wait", len(waiting))
	}
	a.check(how(context.Background(), waiting[0].ID))
}

func TestConfirmations(t *testing.T) {
	t.Parallel()
	t.Run("asked and answered", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		other := a.integration("Other", nil, integrations.EventsMessages)
		asked := a.ask("Delete the old backups")
		if asked.Description != "Delete the old backups" ||
			asked.ExpiresAt != a.clock.Now().Add(10*time.Minute).UTC().Format(time.RFC3339) {
			t.Errorf("asked %+v", asked)
		}
		if got := a.confirmation("read", a.read(asked.ID, ""), http.StatusOK, "waiting"); got != asked {
			t.Errorf("read %+v, asked %+v", got, asked)
		}
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"another's": a.call(other, http.MethodGet, "/confirmations/"+asked.ID, "", nil),
			"unknown":   a.read("conf_no", ""),
		} {
			a.refusal(name, rec, http.StatusNotFound)
		}
		for _, c := range []struct {
			name, method, path, body string
			status                   int
		}{
			{"nothing to say", "POST", "/confirmations", `{}`, 422},
			{"an unknown field", "POST", "/confirmations", `{"text": "x"}`, 400},
			{"too long a wait", "GET", "/confirmations/" + asked.ID + "?wait=26", "", 400},
			{"a negative wait", "GET", "/confirmations/" + asked.ID + "?wait=-1", "", 400},
			{"no number", "GET", "/confirmations/" + asked.ID + "?wait=soon", "", 400},
			{"a wrong method", "DELETE", "/confirmations/" + asked.ID, "", 405},
		} {
			a.refusal(c.name, a.call(a.id, c.method, c.path, c.body, nil), c.status)
		}

		answer := a.waiting(asked.ID, nil)
		a.decide(a.outbox.Approve)
		a.confirmation("approved", a.answered(answer), http.StatusOK, "approved")
		a.confirmation("used", a.read(asked.ID, "?wait=25"), http.StatusOK, "used")

		asked = a.ask("Another")
		a.decide(a.outbox.Reject)
		a.confirmation("rejected", a.read(asked.ID, "?wait=25"), http.StatusOK, "rejected")
	})

	t.Run("two waits at once", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		asked := a.ask("Restart the service")
		first, second := a.waiting(asked.ID, nil), a.waiting(asked.ID, nil)
		third := a.read(asked.ID, "?wait=1")
		a.refusal("a third wait", third, http.StatusTooManyRequests)
		if third.Header().Get("Retry-After") != "1" {
			t.Errorf("headers %v", third.Header())
		}
		// A look that does not stay is no wait.
		a.confirmation("a look", a.read(asked.ID, ""), http.StatusOK, "waiting")
		// Fidus stops.
		a.hub.Close()
		for _, answer := range []<-chan *httptest.ResponseRecorder{first, second} {
			a.confirmation("at shutdown", a.answered(answer), http.StatusOK, "waiting")
		}
		if n := a.server.waits.count(a.id); n != 0 {
			t.Errorf("%d waits left", n)
		}
	})

	t.Run("key revoked while waiting", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		answer := a.waiting(a.ask("Restart").ID, func(ctx context.Context) error {
			keys, err := a.store.Keys(ctx, a.id)
			if err == nil && len(keys) == 0 {
				err = integrations.ErrNoKey
			}
			return err
		})
		a.check(a.store.RevokeKeys(context.Background(), a.id))
		a.refusal("revoked", a.answered(answer), http.StatusUnauthorized)
	})

	t.Run("key expired while waiting", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		asked := a.ask("Restart")
		var expired atomic.Bool
		answer := a.waiting(asked.ID, func(context.Context) error {
			if expired.Load() {
				return integrations.ErrNoKey
			}
			return nil
		})
		expired.Store(true)
		a.decide(a.outbox.Approve)
		a.refusal("expired", a.answered(answer), http.StatusUnauthorized)
		// The yes was not spent on a key that no longer works.
		a.confirmation("with the current key", a.read(asked.ID, ""), http.StatusOK, "approved")
	})

	t.Run("paused while waiting", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		asked := a.ask("Restart")
		answer := a.waiting(asked.ID, nil)
		a.check(a.store.Pause(context.Background(), a.id, ""))
		for step, rec := range map[string]*httptest.ResponseRecorder{
			"while waiting": a.answered(answer),
			"asking":        a.call(a.id, http.MethodPost, "/confirmations", `{"description": "x"}`, nil),
		} {
			if _, reason := a.refusal(step, rec, http.StatusForbidden); reason != "paused" {
				t.Errorf("%s: %q", step, reason)
			}
		}
	})

	t.Run("thirty an hour", func(t *testing.T) {
		t.Parallel()
		a := newAsking(t)
		for range 30 {
			a.ask("Again")
			a.decide(a.outbox.Approve)
		}
		said, reason := a.refusal("one more", a.call(a.id, http.MethodPost, "/confirmations", `{"description": "x"}`, nil),
			http.StatusTooManyRequests)
		if said != "too many confirmations in an hour" || reason != "rate" {
			t.Errorf("%q %q", said, reason)
		}
	})
}
