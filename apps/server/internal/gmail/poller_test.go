package gmail

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestPollerRefreshesAnExpiredTokenAndResumesFromTheCursor(t *testing.T) {
	var q string
	api := fakeGmail(t, &q)
	tokens, form := fakeGoogle(t)
	now := time.UnixMilli(1765460000000)
	o := newOAuth(tokens, func() time.Time { return now })
	p := Poller{OAuth: o, API: api.URL + "/gmail/v1/users/me", Now: func() time.Time { return now }}

	expired, _ := json.Marshal(&oauth2.Token{AccessToken: "old", RefreshToken: "rt", TokenType: "Bearer", Expiry: now.Add(-time.Hour)})
	src := sources.Source{ID: 1, Account: "owner@example.com"}
	batch, err := p.Poll(context.Background(), src, expired, "")
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("grant_type") != "refresh_token" || batch.Credentials == nil {
		t.Fatalf("the token is refreshed and handed back: %v %s", *form, batch.Credentials)
	}
	if !strings.Contains(q, "after:1765373600") {
		t.Fatalf("the first run reads the last 24 hours: %q", q)
	}
	if len(batch.Messages) != 2 || batch.Cursor != "1765458000000" {
		t.Fatalf("batch %d cursor %q", len(batch.Messages), batch.Cursor)
	}

	fresh, _ := json.Marshal(&oauth2.Token{AccessToken: "at", RefreshToken: "rt", TokenType: "Bearer", Expiry: now.Add(time.Hour)})
	batch, err = p.Poll(context.Background(), src, fresh, "1765458000000")
	if err != nil || batch.Credentials != nil || !strings.Contains(q, "after:1765458000") {
		t.Fatalf("resume: creds %s q %q err %v", batch.Credentials, q, err)
	}
}

func TestPollerRejectsBrokenCredentials(t *testing.T) {
	p := Poller{OAuth: NewOAuth("a", "b", "c", time.Now, nil), API: "http://127.0.0.1:1", Now: time.Now}
	if _, err := p.Poll(context.Background(), sources.Source{}, []byte("not json"), ""); err == nil {
		t.Fatal("broken credentials are an error")
	}
}
