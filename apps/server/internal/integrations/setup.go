package integrations

import "context"

// Setup is what the owner chose when adding an integration.
type Setup struct {
	Name     string
	Manifest Manifest
	Grants   []GrantInput
}

// Setup adds an integration with its grants and first key, all or nothing, and returns the key's secret, never
// readable again.
func (s *Store) Setup(ctx context.Context, in Setup, code Code) (Integration, string, error) {
	secret, err := newSecret()
	if err != nil {
		return Integration{}, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Integration{}, "", err
	}
	defer tx.Rollback()
	at := s.now()
	i, err := insert(ctx, tx, at, in.Name, in.Manifest)
	if err != nil {
		return Integration{}, "", err
	}
	chosen := map[int64]bool{}
	for _, input := range in.Grants {
		if chosen[input.SourceID] {
			return Integration{}, "", deny("Choose each account only once")
		}
		chosen[input.SourceID] = true
		g, err := input.normalize()
		if err != nil {
			return Integration{}, "", err
		}
		if g, err = putGrant(ctx, tx, i, g); err != nil {
			return Integration{}, "", err
		}
		if err := apply(ctx, tx, at, i, granted(g)); err != nil {
			return Integration{}, "", err
		}
	}
	_, issued, err := addKey(ctx, tx, at, i.ID, secret, 0)
	if err != nil {
		return Integration{}, "", err
	}
	if err := apply(ctx, tx, at, i, issued); err != nil {
		return Integration{}, "", err
	}
	// Last, so that a caller only asks the owner for a code once nothing else would refuse.
	if code == NoCode {
		return Integration{}, "", ErrNeedsCode
	}
	if err := tx.Commit(); err != nil {
		return Integration{}, "", err
	}
	return i, secret, nil
}
