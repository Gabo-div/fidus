package discord

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func snow(t time.Time) string { return strconv.FormatUint(snowflakeAt(t), 10) }

func snowSeq(t time.Time, i int) string { return strconv.FormatUint(snowflakeAt(t)+uint64(i), 10) }

type msg map[string]any

type fake struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	paths    []string
	user     map[string]any
	guilds   []map[string]any
	channels []map[string]any
	threads  []map[string]any
	joined   []string
	messages map[string][]msg
	limited  map[string]float64
	status   int
}

func newFake(t *testing.T) *fake {
	f := &fake{
		t:        t,
		user:     map[string]any{"id": "100", "username": "fidus", "bot": true},
		guilds:   []map[string]any{{"id": "1", "name": "Acme", "permissions": strconv.Itoa(viewChannel | readHistory)}},
		messages: map[string][]msg{},
		limited:  map[string]float64{},
	}
	f.channels = []map[string]any{
		{"id": "10", "type": 0, "name": "general", "last_message_id": snow(now)},
		{"id": "11", "type": 0, "name": "secret", "last_message_id": snow(now), "permission_overwrites": []map[string]any{
			{"id": "1", "type": 0, "allow": "0", "deny": strconv.Itoa(viewChannel)},
		}},
		{"id": "12", "type": 2, "name": "voice", "last_message_id": snow(now)},
		{"id": "13", "type": 5, "name": "news", "last_message_id": snow(now.Add(-25 * time.Hour))},
		{"id": "14", "type": 0, "name": "staff", "last_message_id": snow(now), "permission_overwrites": []map[string]any{
			{"id": "1", "type": 0, "allow": "0", "deny": strconv.Itoa(viewChannel)},
			{"id": "500", "type": 0, "allow": strconv.Itoa(viewChannel), "deny": "0"},
		}},
	}
	f.threads = []map[string]any{
		{"id": "20", "type": 11, "name": "plan", "parent_id": "10", "last_message_id": snow(now)},
		{"id": "21", "type": 12, "name": "private", "parent_id": "10", "last_message_id": snow(now)},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) connector() *Connector {
	c := New(f.srv.Client(), func() time.Time { return now })
	c.Base = f.srv.URL
	return c
}

func (f *fake) requested(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if p == path {
			n++
		}
	}
	return n
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		f.t.Errorf("connector sent %s %s; it must only read", r.Method, r.URL.Path)
	}
	if r.Header.Get("Authorization") != "Bot tok" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	f.paths = append(f.paths, r.URL.Path)
	retry, limited := f.limited[r.URL.Path]
	if limited {
		delete(f.limited, r.URL.Path)
	}
	f.mu.Unlock()
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if limited {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]any{"message": "You are being rate limited.", "retry_after": retry, "global": false})
		return
	}
	var out any
	path := r.URL.Path
	switch {
	case path == "/users/@me":
		out = f.user
	case path == "/users/@me/guilds":
		out = f.guilds
	case path == "/guilds/1/channels":
		out = f.channels
	case path == "/guilds/1/members/100":
		out = map[string]any{"roles": []string{"500"}, "user": map[string]any{"id": "100"}}
	case path == "/guilds/1/roles":
		out = []map[string]any{{"id": "1", "name": "@everyone"}, {"id": "500", "name": "Ops"}}
	case path == "/guilds/1/threads/active":
		members := []map[string]any{}
		for _, id := range f.joined {
			members = append(members, map[string]any{"id": id, "user_id": "100"})
		}
		out = map[string]any{"threads": f.threads, "members": members}
	case strings.HasPrefix(path, "/channels/") && strings.HasSuffix(path, "/messages"):
		ch := strings.TrimSuffix(strings.TrimPrefix(path, "/channels/"), "/messages")
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit < 1 || limit > 100 {
			f.t.Errorf("limit %d out of range", limit)
		}
		all := f.messages[ch]
		sort.Slice(all, func(i, j int) bool { return id(all[i]) < id(all[j]) })
		page := []msg{}
		for _, m := range all {
			if id(m) > after && len(page) < limit {
				page = append(page, m)
			}
		}
		for i, j := 0, len(page)-1; i < j; i, j = i+1, j-1 {
			page[i], page[j] = page[j], page[i]
		}
		out = page
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func id(m msg) uint64 {
	v, _ := strconv.ParseUint(m["id"].(string), 10, 64)
	return v
}

func message(idStr string, at time.Time, content string) msg {
	return msg{
		"id": idStr, "type": 0, "content": content, "timestamp": at.Format(time.RFC3339Nano),
		"author": map[string]any{"id": "7", "username": "ana", "global_name": "Ana"},
	}
}

func creds(token string) []byte {
	b, _ := json.Marshal(connect.Fields{"token": token})
	return b
}

var src = sources.Source{ID: 1, Kind: "discord"}

func TestVerifyAcceptsBotToken(t *testing.T) {
	f := newFake(t)
	acc, err := f.connector().Verify(context.Background(), connect.Fields{"token": " tok "})
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "100" || acc.Name != "fidus (bot)" {
		t.Fatalf("account = %+v", acc)
	}
	if f.requested("/users/@me/guilds") != 1 {
		t.Fatal("verify should list the servers the bot is in")
	}
}

func TestVerifyAcceptsBotWithoutServers(t *testing.T) {
	f := newFake(t)
	f.guilds = []map[string]any{}
	if _, err := f.connector().Verify(context.Background(), connect.Fields{"token": "tok"}); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRefusesEmptyToken(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "  "})
	if !connect.IsRefused(err) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if f.requested("/users/@me") != 0 {
		t.Fatal("an empty token must not reach Discord")
	}
}

