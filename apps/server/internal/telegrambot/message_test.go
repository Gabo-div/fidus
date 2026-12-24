package telegrambot

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

func TestDescribes(t *testing.T) {
	const (
		ana     = `"from":{"id":7,"first_name":"Ana","last_name":"Diaz","username":"ana"}`
		dm      = `"chat":{"id":7,"type":"private","first_name":"Ana","last_name":"Diaz"}`
		club    = `"chat":{"id":-1000000000123,"type":"supergroup","title":"Club"}`
		head    = `"message_id":31,"date":1797076800,`
		sentAt  = 1797076800
		said    = head + ana + "," + dm
		grouped = head + ana + "," + club
	)
	base := transport.Message{
		ChatRef: "user:7", ChatName: "Ana Diaz", ChatKind: sources.ChatPerson, ID: "31", SenderRef: "user:7",
		SenderName: "Ana Diaz", SenderUsername: "ana", FromOwner: true, SentAt: time.Unix(sentAt, 0).UTC(), Text: "hello",
	}
	with := func(change func(*transport.Message)) *transport.Message {
		m := base
		change(&m)
		return &m
	}
	inClub := func(m *transport.Message) {
		m.ChatRef, m.ChatName, m.ChatKind = "channel:123", "Club", sources.ChatGroup
	}
	notHers := func(m *transport.Message) {
		inClub(m)
		m.FromOwner, m.SenderRef, m.SenderName, m.SenderUsername = false, "", "", ""
	}
	file := func(kind transport.Kind, mime, name string, size int64, id string) *transport.Message {
		return with(func(m *transport.Message) {
			m.Text = ""
			m.Files = []transport.File{{Kind: kind, MIME: mime, Name: name, Size: size, Ref: []byte(`{"id":"` + id + `"}`)}}
		})
	}
	text := func(s string) string { b, _ := json.Marshal(s); return `"text":` + string(b) }
	says := func(written, want string) struct {
		name, json string
		want       *transport.Message
	} {
		return struct {
			name, json string
			want       *transport.Message
		}{written, said + "," + text(written), with(func(m *transport.Message) {
			m.Text = want
			if want != written {
				m.Written = written
			}
		})}
	}
	quoting := func(reply string) string { return said + `,"text":"hello","reply_to_message":{` + reply + `}` }
	quoted := func(q transport.Quoted) *transport.Message {
		return with(func(m *transport.Message) { m.Quoted = &q })
	}

	cases := []struct {
		name, json string
		want       *transport.Message // nil: not published
	}{
		{"the owner in private", said + `,"text":" hello "`, &base},
		{"the owner in a supergroup", grouped + `,"text":"hello"`, with(inClub)},
		{"the owner in a basic group", head + ana + `,"chat":{"id":-55,"type":"group","title":"Old"},"text":"hello"`,
			with(func(m *transport.Message) { m.ChatRef, m.ChatName, m.ChatKind = "chat:55", "Old", sources.ChatGroup })},
		{"the same name and username with another id",
			head + `"from":{"id":8,"first_name":"Ana","last_name":"Diaz","username":"ana"},` + club + `,"text":"hello"`,
			with(func(m *transport.Message) { inClub(m); m.FromOwner, m.SenderRef = false, "user:8" })},
		{"an anonymous admin", head + `"from":{"id":1087968824,"is_bot":true,"first_name":"Group"},` + club + `,"text":"hello",
			"sender_chat":{"id":-1000000000123,"type":"supergroup","title":"Club"}`, with(notHers)},
		{"the owner's name on a chat that speaks", grouped + `,"text":"hello","sender_chat":{"id":-1000000000999,"type":"channel"}`,
			with(notHers)},
		{"a channel's post", head + `"from":{"id":777000,"first_name":"Telegram"},` + club + `,"text":"hello",
			"sender_chat":{"id":-1000000000999,"type":"channel","title":"News"},"is_automatic_forward":true,
			"forward_origin":{"type":"channel"}`,
			with(func(m *transport.Message) { notHers(m); m.Forwarded = true })},
		{"a post through another bot", said + `,"text":"hello","via_bot":{"id":9,"is_bot":true,"first_name":"Gif"}`,
			with(func(m *transport.Message) { m.FromOwner, m.Forwarded = false, true })},
		{"sent for a business account by a bot", said + `,"text":"hello","sender_business_bot":{"id":9,"is_bot":true}`,
			with(func(m *transport.Message) { m.FromOwner, m.Forwarded = false, true })},
		{"what a guest bot posts", said + `,"text":"hello","guest_bot_caller_user":{"id":7}`,
			with(func(m *transport.Message) { m.FromOwner, m.Forwarded = false, true })},
		{"a forwarded text of the owner's", said + `,"text":"hello","forward_origin":{"type":"user","sender_user":{"id":7}}`,
			with(func(m *transport.Message) { m.FromOwner, m.Forwarded = false, true })},
		{"a photo, its largest size", said + `,"photo":[{"file_id":"s","width":90,"height":90,"file_size":10},
			{"file_id":"l","width":800,"height":800,"file_size":900}]`, file(transport.KindImage, "image/jpeg", "", 900, "l")},
		{"a video", said + `,"video":{"file_id":"v","mime_type":"video/mp4","file_name":"a.mp4","file_size":5}`,
			file(transport.KindVideo, "video/mp4", "a.mp4", 5, "v")},
		{"a video message", said + `,"video_note":{"file_id":"n","file_size":5}`, file(transport.KindVideo, "video/mp4", "", 5, "n")},
		{"an animation, which also comes as a document", said + `,"animation":{"file_id":"g","mime_type":"video/mp4","file_size":5},
			"document":{"file_id":"g","file_size":5}`, file(transport.KindGIF, "video/mp4", "", 5, "g")},
		{"audio", said + `,"audio":{"file_id":"a","mime_type":"audio/mpeg","file_name":"s.mp3","file_size":6}`,
			file(transport.KindAudio, "audio/mpeg", "s.mp3", 6, "a")},
		{"a voice note", said + `,"voice":{"file_id":"o","file_size":7}`, file(transport.KindVoice, "audio/ogg", "", 7, "o")},
		{"a sticker", said + `,"sticker":{"file_id":"k","file_size":3}`, file(transport.KindSticker, "image/webp", "", 3, "k")},
		{"a video sticker", said + `,"sticker":{"file_id":"k","is_video":true}`, file(transport.KindSticker, "video/webm", "", 0, "k")},
		{"an animated sticker", said + `,"sticker":{"file_id":"k","is_animated":true}`,
			file(transport.KindSticker, "application/x-tgsticker", "", 0, "k")},
		{"a document", said + `,"document":{"file_id":"d","mime_type":"application/pdf","file_name":"q.pdf","file_size":9}`,
			file(transport.KindDocument, "application/pdf", "q.pdf", 9, "d")},
		{"a caption", said + `,"caption":" look ","document":{"file_id":"d"}`, with(func(m *transport.Message) {
			m.Text, m.Files = "look", []transport.File{{Kind: transport.KindDocument, Ref: []byte(`{"id":"d"}`)}}
		})},
		{"an answer to the owner", quoting(said + `,"text":"first"`),
			quoted(transport.Quoted{MessageID: "31", By: transport.ByOwner, Text: "first"})},
		{"an answer to another", quoting(`"message_id":2,"from":{"id":8},` + dm + `,"caption":"theirs","voice":{"file_id":"o"}`),
			quoted(transport.Quoted{MessageID: "2", By: transport.ByOther, Text: "theirs",
				Files: []transport.File{{Kind: transport.KindVoice, MIME: "audio/ogg", Ref: []byte(`{"id":"o"}`)}}})},
		{"an answer to what the owner forwarded", quoting(said + `,"text":"first","forward_origin":{"type":"hidden_user"}`),
			quoted(transport.Quoted{MessageID: "31", By: transport.ByOther, Text: "first"})},
		{"an answer to the bot itself", quoting(`"message_id":3,"from":{"id":42,"is_bot":true},` + dm + `,"text":"done"`),
			quoted(transport.Quoted{MessageID: "3", By: transport.ByUnknown, Text: "done"})},
		{"an answer to a service message", quoting(`"message_id":4,` + ana + "," + dm), &base},
		{"an answer to a message of another chat", quoting(`"message_id":4,` + ana + "," + club + `,"text":"there"`), &base},
		says("/ping@helper_bot one  two", "/ping one  two"),
		says("/PING@Helper_Bot", "/PING"),
		says("/ping@helper_bot\nweekly", "/ping\nweekly"),
		says("/ping\nweekly", "/ping\nweekly"),
		says("/ping  @helper_bot", "/ping  @helper_bot"),
		says("@helper_bot /ping now", "@helper_bot /ping now"),
		says("/ping@other_bot", "/ping@other_bot"),
		says("@helper_bot are you there", "@helper_bot are you there"),
		says("try /ping@helper_bot", "try /ping@helper_bot"),
		{"a service message", grouped + `,"new_chat_members":[{"id":42,"is_bot":true}]`, nil},
		{"a location", said + `,"location":{"latitude":1,"longitude":2}`, nil},
		{"one not sent yet", `"message_id":0,"date":1797076800,` + ana + "," + dm + `,"text":"hello"`, nil},
	}
	me := identity{id: 42, username: botName}
	read := func(t *testing.T, body string) *message {
		var msg message
		if err := json.Unmarshal([]byte("{"+body+"}"), &msg); err != nil {
			t.Fatal(err)
		}
		return &msg
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := describe(read(t, c.json), false, ownerID, me)
			if c.want == nil {
				if ok {
					t.Fatalf("published %+v", got)
				}
				return
			}
			if !ok || !reflect.DeepEqual(got, *c.want) {
				t.Fatalf("got  %+v %+v\nwant %+v %+v", got, got.Quoted, *c.want, c.want.Quoted)
			}
		})
	}
	t.Run("edited", func(t *testing.T) {
		got, ok := describe(read(t, said+`,"text":"hello"`), true, ownerID, me)
		if !ok || !got.Edited || !got.FromOwner {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("nobody has pressed Start", func(t *testing.T) {
		got, ok := describe(read(t, head+`"chat":{"id":-55,"type":"group"},"text":"hello"`), false, 0, me)
		if !ok || got.FromOwner || got.SenderRef != "" {
			t.Fatalf("got %+v", got)
		}
	})
}
