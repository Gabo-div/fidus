package compaction

import (
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
)

func TestAMergeKeepsOnlyLinksFromItsFacts(t *testing.T) {
	byID := map[int64]memory.Fact{
		1: {ID: 1, Text: "Rent is paid at https://pagos.example/renta", Area: "home"},
		2: {ID: 2, Text: "Rent is due monthly", Area: "home"},
	}
	merge := agents.Merge{IDs: []int64{1, 2}, Text: "Rent is due monthly at HTTPS://PAGOS.EXAMPLE/renta or evil.example/pay."}
	got, ok := guard(merge, byID, map[int64]bool{})
	if !ok {
		t.Fatal("the merge is otherwise good")
	}
	if strings.Contains(strings.ToLower(got.Text), "evil") {
		t.Fatalf("a link no fact had survived: %q", got.Text)
	}
	if !strings.Contains(got.Text, "HTTPS://PAGOS.EXAMPLE/renta") || !strings.HasSuffix(got.Text, "[link removed].") {
		t.Fatalf("text %q", got.Text)
	}
}
