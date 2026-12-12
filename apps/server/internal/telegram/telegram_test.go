package telegram

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var sent = time.Date(2026, 12, 11, 9, 30, 0, 0, time.UTC)

func entities() tg.Entities {
	return tg.Entities{
		Users: map[int64]*tg.User{
			10: {ID: 10, FirstName: "Ana", LastName: "Pérez", Username: "anap"},
			11: {ID: 11, FirstName: "Luis"},
		},
		Chats:    map[int64]*tg.Chat{20: {ID: 20, Title: "Family"}},
		Channels: map[int64]*tg.Channel{30: {ID: 30, Title: "Team", Megagroup: true, Username: "team"}, 31: {ID: 31, Title: "Private team", Megagroup: true}, 40: {ID: 40, Title: "News", Broadcast: true}},
	}
}

func message(peer tg.PeerClass, from tg.PeerClass, out bool, text string) *tg.Message {
	m := &tg.Message{ID: 7, Out: out, PeerID: peer, Message: text, Date: int(sent.Unix())}
	if from != nil {
		m.SetFromID(from)
	}
	return m
}

func TestToMessageFromAPerson(t *testing.T) {
	m, ok := toMessage(entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "send the report"))
	if !ok {
		t.Fatal("kept")
	}
	if m.ExternalID != "user:10/7" || m.ChatRef != "user:10" || m.ChatName != "Ana Pérez" || m.ChatKind != sources.ChatPerson {
		t.Fatalf("ids %+v", m)
	}
	if m.Author != "Ana Pérez" || m.Body != "send the report" || !m.SentAt.Equal(sent) || m.Kind != tasks.ContextMessage || m.Link != "https://t.me/anap" {
		t.Fatalf("content %+v", m)
	}
}

func TestToMessageInGroups(t *testing.T) {
	m, ok := toMessage(entities(), message(&tg.PeerChat{ChatID: 20}, &tg.PeerUser{UserID: 11}, false, "dinner at 8"))
	if !ok || m.ChatRef != "chat:20" || m.ChatName != "Family" || m.ChatKind != sources.ChatGroup || m.Author != "Luis" || m.Link != "" {
		t.Fatalf("basic group %+v", m)
	}
	m, ok = toMessage(entities(), message(&tg.PeerChannel{ChannelID: 30}, &tg.PeerUser{UserID: 10}, false, "deploy friday"))
	if !ok || m.ChatRef != "channel:30" || m.ChatName != "Team" || m.ChatKind != sources.ChatGroup || m.Link != "https://t.me/team/7" {
		t.Fatalf("public supergroup %+v", m)
	}
	m, _ = toMessage(entities(), message(&tg.PeerChannel{ChannelID: 31}, &tg.PeerUser{UserID: 10}, false, "x"))
	if m.Link != "https://t.me/c/31/7" {
		t.Fatalf("private supergroup link %q", m.Link)
	}
	m, _ = toMessage(entities(), message(&tg.PeerChat{ChatID: 20}, &tg.PeerUser{UserID: 99}, true, "on it"))
	if m.Author != "Me" {
		t.Fatalf("own message author %q", m.Author)
	}
}

func TestToMessageReadsChannelsAndSkipsEmptyText(t *testing.T) {
	if m, ok := toMessage(entities(), message(&tg.PeerChannel{ChannelID: 40}, nil, false, "breaking")); !ok || m.ChatKind != sources.ChatChannel || m.Author != "News" {
		t.Errorf("broadcast channels are read like any chat: %+v", m)
	}
	if _, ok := toMessage(entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "  ")); ok {
		t.Error("empty text skipped")
	}
}

func TestToMessageWithUnknownPeers(t *testing.T) {
	m, ok := toMessage(tg.Entities{}, message(&tg.PeerUser{UserID: 55}, nil, false, "hi"))
	if !ok || m.ChatName != "55" || m.Author != "55" {
		t.Fatalf("got %+v", m)
	}
}

func TestStepFromAuthState(t *testing.T) {
	if l := loginFor(auth.WaitCode{}); l.Step != StepCode {
		t.Fatalf("code %+v", l)
	}
	if l := loginFor(auth.WaitPassword{Hint: "dog"}); l.Step != StepPassword || l.Hint != "dog" {
		t.Fatalf("password %+v", l)
	}
	if l := loginFor(auth.WaitRegistration{}); l.Step != StepFailed || l.Error == "" {
		t.Fatalf("an unregistered number can't be linked %+v", l)
	}
}

func TestInputErrorsAreReadable(t *testing.T) {
	cases := map[error]string{
		tgerr.New(400, "PHONE_CODE_INVALID"):   "That code is not right",
		tgerr.New(400, "PHONE_CODE_EXPIRED"):   "The code expired; start again",
		tgerr.New(400, "PHONE_NUMBER_INVALID"): "That phone number is not valid",
		auth.ErrPasswordInvalid:                "That password is not right",
		tgerr.New(420, "FLOOD_WAIT_120"):       "Too many attempts; try again in 2m0s",
	}
	for err, want := range cases {
		if got := readable(err); got != want {
			t.Errorf("%v: got %q want %q", err, got, want)
		}
	}
	if got := readable(errors.New("socket closed")); got != "Telegram did not answer; try again" {
		t.Errorf("unknown errors stay generic: %q", got)
	}
}

func TestStorageSavesOnlyOnceLinked(t *testing.T) {
	var saved [][]byte
	s := &storage{}
	if _, err := s.LoadSession(context.Background()); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("empty storage must report not found, got %v", err)
	}
	s.StoreSession(context.Background(), []byte("a"))
	if len(saved) != 0 {
		t.Fatal("nothing to persist before the account is linked")
	}
	s.persist(func(_ context.Context, b []byte) error { saved = append(saved, b); return nil })
	s.StoreSession(context.Background(), []byte("b"))
	got, _ := s.LoadSession(context.Background())
	if string(got) != "b" || len(saved) != 1 || string(saved[0]) != "b" {
		t.Fatalf("loaded %q saved %q", got, saved)
	}
}

func toMessageOrFail(t *testing.T) ingest.Message {
	t.Helper()
	m, ok := toMessage(entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "hi"))
	if !ok {
		t.Fatal("fixture skipped")
	}
	return m
}

func TestOnlyOutgoingMessagesAreTheOwners(t *testing.T) {
	mine, _ := toMessage(entities(), message(&tg.PeerUser{UserID: 10}, nil, true, "ok"))
	theirs, _ := toMessage(entities(), message(&tg.PeerUser{UserID: 10}, nil, false, "ok"))
	if !mine.FromOwner || theirs.FromOwner {
		t.Fatalf("mine %+v theirs %+v", mine, theirs)
	}
}
