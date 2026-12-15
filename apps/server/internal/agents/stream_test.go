package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheReplyIsReadAsItIsWritten(t *testing.T) {
	doc := `{"reads": [], "reply": "Hola \"Ana\",\nlínea ✓ é fin", "actions": [{"tool": "x", "args": {"reply": "no"}, "summary": "s"}]}`
	for _, size := range []int{1, 2, 3, 7, len(doc)} {
		var got strings.Builder
		r := replyReader{}
		for i := 0; i < len(doc); i += size {
			got.WriteString(r.feed(doc[i:min(i+size, len(doc))]))
		}
		if want := "Hola \"Ana\",\nlínea ✓ é fin"; got.String() != want {
			t.Fatalf("chunks of %d: %q", size, got.String())
		}
	}
}

func TestTheOpenAIClientStreamsTheReply(t *testing.T) {
	doc := `{"reply": "Te propongo moverla.", "reads": [], "actions": []}`
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < len(doc); i += 5 {
			chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": doc[i:min(i+5, len(doc))]}}}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	var streamed strings.Builder
	reply, err := OpenAI{BaseURL: srv.URL, Model: "m", Key: "k", HTTP: srv.Client()}.ChatStream(context.Background(), chatSample, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got["stream"] != true || reply.Reply != "Te propongo moverla." || streamed.String() != "Te propongo moverla." {
		t.Fatalf("stream %v reply %+v streamed %q", got["stream"], reply, streamed.String())
	}
}

func TestTheClaudeClientStreamsTheReply(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"delta","text":"{\"reply\": \"Lis"}`)
		fmt.Fprintln(w, `{"type":"delta","text":"to\", \"reads\": [], \"actions\": []}"}`)
		fmt.Fprintln(w, `{"type":"result","output":{"reply":"Listo","reads":[],"actions":[]},"cost_usd":0}`)
	}))
	defer srv.Close()
	var streamed strings.Builder
	reply, err := ClaudeCode{BaseURL: srv.URL, Key: "k", HTTP: srv.Client()}.ChatStream(context.Background(), chatSample, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatal(err)
	}
	if got["stream"] != true || reply.Reply != "Listo" || streamed.String() != "Listo" {
		t.Fatalf("stream %v reply %+v streamed %q", got["stream"], reply, streamed.String())
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"type":"error","error":"Claude Code failed: error_during_execution"}`)
	}))
	defer failing.Close()
	if _, err := (ClaudeCode{BaseURL: failing.URL, Key: "k", HTTP: failing.Client()}).ChatStream(context.Background(), chatSample, func(string) {}); err == nil || !strings.Contains(err.Error(), "error_during_execution") {
		t.Fatalf("error %v", err)
	}
}
