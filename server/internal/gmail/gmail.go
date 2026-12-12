// Package gmail connects a Google account with read-only access and fetches new mail for ingest.
package gmail

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const Scope = "https://www.googleapis.com/auth/gmail.readonly"

var ErrBadState = errors.New("gmail: unknown or expired sign-in attempt")

type pending struct {
	source   int64
	verifier string
	expires  time.Time
}

// OAuth runs Google's authorization code flow with PKCE. The state is random, single use and expires after
// ten minutes; it is what protects the callback, since the session cookie is not sent on the way back from Google.
type OAuth struct {
	conf    *oauth2.Config
	now     func() time.Time
	mu      sync.Mutex
	pending map[string]pending
}

func NewOAuth(clientID, clientSecret, redirectURL string, now func() time.Time) *OAuth {
	return &OAuth{
		conf:    &oauth2.Config{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL, Scopes: []string{Scope}, Endpoint: google.Endpoint},
		now:     now,
		pending: map[string]pending{},
	}
}

func randomState() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (o *OAuth) Begin(sourceID int64) string {
	state, verifier := randomState(), oauth2.GenerateVerifier()
	o.mu.Lock()
	defer o.mu.Unlock()
	for k, p := range o.pending {
		if o.now().After(p.expires) {
			delete(o.pending, k)
		}
	}
	o.pending[state] = pending{source: sourceID, verifier: verifier, expires: o.now().Add(10 * time.Minute)}
	return o.conf.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier))
}

func (o *OAuth) Finish(ctx context.Context, state, code string) (int64, *oauth2.Token, error) {
	o.mu.Lock()
	p, ok := o.pending[state]
	delete(o.pending, state)
	o.mu.Unlock()
	if !ok || o.now().After(p.expires) {
		return 0, nil, ErrBadState
	}
	tok, err := o.conf.Exchange(ctx, code, oauth2.VerifierOption(p.verifier))
	if err != nil {
		return 0, nil, fmt.Errorf("gmail: exchange: %w", err)
	}
	return p.source, tok, nil
}

// HTTPClient returns a client that refreshes the token as needed and reports the token it ended up with.
func (o *OAuth) HTTPClient(ctx context.Context, tok *oauth2.Token) (*http.Client, oauth2.TokenSource) {
	src := oauth2.ReuseTokenSource(tok, o.conf.TokenSource(ctx, tok))
	return oauth2.NewClient(ctx, src), src
}

type Client struct {
	HTTP *http.Client
	Base string
}

const API = "https://gmail.googleapis.com/gmail/v1/users/me"

func (c Client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := c.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("gmail answered %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func (c Client) Profile(ctx context.Context) (string, error) {
	var p struct {
		EmailAddress string `json:"emailAddress"`
	}
	err := c.get(ctx, "/profile", nil, &p)
	return p.EmailAddress, err
}

type part struct {
	MimeType string `json:"mimeType"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Data string `json:"data"`
	} `json:"body"`
	Parts []part `json:"parts"`
}

type message struct {
	ID           string `json:"id"`
	InternalDate string `json:"internalDate"`
	Snippet      string `json:"snippet"`
	Payload      part   `json:"payload"`
}

func plainText(p part) string {
	if p.MimeType == "text/plain" && p.Body.Data != "" {
		raw, err := base64.URLEncoding.DecodeString(p.Body.Data)
		if err != nil {
			raw, _ = base64.RawURLEncoding.DecodeString(p.Body.Data)
		}
		return strings.TrimSpace(string(raw))
	}
	for _, child := range p.Parts {
		if text := plainText(child); text != "" {
			return text
		}
	}
	return ""
}

func header(p part, name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

func author(from string) string {
	if a, err := mail.ParseAddress(from); err == nil {
		if a.Name != "" {
			return a.Name
		}
		return a.Address
	}
	return from
}

const maxPerRun = 100

// Fetch returns mail received after `since`, oldest first, skipping sent mail, spam, trash and chats.
func (c Client) Fetch(ctx context.Context, account string, since time.Time) ([]ingest.Message, time.Time, error) {
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	q := url.Values{"q": {fmt.Sprintf("after:%d -in:sent -in:spam -in:trash -in:chats", since.Unix())}, "maxResults": {strconv.Itoa(maxPerRun)}}
	if err := c.get(ctx, "/messages", q, &list); err != nil {
		return nil, since, err
	}
	newest := since
	out := []ingest.Message{}
	for _, item := range list.Messages {
		var m message
		if err := c.get(ctx, "/messages/"+url.PathEscape(item.ID), url.Values{"format": {"full"}}, &m); err != nil {
			return nil, since, err
		}
		ms, _ := strconv.ParseInt(m.InternalDate, 10, 64)
		at := time.UnixMilli(ms)
		if !at.After(since) {
			continue
		}
		body := plainText(m.Payload)
		if body == "" {
			body = m.Snippet
		}
		out = append(out, ingest.Message{
			ExternalID: m.ID,
			Author:     author(header(m.Payload, "From")),
			Subject:    header(m.Payload, "Subject"),
			Body:       body,
			Link:       "https://mail.google.com/mail/u/" + account + "/#all/" + m.ID,
			SentAt:     at.UTC(),
			Kind:       tasks.ContextEmail,
			ChatKind:   sources.ChatPerson,
		})
		if at.After(newest) {
			newest = at
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SentAt.Before(out[j].SentAt) })
	return out, newest, nil
}
