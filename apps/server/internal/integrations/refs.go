package integrations

import (
	"context"
	"database/sql"
	"errors"
)

// RefKind is what an opaque id stands for, and its prefix.
type RefKind string

const (
	RefSource RefKind = "src"
	RefChat   RefKind = "chat"
	RefUser   RefKind = "user"
)

// PublicID is what this integration calls the thing: always the same, and unknown to every other. A source has no ref.
func (h *Hub) PublicID(ctx context.Context, integrationID int64, kind RefKind, sourceID int64, ref string) (string, error) {
	// Read first: listing chats asks for many that are there already.
	var id string
	err := h.store.db.QueryRowContext(ctx, `SELECT public_id FROM integration_refs
		WHERE integration_id = ? AND source_id = ? AND kind = ? AND ref = ?`, integrationID, sourceID, kind, ref).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	if id, err = newID(string(kind) + "_"); err != nil {
		return "", err
	}
	// Another call may have stored it since. The update changes nothing; it is there so that the stored id is returned.
	err = h.store.db.QueryRowContext(ctx, `
		INSERT INTO integration_refs (public_id, integration_id, source_id, kind, ref) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (integration_id, source_id, kind, ref) DO UPDATE SET ref = excluded.ref
		RETURNING public_id`, id, integrationID, sourceID, kind, ref).Scan(&id)
	if err != nil {
		return "", err
	}
	return id, nil
}

// Ref is what an id this integration was given stands for.
func (h *Hub) Ref(ctx context.Context, integrationID int64, publicID string) (kind RefKind, sourceID int64, ref string, err error) {
	err = h.store.db.QueryRowContext(ctx, `SELECT kind, source_id, ref FROM integration_refs WHERE public_id = ? AND integration_id = ?`,
		publicID, integrationID).Scan(&kind, &sourceID, &ref)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return kind, sourceID, ref, err
}
