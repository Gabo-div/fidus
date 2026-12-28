package integrations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func issue(t *testing.T, s *Store, id int64, keepOld time.Duration) (Key, string) {
	t.Helper()
	k, secret, err := s.IssueKey(context.Background(), id, keepOld, WithCode)
	if err != nil {
		t.Fatal(err)
	}
	return k, secret
}

func keys(t *testing.T, s *Store, id int64) []Key {
	t.Helper()
	list, err := s.Keys(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// works reports whether a secret still opens the door, and fails on any other error.
func works(t *testing.T, s *Store, secret string) bool {
	t.Helper()
	_, err := s.VerifyKey(context.Background(), secret)
	if err != nil && !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
	return err == nil
}

// everything returns every value of every table as text.
func everything(t *testing.T, db *sql.DB) []string {
	t.Helper()
	column := func(query string) []string {
		t.Helper()
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		names, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		values := make([]any, len(names))
		into := make([]any, len(names))
		for n := range values {
			into[n] = &values[n]
		}
		out := []string{}
		for rows.Next() {
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			for _, v := range values {
				if b, ok := v.([]byte); ok {
					v = string(b)
				}
				out = append(out, fmt.Sprint(v))
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := []string{}
	for _, table := range column(`SELECT name FROM sqlite_master WHERE type = 'table'`) {
		out = append(out, column(`SELECT * FROM "`+table+`"`)...)
	}
	return out
}

func TestIssueKeyShowsTheSecretOnce(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	id := create(t, s, "Helper").ID
	k, secret := issue(t, s, id, 0)
	if !strings.HasPrefix(secret, KeyPrefix) || len(secret) != len(KeyPrefix)+43 {
		t.Fatalf("secret %q", secret)
	}
	if k.IntegrationID != id || k.ExpiresAt != nil || k.LastUsedAt != nil || !k.CreatedAt.Equal(clock.Now()) {
		t.Fatalf("key = %+v", k)
	}
	var hash []byte
	if err := db.QueryRow(`SELECT key_hash FROM integration_keys WHERE id = ?`, k.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256([]byte(secret)); !bytes.Equal(hash, sum[:]) {
		t.Error("stored hash is not the secret's SHA-256")
	}
	for _, value := range everything(t, db) {
		if strings.Contains(value, strings.TrimPrefix(secret, KeyPrefix)) {
			t.Fatalf("the secret is stored: %q", value)
		}
	}
	if got := actions(t, s, &id); !slices.Equal(got, []string{"key_issued Helper", "created Helper"}) {
		t.Fatalf("log = %v", got)
	}
}

func TestRotation(t *testing.T) {
	t.Parallel()
	s, db, clock := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID

	for _, keepOld := range []time.Duration{25 * time.Hour, -time.Second} {
		for _, code := range []Code{NoCode, WithCode} {
			if _, _, err := s.IssueKey(ctx, id, keepOld, code); !errors.Is(err, ErrKeepOld) {
				t.Errorf("keepOld %v, code %v: err = %v", keepOld, code, err)
			}
		}
	}
	if _, _, err := s.IssueKey(ctx, id+1, 0, WithCode); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown integration: err = %v", err)
	}
	if _, err := s.Keys(ctx, id+1); !errors.Is(err, ErrNotFound) {
		t.Errorf("keys of an unknown integration: err = %v", err)
	}

	_, first := issue(t, s, id, 0)
	_, second := issue(t, s, id, 0)
	if works(t, s, first) || !works(t, s, second) {
		t.Fatal("replacing at once did not leave only the new key")
	}

	old := keys(t, s, id)[0]
	recent, third := issue(t, s, id, time.Hour)
	until := clock.Now().Add(time.Hour)
	list := keys(t, s, id)
	if len(list) != 2 || list[0].ID != recent.ID || list[0].ExpiresAt != nil ||
		list[1].ID != old.ID || list[1].ExpiresAt == nil || !list[1].ExpiresAt.Equal(until) {
		t.Fatalf("keys = %+v", list)
	}
	clock.Advance(time.Hour - time.Second)
	if !works(t, s, second) || !works(t, s, third) {
		t.Fatal("both keys should work until the old one expires")
	}
	clock.Advance(time.Second)
	if works(t, s, second) || !works(t, s, third) {
		t.Fatal("the old key should stop working exactly when it expires")
	}
	if list := keys(t, s, id); len(list) != 1 || list[0].ID != recent.ID {
		t.Fatalf("at the expiry second: %+v", list)
	}

	_, fourth := issue(t, s, id, time.Hour)
	_, fifth := issue(t, s, id, 24*time.Hour)
	if works(t, s, third) || !works(t, s, fourth) || !works(t, s, fifth) || len(keys(t, s, id)) != 2 {
		t.Fatalf("only the newest two should remain: %+v", keys(t, s, id))
	}

	// Issuing never leaves the newest key with an expiry, so one is set by hand.
	latest := keys(t, s, id)[0]
	sooner := clock.Now().Add(time.Hour)
	if _, err := db.Exec(`UPDATE integration_keys SET expires_at = ? WHERE id = ?`, sooner.Unix(), latest.ID); err != nil {
		t.Fatal(err)
	}
	issue(t, s, id, 24*time.Hour)
	list = keys(t, s, id)
	if len(list) != 2 || list[1].ID != latest.ID || list[1].ExpiresAt == nil || !list[1].ExpiresAt.Equal(sooner) {
		t.Fatalf("rotating extended a key: %+v", list)
	}
}

func TestVerifyKey(t *testing.T) {
	t.Parallel()
	s, _, clock := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	_, secret := issue(t, s, id, 0)
	if err := s.Pause(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	i, err := s.VerifyKey(ctx, secret)
	if err != nil || i.ID != id || i.Name != "Helper" || !i.Paused {
		t.Fatalf("VerifyKey = %+v, %v", i, err)
	}
	body := strings.TrimPrefix(secret, KeyPrefix)
	altered := KeyPrefix + "A" + body[1:]
	if altered == secret {
		altered = KeyPrefix + "B" + body[1:]
	}
	for _, bad := range []string{"", "fidus_mcp_" + body, altered} {
		if _, err := s.VerifyKey(ctx, bad); !errors.Is(err, ErrNoKey) {
			t.Errorf("VerifyKey(%q) = %v, want ErrNoKey", bad, err)
		}
	}

	first := clock.Now()
	lastUsed := func(want time.Time) {
		t.Helper()
		if !works(t, s, secret) {
			t.Fatal("the key stopped working")
		}
		if got := keys(t, s, id)[0].LastUsedAt; got == nil || !got.Equal(want) {
			t.Fatalf("last used %v, want %v", got, want)
		}
	}
	lastUsed(first)
	clock.Advance(59 * time.Second)
	lastUsed(first)
	clock.Advance(time.Second)
	lastUsed(first.Add(time.Minute))

	if err := s.RevokeKeys(ctx, id); err != nil {
		t.Fatal(err)
	}
	if works(t, s, secret) || len(keys(t, s, id)) != 0 {
		t.Fatal("a revoked key is still there")
	}
	if got := actions(t, s, &id)[0]; got != "keys_revoked Helper" {
		t.Fatalf("log = %v", got)
	}
}

func TestDeletingTheIntegrationEndsItsKeys(t *testing.T) {
	t.Parallel()
	s, db, _ := setup(t)
	id := create(t, s, "Helper").ID
	_, secret := issue(t, s, id, 0)
	if _, err := s.Delete(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT COUNT(*) FROM integration_keys`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if works(t, s, secret) || left != 0 {
		t.Fatalf("%d keys outlived their integration", left)
	}
}

func TestIssueKeyNeedsACode(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	ctx := context.Background()
	id := create(t, s, "Helper").ID
	_, secret := issue(t, s, id, 0)
	before, logged := keys(t, s, id), actions(t, s, &id)
	if _, got, err := s.IssueKey(ctx, id, 0, NoCode); !errors.Is(err, ErrNeedsCode) || got != "" {
		t.Fatalf("err = %v", err)
	}
	if !works(t, s, secret) || len(keys(t, s, id)) != len(before) || !slices.Equal(actions(t, s, &id), logged) {
		t.Fatal("a refused key changed things")
	}
	if _, _, err := s.IssueKey(ctx, id+1, 0, NoCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown integration: err = %v", err)
	}
}
