package integrations

import (
	"context"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// silentAfter is how long a program may go without calling before the owner is told.
const silentAfter = 24 * time.Hour

// Attention is something about the integrations the owner may want to act on.
type Attention struct {
	Subject, Message, Fix string
	Warning               bool // otherwise it only informs
}

type watched struct {
	id            int64
	name, reason  string
	paused, asks  bool
	keyed         bool  // it has a key that still works
	created, used int64 // used is 0 when no key that is kept was ever used
}

// Attention lists what needs the owner, with times written in zone.
func (s *Store) Attention(ctx context.Context, zone *time.Location) ([]Attention, error) {
	var out []Attention
	all, err := s.AllPaused(ctx)
	if err != nil {
		return nil, err
	}
	if all {
		out = append(out, Attention{Subject: "Integrations", Message: "All integrations are paused.",
			Fix: "Resume them in Integrations when you want them working."})
	}
	list, err := s.watched(ctx)
	if err != nil {
		return nil, err
	}
	accounts, err := s.stoppedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	bots, err := s.botTroubles(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for _, i := range list {
		add := func(warning bool, message, fix string) {
			out = append(out, Attention{Subject: i.name, Message: message, Fix: fix, Warning: warning})
		}
		switch {
		// Only the breaker gives a reason.
		case i.paused && i.reason != "":
			add(true, "It is paused. "+sentence(i.reason), "See its activity in Integrations, fix the program and resume it.")
		case i.paused:
			add(false, "You paused it.", "Resume it in Integrations when you want it working.")
		}
		if i.asks {
			add(false, "It asks for a change that waits for your answer.", "Open it in Integrations and approve or reject the change.")
		}
		for _, account := range accounts[i.id] {
			add(true, account.message, account.fix)
		}
		if bot, ok := bots[i.id]; ok {
			if bot.status != sources.StatusConnected {
				message := "Its bot " + bot.name + " stopped working."
				if bot.reason != "" {
					message += " " + sentence(bot.reason)
				}
				add(true, message, "Replace its token on the integration's page in Integrations.")
			}
			if !bot.owned {
				add(false, "Nobody is connected to its bot yet.", "Open it in Integrations and connect yourself to the bot.")
			}
		}
		last := i.used
		if last == 0 {
			last = i.created
		}
		switch {
		case now.Sub(time.Unix(last, 0)) < silentAfter:
		case !i.keyed:
			add(false, "It has no key that works, so no program can connect.",
				"Issue a key in Integrations, or delete it if you are done with it.")
		case i.used == 0:
			add(false, "No program has connected with its key yet.",
				"Give the program its key, or issue a new one in Integrations.")
		// One the owner paused is quiet because the owner asked.
		case !i.paused || i.reason != "":
			add(true, "It has not called Fidus since "+time.Unix(i.used, 0).In(zone).Format("Jan 2 15:04")+".",
				"Check that the program is running and can reach Fidus.")
		}
	}
	return out, nil
}

func (s *Store) watched(ctx context.Context) ([]watched, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, paused, pause_reason, pending_manifest IS NOT NULL, created_at,
			COALESCE((SELECT MAX(last_used_at) FROM integration_keys WHERE integration_id = integrations.id), 0),
			EXISTS (SELECT 1 FROM integration_keys WHERE integration_id = integrations.id AND `+live+`)
		FROM integrations ORDER BY name, id`, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []watched
	for rows.Next() {
		var w watched
		if err := rows.Scan(&w.id, &w.name, &w.paused, &w.reason, &w.asks, &w.created, &w.used, &w.keyed); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

type stoppedAccount struct{ message, fix string }

// stoppedAccounts lists, by integration, the accounts it has access to that are not working.
func (s *Store) stoppedAccounts(ctx context.Context) (map[int64][]stoppedAccount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT g.integration_id, s.name, s.enabled, s.status FROM integration_grants g JOIN sources s ON s.id = g.source_id
		WHERE s.kind <> ? AND (NOT s.enabled OR s.status <> ?) ORDER BY s.name, s.id`,
		sources.KindTelegramBot, sources.StatusConnected)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]stoppedAccount{}
	for rows.Next() {
		var id int64
		var name string
		var enabled bool
		var status sources.Status
		if err := rows.Scan(&id, &name, &enabled, &status); err != nil {
			return nil, err
		}
		state, fix := "is not connected", "Connect it in Sources"
		switch {
		case !enabled:
			state, fix = "is turned off", "Turn it on in Sources"
		case status == sources.StatusError:
			state, fix = "stopped working", "Reconnect it in Sources"
		}
		out[id] = append(out[id], stoppedAccount{fmt.Sprintf("It has access to %s, which %s.", name, state),
			fix + ", or remove the access in Integrations."})
	}
	return out, rows.Err()
}

type botTrouble struct {
	name, reason string
	status       sources.Status
	owned        bool
}

// botTroubles lists, by integration, how its own bot is doing. A bot is not on Sources, so it is told of apart
// from the accounts.
func (s *Store) botTroubles(ctx context.Context) (map[int64]botTrouble, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.integration_id, s.account, s.last_error, s.status, b.owner_id <> 0
		FROM integration_bots b JOIN sources s ON s.id = b.source_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]botTrouble{}
	for rows.Next() {
		var id int64
		var b botTrouble
		if err := rows.Scan(&id, &b.name, &b.reason, &b.status, &b.owned); err != nil {
			return nil, err
		}
		out[id] = b
	}
	return out, rows.Err()
}

// sentence writes a pause's reason as one.
func sentence(reason string) string {
	first, size := utf8.DecodeRuneInString(reason)
	return string(unicode.ToUpper(first)) + reason[size:] + "."
}
