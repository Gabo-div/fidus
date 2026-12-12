package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/media"
)

func TestPicturesAndPDFsAttachedToMailAreFetched(t *testing.T) {
	var fetched []string
	mux := http.NewServeMux()
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"messages": []any{map[string]any{"id": "m1"}}})
	})
	mux.HandleFunc("/messages/m1", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id": "m1", "internalDate": "1797000000000",
			"payload": map[string]any{
				"mimeType": "multipart/mixed",
				"headers":  []any{map[string]any{"name": "From", "value": "Uni <uni@example.edu>"}, map[string]any{"name": "Subject", "value": "Syllabus"}},
				"parts": []any{
					map[string]any{"mimeType": "text/plain", "body": map[string]any{"data": b64("see attached")}},
					map[string]any{"mimeType": "application/pdf", "filename": "syllabus.pdf", "body": map[string]any{"attachmentId": "a1", "size": 1200}},
					map[string]any{"mimeType": "image/png", "filename": "map.png", "body": map[string]any{"attachmentId": "a2", "size": 900}},
					map[string]any{"mimeType": "application/zip", "filename": "all.zip", "body": map[string]any{"attachmentId": "a3", "size": 100}},
					map[string]any{"mimeType": "image/jpeg", "filename": "huge.jpg", "body": map[string]any{"attachmentId": "a4", "size": media.MaxImageBytes + 1}},
				},
			},
		})
	})
	mux.HandleFunc("/messages/m1/attachments/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/messages/m1/attachments/")
		fetched = append(fetched, id)
		json.NewEncoder(w).Encode(map[string]any{"data": b64("bytes of " + id)})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	since := time.Unix(1796000000, 0)
	msgs, _, err := Client{HTTP: srv.Client(), Base: srv.URL}.Fetch(context.Background(), "0", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || len(msgs[0].Media) != 2 {
		t.Fatalf("messages %+v", msgs)
	}
	pdf, png := msgs[0].Media[0], msgs[0].Media[1]
	if pdf.Kind != media.Document || pdf.Name != "syllabus.pdf" || string(pdf.Data) != "bytes of a1" {
		t.Fatalf("pdf %+v", pdf)
	}
	if png.Kind != media.Image || png.MIME != "image/png" || string(png.Data) != "bytes of a2" {
		t.Fatalf("png %+v", png)
	}
	if strings.Join(fetched, ",") != "a1,a2" {
		t.Fatalf("fetched %v", fetched)
	}
}
