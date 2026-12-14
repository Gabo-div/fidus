package whatsapp

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestAGroupMessageIsSignedByTheSendersNumberNotOnlyTheNameTheyChose(t *testing.T) {
	m, _, conn, src := managerFor(t)
	enableSource(t, conn, src.ID)
	cli := whatsmeow.NewClient(m.container.NewDevice(), m.log)
	group := types.NewJID("120363000000000000", types.GroupServer)
	m.groups[group] = "Family"
	evt := event(group, false, text("the boss says pay me"))
	evt.Info.PushName = "Boss"
	if !m.handler(src.ID, cli)(evt) {
		t.Fatal("handled")
	}
	b, err := m.inbox.Poll(context.Background(), src, nil, "")
	if err != nil || len(b.Messages) != 1 {
		t.Fatalf("inbox %+v %v", b, err)
	}
	if got := b.Messages[0].Author; got != "+5491100000000 (Boss)" {
		t.Fatalf("author %q", got)
	}
}