func TestVerifyRefusesWrongToken(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "secret-wrong"})
	if !connect.IsRefused(err) || err.Error() != "Discord refused the bot token" {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "secret-wrong") {
		t.Fatal("the refusal must not hold the token")
	}
}

func TestVerifyRefusesUserAccount(t *testing.T) {
	f := newFake(t)
	f.user = map[string]any{"id": "100", "username": "someone"}
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "tok"})
	if !connect.IsRefused(err) {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

func TestVerifyFailsPlainlyWhenDiscordIsDown(t *testing.T) {
	f := newFake(t)
	f.status = http.StatusBadGateway
	_, err := f.connector().Verify(context.Background(), connect.Fields{"token": "tok"})
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v, want a plain error", err)
	}
}

func TestPollReadsNewMessagesFromReadableChannels(t *testing.T) {
	f := newFake(t)
	old := now.Add(-25 * time.Hour)
	at := now.Add(-time.Hour)
	f.messages["10"] = []msg{
		message(snow(old), old, "too old"),
		{
			"id": snowSeq(at, 1), "type": 19, "timestamp": at.Format(time.RFC3339Nano),
			"content":       "hi <@8> see <#13> and <@&500>",
			"author":        map[string]any{"id": "7", "username": "ana", "global_name": "Ana"},
			"member":        map[string]any{"nick": "Annie"},
			"mentions":      []map[string]any{{"id": "8", "username": "bob", "global_name": "Bob"}},
			"mention_roles": []string{"500"},
			"attachments":   []map[string]any{{"id": "9", "filename": "plan.pdf"}},
			"embeds":        []map[string]any{{"title": "Doc", "description": "Shared doc"}},
			"referenced_message": map[string]any{
				"id": snow(at), "content": "can you send it?", "author": map[string]any{"id": "8", "username": "bob"},
			},
		},
		{"id": snowSeq(at, 2), "type": 7, "content": "", "timestamp": at.Format(time.RFC3339Nano), "author": map[string]any{"id": "9", "username": "joiner"}},
	}
	f.messages["20"] = []msg{message(snowSeq(at, 3), at, "thread note")}
	f.messages["14"] = []msg{message(snowSeq(at, 4), at, "staff note")}
	f.messages["11"] = []msg{message(snowSeq(at, 5), at, "secret")}

	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 3 {
		t.Fatalf("got %d messages: %+v", len(b.Messages), b.Messages)
	}
	m := b.Messages[0]
	if m.ExternalID != snowSeq(at, 1) || m.ChatRef != "10" || m.ChatName != "Acme / #general" || m.ChatKind != sources.ChatGroup {
		t.Fatalf("message = %+v", m)
	}
	if m.Author != "Annie" || m.FromOwner || m.Kind != tasks.ContextMessage || !m.SentAt.Equal(at) {
		t.Fatalf("message = %+v", m)
	}
	if want := "hi @Bob see #news and @Ops\n[file: plan.pdf]\n[embed: Doc — Shared doc]"; m.Body != want {
		t.Fatalf("body = %q, want %q", m.Body, want)
	}
	if m.Link != "https://discord.com/channels/1/10/"+snowSeq(at, 1) {
		t.Fatalf("link = %q", m.Link)
	}
	if m.ReplyTo == nil || m.ReplyTo.Author != "bob" || m.ReplyTo.Body != "can you send it?" || m.ReplyTo.FromOwner {
		t.Fatalf("reply = %+v", m.ReplyTo)
	}
	if b.Messages[1].ChatRef != "20" || b.Messages[1].ChatName != "Acme / #general / plan" {
		t.Fatalf("thread message = %+v", b.Messages[1])
	}
	if b.Messages[2].ChatRef != "14" || b.Messages[2].Body != "staff note" {
		t.Fatalf("role-allowed channel message = %+v", b.Messages[2])
	}
	for _, p := range []string{"/channels/11/messages", "/channels/12/messages", "/channels/13/messages", "/channels/21/messages"} {
		if f.requested(p) != 0 {
			t.Fatalf("%s was read", p)
		}
	}
	var cur map[string]string
	if err := json.Unmarshal([]byte(b.Cursor), &cur); err != nil {
		t.Fatal(err)
	}
	if cur["10"] != snow(now) || cur["20"] != snow(now) {
		t.Fatalf("cursor = %v", cur)
	}
	if b.Credentials != nil {
		t.Fatal("credentials must stay nil")
	}
}

