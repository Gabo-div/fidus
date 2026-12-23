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
