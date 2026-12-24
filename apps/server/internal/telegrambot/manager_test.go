package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func TestReads(t *testing.T) {
	t.Run("a long poll, and the offset moves once an update was handled", func(t *testing.T) {
		r := newRig(t)
		var atPublish []string
		r.pub.on = func() { atPublish = append(atPublish, r.cursor()) }
		r.api.push(private(10, ownerID, "Ana", "one"), private(11, ownerID, "Ana", "two"))
		r.start(t)
		eventually(t, "both handled", func() bool { return r.cursor() == "12" && len(r.api.asks("getUpdates")) == 2 })
		polls := r.api.asks("getUpdates")
		want := map[string]any{"timeout": float64(25), "allowed_updates": []any{"message", "edited_message", "my_chat_member"}}
		if !reflect.DeepEqual(polls[0].params, want) || polls[1].params["offset"] != float64(12) || polls[0].token != token {
			t.Fatalf("asked %+v", polls)
		}
		r.m.Stop()
		if !slices.Equal(atPublish, []string{"", "11"}) || !slices.Equal(r.pub.texts(), []string{"one", "two"}) {
			t.Fatalf("published %v with cursors %v", r.pub.texts(), atPublish)
		}
		// A restart asks only for what was not handled.
		r.manager(t).Start(context.Background())
		eventually(t, "asked again", func() bool { return len(r.api.asks("getUpdates")) == 3 })
		if got := r.api.asks("getUpdates")[2].params["offset"]; got != float64(12) {
			t.Fatalf("offset = %v", got)
		}
	})

	t.Run("a failed publish is asked again", func(t *testing.T) {
		r := newRig(t)
		var atPublish []string
		r.pub.fail = 1
		r.pub.on = func() { atPublish = append(atPublish, r.cursor()) }
		r.api.push(private(10, ownerID, "Ana", "one"), private(11, ownerID, "Ana", "two"))
		r.start(t)
		eventually(t, "both handled", func() bool { return r.cursor() == "12" })
		r.m.Stop()
		if !slices.Equal(r.pub.texts(), []string{"one", "one", "two"}) || !slices.Equal(atPublish, []string{"", "", "11"}) {
			t.Fatalf("published %v with cursors %v", r.pub.texts(), atPublish)
		}
		if !slices.Equal(r.waited(), []time.Duration{time.Second}) {
			t.Fatalf("waited %v", r.waited())
		}
	})

	for _, code := range []int{401, 404} {
		// A name of its own each: a repeated one gets a "#", which cuts the database's path short.
		t.Run(fmt.Sprintf("a rejected token %d ends the reading", code), func(t *testing.T) {
			r := newRig(t)
			r.api.plan("getUpdates", refusal(code, "Unauthorized"))
			r.start(t)
			eventually(t, "the account is in error", func() bool { return r.account(t).Status == sources.StatusError })
			time.Sleep(50 * time.Millisecond)
			if got := r.account(t).LastError; got != "Telegram rejected the bot's token" || len(r.api.asks("getUpdates")) != 1 {
				t.Fatalf("%d: %q after %d polls", code, got, len(r.api.asks("getUpdates")))
			}
		})
	}

	t.Run("another reader", func(t *testing.T) {
		r := newRig(t)
		r.api.plan("getUpdates", refusal(409, "Conflict: terminated by other getUpdates request"))
		r.start(t)
		eventually(t, "the account is in error", func() bool { return r.account(t).Status == sources.StatusError })
		if got := r.account(t).LastError; got != "Another program is reading this bot's messages" {
			t.Fatalf("error = %q", got)
		}
		// It goes on trying, and the error goes once it reads again.
		r.api.push(private(10, ownerID, "Ana", "one"))
		eventually(t, "connected again", func() bool {
			a := r.account(t)
			return a.Status == sources.StatusConnected && a.LastError == ""
		})
	})

	t.Run("waits after a failure", func(t *testing.T) {
		r := newRig(t)
		drop := reply{drop: true}
		busy := refusal(429, "Too Many Requests: retry after 7")
		busy.body = `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":7}}`
		r.api.plan("getUpdates", drop, drop, drop, drop, drop, drop, drop, drop, result("[]"), drop, busy)
		r.start(t)
		eventually(t, "past the script", func() bool { return len(r.api.asks("getUpdates")) == 12 })
		want := []time.Duration{1, 2, 4, 8, 16, 32, 60, 60, 1, 7}
		for i := range want {
			want[i] *= time.Second
		}
		if !slices.Equal(r.waited(), want) {
			t.Fatalf("waited %v, want %v", r.waited(), want)
		}
	})

	t.Run("a reader of a token since changed ends", func(t *testing.T) {
		r := newRig(t)
		r.pub.on = func() { r.change(t) }
		r.api.push(private(10, ownerID, "Ana", "one"), private(11, ownerID, "Ana", "two"))
		r.start(t)
		eventually(t, "published", func() bool { return len(r.pub.texts()) > 0 })
		time.Sleep(50 * time.Millisecond)
		if !slices.Equal(r.pub.texts(), []string{"one"}) || r.cursor() != "" || len(r.api.asks("getUpdates")) != 1 {
			t.Fatalf("published %v, cursor %q, %d polls", r.pub.texts(), r.cursor(), len(r.api.asks("getUpdates")))
		}
	})

	for _, code := range []int{401, 409} {
		t.Run(fmt.Sprintf("an old token answered %d marks nothing", code), func(t *testing.T) {
			r := newRig(t)
			late := refusal(code, "no")
			late.after = make(chan struct{})
			r.api.plan("getUpdates", late)
			r.start(t)
			eventually(t, "reading", func() bool { return len(r.api.asks("getUpdates")) == 1 })
			r.change(t)
			close(late.after)
			time.Sleep(50 * time.Millisecond)
			a := r.account(t)
			if a.Status != sources.StatusConnected || a.LastError != "" || len(r.api.asks("getUpdates")) != 1 {
				t.Fatalf("%s %q after %d polls", a.Status, a.LastError, len(r.api.asks("getUpdates")))
			}
		})
	}

	t.Run("stopped in the middle of a publish", func(t *testing.T) {
		r := newRig(t)
		r.pub.hold = true
		r.api.push(private(10, ownerID, "Ana", "one"))
		r.start(t)
		eventually(t, "publishing", func() bool { return len(r.pub.texts()) == 1 })
		r.m.Stop()
		if r.cursor() != "" {
			t.Fatalf("cursor = %q", r.cursor())
		}
		r.pub.mu.Lock()
		r.pub.hold = false
		r.pub.mu.Unlock()
		r.manager(t).Start(context.Background())
		eventually(t, "handled", func() bool { return r.cursor() == "11" })
		if !slices.Equal(r.pub.texts(), []string{"one", "one"}) {
			t.Fatalf("published %v", r.pub.texts())
		}
	})

	t.Run("a restart that cannot look the bot up tries again", func(t *testing.T) {
		r := newRig(t)
		r.start(t)
		eventually(t, "reading", func() bool { return len(r.api.asks("getUpdates")) == 1 })
		rename := func(from, to string) {
			t.Helper()
			if _, err := r.db.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
				t.Fatal(err)
			}
		}
		// The list of bots counts their chats, so it fails without that table.
		rename("source_chats", "away")
		r.change(t)
		r.m.Restart(r.id)
		eventually(t, "tried twice", func() bool { return len(r.waited()) >= 2 })
		rename("away", "source_chats")
		eventually(t, "reading with the new token", func() bool { return len(r.api.asks("getUpdates")) == 2 })
		if got := r.waited()[:2]; !slices.Equal(got, []time.Duration{time.Second, 2 * time.Second}) {
			t.Fatalf("waited %v", got)
		}
	})

	t.Run("a new token and a removed bot", func(t *testing.T) {
		r := newRig(t)
		r.start(t)
		eventually(t, "reading", func() bool { return len(r.api.asks("getUpdates")) == 1 })
		r.seal(t, "42:other-token")
		r.m.Restart(r.id)
		eventually(t, "reading with the new one", func() bool { return len(r.api.asks("getUpdates")) == 2 })
		if got := r.api.asks("getUpdates")[1].token; got != "42:other-token" {
			t.Fatalf("token = %q", got)
		}
		if _, err := r.db.Exec(`DELETE FROM sources WHERE id = ?`, r.id); err != nil {
			t.Fatal(err)
		}
		r.m.Restart(r.id)
		r.api.push(private(10, ownerID, "Ana", "one"))
		time.Sleep(50 * time.Millisecond)
		if n := len(r.api.asks("getUpdates")); n != 2 || len(r.pub.texts()) != 0 {
			t.Fatalf("still reading: %d polls, %v", n, r.pub.texts())
		}
	})

	t.Run("a token that cannot be read is told", func(t *testing.T) {
		r := newRig(t)
		if _, err := r.db.Exec(`UPDATE sources SET credentials = x'00' WHERE id = ?`, r.id); err != nil {
			t.Fatal(err)
		}
		r.start(t)
		eventually(t, "the account is in error", func() bool { return r.account(t).Status == sources.StatusError })
		if got := r.account(t).LastError; got != "The stored token could not be read; set the bot again" || len(r.api.asks("")) != 0 {
			t.Fatalf("%q, asked %v", got, r.api.asks(""))
		}
	})

	t.Run("a disconnected bot is not read", func(t *testing.T) {
		r := newRig(t)
		if _, err := r.db.Exec(`UPDATE sources SET status = 'disconnected' WHERE id = ?`, r.id); err != nil {
			t.Fatal(err)
		}
		r.start(t)
		r.m.Restart(r.id)
		time.Sleep(50 * time.Millisecond)
		if got := r.api.asks(""); len(got) != 0 {
			t.Fatalf("asked %v", got)
		}
	})

	t.Run("a token is checked before it is kept", func(t *testing.T) {
		r := newRig(t)
		ctx := context.Background()
		if id, name, err := r.m.Check(ctx, " "+token+" "); err != nil || id != 42 || name != botName {
			t.Fatalf("Check = %d, %q, %v", id, name, err)
		}
		r.api.plan("getMe", refusal(401, "Unauthorized"), refusal(404, "Not Found"))
		for _, bad := range []string{token, token, "nonsense", "42:../../etc", "42:a/getUpdates?x=1"} {
			if _, _, err := r.m.Check(ctx, bad); !errors.Is(err, ErrBadToken) {
				t.Fatalf("Check(%q) = %v", bad, err)
			}
		}
		// What is not a token never reaches the address of a request.
		if n := len(r.api.asks("")); n != 3 {
			t.Fatalf("%d requests", n)
		}
		r.api.plan("getMe", refusal(500, "Internal Server Error"))
		if _, _, err := r.m.Check(ctx, token); err == nil || errors.Is(err, ErrBadToken) {
			t.Fatalf("a failure of Telegram says nothing of the token: %v", err)
		}
	})
}

