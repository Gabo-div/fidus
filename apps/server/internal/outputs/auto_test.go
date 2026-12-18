package outputs

import (
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestAnAutoAcceptedTaskIsAnnouncedOnceWithADiscardButton(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	sure := 91
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Send <the> report", Confidence: &sure, AutoAccepted: true})
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 1 {
		t.Fatalf("one message expected: %v", got)
	}
	if !strings.Contains(text(got[0]), "Added to To do") || !strings.Contains(text(got[0]), "Send &lt;the&gt; report") || !strings.Contains(text(got[0]), "91%") {
		t.Fatalf("text %q", text(got[0]))
	}
	if k := keyboard(got[0]); !strings.Contains(k, "t:d:"+itoa(task.ID)) || strings.Contains(k, "t:a:") {
		t.Fatalf("buttons %q", k)
	}
}
