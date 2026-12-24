package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// platform is a transport that records what it is told to do and answers what the test says.
type platform struct {
	mu   sync.Mutex
	n    int
	sent []transport.Outgoing
	did  []string
	err  error
	// hold, when set, keeps Send going until it is closed.
	hold chan struct{}
}

func (p *platform) NewSendID(int64) (string, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return fmt.Sprintf("s%d", p.n), true, nil
}

func (p *platform) Send(ctx context.Context, _ int64, m transport.Outgoing) (string, error) {
	p.mu.Lock()
	p.sent = append(p.sent, m)
	hold, err := p.hold, p.err
	p.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if err != nil {
		return "", err
	}
	return m.SendID, nil
}

func (p *platform) act(what string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.did = append(p.did, what)
	return p.err
}

func (p *platform) React(_ context.Context, _ int64, _ string, to transport.Target, emoji string) error {
	return p.act("react " + to.MessageID + " " + emoji)
}

func (p *platform) Edit(_ context.Context, _ int64, _ string, m transport.Own, text string) error {
	return p.act("edit " + m.MessageID + " " + text)
}

func (p *platform) Delete(_ context.Context, _ int64, _ string, m transport.Own) error {
	return p.act("delete " + m.MessageID)
}

func (p *platform) Takes(transport.Kind, bool) bool { return true }

func (p *platform) Kinds() []transport.Kind {
	return []transport.Kind{transport.KindImage, transport.KindDocument}
}

func (p *platform) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

// meanwhile runs then before the first of the body is read.
type meanwhile struct {
	r    io.Reader
	then func()
}

func (m *meanwhile) Read(p []byte) (int, error) {
	if m.then != nil {
		m.then()
		m.then = nil
	}
	return m.r.Read(p)
}

// unread fails the test if a body that must not be read is.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

type answered struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

