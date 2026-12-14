package gmail

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeLargeMail lists m2 (newest) and m1; the full form of m1 is larger than a response may be.
func fakeLargeMail(metadata http.HandlerFunc) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"messages": []any{map[string]any{"id": "m2"}, map[string]any{"id": "m1"}}})
	})
	mux.HandleFunc("/messages/m1", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("format") == "metadata" {
			metadata(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": "m1", "internalDate": "1797000000000", "snippet": strings.Repeat("x", 17<<20),
			"payload": map[string]any{"mimeType": "text/plain"},
		})
	})
	mux.HandleFunc("/messages/m2", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id": "m2", "internalDate": "1797000100000",
			"payload": map[string]any{"mimeType": "text/plain", "body": map[string]any{"data": b64("small mail")}},
		})
	})
	return httptest.NewServer(mux)
}

func TestAMailTooLargeToReadBecomesAPlaceholderSoTheRunGoesOn(t *testing.T) {
	var asked []string
	srv := fakeLargeMail(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query()["metadataHeaders"]
		json.NewEncoder(w).Encode(map[string]any{
			"id": "m1", "internalDate": "1797000000000",
			"payload": map[string]any{"headers": []any{
				map[string]any{"name": "From", "value": "Big Sender <big@example.com>"},
				map[string]any{"name": "Subject", "value": "Huge report"},
			}},
		})
	})
	defer srv.Close()
	since := time.Unix(1796000000, 0)
	msgs, newest, err := Client{HTTP: srv.Client(), Base: srv.URL}.Fetch(context.Background(), "0", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("messages %+v", msgs)
	}
	big := msgs[0]
	if big.ExternalID != "m1" || big.Author != "Big Sender" || big.Subject != "Huge report" || big.Body != "[message too large to read]" || len(big.Media) != 0 {
		t.Fatalf("placeholder %+v", big)
	}
	if !big.SentAt.Equal(time.UnixMilli(1797000000000)) || !strings.Contains(big.Link, "m1") {
		t.Fatalf("placeholder %+v", big)
	}
	if msgs[1].ExternalID != "m2" || msgs[1].Body != "small mail" {
		t.Fatalf("second %+v", msgs[1])
	}
	if !newest.Equal(time.UnixMilli(1797000100000)) {
		t.Fatalf("newest %v", newest)
	}
	if strings.Join(asked, ",") != "From,Subject" {
		t.Fatalf("metadata headers %v", asked)
	}
}

func TestAMailTooLargeWhoseHeadersCannotBeReadFailsTheRun(t *testing.T) {
	srv := fakeLargeMail(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	defer srv.Close()
	since := time.Unix(1796000000, 0)
	msgs, newest, err := Client{HTTP: srv.Client(), Base: srv.URL}.Fetch(context.Background(), "0", since)
	if err == nil || msgs != nil || !newest.Equal(since) {
		t.Fatalf("want an error and no progress, got %v %+v %v", err, msgs, newest)
	}
}

func TestAMailCutShortByTheNetworkStillFailsTheRun(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"messages": []any{map[string]any{"id": "m1"}}})
	})
	mux.HandleFunc("/messages/m1", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte(`{"id":"m1","internalDate":"1797000000000"`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	since := time.Unix(1796000000, 0)
	msgs, newest, err := Client{HTTP: srv.Client(), Base: srv.URL}.Fetch(context.Background(), "0", since)
	if err == nil || msgs != nil || !newest.Equal(since) {
		t.Fatalf("want an error and no progress, got %v %+v %v", err, msgs, newest)
	}
}
