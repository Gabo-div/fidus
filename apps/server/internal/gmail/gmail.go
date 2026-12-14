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
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const Scope = "https://www.googleapis.com/auth/gmail.readonly"

var ErrBadState = errors.New("gmail: unknown or expired sign-in attempt")

type pending struct {
	source   int64
	session  string
	verifier string
	expires  time.Time
}

// SessionCheck reports whether the session that started a sign-in is still signed in.
type SessionCheck func(ctx context.Context, session string) bool

// OAuth runs Google's authorization code flow with PKCE. The state is random, single use and expires after
// ten minutes; it is what protects the callback, since the session cookie is not sent on the way back from Google.
// Each state belongs to the session that started it and dies with it.
type OAuth struct {
	conf    *oauth2.Config
	now     func() time.Time
	active  SessionCheck
	mu      sync.Mutex
	pending map[string]pending
}

func NewOAuth(clientID, clientSecret, redirectURL string, now func() time.Time, active SessionCheck) *OAuth {
	return &OAuth{
		conf:    &oauth2.Config{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL, Scopes: []string{Scope}, Endpoint: google.Endpoint},
		now:     now,
		active:  active,
		pending: map[string]pending{},
	}
}

func randomState() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (o *OAuth) Begin(sourceID int64, session string) string {
	state, verifier := randomState(), oauth2.GenerateVerifier()
	o.mu.Lock()
	defer o.mu.Unlock()
	for k, p := range o.pending {
		if o.now().After(p.expires) {
			delete(o.pending, k)
		}
	}
	o.pending[state] = pending{source: sourceID, session: session, verifier: verifier, expires: o.now().Add(10 * time.Minute)}
	return o.conf.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier))
}

func (o *OAuth) Finish(ctx context.Context, state, code string) (int64, *oauth2.Token, error) {
	o.mu.Lock()
	p, ok := o.pending[state]
	delete(o.pending, state)
	o.mu.Unlock()
	if !ok || o.now().After(p.expires) || o.active == nil || !o.active(ctx, p.session) {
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
	// Now bounds the window while catching up on a large backlog; nil means time.Now.
	Now func() time.Time
}

const API = "https://gmail.googleapis.com/gmail/v1/users/me"

const maxResponse = 16 << 20

var errTooLarge = errors.New("gmail: response too large")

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
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("gmail answered %d", resp.StatusCode)
	}
	if len(body) > maxResponse {
		return errTooLarge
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
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Data         string `json:"data"`
		AttachmentID string `json:"attachmentId"`
		Size         int    `json:"size"`
	} `json:"body"`
	Parts []part `json:"parts"`
}

func decodeData(data string) ([]byte, error) {
	raw, err := base64.URLEncoding.DecodeString(data)
	if err != nil {
		raw, err = base64.RawURLEncoding.DecodeString(data)
	}
	return raw, err
}

// attachments lists the pictures and PDFs within the size limits, in the order they appear.
func attachments(p part) []part {
	var out []part
	if p.Filename != "" && p.Body.AttachmentID != "" {
		switch {
		case strings.HasPrefix(p.MimeType, "image/") && p.Body.Size <= media.MaxImageBytes,
			p.MimeType == "application/pdf" && p.Body.Size <= media.MaxDocumentBytes:
			out = append(out, p)
		}
	}
	for _, child := range p.Parts {
		out = append(out, attachments(child)...)
	}
	return out
}

func (c Client) attachment(ctx context.Context, id string, p part) (media.File, error) {
	var att struct {
		Data string `json:"data"`
	}
	if err := c.get(ctx, "/messages/"+url.PathEscape(id)+"/attachments/"+url.PathEscape(p.Body.AttachmentID), nil, &att); err != nil {
		return media.File{}, err
	}
	data, err := decodeData(att.Data)
	if err != nil {
		return media.File{}, err
	}
	kind := media.Image
	if p.MimeType == "application/pdf" {
		kind = media.Document
	}
	return media.File{Kind: kind, MIME: p.MimeType, Name: p.Filename, Data: data}, nil
}

type message struct {
	ID           string   `json:"id"`
	LabelIDs     []string `json:"labelIds"`
	InternalDate string   `json:"internalDate"`
	Snippet      string   `json:"snippet"`
	Payload      part     `json:"payload"`
}

