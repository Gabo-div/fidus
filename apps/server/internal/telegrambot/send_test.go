package telegrambot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var nothingSent = []error{transport.ErrRefused, transport.ErrUnsupported, transport.ErrNotConnected,
	transport.ErrUnknownChat, transport.ErrNotSent}

// mayHaveGone tells an error after which the outbox cannot say that nothing happened.
func mayHaveGone(err error) bool {
	for _, sure := range nothingSent {
		if errors.Is(err, sure) {
			return false
		}
	}
	return err != nil
}

func TestSends(t *testing.T) {
	file := func(kind transport.Kind, f transport.OutFile) *transport.OutFile {
		f.Kind, f.Data = kind, []byte("bytes")
		return &f
	}
	quote := &transport.Target{MessageID: "9"}
	cases := []struct {
		name         string
		out          transport.Outgoing
		method       string
		fields       map[string]any
		part, partAs string
	}{
		{"text to a person", transport.Outgoing{ChatRef: "user:7", Text: "hi"}, "sendMessage",
			map[string]any{"chat_id": 7.0, "text": "hi", "link_preview_options": map[string]any{"is_disabled": true}}, "", ""},
		{"a quote in a supergroup", transport.Outgoing{ChatRef: "channel:123", Text: "hi", Quote: quote}, "sendMessage",
			map[string]any{"chat_id": -1000000000123.0, "text": "hi", "link_preview_options": map[string]any{"is_disabled": true},
				"reply_parameters": map[string]any{"message_id": 9.0}}, "", ""},
		{"a picture", transport.Outgoing{ChatRef: "chat:55", Text: "look", Quote: quote, File: file(transport.KindImage, transport.OutFile{})},
			"sendPhoto", map[string]any{"chat_id": "-55", "caption": "look", "reply_parameters": `{"message_id":9}`}, "photo", "photo.jpg"},
		{"a video", transport.Outgoing{ChatRef: "user:7", File: file(transport.KindVideo,
			transport.OutFile{Name: "clip.mp4", Seconds: 2.6, Width: 640, Height: 480})},
			"sendVideo", map[string]any{"chat_id": "7", "duration": "3", "width": "640", "height": "480", "supports_streaming": "true"},
			"video", "clip.mp4"},
		{"a GIF", transport.Outgoing{ChatRef: "user:7", File: file(transport.KindGIF, transport.OutFile{})},
			"sendAnimation", map[string]any{"chat_id": "7"}, "animation", "animation.mp4"},
		{"audio", transport.Outgoing{ChatRef: "user:7", File: file(transport.KindAudio, transport.OutFile{Name: "s.mp3", Seconds: 4})},
			"sendAudio", map[string]any{"chat_id": "7", "duration": "4"}, "audio", "s.mp3"},
		{"a voice note", transport.Outgoing{ChatRef: "user:7", File: file(transport.KindVoice, transport.OutFile{Seconds: -1})},
			"sendVoice", map[string]any{"chat_id": "7"}, "voice", "voice.ogg"},
		{"a sticker", transport.Outgoing{ChatRef: "user:7", File: file(transport.KindSticker, transport.OutFile{Name: "x.png"})},
			"sendSticker", map[string]any{"chat_id": "7"}, "sticker", "sticker.webp"},
		{"a document", transport.Outgoing{ChatRef: "user:7", Text: "the report",
			File: file(transport.KindDocument, transport.OutFile{Name: "r.pdf", MIME: "application/pdf"})},
			"sendDocument", map[string]any{"chat_id": "7", "caption": "the report", "disable_content_type_detection": "true"},
			"document", "r.pdf"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			id, err := r.m.Send(context.Background(), r.id, c.out)
			calls := r.api.asks("")
			if err != nil || id != "501" || len(calls) != 1 {
				t.Fatalf("Send = %q, %v; asked %+v", id, err, calls)
			}
			got := calls[0]
			if got.method != c.method || got.token != token || !reflect.DeepEqual(got.params, c.fields) {
				t.Fatalf("asked %s %+v, want %s %+v", got.method, got.params, c.method, c.fields)
			}
			if c.part != "" && (len(got.files) != 1 || got.files[c.part] != upload{name: c.partAs, data: "bytes"}) {
				t.Fatalf("files %+v", got.files)
			}
		})
	}

	t.Run("changes", func(t *testing.T) {
		r := newRig(t)
		ctx := context.Background()
		target := transport.Target{MessageID: "9"}
		own, filed := transport.Own{MessageID: "9"}, transport.Own{MessageID: "9", HasFile: true}
		for _, err := range []error{
			r.m.React(ctx, r.id, "user:7", target, "👍"),
			r.m.React(ctx, r.id, "user:7", target, ""),
			r.m.Edit(ctx, r.id, "user:7", own, "new"),
			r.m.Edit(ctx, r.id, "user:7", filed, "new"),
			r.m.Delete(ctx, r.id, "chat:55", own),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		var got []string
		for _, a := range r.api.asks("") {
			body, _ := json.Marshal(a.params)
			got = append(got, a.method+" "+string(body))
		}
		want := []string{
			`setMessageReaction {"chat_id":7,"message_id":9,"reaction":[{"emoji":"👍","type":"emoji"}]}`,
			`setMessageReaction {"chat_id":7,"message_id":9,"reaction":[]}`,
			`editMessageText {"chat_id":7,"link_preview_options":{"is_disabled":true},"message_id":9,"text":"new"}`,
			`editMessageCaption {"caption":"new","chat_id":7,"message_id":9}`,
			`deleteMessage {"chat_id":-55,"message_id":9}`,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("asked %v", got)
		}
		// An edit already made is no failure.
		r.api.plan("editMessageText", refusal(400, "Bad Request: message is not modified: specified new message content"))
		if err := r.m.Edit(ctx, r.id, "user:7", own, "new"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("what cannot be sent", func(t *testing.T) {
		r := newRig(t)
		ctx := context.Background()
		cases := []struct {
			out  transport.Outgoing
			want error
		}{
			{transport.Outgoing{ChatRef: "user:7", File: file(transport.KindSoundSticker, transport.OutFile{})}, transport.ErrUnsupported},
			{transport.Outgoing{ChatRef: "user:7", Text: "x", File: file(transport.KindSticker, transport.OutFile{})}, transport.ErrUnsupported},
			{transport.Outgoing{ChatRef: "123@g.us", Text: "x"}, transport.ErrUnknownChat},
			{transport.Outgoing{ChatRef: "user:-7", Text: "x"}, transport.ErrUnknownChat},
			{transport.Outgoing{ChatRef: "user:7", Text: "x", Quote: &transport.Target{MessageID: "abc"}}, transport.ErrRefused},
		}
		for _, c := range cases {
			if _, err := r.m.Send(ctx, r.id, c.out); !errors.Is(err, c.want) {
				t.Errorf("%+v: %v, want %v", c.out, err, c.want)
			}
		}
		if calls := r.api.asks(""); len(calls) != 0 {
			t.Fatalf("asked %+v", calls)
		}
		if r.m.Takes(transport.KindSticker, true) || !r.m.Takes(transport.KindSticker, false) ||
			!r.m.Takes(transport.KindDocument, true) || r.m.Takes(transport.KindSoundSticker, false) {
			t.Fatal("Takes")
		}
		first, fixed, err := r.m.NewSendID(r.id)
		second, _, _ := r.m.NewSendID(r.id)
		if err != nil || fixed || first == "" || first == second {
			t.Fatalf("NewSendID = %q %q, %v, %v", first, second, fixed, err)
		}
	})

	t.Run("how it failed", func(t *testing.T) {
		send := func(r *rig, ctx context.Context) []error {
			_, text := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7", Text: "x"})
			_, photo := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7", File: file(transport.KindImage, transport.OutFile{})})
			return []error{text, photo,
				r.m.React(ctx, r.id, "user:7", transport.Target{MessageID: "9"}, "👍"),
				r.m.Edit(ctx, r.id, "user:7", transport.Own{MessageID: "9"}, "new"),
				r.m.Delete(ctx, r.id, "user:7", transport.Own{MessageID: "9"}),
			}
		}
		every := func(r *rig, p reply) {
			for _, method := range []string{"sendMessage", "sendPhoto", "setMessageReaction", "editMessageText", "deleteMessage"} {
				r.api.plan(method, p)
			}
		}
		check := func(t *testing.T, got []error, want error) {
			t.Helper()
			for i, err := range got {
				if want == nil && !mayHaveGone(err) || want != nil && !errors.Is(err, want) {
					t.Errorf("call %d: %v", i, err)
				}
			}
		}
		for name, c := range map[string]struct {
			reply reply
			want  error // nil: it may have happened
		}{
			"bad request":        {refusal(400, "Bad Request: chat not found"), transport.ErrRefused},
			"forbidden":          {refusal(403, "Forbidden: bot was blocked by the user"), transport.ErrRefused},
			"not found":          {refusal(404, "Not Found"), transport.ErrRefused},
			"too large":          {reply{status: 413, body: "<html>too large</html>"}, transport.ErrRefused},
			"too many":           {refusal(429, "Too Many Requests"), transport.ErrRefused},
			"token":              {refusal(401, "Unauthorized"), transport.ErrNotConnected},
			"a server error":     {refusal(500, "Internal Server Error"), nil},
			"a gateway's page":   {reply{status: 502, body: "<html>bad gateway</html>"}, nil},
			"a redirect":         {reply{status: 307, header: http.Header{"Location": {"/elsewhere"}}}, nil},
			"a lost connection":  {reply{drop: true}, nil},
			"an unreadable body": {reply{body: "{"}, nil},
		} {
			t.Run(name, func(t *testing.T) {
				r := newRig(t)
				every(r, c.reply)
				check(t, send(r, context.Background()), c.want)
				if n := len(r.api.asks("")); n != 5 {
					t.Fatalf("%d requests: each is made once", n)
				}
			})
		}
		t.Run("a timeout after the request left", func(t *testing.T) {
			r := newRig(t)
			every(r, reply{hang: true})
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			_, err := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7", Text: "x"})
			if !mayHaveGone(err) {
				t.Fatal(err)
			}
		})
		t.Run("no connection", func(t *testing.T) {
			r := newRig(t)
			r.api.Listener.Close()
			check(t, send(r, context.Background()), transport.ErrNotSent)
		})
		t.Run("given up before", func(t *testing.T) {
			r := newRig(t)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7", Text: "x"})
			if !errors.Is(err, transport.ErrNotSent) || len(r.api.asks("")) != 0 {
				t.Fatal(err)
			}
		})
		t.Run("no token any more", func(t *testing.T) {
			r := newRig(t)
			if _, err := r.db.Exec(`UPDATE sources SET credentials = NULL WHERE id = ?`, r.id); err != nil {
				t.Fatal(err)
			}
			check(t, send(r, context.Background()), transport.ErrNotConnected)
		})
		t.Run("sent without an id", func(t *testing.T) {
			r := newRig(t)
			r.api.plan("sendMessage", result(`{"message_id":0}`))
			_, err := r.m.Send(context.Background(), r.id, transport.Outgoing{ChatRef: "user:7", Text: "x"})
			if !mayHaveGone(err) {
				t.Fatal(err)
			}
		})
	})
}

func TestDownloads(t *testing.T) {
	doc := func(size int64) transport.File {
		return transport.File{Kind: transport.KindDocument, Size: size, Ref: []byte(`{"id":"FILE"}`)}
	}
	found := result(`{"file_id":"FILE","file_size":5,"file_path":"documents/file_1.pdf"}`)
	cases := []struct {
		name      string
		file      transport.File
		max       int64
		info, get *reply
		want      error
		requests  int
	}{
		{"getFile, then the file", doc(5), 5, &found, &reply{body: "bytes"}, nil, 2},
		{"declared larger than asked", doc(6), 5, nil, nil, transport.ErrTooLarge, 0},
		{"larger than a bot may have", doc(20<<20 + 1), 1 << 30, nil, nil, transport.ErrTooLarge, 0},
		{"said larger by Telegram", doc(0), 4, &found, nil, transport.ErrTooLarge, 1},
		{"larger than said", doc(0), 4, &reply{body: `{"ok":true,"result":{"file_path":"a"}}`}, &reply{body: "bytes"}, transport.ErrTooLarge, 2},
		{"too big for the Bot API", doc(0), 1 << 30, new(refusal(400, "Bad Request: file is too big")), nil, transport.ErrTooLarge, 1},
		{"a file no longer there", doc(5), 9, new(refusal(400, "Bad Request: wrong file_id or the file is temporarily unavailable")), nil,
			transport.ErrGone, 1},
		{"an expired path", doc(5), 9, &found, &reply{status: 404, body: "Not Found"}, transport.ErrGone, 2},
		{"a path out of the files", doc(5), 9, new(result(`{"file_path":"../bot1:x/getMe"}`)), nil, transport.ErrGone, 1},
		{"a rejected token", doc(5), 9, new(refusal(401, "Unauthorized")), nil, transport.ErrNotConnected, 1},
		{"not ours", transport.File{Ref: []byte(`{"peer":"user"}`)}, 9, nil, nil, transport.ErrGone, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			if c.info != nil {
				r.api.plan("getFile", *c.info)
			}
			if c.get != nil {
				r.api.plan("file", *c.get)
			}
			data, err := r.m.Download(context.Background(), r.id, c.file, c.max)
			calls := r.api.asks("")
			if c.want == nil && (err != nil || string(data) != "bytes" || calls[0].params["file_id"] != "FILE" ||
				calls[1].params["path"] != "documents/file_1.pdf" || calls[1].token != token) {
				t.Fatalf("Download = %q, %v, asked %+v", data, err, calls)
			}
			if c.want != nil && (!errors.Is(err, c.want) || data != nil) {
				t.Fatalf("Download = %q, %v", data, err)
			}
			if len(calls) != c.requests {
				t.Fatalf("asked %+v", calls)
			}
		})
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTheTokenStaysInside(t *testing.T) {
	logged := &lockedBuffer{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })

	var followed atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	t.Cleanup(elsewhere.Close)

	var errs []error
	everything := func(r *rig) {
		ctx := context.Background()
		_, _, check := r.m.Check(ctx, token)
		_, send := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7", Text: "x"})
		_, upload := r.m.Send(ctx, r.id, transport.Outgoing{ChatRef: "user:7",
			File: &transport.OutFile{Kind: transport.KindDocument, Data: []byte("x")}})
		_, download := r.m.Download(ctx, r.id, transport.File{Ref: []byte(`{"id":"FILE"}`)}, 10)
		errs = append(errs, check, send, upload, download,
			r.m.React(ctx, r.id, "user:7", transport.Target{MessageID: "9"}, "👍"),
			r.m.Edit(ctx, r.id, "user:7", transport.Own{MessageID: "9"}, "new"),
			r.m.Delete(ctx, r.id, "user:7", transport.Own{MessageID: "9"}))
	}
	methods := []string{"getMe", "sendMessage", "sendDocument", "getFile", "file", "setMessageReaction", "editMessageText", "deleteMessage"}
	// A platform that repeats the token in what it says.
	echo := "Bad Request: no bot " + token
	for _, p := range []reply{
		refusal(400, echo), refusal(401, echo), refusal(500, echo), {drop: true}, {body: token},
		{status: 307, header: http.Header{"Location": {elsewhere.URL + "/bot" + token}}},
	} {
		r := newRig(t)
		for _, method := range methods {
			r.api.plan(method, p)
		}
		if p.status != 401 {
			r.api.plan("file", p)
		}
		everything(r)
		// And the reading, which logs what goes wrong.
		r.api.plan("getUpdates", p)
		r.start(t)
		eventually(t, "polled", func() bool { return len(r.api.asks("getUpdates")) > 0 })
		time.Sleep(20 * time.Millisecond)
		r.m.Stop()
	}
	r := newRig(t)
	r.api.Listener.Close()
	everything(r)
	r.start(t)
	eventually(t, "tried", func() bool { return len(r.waited()) > 2 })
	r.m.Stop()

	for _, err := range errs {
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("error says %v", err)
		}
	}
	if len(errs) == 0 || errs[0] == nil {
		t.Fatal("nothing failed")
	}
	if out := logged.String(); !strings.Contains(out, "telegrambot") || strings.Contains(out, "secret") {
		t.Errorf("logged: %.600s", out)
	}
	if followed.Load() != 0 {
		t.Error("a redirect was followed")
	}
}
