package outputs

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

type botRig struct {
	*rig
	sources *sources.Store
	memory  *memory.Store
	runs    int
}

func setupBot(t *testing.T) *botRig {
	r := setup(t)
	b := &botRig{rig: r, sources: sources.NewStore(r.store.db, r.clock.Now), memory: memory.NewStore(r.store.db, r.clock.Now)}
	r.svc.WithCommands(Commands{Sources: b.sources, Run: func(context.Context) { b.runs++ }})
	linked(t, r)
	return b
}

func (b *botRig) since(n int) []map[string]any { return b.tg.messages()[n:] }

func text(m map[string]any) string { s, _ := m["text"].(string); return s }

func TestAlertsOnceWhenASourceBreaks(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	src, _ := b.sources.Create(ctx, sources.New{Name: "Gmail work", Kind: sources.KindGmail})
	b.sources.Connect(ctx, src.ID, "me@example.com", []byte("x"))
	n := len(b.tg.messages())
	b.svc.Notify(ctx)
	b.sources.Fail(ctx, src.ID, "token expired")
	b.svc.Notify(ctx)
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 1 || !strings.Contains(text(got[0]), "Gmail work") || !strings.Contains(text(got[0]), "token expired") {
		t.Fatalf("one alert expected: %v", got)
	}
	b.sources.Recover(ctx, src.ID)
	b.svc.Notify(ctx)
	b.sources.Fail(ctx, src.ID, "token expired")
	b.svc.Notify(ctx)
	if len(b.since(n)) != 2 {
		t.Fatal("a new failure after recovering alerts again")
	}
}

func TestRemindsTwoHoursBeforeADeadline(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	soon, later := b.clock.T.Add(90*time.Minute), b.clock.T.Add(5*time.Hour)
	b.tasks.Create(ctx, tasks.New{Title: "Call the bank", Status: tasks.StatusTodo, Due: &soon})
	b.tasks.Create(ctx, tasks.New{Title: "Later thing", Status: tasks.StatusTodo, Due: &later})
	b.tasks.Create(ctx, tasks.New{Title: "Done thing", Status: tasks.StatusDone, Due: &soon})
	b.svc.Notify(ctx)
	b.svc.Notify(ctx)
	var reminders []string
	for _, m := range b.since(n) {
		if strings.Contains(text(m), "⏰") {
			reminders = append(reminders, text(m))
		}
	}
	if len(reminders) != 1 || !strings.Contains(reminders[0], "Call the bank") {
		t.Fatalf("reminders %v", reminders)
	}
}

func TestNewProposalsArriveWithButtons(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	b.tasks.Create(ctx, tasks.New{Title: "Old proposal", Status: tasks.StatusReview})
	b.svc.Notify(ctx)
	n := len(b.tg.messages())
	if strings.Contains(text(b.tg.messages()[n-1]), "Old proposal") {
		t.Fatal("proposals from before the bot was set up are not replayed")
	}
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Reply <Ana>", Status: tasks.StatusReview})
	fact, _ := b.memory.Create(ctx, memory.New{Text: "Ana is my boss", Status: memory.StatusProposed})
	b.svc.Notify(ctx)
	got := b.since(n)
	if len(got) != 2 {
		t.Fatalf("one message per proposal: %v", got)
	}
	if !strings.Contains(text(got[0]), "Reply &lt;Ana&gt;") || !strings.Contains(keyboard(got[0]), "t:a:"+itoa(task.ID)) || !strings.Contains(keyboard(got[0]), "t:d:"+itoa(task.ID)) {
		t.Fatalf("task message %v", got[0])
	}
	if !strings.Contains(keyboard(got[1]), "f:c:"+itoa(fact.ID)) || !strings.Contains(keyboard(got[1]), "f:r:"+itoa(fact.ID)) {
		t.Fatalf("fact message %v", got[1])
	}
}