func plainText(p part) string {
	if p.MimeType == "text/plain" && p.Body.Data != "" && p.Filename == "" {
		raw, _ := decodeData(p.Body.Data)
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

var (
	maxPerRun = 100
	// maxScan bounds how many message ids one listing collects; a larger backlog is narrowed by date first.
	maxScan = 5000
)

// list returns the ids after since and before end (zero end means no bound), newest first, and whether more were left.
func (c Client) list(ctx context.Context, since, end time.Time) ([]string, bool, error) {
	query := fmt.Sprintf("after:%d", since.Unix())
	if !end.IsZero() {
		query += fmt.Sprintf(" before:%d", end.Unix())
	}
	query += " {in:sent in:inbox} -category:promotions -category:social -in:spam -in:trash -in:chats"
	var ids []string
	token := ""
	for {
		var list struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
			NextPageToken string `json:"nextPageToken"`
		}
		q := url.Values{"q": {query}, "maxResults": {"500"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		if err := c.get(ctx, "/messages", q, &list); err != nil {
			return nil, false, err
		}
		for _, m := range list.Messages {
			ids = append(ids, m.ID)
		}
		if token = list.NextPageToken; token == "" {
			return ids, false, nil
		}
		if len(ids) >= maxScan {
			return ids, true, nil
		}
	}
}

// Fetch reads mail after since from the inbox (without Promotions and Social) and Sent, oldest first and at most
// maxPerRun per call, so a backlog is caught up over several runs without gaps. Sent mail is the owner's.
func (c Client) Fetch(ctx context.Context, account string, since time.Time) ([]ingest.Message, time.Time, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	var end time.Time
	ids, more, err := c.list(ctx, since, end)
	// Too many to list at once: halve the window until its oldest part fits, so nothing older is skipped.
	for err == nil && more {
		if end.IsZero() {
			end = now()
		}
		end = since.Add(end.Sub(since) / 2)
		if end.Sub(since) < time.Second {
			break
		}
		ids, more, err = c.list(ctx, since, end)
		if err == nil && len(ids) == 0 {
			// Nothing in this window: everything up to its end has been read.
			return []ingest.Message{}, end.Add(-time.Second), nil
		}
	}
	if err != nil {
		return nil, since, err
	}
	// The list is newest first; the oldest are at the end.
	if len(ids) > maxPerRun {
		ids = ids[len(ids)-maxPerRun:]
	}
	newest := since
	out := []ingest.Message{}
	budget := int64(media.MaxFetchBytes)
	for _, id := range ids {
		var m message
		tooLarge := false
		if err := c.get(ctx, "/messages/"+url.PathEscape(id), url.Values{"format": {"full"}}, &m); err != nil {
			if !errors.Is(err, errTooLarge) {
				return nil, since, err
			}
			// A mail that can never be read in full must not stop the source; its headers stand in for it.
			slog.Warn("gmail: message too large to read", "id", id)
			m, tooLarge = message{}, true
			q := url.Values{"format": {"metadata"}, "metadataHeaders": {"From", "Subject"}}
			if err := c.get(ctx, "/messages/"+url.PathEscape(id), q, &m); err != nil {
				return nil, since, err
			}
			m.ID = id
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
		if tooLarge {
			body = "[message too large to read]"
		}
		msg := ingest.Message{
			ExternalID: m.ID,
			Author:     author(header(m.Payload, "From")),
			Subject:    header(m.Payload, "Subject"),
			Body:       body,
			Link:       "https://mail.google.com/mail/u/" + account + "/#all/" + m.ID,
			SentAt:     at.UTC(),
			Kind:       tasks.ContextEmail,
			ChatKind:   sources.ChatPerson,
		}
		if slices.Contains(m.LabelIDs, "SENT") {
			msg.FromOwner, msg.Author = true, "Me"
		}
		// One attachment that cannot be fetched must not hold back the rest of the mail.
		parts, skipped := attachments(m.Payload), 0
		if len(parts) > media.MaxPerMessage {
			parts, skipped = parts[:media.MaxPerMessage], len(parts)-media.MaxPerMessage
		}
		for i, p := range parts {
			if budget -= int64(p.Body.Size); budget < 0 {
				skipped += len(parts) - i
				break
			}
			f, err := c.attachment(ctx, m.ID, p)
			if err != nil {
				slog.Warn("gmail: attachment not read", "err", err)
				continue
			}
			msg.Media = append(msg.Media, f)
		}
		if skipped > 0 {
			msg.Body = strings.TrimSpace(msg.Body + "\n" + media.NotRead(skipped))
		}
		out = append(out, msg)
		if at.After(newest) {
			newest = at
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SentAt.Before(out[j].SentAt) })
	return out, newest, nil
}
