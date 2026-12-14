// Package slack reads the conversations a Slack user is in with a user token from an app the owner installs to
// their own workspace. It only calls read methods: it never posts, reacts, marks as read or sets presence.
package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
)

// Manifest creates the Slack app the owner installs: user scopes that read conversations and names, nothing else.
const Manifest = `display_information:
  name: Fidus Reader
  description: Lets Fidus read the conversations you are in.
oauth_config:
  scopes:
    user:
      - channels:read
      - channels:history
      - groups:read
      - groups:history
      - im:read
      - im:history
      - mpim:read
      - mpim:history
      - users:read
settings:
  org_deploy_enabled: false
  socket_mode_enabled: false
  token_rotation_enabled: false
`

// FieldToken is the only field the owner pastes: the app's User OAuth Token.
const FieldToken = "token"

const (
	API = "https://slack.com/api"
	// MaxMessages is how many messages one Poll returns at most; the rest wait for the next one.
	MaxMessages = 100
	// MaxConversations caps the conversations.history reads per Poll; the others are read on later polls in turn.
	MaxConversations = 20
	// MaxBody is how many characters of a message are kept.
	MaxBody = 4000

	maxResponse     = 16 << 20
	listPageSize    = 200
	maxListPages    = 20
	historyPageSize = 200
	maxHistoryPages = 5
	maxLookups      = 50

	maxThreadReads            = 20
	maxReplyPages             = 5
	maxThreadsPerConversation = 20
	maxThreads                = 50
	threadTTL                 = 3 * 24 * time.Hour

	maxLookbacks   = 5
	lookbackEvery  = 30 * time.Minute
	lookbackWindow = 72 * time.Hour
	maxCachedNames = 10000
	conversations  = "public_channel,private_channel,mpim,im"
)

type Connector struct {
	HTTP *http.Client
	Base string
	Now  func() time.Time

	mu    sync.Mutex
	names map[string]string
}

var (
	_ connect.Connector  = (*Connector)(nil)
	_ connect.Manifester = (*Connector)(nil)
	_ connect.Lister     = (*Connector)(nil)
)

func (c *Connector) Manifest() string { return Manifest }

func New(client *http.Client, now func() time.Time) *Connector {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &Connector{HTTP: client, Now: now, names: map[string]string{}}
}

// apiError is an answer with ok false. Its code comes from Slack and never holds the token.
type apiError struct {
	method string
	code   string
	needed string
}

func (e *apiError) Error() string { return "slack " + e.method + ": " + e.code }

var errRateLimited = errors.New("slack is rate limiting reads; the rest is read on the next sync")

func (c *Connector) call(ctx context.Context, token, method string, q url.Values, out any) error {
	base := c.Base
	if base == "" {
		base = API
	}
	u := strings.TrimRight(base, "/") + "/" + method
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// The URL never holds the token, so the transport error is safe to keep.
		return fmt.Errorf("slack %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return errRateLimited
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("slack %s answered %d", method, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("slack %s: %w", method, err)
	}
	if len(body) > maxResponse {
		return fmt.Errorf("slack %s: response too large", method)
	}
	var env struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("slack %s: unreadable answer", method)
	}
	if !env.OK {
		return &apiError{method: method, code: env.Error, needed: env.Needed}
	}
	return json.Unmarshal(body, out)
}

var revoked = map[string]bool{"invalid_auth": true, "not_authed": true, "token_revoked": true, "token_expired": true, "account_inactive": true}

// scopeName keeps only the characters a scope list can have, since the text is shown to the owner.
func scopeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r == ':' || r == '.' || r == '_' || r == ',' {
			return r
		}
		return -1
	}, s)
	if len(s) > 100 || s == "" {
		return "a read"
	}
	return s
}

// refusal turns the answers the owner can fix into a refusal; anything else stays a plain error.
func refusal(err error) error {
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	switch {
	case revoked[api.code]:
		return connect.Refused("Slack did not accept the token; it may have been revoked. Paste a new User OAuth Token.")
	case api.code == "missing_scope":
		return connect.Refused("The Slack app is missing the " + scopeName(api.needed) + " scope. Create it from the manifest, reinstall it and paste the new User OAuth Token.")
	}
	return err
}

type identity struct {
	URL    string `json:"url"`
	Team   string `json:"team"`
	User   string `json:"user"`
	TeamID string `json:"team_id"`
	UserID string `json:"user_id"`
}

func (c *Connector) whoami(ctx context.Context, token string) (identity, error) {
	var id identity
	if err := c.call(ctx, token, "auth.test", nil, &id); err != nil {
		return id, refusal(err)
	}
	if id.TeamID == "" || id.UserID == "" {
		return id, errors.New("slack auth.test: no team or user in the answer")
	}
	return id, nil
}

func (c *Connector) Verify(ctx context.Context, fields connect.Fields) (connect.Account, error) {
	token := strings.TrimSpace(fields[FieldToken])
	if !strings.HasPrefix(token, "xoxp-") {
		return connect.Account{}, connect.Refused("Paste the User OAuth Token (xoxp-…)")
	}
	id, err := c.whoami(ctx, token)
	if err != nil {
		return connect.Account{}, err
	}
	var probe struct{}
	q := url.Values{"types": {conversations}, "exclude_archived": {"true"}, "limit": {"1"}}
	if err := c.call(ctx, token, "users.conversations", q, &probe); err != nil {
		return connect.Account{}, refusal(err)
	}
	return connect.Account{ID: id.TeamID + ":" + id.UserID, Name: id.User + " (" + id.Team + ")"}, nil
}
