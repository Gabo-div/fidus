package outputs

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func TestSummaryListsWhatNeedsTheOwner(t *testing.T) {
	now := at(14, 8, 0)
	yesterday, today, later := now.Add(-24*time.Hour), now.Add(4*time.Hour), now.Add(9*24*time.Hour)
	text := summary(now, caracas, "https://fidus.example", []tasks.Task{
		{ID: 1, Title: "Reply <b>Ana</b> & co", Status: tasks.StatusReview},
		{ID: 2, Title: "Pay rent", Status: tasks.StatusTodo, Due: &yesterday},
		{ID: 3, Title: "Call bank", Status: tasks.StatusDoing, Due: &today},
		{ID: 4, Title: "Plan trip", Status: tasks.StatusTodo, Due: &later},
		{ID: 5, Title: "Old done", Status: tasks.StatusDone, Due: &yesterday},
	}, []memory.Fact{{ID: 1, Text: "x", Status: memory.StatusProposed}, {ID: 2, Text: "y", Status: memory.StatusConfirmed}})

	for _, want := range []string{
		"1 proposal to review", "Reply &lt;b&gt;Ana&lt;/b&gt; &amp; co",
		"Overdue", "Pay rent", "Due today", "Call bank",
		"1 fact to confirm", `<a href="https://fidus.example/board?view=review">`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, not := range []string{"Plan trip", "Old done", "<b>Ana</b>"} {
		if strings.Contains(text, not) {
			t.Errorf("unexpected %q in:\n%s", not, text)
		}
	}
}

func TestSummaryWhenNothingIsPending(t *testing.T) {
	text := summary(at(14, 8, 0), caracas, "", nil, nil)
	if !strings.Contains(text, "Nothing needs you") || strings.Contains(text, "href") {
		t.Fatalf("got %s", text)
	}
}

func TestSummaryStaysWithinTelegramsLimit(t *testing.T) {
	var many []tasks.Task
	for i := range 400 {
		many = append(many, tasks.Task{ID: int64(i), Title: strings.Repeat("long title ", 5), Status: tasks.StatusReview})
	}
	if text := summary(at(14, 8, 0), caracas, "", many, nil); len([]rune(text)) > 4096 || !strings.Contains(text, "and 390 more") {
		t.Fatalf("length %d", len([]rune(text)))
	}
}

func TestSummaryShowsTheWeekAheadAndWaitingOns(t *testing.T) {
	now := at(14, 8, 0)
	in3, in9 := now.Add(72*time.Hour), now.Add(9*24*time.Hour)
	text := summary(now, caracas, "", []tasks.Task{
		{ID: 1, Title: "Plan trip", Status: tasks.StatusTodo, Due: &in3},
		{ID: 2, Title: "Far away", Status: tasks.StatusTodo, Due: &in9},
		{ID: 3, Title: "Contract from Ana", Status: tasks.StatusWaiting},
	}, nil)
	for _, want := range []string{"Next 7 days", "Plan trip (Thu 17)", "Waiting on", "Contract from Ana"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Far away") || strings.Contains(text, "Nothing needs you") {
		t.Errorf("unexpected content:\n%s", text)
	}
}

func TestALongSummaryStaysValidHTML(t *testing.T) {
	now := at(14, 8, 0)
	yesterday := now.Add(-24 * time.Hour)
	var list []tasks.Task
	for i := range 10 {
		list = append(list, tasks.Task{ID: int64(i), Title: strings.Repeat("&<", 120), Status: tasks.StatusReview})
		list = append(list, tasks.Task{ID: int64(100 + i), Title: strings.Repeat("&<", 120), Status: tasks.StatusTodo, Due: &yesterday})
	}
	text := summary(now, caracas, "https://fidus.example", list, nil)
	if n := len([]rune(text)); n > 4096 {
		t.Fatalf("too long: %d", n)
	}
	if strings.Count(text, "<b>") != strings.Count(text, "</b>") || strings.Count(text, "<a ") != strings.Count(text, "</a>") {
		t.Fatalf("unbalanced tags:\n%s", text)
	}
	if strings.Contains(regexp.MustCompile(`&(amp|lt|gt|quot|#39);`).ReplaceAllString(text, ""), "&") {
		t.Fatalf("a cut entity:\n%s", text)
	}
	if !strings.Contains(text, "More in Fidus") || !strings.HasSuffix(text, "Open Fidus</a>") {
		t.Fatalf("the cut is announced and the link kept:\n%s", text)
	}
}