func TestStrangers(t *testing.T) {
	r := newRig(t)
	member := func(updateID int64, chat map[string]any, state map[string]any) string {
		return marshal(map[string]any{"update_id": updateID, "my_chat_member": map[string]any{
			"date": 1797076800, "chat": chat, "from": map[string]any{"id": 8, "first_name": "Eve"}, "new_chat_member": state,
		}})
	}
	super := map[string]any{"id": -1000000000123, "type": "supergroup", "title": "Club"}
	r.api.push(
		private(10, 8, "Eve", "let me in"),
		member(11, super, map[string]any{"status": "member"}),
		member(12, map[string]any{"id": -55, "type": "group", "title": "Old club"}, map[string]any{"status": "administrator"}),
		member(13, map[string]any{"id": -1000000000124, "type": "channel", "title": "News"}, map[string]any{"status": "left"}),
		member(14, map[string]any{"id": 9, "type": "private", "first_name": "Zed"}, map[string]any{"status": "member"}),
		member(15, map[string]any{"id": -56, "type": "group", "title": "Gone"}, map[string]any{"status": "restricted", "is_member": false}),
		// The owner in a group that was not granted.
		marshal(map[string]any{"update_id": 16, "message": map[string]any{
			"message_id": 5, "date": 1797076800, "text": "/ping", "from": map[string]any{"id": ownerID, "first_name": "Ana"}, "chat": super,
		}}),
	)
	r.start(t)
	eventually(t, "all handled", func() bool { return r.cursor() == "17" })
	r.m.Stop()

	met, _ := r.owners.seen()
	var got []sources.Chat
	for _, c := range met {
		if c.LastMessageAt == nil || c.LastMessageAt.Unix() != 1797076800 {
			t.Fatalf("no time on %+v", c)
		}
		c.LastMessageAt = nil
		got = append(got, c)
	}
	club := sources.Chat{Ref: "channel:123", Name: "Club", Kind: sources.ChatGroup}
	want := []sources.Chat{
		{Ref: "user:8", Name: "Eve", Kind: sources.ChatPerson},
		club,
		{Ref: "chat:55", Name: "Old club", Kind: sources.ChatGroup},
		club,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %+v", got)
	}
	if len(r.pub.texts()) != 0 {
		t.Fatalf("published %v", r.pub.texts())
	}
	for _, a := range r.api.asks("") {
		if a.method != "getUpdates" {
			t.Fatalf("answered a stranger with %s", a.method)
		}
	}
}

