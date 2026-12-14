// Package connect is what the sources that sign in with a token or key the owner pastes have in common.
package connect

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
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

// Lister is a connector that can name what its source reads (repositories, projects, channels) before any message
// arrives, so the owner can choose among them right after connecting. It only reads.
type Lister interface {
	Chats(ctx context.Context, fields Fields) ([]sources.Chat, error)
}

// Tester is a connector whose request the owner writes, so they can send it once and see the whole exchange
// before connecting. Cursor is what to fill in for {{cursor}}.
type Tester interface {
	Test(ctx context.Context, fields Fields, cursor string) (Probe, error)
}

// Probe is one request as far as it got: the answer, how long it took, and what would be read from it, or why not.
type Probe struct {
	Status      int
	Duration    time.Duration
	ContentType string
	Size        int
	Headers     map[string]string
	// Body is the answer as text, up to a limit; Clipped says there was more.
	Body     string
	Clipped  bool
	Messages []ingest.Message
	Cursor   string
	Logs     []string
	Error    string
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
