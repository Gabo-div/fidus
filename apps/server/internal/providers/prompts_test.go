package providers

import (
	"context"
	"testing"
)

func TestAnAgentKeepsItsOwnPrompts(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	p, err := s.Create(ctx, New{Name: "a", Kind: KindOpenAI, BaseURL: "https://a.example/v1", Model: "m", Instructions: "Be brief", SystemPrompt: "You track invoices.", ContextTemplate: "{{messages}}"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Instructions != "Be brief" || p.SystemPrompt != "You track invoices." || p.ContextTemplate != "{{messages}}" {
		t.Fatalf("created %+v", p)
	}
	p, err = s.Update(ctx, p.ID, Patch{Instructions: ptr("Titles in English"), SystemPrompt: ptr("")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Instructions != "Titles in English" || p.SystemPrompt != "" || p.ContextTemplate != "{{messages}}" {
		t.Fatalf("updated %+v", p)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].Instructions != "Titles in English" || list[0].ContextTemplate != "{{messages}}" {
		t.Fatalf("listed %+v", list)
	}
}
