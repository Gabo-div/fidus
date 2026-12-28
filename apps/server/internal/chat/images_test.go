package chat

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 64)...)

func TestThePicturesTheOwnerAttachesAreKeptAndShownToTheAgent(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	got, err := w.svc.Send(ctx, c.ID, "What is this receipt for?", Image{Data: pngBytes})
	if err != nil {
		t.Fatal(err)
	}
	owner := got[0]
	if owner.Role != RoleOwner || len(owner.Images) != 1 || owner.Images[0].MIME != "image/png" {
		t.Fatalf("owner message %+v", owner)
	}
	mime, data, err := w.svc.Image(ctx, c.ID, owner.Images[0].ID)
	if err != nil || mime != "image/png" || !bytes.Equal(data, pngBytes) {
		t.Fatalf("image %q %d %v", mime, len(data), err)
	}
	turn := w.agent.requests[0].Turns[0]
	if turn.Text != "What is this receipt for?" || len(turn.Pictures) != 1 || !bytes.Equal(turn.Pictures[0].Data, pngBytes) || turn.Pictures[0].MIME != "image/png" {
		t.Fatalf("turn %+v", turn)
	}

	w.svc.Send(ctx, c.ID, "And the total?")
	if later := w.agent.requests[1].Turns; len(later[0].Pictures) != 1 {
		t.Fatalf("the agent forgot the picture on the next turn: %+v", later[0])
	}
}

func TestAPictureAloneIsAMessage(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	if _, err := w.svc.Send(ctx, c.ID, "  ", Image{Data: pngBytes}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := w.svc.Get(ctx, c.ID); c.Title != "Picture" {
		t.Fatalf("title %q", c.Title)
	}
}

func TestOnlyAFewRealPicturesOfABoundedSizeAreAccepted(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	many := make([]Image, MaxImages+1)
	for i := range many {
		many[i] = Image{Data: pngBytes}
	}
	big := append(append([]byte{}, pngBytes...), make([]byte, MaxImageBytes)...)
	for name, images := range map[string][]Image{
		"not a picture": {{Data: []byte("<svg onload=alert(1)>")}},
		"too many":      many,
		"too big":       {{Data: big}},
	} {
		if _, err := w.svc.Send(ctx, c.ID, "look", images...); !errors.Is(err, ErrImage) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, msgs, _ := w.svc.Get(ctx, c.ID); len(msgs) != 0 || len(w.agent.requests) != 0 {
		t.Fatalf("a refused message was kept or sent: %d %d", len(msgs), len(w.agent.requests))
	}
}

func TestAPictureIsOnlyServedFromItsOwnConversationAndGoesWithIt(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	c, _ := w.svc.Create(ctx, w.work.ID)
	other, _ := w.svc.Create(ctx, w.work.ID)
	got, _ := w.svc.Send(ctx, c.ID, "look", Image{Data: pngBytes})
	id := got[0].Images[0].ID
	if _, _, err := w.svc.Image(ctx, other.ID, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("served from another conversation: %v", err)
	}
	w.svc.Delete(ctx, c.ID)
	var left int
	w.db.QueryRow(`SELECT COUNT(*) FROM chat_images`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d pictures outlived their conversation", left)
	}
}
