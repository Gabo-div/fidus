package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestWithKeyReadsTheProviderAndItsKeyTogether(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	p, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m", APIKey: "key-a", Areas: []string{"work"}})
	got, key, err := s.WithKey(ctx, p.ID)
	if err != nil || got.BaseURL != "https://a.example/v1" || key != "key-a" || len(got.Areas) != 1 {
		t.Fatalf("provider %+v key %q err %v", got, key, err)
	}
	if _, _, err := s.WithKey(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func TestACheckNeverSendsAKeyToAnotherAddress(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	var wrong atomic.Int64
	server := func(key string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer "+key {
				wrong.Add(1)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	a, b := server("key-a"), server("key-b")
	addresses := []string{a.URL, b.URL}
	keyOf := map[string]string{a.URL: "key-a", b.URL: "key-b"}
	p, _ := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: a.URL, Model: "m", APIKey: "key-a"})
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			url := addresses[i%2]
			key := keyOf[url]
			if _, err := s.Update(ctx, p.ID, Patch{BaseURL: &url, APIKey: &key}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	checker := NewChecker(s, http.DefaultClient)
	for i := 0; i < 200; i++ {
		if _, err := checker.Check(ctx, p.ID); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	<-done
	if n := wrong.Load(); n > 0 {
		t.Fatalf("a key reached another address %d times", n)
	}
}
