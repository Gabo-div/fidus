package integrations

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestAttention(t *testing.T) {
	t.Parallel()
	caracas := time.FixedZone("Caracas", -4*3600)
	type world struct {
		bench
		id  int64
		key string
	}
	// use calls Fidus with the integration's key, as its program does.
	use := func(t *testing.T, w world) {
		t.Helper()
		if _, err := w.s.VerifyKey(context.Background(), w.key); err != nil {
			t.Fatal(err)
		}
	}
	pause := func(reason string) func(*testing.T, world) {
		return func(t *testing.T, w world) {
			t.Helper()
			use(t, w)
			if err := w.s.Pause(context.Background(), w.id, reason); err != nil {
				t.Fatal(err)
			}
		}
	}
	revoke := func(t *testing.T, w world) {
		t.Helper()
		if err := w.s.RevokeKeys(context.Background(), w.id); err != nil {
			t.Fatal(err)
		}
	}
	account := func(set string) func(*testing.T, world) {
		return func(t *testing.T, w world) {
			t.Helper()
			use(t, w)
			w.exec(t, `UPDATE sources SET `+set)
		}
	}
	warning := func(message string) Attention {
		return Attention{Subject: "Report helper", Message: message, Warning: true}
	}
	info := func(message string) Attention { return Attention{Subject: "Report helper", Message: message} }
	for _, c := range []struct {
		name string
		then func(*testing.T, world)
		want []Attention
	}{
		{"all is well", use, nil},
		{"made today and never connected", func(t *testing.T, w world) { w.clock.Advance(23 * time.Hour) }, nil},
		{"made over a day ago and never connected", func(t *testing.T, w world) { w.clock.Advance(25 * time.Hour) },
			[]Attention{info("No program has connected with its key yet.")}},
		{"silent for a day", func(t *testing.T, w world) { use(t, w); w.clock.Advance(25 * time.Hour) },
			[]Attention{warning("It has not called Fidus since Dec 11 08:00.")}},
		{"heard from within a day", func(t *testing.T, w world) { use(t, w); w.clock.Advance(23 * time.Hour) }, nil},
		{"paused by the breaker", pause(pausedRefusals),
			[]Attention{warning("It is paused. You refused three requests in a row.")}},
		{"paused by the owner", pause(""), []Attention{info("You paused it.")}},
		{"paused by the owner and silent since", func(t *testing.T, w world) {
			pause("")(t, w)
			w.clock.Advance(25 * time.Hour)
		}, []Attention{info("You paused it.")}},
		{"no key left, never connected", func(t *testing.T, w world) {
			revoke(t, w)
			w.clock.Advance(25 * time.Hour)
		}, []Attention{info("It has no key that works, so no program can connect.")}},
		{"a key that ran out after connecting", func(t *testing.T, w world) {
			use(t, w)
			w.exec(t, `UPDATE integration_keys SET expires_at = 0`)
			w.clock.Advance(25 * time.Hour)
		}, []Attention{info("It has no key that works, so no program can connect.")}},
		{"a change waiting", func(t *testing.T, w world) {
			use(t, w)
			m := every()
			m.Description = "new"
			if err := w.s.Declare(context.Background(), w.id, m); err != nil {
				t.Fatal(err)
			}
		}, []Attention{info("It asks for a change that waits for your answer.")}},
		{"an account turned off", account(`enabled = 0`),
			[]Attention{warning("It has access to Phone, which is turned off.")}},
		{"an account not connected", account(`status = '` + string(sources.StatusDisconnected) + `'`),
			[]Attention{warning("It has access to Phone, which is not connected.")}},
		{"an account in error", account(`status = '` + string(sources.StatusError) + `'`),
			[]Attention{warning("It has access to Phone, which stopped working.")}},
		{"a bot nobody started", func(t *testing.T, w world) { use(t, w); setBot(t, w.s, w.id, 555) },
			[]Attention{info("Nobody is connected to its bot yet.")}},
		{"a bot in error", func(t *testing.T, w world) {
			use(t, w)
			owned(t, w.s, w.id, 555, 7)
			w.exec(t, `UPDATE sources SET status = 'error', last_error = 'Telegram rejected the bot''s token'
				WHERE kind = 'telegram_bot'`)
		}, []Attention{warning("Its bot @bot555 stopped working. Telegram rejected the bot's token.")}},
		{"everything paused", func(t *testing.T, w world) {
			use(t, w)
			if err := w.s.PauseAll(context.Background(), true); err != nil {
				t.Fatal(err)
			}
		}, []Attention{{Subject: "Integrations", Message: "All integrations are paused."}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := newBench(t)
			b.exec(t, `UPDATE sources SET name = 'Phone'`)
			w := world{bench: b, id: declaring(t, b.s, "Report helper", every())}
			b.grantOn(t, w.id, b.source, false, nil, SendReply)
			var err error
			if _, w.key, err = b.s.IssueKey(context.Background(), w.id, 0, WithCode); err != nil {
				t.Fatal(err)
			}
			c.then(t, w)
			got, err := b.s.Attention(context.Background(), caracas)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				if got[i].Fix == "" {
					t.Errorf("%q has no fix", got[i].Message)
				}
				// Bots are not on Sources: the owner replaces the token on the integration's page.
				if strings.HasPrefix(got[i].Message, "Its bot") && (!strings.Contains(got[i].Fix, "token") ||
					strings.Contains(got[i].Fix, "Sources")) {
					t.Errorf("fix %q", got[i].Fix)
				}
				got[i].Fix = ""
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
}
