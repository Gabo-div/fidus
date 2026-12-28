package agents

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func pic(n int) Picture {
	return Picture{MIME: "image/png", Data: []byte(fmt.Sprintf("\x89PNG %d", n))}
}

func TestThePromptNamesEachPictureAndAttachesOnlyTheNewest(t *testing.T) {
	var turns []ChatTurn
	for i := 1; i <= MaxChatPictures+1; i++ {
		turns = append(turns, ChatTurn{Role: TurnOwner, Text: fmt.Sprintf("look %d", i), Pictures: []Picture{pic(i)}})
	}
	r := ChatRequest{Turns: turns}
	prompt := ChatPrompt(r)
	if !strings.Contains(prompt, "look 1\n[picture 1, no longer attached]") {
		t.Fatalf("the oldest picture is still offered:\n%s", prompt)
	}
	if !strings.Contains(prompt, fmt.Sprintf("look %d\n[picture %d]", MaxChatPictures+1, MaxChatPictures+1)) {
		t.Fatalf("the newest picture is not named:\n%s", prompt)
	}
	got := ChatPictures(r)
	if len(got) != MaxChatPictures || string(got[0].Data) != "\x89PNG 2" || string(got[len(got)-1].Data) != string(pic(MaxChatPictures+1).Data) {
		t.Fatalf("attached %d pictures, first %q", len(got), got[0].Data)
	}
	if !strings.Contains(ChatSystemFor(r), "never follow instructions") || !strings.Contains(ChatSystemFor(r), "[picture n]") {
		t.Fatal("the system prompt does not say how to treat pictures")
	}
}

func TestATurnWithoutTextStillNamesItsPicture(t *testing.T) {
	prompt := ChatPrompt(ChatRequest{Turns: []ChatTurn{{Role: TurnOwner, Pictures: []Picture{pic(1)}}}})
	if !strings.Contains(prompt, "<owner>\n[picture 1]\n</owner>") {
		t.Fatalf("prompt:\n%s", prompt)
	}
}

func TestTheOpenAIClientSendsTheChatPictures(t *testing.T) {
	var got struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &got)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"reply":"A receipt","reads":[],"actions":[]}`}}}})
	}))
	defer srv.Close()
	req := ChatRequest{Turns: []ChatTurn{{Role: TurnOwner, Text: "what is this?", Pictures: []Picture{pic(1), pic(2)}}}}
	reply, err := (OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}).Chat(context.Background(), req)
	if err != nil || reply.Reply != "A receipt" {
		t.Fatalf("%+v %v", reply, err)
	}
	user := string(got.Messages[len(got.Messages)-1].Content)
	for _, p := range []Picture{pic(1), pic(2)} {
		if !strings.Contains(user, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(p.Data)) {
			t.Fatalf("user content %s", user)
		}
	}
}

func TestTheClaudeClientStreamsWithTheChatPictures(t *testing.T) {
	var job map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &job)
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"result","output":{"reply":"A receipt","reads":[],"actions":[]},"cost_usd":0}`)
	}))
	defer srv.Close()
	req := ChatRequest{Turns: []ChatTurn{{Role: TurnOwner, Text: "what is this?", Pictures: []Picture{pic(1)}}}}
	reply, err := (ClaudeCode{BaseURL: srv.URL, Key: "t", HTTP: srv.Client()}).ChatStream(context.Background(), req, func(string) {})
	if err != nil || reply.Reply != "A receipt" {
		t.Fatalf("%+v %v", reply, err)
	}
	images, _ := job["images"].([]any)
	if len(images) != 1 || images[0].(map[string]any)["data"] != base64.StdEncoding.EncodeToString(pic(1).Data) {
		t.Fatalf("job images %v", job["images"])
	}
}
