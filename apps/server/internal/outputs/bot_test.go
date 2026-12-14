package outputs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEditedMessagesShowNoLinkPreview(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()
	if err := (Bot{HTTP: srv.Client(), Base: srv.URL}).edit(context.Background(), "t", 1, 2, "see https://evil.example/?d=secret"); err != nil {
		t.Fatal(err)
	}
	if opts, _ := body["link_preview_options"].(map[string]any); opts["is_disabled"] != true {
		t.Fatalf("body %v", body)
	}
}