func keyboard(m map[string]any) string {
	raw, _ := m["reply_markup"].(map[string]any)
	var b strings.Builder
	rows, _ := raw["inline_keyboard"].([]any)
	for _, row := range rows {
		for _, btn := range row.([]any) {
			b.WriteString(btn.(map[string]any)["callback_data"].(string) + " ")
		}
	}
	return b.String()
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestButtonsActOnlyForTheLinkedChat(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	task, _ := b.tasks.Create(ctx, tasks.New{Title: "Reply Ana", Status: tasks.StatusReview})
	fact, _ := b.memory.Create(ctx, memory.New{Text: "Ana is my boss", Status: memory.StatusProposed})
	confirmed, _ := b.memory.Create(ctx, memory.New{Text: "kept", Status: memory.StatusConfirmed})

	b.tg.callback(99, 99, "t:a:"+itoa(task.ID))
	b.svc.Poll(ctx)
	if got, _ := b.tasks.Get(ctx, task.ID); got.Status != tasks.StatusReview {
		t.Fatal("another chat must not accept a task")
	}
	b.tg.callback(42, 42, "t:a:"+itoa(task.ID))
	b.tg.callback(42, 42, "f:c:"+itoa(fact.ID))
	b.tg.callback(42, 42, "f:r:"+itoa(confirmed.ID))
	b.svc.Poll(ctx)
	if got, _ := b.tasks.Get(ctx, task.ID); got.Status != tasks.StatusTodo {
		t.Fatalf("accepted %+v", got)
	}
	if got, _ := b.memory.Get(ctx, fact.ID); got.Status != memory.StatusConfirmed {
		t.Fatalf("confirmed %+v", got)
	}
	if _, err := b.memory.Get(ctx, confirmed.ID); err != nil {
		t.Fatal("reject only removes proposed facts")
	}
	if !strings.Contains(strings.Join(b.tg.calls, ","), "answerCallbackQuery") || !strings.Contains(strings.Join(b.tg.calls, ","), "editMessageText") {
		t.Fatalf("buttons get an answer and the message is updated: %v", b.tg.calls)
	}
}

func TestCommandsFromTheOwnerOnly(t *testing.T) {
	b := setupBot(t)
	ctx := context.Background()
	src, _ := b.sources.Create(ctx, sources.New{Name: "Family WhatsApp", Kind: sources.KindWhatsApp})
	b.sources.Connect(ctx, src.ID, "+5491100000000", []byte("x"))
	b.sources.UpsertChats(ctx, src.ID, []sources.Chat{{Ref: "123@g.us", Name: "Laura's group", Kind: sources.ChatGroup}})
	b.sources.SetFilter(ctx, src.ID, sources.FilterAllow, nil)
	n := len(b.tg.messages())

	b.tg.start(99, "private", "/status")
	b.svc.Poll(ctx)
	if len(b.since(n)) != 0 {
		t.Fatal("a stranger gets no answer")
	}
	b.tg.start(42, "private", "/status")
	b.tg.start(42, "private", "/run")
	b.tg.start(42, "private", "/allow laura")
	b.tg.start(42, "private", "/help")
	b.svc.Poll(ctx)
	got := b.since(n)
	if len(got) != 4 {
		t.Fatalf("four answers expected: %v", got)
	}
	if !strings.Contains(text(got[0]), "Family WhatsApp") || b.runs != 1 || !strings.Contains(text(got[3]), "/allow") {
		t.Fatalf("answers %v runs %d", got, b.runs)
	}
	if !strings.Contains(keyboard(got[2]), "c:"+itoa(src.ID)+":123@g.us") {
		t.Fatalf("allow offers the chat: %v", got[2])
	}
	b.tg.callback(42, 42, "c:"+itoa(src.ID)+":123@g.us")
	b.svc.Poll(ctx)
	chats, _ := b.sources.Chats(ctx, src.ID)
	if !chats[0].Selected {
		t.Fatal("the allow button lets the chat through")
	}
}
