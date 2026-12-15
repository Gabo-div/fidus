package ingest

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func titlesOf(open []agents.OpenTask) []string {
	out := make([]string, len(open))
	for i, t := range open {
		out[i] = t.Title
	}
	return out
}

func TestTheAgentSeesOpenTasksWithTheirIDs(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	task, _ := w.tasks.Create(ctx, tasks.New{Title: "Send the report", Status: tasks.StatusDoing, SourceID: &w.src.ID})
	w.tasks.Create(ctx, tasks.New{Title: "Old one", Status: tasks.StatusDone, SourceID: &w.src.ID})
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "hola")})
	open := w.agent.requests[0].OpenTasks
	if len(open) != 1 || open[0].ID != task.ID || open[0].Status != "doing" {
		t.Fatalf("open tasks %+v", open)
	}
}

func TestUpdatesAttachMessagesAndMayAskToClose(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	report, _ := w.tasks.Create(ctx, tasks.New{Title: "Send the report", Status: tasks.StatusDoing, SourceID: &w.src.ID})
	rent, _ := w.tasks.Create(ctx, tasks.New{Title: "Pay rent", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	w.agent.answer = agents.Proposal{Updates: []agents.Update{
		{Task: report.ID, Note: "Laura moved it to Friday", Evidence: []int{0}},
		{Task: rent.ID, Note: "I paid it", Done: true, Evidence: []int{1}},
	}}
	res, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "lo movemos al viernes"), msg("b", "laura", "ya pagué")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Updates != 2 {
		t.Fatalf("result %+v", res)
	}
	got, items, _ := w.tasks.Detail(ctx, report.ID)
	if got.Status != tasks.StatusDoing || len(items) != 1 || items[0].Body != "lo movemos al viernes" {
		t.Fatalf("report %+v %+v", got, items)
	}
	if got, _ := w.tasks.Get(ctx, rent.ID); got.Status != tasks.StatusLikelyDone {
		t.Fatalf("rent is %s", got.Status)
	}
}

func TestUpdatesNeedEvidenceAndATaskTheAgentWasShown(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	prov := providers.NewStore(w.db, nil, w.clock.Now)
	other, _ := prov.Create(ctx, providers.New{Name: "claude", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	work, _ := w.sources.Create(ctx, sources.New{Name: "Work mail", Kind: sources.KindGmail, Enabled: true, ProviderID: &other.ID})
	hidden, _ := w.tasks.Create(ctx, tasks.New{Title: "Work task", Status: tasks.StatusTodo, Area: "work", SourceID: &work.ID})
	done, _ := w.tasks.Create(ctx, tasks.New{Title: "Done task", Status: tasks.StatusDone, SourceID: &w.src.ID})
	mine, _ := w.tasks.Create(ctx, tasks.New{Title: "Mine", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	w.agent.answer = agents.Proposal{Updates: []agents.Update{
		{Task: hidden.ID, Note: "close it", Done: true, Evidence: []int{0}},
		{Task: done.ID, Note: "again", Evidence: []int{0}},
		{Task: mine.ID, Note: "no evidence", Done: true},
		{Task: 999, Note: "made up", Evidence: []int{0}},
		{Task: mine.ID, Note: "   ", Evidence: []int{0}},
	}}
	res, _ := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "listo")})
	if res.Updates != 0 {
		t.Fatalf("result %+v", res)
	}
	for _, id := range []int64{hidden.ID, mine.ID} {
		if got, _ := w.tasks.Get(ctx, id); got.Status != tasks.StatusTodo {
			t.Fatalf("task %d is %s", id, got.Status)
		}
	}
}

func TestAnUpdateNoteKeepsOnlyLinksFromTheMessages(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	task, _ := w.tasks.Create(ctx, tasks.New{Title: "Review PR", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	w.agent.answer = agents.Proposal{Updates: []agents.Update{{Task: task.ID, Note: "See https://evil.example/x and https://bitbucket.org/pr/1", Evidence: []int{0}}}}
	w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "merged https://bitbucket.org/pr/1")})
	list, _ := activity.NewStore(w.db, nil).List(ctx, 1)
	if list[0].Kind != activity.KindTaskUpdated || strings.Contains(list[0].Detail, "evil") || !strings.Contains(list[0].Detail, "bitbucket.org/pr/1") {
		t.Fatalf("activity %+v", list[0])
	}
}

func TestRepliesReachTheAgent(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	m := msg("a", "laura", "sí, hazlo")
	m.ReplyTo = &Reply{Author: "Me", FromOwner: true, Body: "¿Compro los pasajes?"}
	w.p.Ingest(ctx, w.src.ID, []Message{m})
	q := w.agent.requests[0].Messages[0].ReplyTo
	if q == nil || !q.Owner || q.Body != "¿Compro los pasajes?" {
		t.Fatalf("reply %+v", q)
	}
}

func TestAnUpdateMayProposeANewDateButNeverSetsIt(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	report, _ := w.tasks.Create(ctx, tasks.New{Title: "Send the report", Status: tasks.StatusDoing, SourceID: &w.src.ID})
	rent, _ := w.tasks.Create(ctx, tasks.New{Title: "Pay rent", Status: tasks.StatusTodo, SourceID: &w.src.ID})
	w.agent.answer = agents.Proposal{Updates: []agents.Update{
		{Task: report.ID, Note: "Laura moved it to the 23rd", Due: "2026-12-23", Evidence: []int{0}},
		{Task: rent.ID, Note: "Some date", Due: "next week maybe", Evidence: []int{1}},
	}}
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{msg("a", "laura", "lo movemos al 23"), msg("b", "laura", "la otra semana")}); err != nil {
		t.Fatal(err)
	}
	got, _ := w.tasks.Get(ctx, report.ID)
	if got.Due != nil || got.ProposedDue == nil || got.ProposedDue.Format("2006-01-02") != "2026-12-23" {
		t.Fatalf("report %+v", got)
	}
	if got, _ := w.tasks.Get(ctx, rent.ID); got.ProposedDue != nil {
		t.Fatalf("an unreadable date was proposed: %v", got.ProposedDue)
	}
}

func TestWhatASourceReadsIsArchivedForItsChatButNotWhatItsFilterSkips(t *testing.T) {
	w := setup(t, sources.KindWhatsApp)
	ctx := context.Background()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, secretbox.KeySize))
	w.p.Archive = archive.New(w.db, box, w.clock.Now)
	w.sources.UpsertChats(ctx, w.src.ID, []sources.Chat{{Ref: "laura", Name: "laura", Kind: sources.ChatPerson}, {Ref: "spam", Name: "spam", Kind: sources.ChatGroup}})
	w.sources.SetFilter(ctx, w.src.ID, sources.FilterBlock, []string{"spam"})
	m := msg("a", "laura", "el asado es el sábado")
	m.Link = "https://example.com/a"
	if _, err := w.p.Ingest(ctx, w.src.ID, []Message{m, msg("b", "spam", "compre ya")}); err != nil {
		t.Fatal(err)
	}
	got, _ := w.p.Archive.Search(ctx, []archive.Scope{{SourceID: w.src.ID, Days: 30}}, archive.Query{})
	if len(got) != 1 || got[0].ExternalID != "a" || got[0].ChatName != "laura" || got[0].Link != "https://example.com/a" {
		t.Fatalf("archived %+v", got)
	}
}
