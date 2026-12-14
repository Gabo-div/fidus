package ingest

import (
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type seeingAgent struct{ *fakeAgent }

func (seeingAgent) Describe(context.Context, []byte, string) (string, error) {
	return "Flyer: exam Friday 9:00", nil
}

type fixedTranscriber string

func (f fixedTranscriber) Transcribe(context.Context, []byte, string) (string, error) {
	return string(f), nil
}

func TestMediaBecomesTextBeforeTheAgentReadsIt(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.p.client = func(_ providers.Provider, _ string) agents.Client { return seeingAgent{w.agent} }
	w.p.WithMedia(media.Reader{Transcriber: fixedTranscriber("llego a las 5")})
	photo := msg("a", "laura", "")
	photo.Media = []media.File{{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")}}
	voice := msg("b", "laura", "escucha")
	voice.Media = []media.File{{Kind: media.Voice, MIME: "audio/ogg", Data: []byte("ogg")}}
	w.agent.answer = agents.Proposal{Tasks: []agents.Task{{Title: "Study for the exam", Evidence: []int{0}}}}
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{photo, voice})
	if err != nil {
		t.Fatal(err)
	}
	if res.New != 2 {
		t.Fatalf("a message with only a picture is still read: %+v", res)
	}
	got := w.agent.requests[0].Messages
	if got[0].Body != "[image: Flyer: exam Friday 9:00]" || got[1].Body != "escucha\n[voice note transcript: llego a las 5]" {
		t.Fatalf("bodies %q %q", got[0].Body, got[1].Body)
	}
	list, _ := w.tasks.List(ctx, tasks.Filter{})
	_, items, _ := w.tasks.Detail(ctx, list[0].ID)
	if !strings.Contains(items[0].Body, "Flyer") {
		t.Fatalf("the task keeps the description as context: %+v", items)
	}
}

func TestPicturesAreNotReadWhenTheAgentCannotSee(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	w.p.WithMedia(media.Reader{})
	photo := msg("a", "laura", "mira")
	photo.Media = []media.File{{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")}}
	w.p.Ingest(ctx, w.src.ID, []Message{photo})
	if got := w.agent.requests[0].Messages[0].Body; got != "mira\n[image not read]" {
		t.Fatalf("%q", got)
	}
}

type countingAgent struct {
	*fakeAgent
	calls *int
}

func (c countingAgent) Describe(context.Context, []byte, string) (string, error) {
	*c.calls++
	return "a picture", nil
}

func TestOnlySomePicturesOfOneMessageAreDescribed(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	calls := 0
	w.p.client = func(_ providers.Provider, _ string) agents.Client { return countingAgent{w.agent, &calls} }
	w.p.WithMedia(media.Reader{})
	m := msg("a", "laura", "fotos")
	for i := 0; i < media.MaxPerMessage+3; i++ {
		m.Media = append(m.Media, media.File{Kind: media.Image, MIME: "image/jpeg", Data: []byte("jpg")})
	}
	w.p.Ingest(context.Background(), w.src.ID, []Message{m})
	body := w.agent.requests[0].Messages[0].Body
	if calls != media.MaxPerMessage || !strings.Contains(body, "[3 attachments not read]") {
		t.Fatalf("calls %d body %q", calls, body)
	}
}
