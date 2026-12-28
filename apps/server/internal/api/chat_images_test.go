package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
)

func TestTheOwnerAttachesPicturesToAChatMessage(t *testing.T) {
	h, work := chatHarness(t, &chatAgent{})
	c := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	other := decode[chat.Conversation](t, h.do("POST", "/api/chats", map[string]any{"provider_id": work.ID}))
	// Bigger than the body every other route accepts.
	picture := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 3<<19)...)
	rec := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "", "images": []string{base64.StdEncoding.EncodeToString(picture)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	sent := decode[SendChatResponse](t, rec)
	if len(sent.Messages[0].Images) != 1 || sent.Messages[0].Images[0].MIME != "image/png" {
		t.Fatalf("owner message %+v", sent.Messages[0])
	}
	url := "/api/chats/" + itoa(c.ID) + "/images/" + itoa(sent.Messages[0].Images[0].ID)
	rec = h.do("GET", url, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), picture) {
		t.Fatalf("image: %d %q %d bytes", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("an image is served without nosniff")
	}
	if code := h.do("GET", "/api/chats/"+itoa(other.ID)+"/images/"+itoa(sent.Messages[0].Images[0].ID), nil).Code; code != http.StatusNotFound {
		t.Fatalf("served from another conversation: %d", code)
	}

	for name, images := range map[string][]string{
		"not base64":   {"%%%"},
		"not an image": {base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>"))},
	} {
		if code := h.do("POST", "/api/chats/"+itoa(c.ID)+"/messages", map[string]any{"text": "look", "images": images}).Code; code != http.StatusUnprocessableEntity && code != http.StatusBadRequest {
			t.Fatalf("%s: %d", name, code)
		}
	}
	if code := h.do("PATCH", "/api/chats/"+itoa(c.ID), map[string]any{"title": base64.StdEncoding.EncodeToString(picture)}).Code; code != http.StatusRequestEntityTooLarge && code != http.StatusBadRequest {
		t.Fatalf("another route took a big body: %d", code)
	}
}
