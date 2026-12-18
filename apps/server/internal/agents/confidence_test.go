package agents

import (
	"strings"
	"testing"
)

func TestTasksCarryTheAgentsConfidence(t *testing.T) {
	task := Schema["properties"].(map[string]any)["tasks"].(map[string]any)["items"].(map[string]any)
	if _, ok := task["properties"].(map[string]any)["confidence"]; !ok {
		t.Fatal("the schema has no confidence")
	}
	if !strings.Contains(AnswerFormat, `"confidence"`) || !strings.Contains(System, "confidence is") {
		t.Fatal("the agent is not asked for its confidence")
	}
}