func TestStart(t *testing.T) {
	const code = "K7mQ2"
	cases := []struct {
		name    string
		update  string
		linked  []string
		answers int
	}{
		{"the right code", private(10, 8, "Bea", "/start "+code), []string{code + " 8 Bea"}, 1},
		{"a wrong code", private(10, 8, "Bea", "/start nope"), []string{"nope 8 Bea"}, 0},
		{"the bot named", private(10, 8, "Bea", "/start@helper_bot "+code), []string{code + " 8 Bea"}, 1},
		{"a stale one of the owner", private(10, ownerID, "Ana", "/start used"), []string{"used 7 Ana"}, 0},
		{"an edit", `{"update_id":10,"edited_message":{"message_id":1,"date":1797076800,"text":"/start K7mQ2",
			"from":{"id":7,"first_name":"Ana"},"chat":{"id":7,"type":"private"}}}`, nil, 0},
		{"another bot writing it", `{"update_id":10,"message":{"message_id":1,"date":1797076800,"text":"/start K7mQ2",
			"from":{"id":9,"is_bot":true,"first_name":"Bot"},"chat":{"id":9,"type":"private"}}}`, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.owners.code = code
			r.api.push(c.update)
			r.start(t)
			eventually(t, "handled", func() bool { return r.cursor() == "11" })
			r.m.Stop()
			_, linked := r.owners.seen()
			sent := r.api.asks("sendMessage")
			if !slices.Equal(linked, c.linked) || len(sent) != c.answers || len(r.pub.texts()) != 0 {
				t.Fatalf("linked %v, sent %+v, published %v", linked, sent, r.pub.texts())
			}
			if c.answers == 1 && (sent[0].params["chat_id"] != float64(8) || sent[0].params["text"] != "Connected. You can write to me here.") {
				t.Fatalf("answered %+v", sent[0].params)
			}
		})
	}

	t.Run("an owner nothing of whom is delivered", func(t *testing.T) {
		r := newRig(t)
		r.owners.code, r.owners.deaf = code, true
		r.api.push(private(10, 8, "Bea", "/start "+code))
		r.start(t)
		eventually(t, "handled", func() bool { return r.cursor() == "11" })
		r.m.Stop()
		if sent := r.api.asks("sendMessage"); len(sent) != 1 || sent[0].params["text"] != "Connected." {
			t.Fatalf("answered %+v", sent)
		}
	})

	t.Run("a failure to link is tried again", func(t *testing.T) {
		r := newRig(t)
		r.owners.code, r.owners.linkErr = code, 1
		r.api.push(private(10, 8, "Bea", "/start "+code))
		r.start(t)
		eventually(t, "handled", func() bool { return r.cursor() == "11" })
		r.m.Stop()
		if _, linked := r.owners.seen(); len(linked) != 2 || len(r.api.asks("sendMessage")) != 1 {
			t.Fatalf("linked %v", linked)
		}
	})
}
