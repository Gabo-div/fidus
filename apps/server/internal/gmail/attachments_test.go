package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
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

func TestAttachmentsStopAtTheLimitPerMessageAndPerRun(t *testing.T) {
	const mails = 4
	images := func() []any {
		parts := []any{map[string]any{"mimeType": "text/plain", "body": map[string]any{"data": b64("photos")}}}
		for i := 0; i < media.MaxPerMessage+2; i++ {
			parts = append(parts, map[string]any{"mimeType": "image/png", "filename": "p.png", "body": map[string]any{"attachmentId": "a", "size": media.MaxImageBytes}})
		}
		return parts
	}
	fetched := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		var list []any
		for i := 0; i < mails; i++ {
			list = append(list, map[string]any{"id": "m" + string(rune('1'+i))})
		}
		json.NewEncoder(w).Encode(map[string]any{"messages": list})
	})
	mux.HandleFunc("/messages/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/attachments/") {
			fetched++
			json.NewEncoder(w).Encode(map[string]any{"data": b64("x")})
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/messages/")
		json.NewEncoder(w).Encode(map[string]any{"id": id, "internalDate": "1797000000000", "payload": map[string]any{"mimeType": "multipart/mixed", "parts": images()}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	msgs, _, err := Client{HTTP: srv.Client(), Base: srv.URL}.Fetch(context.Background(), "0", time.Unix(1796000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	first := msgs[slices.IndexFunc(msgs, func(m ingest.Message) bool { return m.ExternalID == "m1" })]
	if len(first.Media) != media.MaxPerMessage || !strings.Contains(first.Body, "[2 attachments not read]") {
		t.Fatalf("first mail: %d media, body %q", len(first.Media), first.Body)
	}
	if want := media.MaxFetchBytes / media.MaxImageBytes; fetched != want {
		t.Fatalf("fetched %d attachments in one run, want %d", fetched, want)
	}
}
