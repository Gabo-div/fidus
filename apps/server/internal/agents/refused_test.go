package agents

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func refusing(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func TestARefusalKeepsTheProvidersReason(t *testing.T) {
	srv := refusing(http.StatusPaymentRequired, `{"error":{"message":"Insufficient credits. Add more using https://openrouter.ai/settings/credits","code":402}}`)
	defer srv.Close()
	_, err := (OpenAI{BaseURL: srv.URL, Model: "m", Key: "sk-or-secret", HTTP: srv.Client()}).Propose(context.Background(), sample)
	var refused *Refused
	if !errors.As(err, &refused) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if refused.Status != http.StatusPaymentRequired || !strings.HasPrefix(refused.Message, "Insufficient credits.") {
		t.Fatalf("refusal %+v", refused)
	}
	if !strings.Contains(err.Error(), "402") || !strings.Contains(err.Error(), "Insufficient credits") {
		t.Fatalf("error text %q", err)
	}
}

func TestARefusalFromTheClaudeRunnerKeepsItsReason(t *testing.T) {
	srv := refusing(http.StatusTooManyRequests, `{"error":"too many runs queued"}`)
	defer srv.Close()
	_, err := (ClaudeCode{BaseURL: srv.URL, Key: "t", HTTP: srv.Client()}).Propose(context.Background(), sample)
	var refused *Refused
	if !errors.As(err, &refused) || refused.Status != http.StatusTooManyRequests || refused.Message != "too many runs queued" {
		t.Fatalf("refusal %v", err)
	}
}

func TestAStreamedChatRefusalKeepsTheReason(t *testing.T) {
	srv := refusing(http.StatusUnauthorized, `{"error":{"message":"No auth credentials found"}}`)
	defer srv.Close()
	req := ChatRequest{Today: time.Now(), Agent: "a", Turns: []ChatTurn{{Role: TurnOwner, Text: "hi"}}}
	_, err := (OpenAI{BaseURL: srv.URL, Model: "m", Key: "k", HTTP: srv.Client()}).ChatStream(context.Background(), req, func(string) {})
	var refused *Refused
	if !errors.As(err, &refused) || refused.Status != http.StatusUnauthorized || refused.Message != "No auth credentials found" {
		t.Fatalf("refusal %v", err)
	}
}

func TestARefusalNeverRepeatsTheKeyAndStaysShort(t *testing.T) {
	long := strings.Repeat("word ", 200)
	srv := refusing(http.StatusBadRequest, `{"error":{"message":"bad key sk-or-secret\n\ttry again `+long+`"}}`)
	defer srv.Close()
	_, err := (OpenAI{BaseURL: srv.URL, Model: "m", Key: "sk-or-secret", HTTP: srv.Client()}).Propose(context.Background(), sample)
	var refused *Refused
	if !errors.As(err, &refused) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if strings.Contains(refused.Message, "sk-or-secret") || strings.ContainsAny(refused.Message, "\n\t") {
		t.Fatalf("message %q", refused.Message)
	}
	if utf8.RuneCountInString(refused.Message) > MaxRefusal {
		t.Fatalf("message is %d long", utf8.RuneCountInString(refused.Message))
	}
}

func TestARefusalWithoutAReadableBodyKeepsTheStatus(t *testing.T) {
	srv := refusing(http.StatusBadGateway, `<html>bad gateway</html>`)
	defer srv.Close()
	_, err := (OpenAI{BaseURL: srv.URL, Model: "m", HTTP: srv.Client()}).Propose(context.Background(), sample)
	var refused *Refused
	if !errors.As(err, &refused) || refused.Status != http.StatusBadGateway || refused.Message != "" {
		t.Fatalf("refusal %v", err)
	}
	if err.Error() != "agent answered 502" {
		t.Fatalf("error text %q", err)
	}
}
