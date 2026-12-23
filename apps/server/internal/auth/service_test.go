package auth

import (
	"context"
	"testing"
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
