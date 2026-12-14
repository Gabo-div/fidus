package whatsapp

import (
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

func TestDownloadedMediaLargerThanItsLimitIsRejected(t *testing.T) {
	for _, c := range []struct {
		kind  media.Kind
		limit int
	}{
		{media.Image, media.MaxImageBytes},
		{media.Voice, media.MaxVoiceBytes},
		{media.Document, media.MaxDocumentBytes},
	} {
		if !fits(c.kind, make([]byte, c.limit)) {
			t.Errorf("%s at the limit is kept", c.kind)
		}
		if fits(c.kind, make([]byte, c.limit+1)) {
			t.Errorf("%s past the limit, whatever size the sender declared, is rejected", c.kind)
		}
	}
	if fits(media.Kind("video"), []byte("x")) {
		t.Error("an unknown kind is rejected")
	}
}
