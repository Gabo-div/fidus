package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

func TestReplacingTheOwnerRevokesIntegrationKeys(t *testing.T) {
	svc, _, _ := setup(t)
	for _, insert := range []string{
		`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (1, 'Helper', '{}', 0, 0)`,
		`INSERT INTO integration_keys (integration_id, key_hash, created_at) VALUES (1, x'01', 0)`,
	} {
		if _, err := svc.db.Exec(insert); err != nil {
			t.Fatal(err)
		}
	}
	e, err := NewEnrollment("owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveOwner(context.Background(), "owner", password, e); err != nil {
		t.Fatal(err)
	}
	var keys, integrations int
	if err := svc.db.QueryRow(`SELECT (SELECT COUNT(*) FROM integration_keys), (SELECT COUNT(*) FROM integrations)`).
		Scan(&keys, &integrations); err != nil {
		t.Fatal(err)
	}
	if keys != 0 || integrations != 1 {
		t.Fatalf("%d keys and %d integrations left, want 0 and 1", keys, integrations)
	}
}

func TestConfirm(t *testing.T) {
	svc, clock, secret := setup(t)
	ctx := context.Background()
	now := func() string { return code(t, secret, clock.Now()) }
	accepted := func(name, c string) {
		t.Helper()
		if err := svc.Confirm(ctx, c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	refused := func(name, c string) {
		t.Helper()
		if err := svc.Confirm(ctx, c); !errors.Is(err, ErrWrongCode) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}

	refused("a wrong code", "000000")
	refused("no code", "")
	first := now()
	accepted("the current code", first)
	refused("the same code again", first)

	clock.Advance(30 * time.Second)
	signedIn := now()
	if _, err := svc.Login(ctx, "owner", password, signedIn); err != nil {
		t.Fatal(err)
	}
	refused("a code used to sign in", signedIn)
	clock.Advance(30 * time.Second)
	accepted("the next step's code", now())

	clock.Advance(30 * time.Second)
	var sealed []byte
	var generation int64
	if err := svc.db.QueryRow(`SELECT totp_secret, generation FROM owner`).Scan(&sealed, &generation); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetOwner(ctx, "owner", password); err != nil {
		t.Fatal(err)
	}
	refused("the replaced owner's code", now())
	if err := svc.spend(ctx, sealed, 0, generation, now()); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("a code read just before the owner was replaced: err = %v", err)
	}

	nobody := NewService(testutil.DB(t), svc.box, clock.Now)
	if err := nobody.Confirm(ctx, now()); !errors.Is(err, ErrWrongCode) {
		t.Fatalf("no owner: err = %v", err)
	}
}

func TestReplacingTheOwnerForgetsBotOwners(t *testing.T) {
	svc, _, _ := setup(t)
	for _, q := range []string{
		`INSERT INTO integrations (id, name, manifest, created_at, updated_at) VALUES (1, 'Helper', '{}', 0, 0), (2, 'Other', '{}', 0, 0),
			(3, 'Apart', '{}', 0, 0)`,
		`INSERT INTO sources (id, name, kind, enabled, account_id, created_at, updated_at)
			VALUES (1, '@a', 'telegram_bot', 1, '11', 0, 0), (2, '@b', 'telegram_bot', 1, '12', 0, 0)`,
		`INSERT INTO integration_bots (source_id, integration_id, owner_id, owner_name, start_hash, start_expires)
			VALUES (1, 1, 7, 'Ana', x'01', 99), (2, 2, 7, 'Ana', NULL, NULL)`,
		// The first has a group besides the owner's chat; the second only that chat.
		`INSERT INTO integration_grants (id, integration_id, source_id, capabilities) VALUES (1, 1, 1, '[]'), (2, 2, 2, '[]')`,
		`INSERT INTO integration_grant_chats (grant_id, chat_ref) VALUES (1, 'user:7'), (1, 'group:1'), (2, 'user:7')`,
		`INSERT INTO integration_events (public_id, integration_id, grant_id, source_id, type, by_owner, chat_ref, message_id,
			created_at, expires_at) VALUES ('evt_1', 1, 1, 1, 'command', 1, 'group:1', 'm1', 0, 99),
			('evt_2', 1, 1, 1, 'message', 0, 'group:1', 'm2', 0, 99)`,
		`INSERT INTO integration_approvals (public_id, integration_id, kind, asked_at, expires_at)
			VALUES ('apr_1', 1, 'confirmation', 0, 99), ('apr_2', 2, 'confirmation', 0, 99), ('apr_3', 3, 'confirmation', 0, 99)`,
	} {
		if _, err := svc.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	e, err := NewEnrollment("owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveOwner(context.Background(), "owner", password, e); err != nil {
		t.Fatal(err)
	}
	text := func(query string) string {
		t.Helper()
		var got string
		if err := svc.db.QueryRow(query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for query, want := range map[string]string{
		`SELECT group_concat(owner_id || '/' || owner_name || '/' || (start_hash IS NULL) || (start_expires IS NULL), ' ') FROM integration_bots`: "0//11 0//11",
		`SELECT group_concat(grant_id || '/' || chat_ref, ' ') FROM integration_grant_chats`:                                                      "1/group:1",
		`SELECT group_concat(id, ' ') FROM integration_grants`:                                                                                    "1",
		// What the old owner had asked for is not there to run.
		`SELECT group_concat(public_id, ' ') FROM integration_events WHERE state = 'queued'`:             "evt_2",
		`SELECT group_concat(integration_name, ' ') FROM integration_log WHERE action = 'grant_removed'`: "Other",
		// Nor is what they had asked for there to approve, where their chat was granted.
		`SELECT group_concat(state, ' ') FROM integration_approvals`: "expired expired waiting",
	} {
		if got := text(query); got != want {
			t.Errorf("%s = %q, want %q", query, got, want)
		}
	}
}
