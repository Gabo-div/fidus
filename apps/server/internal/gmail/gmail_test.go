package gmail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func fakeGoogle(t *testing.T) (*httptest.Server, *url.Values) {
	var got url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "refresh_token": "rt", "token_type": "Bearer", "expires_in": 3600})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &got
}

func newOAuth(srv *httptest.Server, now func() time.Time) *OAuth {
	o := NewOAuth("client-id", "client-secret", "https://fidus.example/api/oauth/google/callback", now,
		func(context.Context, string) bool { return true })
	o.conf.Endpoint = oauth2.Endpoint{AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token"}
	return o
}

func TestBeginAsksForOfflineReadOnlyAccessWithPKCE(t *testing.T) {
	srv, _ := fakeGoogle(t)
	o := newOAuth(srv, time.Now)
	raw := o.Begin(7, "session")
	u, _ := url.Parse(raw)
	q := u.Query()
	if q.Get("scope") != "https://www.googleapis.com/auth/gmail.readonly" || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Fatalf("query %v", q)
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || len(q.Get("state")) < 32 {
		t.Fatalf("pkce/state %v", q)
	}
	if q.Get("redirect_uri") != "https://fidus.example/api/oauth/google/callback" {
		t.Fatalf("redirect %q", q.Get("redirect_uri"))
	}
}

func TestFinishExchangesOnceAndChecksTheState(t *testing.T) {
	srv, form := fakeGoogle(t)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	o := newOAuth(srv, func() time.Time { return now })
	state := mustState(t, o.Begin(7, "session"))

	id, tok, err := o.Finish(context.Background(), state, "the-code")
	if err != nil || id != 7 || tok.RefreshToken != "rt" {
		t.Fatalf("id %d tok %+v err %v", id, tok, err)
	}
	if form.Get("code") != "the-code" || form.Get("code_verifier") == "" {
		t.Fatalf("token request %v", *form)
	}
	if _, _, err := o.Finish(context.Background(), state, "the-code"); !errors.Is(err, ErrBadState) {
		t.Fatalf("a state works once: %v", err)
	}
	if _, _, err := o.Finish(context.Background(), "forged", "x"); !errors.Is(err, ErrBadState) {
		t.Fatalf("unknown state: %v", err)
	}
	late := mustState(t, o.Begin(8, "session"))
	now = now.Add(11 * time.Minute)
	if _, _, err := o.Finish(context.Background(), late, "x"); !errors.Is(err, ErrBadState) {
		t.Fatalf("expired state: %v", err)
	}
}

func mustState(t *testing.T, raw string) string {
	t.Helper()
	u, _ := url.Parse(raw)
	return u.Query().Get("state")
}

func b64(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }

func fakeGmail(t *testing.T, listQuery *string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/gmail/v1/users/me/profile", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"emailAddress": "owner@example.com"})
	})
	mux.HandleFunc("/gmail/v1/users/me/messages", func(w http.ResponseWriter, r *http.Request) {
		*listQuery = r.URL.Query().Get("q")
		json.NewEncoder(w).Encode(map[string]any{"messages": []any{map[string]any{"id": "m2"}, map[string]any{"id": "m1"}, map[string]any{"id": "old"}}})
	})
	mux.HandleFunc("/gmail/v1/users/me/messages/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")
		msgs := map[string]any{
			"m1": map[string]any{"id": "m1", "internalDate": "1765454400000", "snippet": "snip one",
				"payload": map[string]any{"mimeType": "multipart/alternative", "headers": []any{
					map[string]any{"name": "From", "value": "Laura Pérez <laura@example.com>"}, map[string]any{"name": "Subject", "value": "Q1 budget"}},
					"parts": []any{
						map[string]any{"mimeType": "text/html", "body": map[string]any{"data": b64("<p>html</p>")}},
						map[string]any{"mimeType": "text/plain", "body": map[string]any{"data": b64("We need comments before Friday.")}},
					}}},
			"m2": map[string]any{"id": "m2", "internalDate": "1765458000000", "snippet": "only a snippet",
				"payload": map[string]any{"mimeType": "text/html", "headers": []any{map[string]any{"name": "From", "value": "news@example.com"}, map[string]any{"name": "Subject", "value": "News"}},
					"body": map[string]any{"data": b64("<b>hi</b>")}}},
			"old": map[string]any{"id": "old", "internalDate": "1000", "payload": map[string]any{"headers": []any{}}},
		}
		json.NewEncoder(w).Encode(msgs[id])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchReadsNewMailOldestFirst(t *testing.T) {
	var q string
	srv := fakeGmail(t, &q)
	c := Client{HTTP: srv.Client(), Base: srv.URL + "/gmail/v1/users/me"}
	ctx := context.Background()
	if email, err := c.Profile(ctx); err != nil || email != "owner@example.com" {
		t.Fatalf("profile %q %v", email, err)
	}
	since := time.UnixMilli(1765450000000)
	msgs, newest, err := c.Fetch(ctx, "owner@example.com", since)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "after:1765450000") || !strings.Contains(q, "{in:sent in:inbox} -category:promotions -category:social") || !strings.Contains(q, "-in:spam") {
		t.Fatalf("query %q", q)
	}
	if len(msgs) != 2 || msgs[0].ExternalID != "m1" || msgs[1].ExternalID != "m2" {
		t.Fatalf("messages %+v", msgs)
	}
	m := msgs[0]
	if m.Author != "Laura Pérez" || m.Subject != "Q1 budget" || m.Body != "We need comments before Friday." || m.Link != "https://mail.google.com/mail/u/owner@example.com/#all/m1" || m.Kind != "email" {
		t.Fatalf("message %+v", m)
	}
	if msgs[1].Body != "only a snippet" || !newest.Equal(time.UnixMilli(1765458000000)) {
		t.Fatalf("fallback %+v newest %v", msgs[1], newest)
	}
}
