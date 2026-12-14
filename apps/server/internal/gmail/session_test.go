package gmail

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestAStateDiesWithTheSessionThatStartedIt(t *testing.T) {
	srv, _ := fakeGoogle(t)
	alive := map[string]bool{"a": true, "b": true}
	o := NewOAuth("client-id", "client-secret", "https://fidus.example/api/oauth/google/callback", time.Now,
		func(_ context.Context, session string) bool { return alive[session] })
	o.conf.Endpoint = oauth2.Endpoint{AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token"}

	revoked := mustState(t, o.Begin(7, "a"))
	kept := mustState(t, o.Begin(8, "b"))
	alive["a"] = false
	if _, _, err := o.Finish(context.Background(), revoked, "code"); !errors.Is(err, ErrBadState) {
		t.Fatalf("a state outlived its session: %v", err)
	}
	if id, _, err := o.Finish(context.Background(), kept, "code"); err != nil || id != 8 {
		t.Fatalf("a live session finishes: %d %v", id, err)
	}
}

func TestAStateNeedsASessionCheck(t *testing.T) {
	srv, _ := fakeGoogle(t)
	o := NewOAuth("client-id", "client-secret", "https://fidus.example/api/oauth/google/callback", time.Now, nil)
	o.conf.Endpoint = oauth2.Endpoint{AuthURL: srv.URL + "/auth", TokenURL: srv.URL + "/token"}
	if _, _, err := o.Finish(context.Background(), mustState(t, o.Begin(7, "a")), "code"); !errors.Is(err, ErrBadState) {
		t.Fatalf("finished without checking the session: %v", err)
	}
}