func TestMessages(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- b.outbox.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	<-b.outbox.Ready()

	b.chat(numbered, "+58 412 5550199", "person")
	caps := []integrations.Capability{integrations.EventsMessages, integrations.SendReply, integrations.SendStart,
		integrations.SendMedia, integrations.React, integrations.OwnEdit}
	program := func(name string) int64 {
		t.Helper()
		in, err := b.store.Create(ctx, name, integrations.Manifest{Capabilities: caps})
		b.check(err)
		ask := false
		_, err = b.store.SetGrant(ctx, in.ID, integrations.GrantInput{SourceID: b.source, AllChats: true,
			Capabilities: caps, AskFirst: &ask}, integrations.WithCode)
		b.check(err)
		_, _, err = b.store.IssueKey(ctx, in.ID, 0, integrations.WithCode)
		b.check(err)
		return in.ID
	}
	id, other := program("A"), program("B")
	b.publish(b.said("m1", "look"))
	page := b.poll(id, `{"wait": 0}`)
	event := page.Events[0]
	// Acknowledged, so that a pause has nothing waiting to drop.
	b.poll(id, `{"cursor": "`+page.Cursor+`", "wait": 0}`)
	heard, _ := event["message_id"].(string)
	chatID := b.public(id, integrations.RefChat, numbered)

	do := func(id int64, method, path, body string, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		in, err := b.store.Get(ctx, id)
		b.check(err)
		req := httptest.NewRequest(method, Prefix+path, strings.NewReader(body))
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		rec := httptest.NewRecorder()
		b.server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), in, nil)))
		return rec
	}
	send := func(key, body string) *httptest.ResponseRecorder {
		return do(id, http.MethodPost, "/messages", body, "Idempotency-Key", key)
	}
	message := func(step string, rec *httptest.ResponseRecorder, status, reason string) answered {
		t.Helper()
		var out answered
		var fields map[string]any
		if err := errors.Join(json.Unmarshal(rec.Body.Bytes(), &out), json.Unmarshal(rec.Body.Bytes(), &fields)); err != nil ||
			rec.Code != http.StatusOK || len(fields) != 4 || !strings.HasPrefix(out.ID, "msg_") || out.Status != status ||
			out.Reason != reason || out.At != b.clock.Now().UTC().Format(time.RFC3339) {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		return out
	}
	done := func(step string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Errorf("%s: %d %s", step, rec.Code, rec.Body)
		}
	}
	fails := func(step string, rec *httptest.ResponseRecorder, status int, said, reason string) {
		t.Helper()
		gotSaid, gotReason := b.refusal(step, rec, status)
		if (said != "" && gotSaid != said) || gotReason != reason {
			t.Errorf("%s: %q %q", step, gotSaid, gotReason)
		}
	}

	reply := `{"chat": "` + chatID + `", "reply_to": "` + heard + `", "quote": true, "text": "done"}`
	first := message("a reply", send("k1", reply), "sent", "")
	if last := b.platform.sent[0]; last.Text != "done" || last.ChatRef != numbered || last.Quote == nil || last.Quote.MessageID != "m1" {
		t.Errorf("sent %+v", last)
	}
	if again := message("the same key", send("k1", reply), "sent", ""); again != first || len(b.platform.sent) != 1 {
		t.Errorf("sent twice: %+v, %d", again, len(b.platform.sent))
	}
	fails("the key for another request", send("k1", `{"chat": "`+chatID+`", "text": "else"}`), http.StatusConflict,
		"the idempotency key was used for another request", "")
	if got := message("read again", do(id, http.MethodGet, "/messages/"+first.ID, ""), "sent", ""); got != first {
		t.Errorf("read %+v, sent %+v", got, first)
	}
	fails("another's message", do(other, http.MethodGet, "/messages/"+first.ID, ""), http.StatusNotFound, "not found", "")
	fails("no such message", do(id, http.MethodGet, "/messages/msg_no", ""), http.StatusNotFound, "not found", "")

	done("edit", do(id, http.MethodPatch, "/messages/"+first.ID, `{"text": "fixed"}`))
	done("react", do(id, http.MethodPut, "/messages/"+heard+"/reaction", `{"emoji": "👍"}`))
	done("clear", do(id, http.MethodPut, "/messages/"+heard+"/reaction", `{"emoji": ""}`))
	done("delete", do(id, http.MethodDelete, "/messages/"+first.ID, ""))
	if want := []string{"edit s1 fixed", "react m1 👍", "react m1 ", "delete s1"}; !slices.Equal(b.platform.did, want) {
		t.Errorf("did %q", b.platform.did)
	}

	b.clock.Advance(time.Minute + time.Second)
	for _, c := range []struct {
		name, method, path, body, key string
		status                        int
		said                          string
	}{
		{"no key", "POST", "/messages", `{"chat": "` + chatID + `", "text": "x"}`, "", 422, "The idempotency key must be 1 to 100 visible ASCII characters"},
		{"nothing to say", "POST", "/messages", `{"chat": "` + chatID + `"}`, "k2", 422, "Send a text or a file"},
		{"an unknown chat", "POST", "/messages", `{"chat": "chat_no", "text": "x"}`, "k2", 404, "not found"},
		{"an unknown field", "POST", "/messages", `{"chat": "` + chatID + `", "txt": "x"}`, "k2", 400, "malformed request"},
		{"an edit to nothing", "PATCH", "/messages/" + first.ID, `{"text": " "}`, "", 422, "Write a text"},
		{"an edit of another's", "PATCH", "/messages/msg_no", `{"text": "x"}`, "", 404, "not found"},
		{"an edit of an event", "PATCH", "/messages/" + heard, `{"text": "x"}`, "", 404, "not found"},
		{"a long reaction", "PUT", "/messages/" + heard + "/reaction", `{"emoji": "` + strings.Repeat("👍", 5) + `"}`, "", 422, ""},
		{"no emoji", "PUT", "/messages/" + heard + "/reaction", `{}`, "", 422, ""},
		{"a reaction to nothing", "PUT", "/messages/msg_no/reaction", `{"emoji": "👍"}`, "", 404, "not found"},
		{"a wrong method", "POST", "/messages/" + first.ID, ``, "", 405, ""},
	} {
		fails(c.name, do(id, c.method, c.path, c.body, "Idempotency-Key", c.key), c.status, c.said, "")
	}
	if len(b.platform.did) != 4 || len(b.platform.sent) != 1 {
		t.Errorf("a refused request reached the platform: %q %d", b.platform.did, len(b.platform.sent))
	}

	upload := func(mime, body string) *httptest.ResponseRecorder {
		return do(id, http.MethodPost, "/files?name=q3.pdf", body, "Content-Type", mime)
	}
	held := func(step string, rec *httptest.ResponseRecorder, size int) string {
		t.Helper()
		var out struct {
			ID        string `json:"id"`
			Size      int    `json:"size"`
			ExpiresAt string `json:"expires_at"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusCreated ||
			!strings.HasPrefix(out.ID, "file_") || out.Size != size ||
			out.ExpiresAt != b.clock.Now().Add(10*time.Minute).UTC().Format(time.RFC3339) {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		return out.ID
	}
	fails("an empty file", upload("application/pdf", ""), http.StatusUnprocessableEntity, "The file is empty", "")
	file := held("a file", upload("application/pdf", "pdf"), 3)
	held("a second", upload("application/pdf", "two"), 3)
	fails("a third", upload("application/pdf", "3"), http.StatusTooManyRequests, "too many files are waiting", "")
	message("a file sent", send("k3", `{"chat": "`+chatID+`", "file": "`+file+`", "kind": "document", "text": "here"}`), "sent", "")
	if f := b.platform.sent[1].File; f == nil || f.Kind != transport.KindDocument || f.MIME != "application/pdf" ||
		f.Name != "q3.pdf" || string(f.Data) != "pdf" || b.platform.sent[1].Text != "here" {
		t.Errorf("sent %+v", b.platform.sent[1])
	}

	// A send the platform did not take is never reported as sent, and the others say what became of them.
	b.platform.fail(transport.ErrRefused)
	failed := message("refused by the platform", send("k4", `{"chat": "`+chatID+`", "text": "no"}`), "failed", "the platform refused it")
	message("read as failed", do(id, http.MethodGet, "/messages/"+failed.ID, ""), "failed", "the platform refused it")
	b.platform.fail(errors.New("timeout writing to 584125550199"))
	message("no answer", send("k5", `{"chat": "`+chatID+`", "text": "maybe"}`), "unknown",
		"no answer from the platform; it may have been sent")
	b.platform.fail(nil)
	kept := message("kept", send("k6", `{"chat": "`+chatID+`", "text": "mine"}`), "sent", "")
	for _, c := range []struct {
		err    error
		status int
		said   string
	}{
		{transport.ErrRefused, http.StatusBadGateway, "the platform refused it"},
		{transport.ErrUnsupported, http.StatusUnprocessableEntity, "the platform cannot do that"},
		{transport.ErrNotConnected, http.StatusServiceUnavailable, "the account is not connected"},
		{transport.ErrNotSent, http.StatusServiceUnavailable, "it could not be sent"},
		{errors.New("timeout writing to 584125550199"), http.StatusBadGateway, "no answer from the platform; it may have happened"},
	} {
		b.platform.fail(c.err)
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"react":  do(id, http.MethodPut, "/messages/"+heard+"/reaction", `{"emoji": "👍"}`),
			"edit":   do(id, http.MethodPatch, "/messages/"+kept.ID, `{"text": "x"}`),
			"delete": do(id, http.MethodDelete, "/messages/"+kept.ID, ""),
		} {
			fails(name+": "+c.err.Error(), rec, c.status, c.said, "")
		}
	}
	b.platform.fail(nil)

	// A platform that takes its time is answered for after a while, as still being sent.
	b.clock.Advance(time.Minute + time.Second)
	hold := make(chan struct{})
	b.platform.hold, b.server.wait = hold, 50*time.Millisecond
	slow := send("k7", `{"chat": "`+chatID+`", "text": "slow"}`)
	message("still going", slow, "sending", "")
	b.platform.mu.Lock()
	b.platform.hold = nil
	b.platform.mu.Unlock()
	close(hold)
	b.server.wait = sendWait

	b.grant(id, nil, integrations.EventsMessages, integrations.SendReply)
	fails("without react", do(id, http.MethodPut, "/messages/"+heard+"/reaction", `{"emoji": "👍"}`),
		http.StatusForbidden, "it does not have that permission", "capability")
	fails("without send.start", send("k8", `{"chat": "`+chatID+`", "text": "x"}`),
		http.StatusForbidden, "it does not have that permission", "capability")
	// Without AskFirst named, a new conversation has to ask the owner.
	b.grant(id, nil, caps...)
	b.clock.Advance(11 * time.Minute)
	// What waits for the owner is accepted, not done.
	for _, step := range []string{"asks first", "the same key again"} {
		rec := send("k9", `{"chat": "`+chatID+`", "text": "x"}`)
		var held answered
		if err := json.Unmarshal(rec.Body.Bytes(), &held); err != nil || rec.Code != http.StatusAccepted ||
			!strings.HasPrefix(held.ID, "msg_") || held.Status != "waiting_approval" || held.Reason != "" {
			t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
		}
		message("read while it waits", do(id, http.MethodGet, "/messages/"+held.ID, ""), "waiting_approval", "")
	}

	// uploads is what the log says of the uploads of an integration, newest first.
	uploads := func(who int64) (out []string) {
		t.Helper()
		log, err := b.store.Log(ctx, &who, 200)
		b.check(err)
		for _, e := range log {
			if e.Action == "upload" {
				out = append(out, e.Result+" "+e.Reason)
			}
		}
		return out
	}
	post := func(who int64, body io.Reader) *httptest.ResponseRecorder {
		t.Helper()
		in, err := b.store.Get(ctx, who)
		b.check(err)
		req := httptest.NewRequest(http.MethodPost, Prefix+"/files", body)
		rec := httptest.NewRecorder()
		b.server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), in, nil)))
		return rec
	}
	// A file that could never be sent is not even read.
	noUpload := func(step string, body io.Reader) {
		t.Helper()
		fails(step, post(id, body), http.StatusForbidden, "it does not have that permission", "capability")
	}
	b.grant(id, nil, integrations.EventsMessages, integrations.React, integrations.OwnEdit)
	noUpload("upload with no way to send", unread{t})
	noUpload("and again", unread{t})
	b.grant(id, nil, integrations.SendStart)
	held("upload to start a conversation", post(id, strings.NewReader("pdf")), 3)
	b.clock.Advance(time.Minute)
	noUpload("the grant taken while the file came in",
		&meanwhile{r: strings.NewReader("pdf"), then: func() { b.grant(id, nil, integrations.EventsMessages) }})
	if got := uploads(id); !slices.Equal(got, []string{"refused capability", "refused capability"}) {
		t.Errorf("logged %q", got)
	}
	b.grant(id, nil, caps...)

	b.check(b.store.Pause(ctx, id, "enough"))
	before := len(b.platform.sent) + len(b.platform.did)
	paused := func(step string, rec *httptest.ResponseRecorder) {
		t.Helper()
		fails(step, rec, http.StatusForbidden, "the integration is paused", "paused")
	}
	paused("send", send("k10", `{"chat": "`+chatID+`", "text": "x"}`))
	paused("react", do(id, http.MethodPut, "/messages/"+heard+"/reaction", `{"emoji": "👍"}`))
	paused("edit", do(id, http.MethodPatch, "/messages/"+kept.ID, `{"text": "x"}`))
	paused("delete", do(id, http.MethodDelete, "/messages/"+kept.ID, ""))
	upPaused := func(step string, who int64) {
		t.Helper()
		in, err := b.store.Get(ctx, who)
		b.check(err)
		req := httptest.NewRequest(http.MethodPost, Prefix+"/files", unread{t})
		rec := httptest.NewRecorder()
		b.server.Handler().ServeHTTP(rec, req.WithContext(WithIntegration(req.Context(), in, nil)))
		paused(step, rec)
	}
	upPaused("upload", id)
	b.check(b.store.PauseAll(ctx, true))
	upPaused("upload while all are paused", other)
	upPaused("and again while all are paused", other)
	if got := uploads(other); !slices.Equal(got, []string{"refused paused"}) {
		t.Errorf("logged %q", got)
	}
	if len(b.platform.sent)+len(b.platform.did) != before {
		t.Error("a paused integration reached the platform")
	}
}
