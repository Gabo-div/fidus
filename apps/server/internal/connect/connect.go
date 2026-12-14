// Package connect is what the sources that sign in with a token or key the owner pastes have in common.
package connect

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

// Fields are the values the owner pasted, by name: a token, an email, a site address.
type Fields map[string]string

// Account is who the fields sign in as: a stable ID and the name the owner sees. Scope is the site or workspace
// when one person can be read in several of them, so each gets its own source.
type Account struct {
	ID    string
	Name  string
	Scope string
}

// Identity is what keeps two sources from reading the same account in the same place.
func (a Account) Identity() string {
	if a.Scope == "" {
		return a.ID
	}
	return strings.ToLower(a.Scope) + ":" + a.ID
}

// Connector reads one kind of source. Its credentials are the JSON of the Fields it verified.
type Connector interface {
	syncer.Poller
	// Verify checks the fields with the service, only reading, and names the account they open.
	Verify(ctx context.Context, fields Fields) (Account, error)
}

// Manifester is a connector whose service needs an app the owner creates from a manifest first.
type Manifester interface {
	Manifest() string
}

// RefusedError is a reason the service or the fields themselves were not accepted, safe to show the owner:
// it never holds a token.
type RefusedError struct{ Reason string }

func (e RefusedError) Error() string { return e.Reason }

func Refused(reason string) error { return RefusedError{Reason: reason} }

// IsRefused tells a refusal the owner can fix apart from a failure to reach the service.
func IsRefused(err error) bool {
	var r RefusedError
	return errors.As(err, &r)
}

// Decode reads the fields a connector stored as its credentials.
func Decode(credentials []byte) (Fields, error) {
	var f Fields
	if err := json.Unmarshal(credentials, &f); err != nil {
		return nil, errors.New("connect: stored credentials are not readable; connect the source again")
	}
	return f, nil
}
