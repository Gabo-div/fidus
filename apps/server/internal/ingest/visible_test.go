package ingest

import (
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestTheLaneRuleIsTheSameForEveryCaller(t *testing.T) {
	agent, other := int64(1), int64(2)
	mine, theirs := int64(10), int64(20)
	visible := Visible([]sources.Source{{ID: mine, ProviderID: &agent}, {ID: theirs, ProviderID: &other}}, agent, []string{"Work"})
	for name, tc := range map[string]struct {
		source, agent *int64
		area          string
		want          bool
	}{
		"its own source":           {&mine, nil, "", true},
		"another agent's source":   {&theirs, nil, "work", false},
		"made in its area":         {nil, nil, "work", true},
		"made with no area":        {nil, nil, "", true},
		"made in another area":     {nil, nil, "home", false},
		"kept for it":              {nil, &agent, "home", true},
		"kept for another agent":   {nil, &other, "work", false},
		"a deleted source's agent": {ptr(int64(99)), nil, "", false},
	} {
		if got := visible(tc.source, tc.agent, tc.area); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func ptr[T any](v T) *T { return &v }
