package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
)

func TestAnAgentsPromptsAreCheckedAndKept(t *testing.T) {
	h := newHarness(t)
	h.login()
	rec := h.do("POST", "/api/providers", map[string]any{
		"name": "Work", "kind": "openai", "base_url": "https://api.example.com/v1", "model": "m",
		"instructions": "Be brief", "system_prompt": "You track invoices for {{source}}.", "context_template": "{{today}}\n{{messages}}",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	p := decode[providers.Provider](t, rec)
	if p.Instructions != "Be brief" || p.SystemPrompt == "" || p.ContextTemplate == "" {
		t.Fatalf("created %+v", p)
	}
	for name, body := range map[string]map[string]any{
		"unknown placeholder": {"context_template": "{{messages}} {{weather}}"},
		"no messages":         {"context_template": "{{today}}"},
		"messages in system":  {"system_prompt": "{{messages}}"},
		"too long":            {"instructions": strings.Repeat("x", 4001)},
	} {
		rec := h.do("PATCH", "/api/providers/"+itoa(p.ID), body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	rec = h.do("PATCH", "/api/providers/"+itoa(p.ID), map[string]any{"system_prompt": "", "instructions": "Titles in English"})
	if rec.Code != http.StatusOK {
		t.Fatalf("restore default: %d %s", rec.Code, rec.Body)
	}
	if p := decode[providers.Provider](t, rec); p.SystemPrompt != "" || p.Instructions != "Titles in English" || p.ContextTemplate != "{{today}}\n{{messages}}" {
		t.Fatalf("updated %+v", p)
	}
}

func TestTheDefaultPromptsAndPlaceholdersAreShown(t *testing.T) {
	h := newHarness(t)
	h.login()
	rec := h.do("GET", "/api/providers/prompts", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := decode[PromptDefaults](t, rec)
	if got.System != agents.DefaultSystem || got.Context != agents.DefaultContext || got.AnswerFormat != agents.AnswerFormat || len(got.Placeholders) != len(agents.Placeholders) {
		t.Fatalf("defaults %+v", got)
	}
}
