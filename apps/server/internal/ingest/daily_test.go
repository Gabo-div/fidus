package ingest

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestEachSourceHasAttachmentsReadOnlyUpToADailyCap(t *testing.T) {
	w := setup(t, sources.KindGmail)
	ctx := context.Background()
	calls := 0
	w.p.client = func(_ providers.Provider, _ string) agents.Client { return countingAgent{w.agent, &calls} }
	w.p.WithMedia(media.Reader{})
	pictures := func(id string, n int) Message {
		m := msg(id, "sender-"+id, "fotos")
		for i := 0; i < n; i++ {
			m.Media = append(m.Media, media.File{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")})
		}
		return m
	}
	lastBody := func() string {
		got := w.agent.requests[len(w.agent.requests)-1].Messages
		return got[len(got)-1].Body
	}

	var full []Message
	for i := 0; i < media.MaxPerDay/media.MaxPerMessage; i++ {
		full = append(full, pictures("full"+strconv.Itoa(i), media.MaxPerMessage))
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, full); err != nil {
		t.Fatal(err)
	}
	if calls != media.MaxPerDay {
		t.Fatalf("calls %d", calls)
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{pictures("over", 2)}); err != nil {
		t.Fatal(err)
	}
	if body := lastBody(); calls != media.MaxPerDay || body != "fotos\n[2 attachments not read]" {
		t.Fatalf("calls %d body %q", calls, body)
	}

	agentID := *w.src.ProviderID
	other, err := w.sources.Create(ctx, sources.New{Name: "Other mail", Kind: sources.KindGmail, Enabled: true, ProviderID: &agentID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.p.Ingest(ctx, other.ID, []Message{pictures("elsewhere", 1)}); err != nil {
		t.Fatal(err)
	}
	if calls != media.MaxPerDay+1 {
		t.Fatalf("another source keeps its own cap: calls %d", calls)
	}

	w.clock.Advance(24 * time.Hour)
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{pictures("tomorrow", 1)}); err != nil {
		t.Fatal(err)
	}
	if body := lastBody(); calls != media.MaxPerDay+2 || body != "fotos\n[image: a picture]" {
		t.Fatalf("the cap starts again the next day: calls %d body %q", calls, body)
	}
}

func TestOneSenderGetsOnlyPartOfTheDailyCap(t *testing.T) {
	w := setup(t, sources.KindGmail)
	ctx := context.Background()
	calls := 0
	w.p.client = func(_ providers.Provider, _ string) agents.Client { return countingAgent{w.agent, &calls} }
	w.p.WithMedia(media.Reader{})
	var batch []Message
	for i := 0; i < media.MaxPerDay/media.MaxPerMessage; i++ {
		m := msg("same"+strconv.Itoa(i), "spammer", "fotos")
		for j := 0; j < media.MaxPerMessage; j++ {
			m.Media = append(m.Media, media.File{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")})
		}
		batch = append(batch, m)
	}
	if _, err := w.p.Ingest(ctx, w.src.ID, batch); err != nil {
		t.Fatal(err)
	}
	if calls != media.MaxPerSenderPerDay {
		t.Fatalf("one sender had %d attachments read", calls)
	}
	friend := msg("friend", "ana", "foto")
	friend.Media = []media.File{{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")}}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{friend}); err != nil {
		t.Fatal(err)
	}
	if calls != media.MaxPerSenderPerDay+1 {
		t.Fatalf("another sender still gets read: calls %d", calls)
	}
}
