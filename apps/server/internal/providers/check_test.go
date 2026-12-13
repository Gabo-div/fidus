package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCheckCallsTheModelListWithTheKey(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "or", Kind: KindOpenAI, BaseURL: srv.URL + "/api/v1/", Model: "m", APIKey: "sk-test"})

	res, err := NewChecker(s, srv.Client()).Check(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Status != 200 || gotPath != "/api/v1/models" || gotAuth != "Bearer sk-test" {
		t.Fatalf("res %+v path %q auth %q", res, gotPath, gotAuth)
	}
}

func TestCheckReportsRejectedKeysAndUnreachableHosts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("claude code is checked on /health, got %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "c", Kind: KindClaudeCode, BaseURL: srv.URL, Model: "haiku"})
	c := NewChecker(s, srv.Client())

	res, err := c.Check(ctx, p.ID)
	if err != nil || res.OK || res.Status != http.StatusUnauthorized {
		t.Fatalf("res %+v err %v", res, err)
	}

	srv.Close()
	res, err = c.Check(ctx, p.ID)
	if err != nil || res.OK || res.Status != 0 || res.Error == "" {
		t.Fatalf("unreachable: %+v err %v", res, err)
	}
	if _, err := c.Check(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestCheckGivesUpAfterTheTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "slow", Kind: KindOpenAI, BaseURL: srv.URL, Model: "m"})
	c := NewChecker(s, srv.Client())
	c.timeout = 50 * time.Millisecond
	start := time.Now()
	res, err := c.Check(ctx, p.ID)
	if err != nil || res.OK || time.Since(start) > 2*time.Second {
		t.Fatalf("res %+v err %v after %v", res, err, time.Since(start))
	}
}

func TestAClaudeAgentWithoutATokenIsNotSignedIn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"logged_in":true}`))
	}))
	defer srv.Close()
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "c", Kind: KindClaudeCode, BaseURL: srv.URL, Model: "haiku"})
	res, err := NewChecker(s, srv.Client()).Check(ctx, p.ID)
	if err != nil || res.OK || res.Status != http.StatusServiceUnavailable {
		t.Fatalf("res %+v err %v", res, err)
	}
}