func TestPollReadsPrivateThreadsTheBotJoined(t *testing.T) {
	f := newFake(t)
	f.joined = []string{"21"}
	at := now.Add(-time.Minute)
	f.messages["21"] = []msg{message(snow(at), at, "private hello")}
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || b.Messages[0].ChatRef != "21" {
		t.Fatalf("messages = %+v", b.Messages)
	}
}

func TestPollSkipsChannelsWithoutNewMessages(t *testing.T) {
	f := newFake(t)
	cursor := `{"10":"` + snow(now) + `","14":"` + snow(now) + `","20":"` + snow(now) + `"}`
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 0 {
		t.Fatalf("messages = %+v", b.Messages)
	}
	for _, p := range []string{"/channels/10/messages", "/channels/14/messages", "/channels/20/messages", "/channels/13/messages"} {
		if f.requested(p) != 0 {
			t.Fatalf("%s was read without new messages", p)
		}
	}
}

func TestPollReturnsTheOldestHundredAndContinues(t *testing.T) {
	f := newFake(t)
	start := now.Add(-2 * time.Hour)
	for i := range 150 {
		at := start.Add(time.Duration(i) * time.Second)
		f.messages["10"] = append(f.messages["10"], message(snow(at), at, "n"+strconv.Itoa(i)))
	}
	c := f.connector()
	b, err := c.Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 100 || b.Messages[0].Body != "n0" || b.Messages[99].Body != "n99" {
		t.Fatalf("first poll: %d messages", len(b.Messages))
	}
	b2, err := c.Poll(context.Background(), src, creds("tok"), b.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(b2.Messages) != 50 || b2.Messages[0].Body != "n100" || b2.Messages[49].Body != "n149" {
		t.Fatalf("second poll: %d messages", len(b2.Messages))
	}
}

func TestPollStopsOnRateLimitAndKeepsItsPlace(t *testing.T) {
	f := newFake(t)
	at := now.Add(-time.Hour)
	f.messages["10"] = []msg{message(snow(at), at, "later")}
	f.limited["/channels/10/messages"] = 30
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if f.requested("/channels/10/messages") != 1 {
		t.Fatalf("rate-limited channel was requested %d times", f.requested("/channels/10/messages"))
	}
	for _, m := range b.Messages {
		if m.ChatRef == "10" {
			t.Fatal("rate-limited channel returned messages")
		}
	}
	b2, err := f.connector().Poll(context.Background(), src, creds("tok"), b.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(b2.Messages) != 1 || b2.Messages[0].Body != "later" {
		t.Fatalf("next poll = %+v", b2.Messages)
	}
}

func TestPollWaitsOutAShortRateLimit(t *testing.T) {
	f := newFake(t)
	at := now.Add(-time.Hour)
	f.messages["10"] = []msg{message(snow(at), at, "hello")}
	f.limited["/channels/10/messages"] = 0.01
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 1 || f.requested("/channels/10/messages") != 2 {
		t.Fatalf("messages = %d, requests = %d", len(b.Messages), f.requested("/channels/10/messages"))
	}
}

func TestPollFailsWhenRateLimitedFromTheStart(t *testing.T) {
	f := newFake(t)
	f.limited["/users/@me"] = 30
	if _, err := f.connector().Poll(context.Background(), src, creds("tok"), ""); err == nil {
		t.Fatal("want an error when nothing could be read")
	}
}

func TestPollRefusesRevokedToken(t *testing.T) {
	f := newFake(t)
	_, err := f.connector().Poll(context.Background(), src, creds("revoked"), "")
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollAsksForTheMessageContentIntent(t *testing.T) {
	f := newFake(t)
	at := now.Add(-time.Hour)
	f.messages["10"] = []msg{message(snow(at), at, ""), message(snowSeq(at, 1), at, "")}
	_, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "Message Content Intent") {
		t.Fatalf("err = %v", err)
	}
}

func TestPollCutsLongBodies(t *testing.T) {
	f := newFake(t)
	at := now.Add(-time.Hour)
	f.messages["10"] = []msg{message(snow(at), at, strings.Repeat("é", 5000))}
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(b.Messages[0].Body)); n != maxBody {
		t.Fatalf("body has %d runes, want %d", n, maxBody)
	}
}

func TestPollForgetsChannelsThatAreGone(t *testing.T) {
	f := newFake(t)
	cursor := `{"999":"5","10":"` + snow(now) + `"}`
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), cursor)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.Cursor, `"999"`) {
		t.Fatalf("cursor kept a deleted channel: %s", b.Cursor)
	}
}

