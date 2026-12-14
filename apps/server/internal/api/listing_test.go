package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

type slowLister struct {
	fakeConnector
	started  chan struct{}
	release  chan struct{}
	canceled chan bool
}

func (f *slowLister) Chats(ctx context.Context, _ connect.Fields) ([]sources.Chat, error) {
	f.started <- struct{}{}
	<-f.release
	f.canceled <- ctx.Err() != nil
	return []sources.Chat{{Ref: "octo/api", Name: "octo/api", Kind: sources.ChatGroup}}, nil
}

func TestOpeningTheChatListDoesNotWaitForTheService(t *testing.T) {
	fake := &slowLister{started: make(chan struct{}, 1), release: make(chan struct{}), canceled: make(chan bool, 1)}
	h := newHarnessWith(t, func(d *Deps) { d.Connectors = map[sources.Kind]connect.Connector{sources.KindGitHub: fake} })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "GitHub", "kind": "github"}))
	h.do("POST", "/api/sources/"+itoa(src.ID)+"/connect", map[string]any{"fields": map[string]string{"token": "ghp_secret"}})
	path := "/api/sources/" + itoa(src.ID) + "/chats"

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest("GET", path, nil).WithContext(ctx)
		req.RemoteAddr = "100.64.0.2:5555"
		req.AddCookie(h.cookie)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		done <- rec
	}()
	var rec *httptest.ResponseRecorder
	select {
	case rec = <-done:
	case <-time.After(2 * time.Second):
		close(fake.release)
		<-done
		cancel()
		t.Fatal("the chat list waited for the service")
	}
	cancel()
	if got := decode[ChatList](t, rec); rec.Code != http.StatusOK || len(got.Chats) != 0 {
		t.Fatalf("%d %+v, want the chats already stored", rec.Code, got)
	}
	<-fake.started
	close(fake.release)
	if <-fake.canceled {
		t.Fatal("the listing ran under the request's context, which ended with the response")
	}

	eventually(t, "the listing never reached the store", func() bool {
		got := decode[ChatList](t, h.do("GET", path, nil))
		return len(got.Chats) == 1 && got.Chats[0].Ref == "octo/api"
	})
}
