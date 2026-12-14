package ingest

import (
	"bytes"
	"context"
	"strconv"
	"sync"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestTheClientAlwaysGetsTheKeyOfItsOwnAddress(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, secretbox.KeySize))
	prov := providers.NewStore(w.db, box, w.clock.Now)
	addresses := []string{"https://a.example/v1", "https://b.example/v1"}
	keyOf := map[string]string{addresses[0]: "key-a", addresses[1]: "key-b"}
	id := *w.src.ProviderID
	pointAt := func(url string) error {
		key := keyOf[url]
		_, err := prov.Update(ctx, id, providers.Patch{BaseURL: &url, APIKey: &key})
		return err
	}
	if err := pointAt(addresses[0]); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wrong []string
	w.p.client = func(p providers.Provider, key string) agents.Client {
		if keyOf[p.BaseURL] != key {
			mu.Lock()
			wrong = append(wrong, p.BaseURL+" with "+key)
			mu.Unlock()
		}
		return w.agent
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if err := pointAt(addresses[i%2]); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for i := 0; i < 300; i++ {
		if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("m"+strconv.Itoa(i), "laura", "hola")}); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	<-done
	if len(wrong) > 0 {
		t.Fatalf("a client got the key of another address: %d times, e.g. %s", len(wrong), wrong[0])
	}
}