func TestSnowflakeAt(t *testing.T) {
	at := time.UnixMilli(1462015105796).UTC()
	if got := snowflakeAt(at); got != 175928847299117063>>22<<22 {
		t.Fatalf("snowflake = %d", got)
	}
}

func TestChatsListsTheChannelsPollReads(t *testing.T) {
	f := newFake(t)
	f.channels = append(f.channels, map[string]any{"id": "15", "type": 0, "name": "quiet", "last_message_id": nil})
	chats, err := f.connector().Chats(context.Background(), connect.Fields{"token": " tok "})
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	for _, p := range f.paths {
		if strings.HasSuffix(p, "/messages") {
			t.Errorf("%s was read; listing must not read messages", p)
		}
	}
	f.mu.Unlock()
	got := map[string]sources.Chat{}
	for _, ch := range chats {
		got[ch.Ref] = ch
	}
	want := map[string]string{"10": "Acme / #general", "13": "Acme / #news", "14": "Acme / #staff", "15": "Acme / #quiet", "20": "Acme / #general / plan"}
	if len(chats) != len(want) || len(got) != len(want) {
		t.Fatalf("chats = %+v, want %v", chats, want)
	}
	for ref, name := range want {
		if ch := got[ref]; ch.Name != name || ch.Kind != sources.ChatGroup {
			t.Fatalf("chat %s = %+v, want %q", ref, ch, name)
		}
	}
	at := snowflakeTime(snowflakeAt(now))
	if ch := got["10"]; ch.LastMessageAt == nil || !ch.LastMessageAt.Equal(at) {
		t.Fatalf("general = %+v, want last message at %v", ch, at)
	}
	if ch := got["13"]; ch.LastMessageAt == nil || !ch.LastMessageAt.Equal(at.Add(-25*time.Hour)) {
		t.Fatalf("news = %+v", ch)
	}
	if ch := got["15"]; ch.LastMessageAt != nil {
		t.Fatalf("quiet = %+v, want no last message", ch)
	}

	at = now.Add(-time.Hour)
	f.messages["10"] = []msg{message(snow(at), at, "hello")}
	f.messages["20"] = []msg{message(snowSeq(at, 1), at, "thread note")}
	b, err := f.connector().Poll(context.Background(), src, creds("tok"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Messages) != 2 {
		t.Fatalf("messages = %+v", b.Messages)
	}
	for _, m := range b.Messages {
		if ch, ok := got[m.ChatRef]; !ok || ch.Name != m.ChatName || ch.Kind != m.ChatKind {
			t.Fatalf("Poll names %s %q, Chats has %+v", m.ChatRef, m.ChatName, ch)
		}
	}
}

func TestChatsListsPrivateThreadsTheBotJoined(t *testing.T) {
	f := newFake(t)
	f.joined = []string{"21"}
	chats, err := f.connector().Chats(context.Background(), connect.Fields{"token": "tok"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range chats {
		if ch.Ref == "21" && ch.Name == "Acme / #general / private" {
			return
		}
	}
	t.Fatalf("chats = %+v, want the joined private thread", chats)
}

func TestChatsRefusesWhatPollRefuses(t *testing.T) {
	f := newFake(t)
	if _, err := f.connector().Chats(context.Background(), connect.Fields{"token": " "}); !connect.IsRefused(err) {
		t.Fatalf("err = %v, want a refusal for a blank token", err)
	}
	_, err := f.connector().Chats(context.Background(), connect.Fields{"token": "revoked"})
	if !connect.IsRefused(err) || strings.Contains(err.Error(), "revoked") {
		t.Fatalf("err = %v", err)
	}
}

func TestChatsFailsWhenRateLimitedBeforeListingAnything(t *testing.T) {
	f := newFake(t)
	f.limited["/guilds/1/channels"] = 30
	if _, err := f.connector().Chats(context.Background(), connect.Fields{"token": "tok"}); err == nil {
		t.Fatal("want an error when no channel could be listed")
	}
}
