package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// downloads is a transport whose files are their references.
type downloads struct {
	mu      sync.Mutex
	asked   []int64 // the sizes allowed, one per call
	sources []int64
	err     error
	// data, when set, is what every file holds.
	data []byte
	// hold, when set, keeps every download going until it is closed; entered tells that one began.
	hold, entered chan struct{}
}

func (d *downloads) Download(_ context.Context, sourceID int64, f transport.File, max int64) ([]byte, error) {
	d.mu.Lock()
	d.asked, d.sources = append(d.asked, max), append(d.sources, sourceID)
	err, hold, entered, data := d.err, d.hold, d.entered, d.data
	d.mu.Unlock()
	if hold != nil {
		entered <- struct{}{}
		<-hold
	}
	if err != nil {
		return nil, err
	}
	if data != nil {
		return data, nil
	}
	return []byte("bytes of " + string(f.Ref)), nil
}

func (d *downloads) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.asked)
}

func TestFiles(t *testing.T) {
	t.Parallel()
	b := newBench(t)
	ctx := context.Background()
	b.chat(numbered, "+58 412 5550199", "person")
	b.chat("1@g.us", "Team", "group")
	caps := []integrations.Capability{integrations.EventsMessages, integrations.MediaRead}
	a, second, third := b.integration("A", []string{numbered}, caps...), b.integration("B", nil, caps...), b.integration("C", nil, caps...)

	m := b.said("m1", "look")
	m.Files = []transport.File{{Kind: transport.KindImage, Size: 3, Ref: []byte("new")}}
	m.Quoted = &transport.Quoted{By: transport.ByOther, Files: []transport.File{{Kind: transport.KindDocument, Size: 3, Ref: []byte("old")}}}
	b.publish(m)
	// own is the prefix of the files of the one event an integration has, and the cursor that acknowledges it.
	own := func(id int64) (string, string) {
		page := b.poll(id, `{"wait": 0}`)
		public, _ := page.Events[0]["id"].(string)
		return "/files/file_" + strings.TrimPrefix(public, "evt_"), page.Cursor
	}
	mine, cursor := own(a)
	theirs, _ := own(second)
	others, _ := own(third)

	get := func(id int64, path string) *httptest.ResponseRecorder {
		return b.call(id, http.MethodGet, path, "", nil)
	}
	served := func(step string, rec *httptest.ResponseRecorder, want string) {
		t.Helper()
		if rec.Code != http.StatusOK || rec.Body.String() != want || rec.Header().Get("Content-Type") != "application/octet-stream" ||
			rec.Header().Get("Content-Disposition") != "attachment" {
			t.Errorf("%s: %d %v %s", step, rec.Code, rec.Header(), rec.Body)
		}
	}
	served("a file", get(a, mine+"_0"), "bytes of new")
	served("a quoted file", get(a, mine+"_q0"), "bytes of old")
	if !slices.Equal(b.files.asked, []int64{16 << 20, 16 << 20}) || !slices.Equal(b.files.sources, []int64{b.source, b.source}) {
		t.Errorf("asked %v of %v", b.files.asked, b.files.sources)
	}

	before := b.files.calls()
	unknown, _ := b.refusal("made up", get(a, "/files/file_abc_0"), http.StatusNotFound)
	for _, path := range []string{theirs + "_0", mine + "_1", mine + "_q1", mine + "_-1", mine + "_00", mine + "_+0", mine,
		"/files/nothing", "/files/" + strings.TrimPrefix(mine, "/files/file_") + "_0"} {
		if said, _ := b.refusal(path, get(a, path), http.StatusNotFound); said != unknown {
			t.Errorf("%s: %q, want %q", path, said, unknown)
		}
	}
	if b.files.calls() != before {
		t.Error("a file that is not there reached the transport")
	}

	for _, c := range []struct {
		err    error
		status int
	}{
		{transport.ErrTooLarge, http.StatusRequestEntityTooLarge},
		{transport.ErrGone, http.StatusGone},
		{transport.ErrNotConnected, http.StatusServiceUnavailable},
		{errors.New("no file at 584125550199"), http.StatusInternalServerError},
	} {
		b.files.err = c.err
		if said, _ := b.refusal(c.err.Error(), get(a, mine+"_0"), c.status); strings.Contains(said, "5550199") {
			t.Errorf("the platform's error reaches the program: %s", said)
		}
	}
	b.files.err = nil
	// A transport that lets too much through.
	b.files.data = make([]byte, 16<<20+1)
	b.refusal("more than the limit", get(a, mine+"_0"), http.StatusRequestEntityTooLarge)
	b.files.data = nil

	b.files.hold, b.files.entered = make(chan struct{}), make(chan struct{})
	answers := make(chan *httptest.ResponseRecorder, 4)
	start := func(id int64, path string) {
		for range 2 {
			go func() { answers <- get(id, path) }()
			<-b.files.entered
		}
	}
	busy := func(step string, rec *httptest.ResponseRecorder) {
		t.Helper()
		b.refusal(step, rec, http.StatusTooManyRequests)
		if rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %v", step, rec.Header())
		}
	}
	// allowed counts the downloads the log of A says were allowed.
	allowed := func() (n int) {
		t.Helper()
		log, err := b.store.Log(ctx, &a, 200)
		b.check(err)
		for _, e := range log {
			if e.Action == "read_file" && e.Result == "ok" {
				n++
			}
		}
		return n
	}
	start(a, mine+"_0")
	logged := allowed()
	busy("a third of one integration", get(a, mine+"_0"))
	if allowed() != logged {
		t.Error("a download turned away as one too many is logged as allowed")
	}
	start(second, theirs+"_0")
	busy("a fifth in all", get(third, others+"_0"))
	close(b.files.hold)
	for range 4 {
		served("held", <-answers, "bytes of new")
	}
	b.files.hold = nil
	served("once the others are done", get(third, others+"_0"), "bytes of new")

	before = b.files.calls()
	refused := func(step, want string) {
		t.Helper()
		if _, reason := b.refusal(step, get(a, mine+"_0"), http.StatusForbidden); reason != want {
			t.Errorf("%s: reason %q, want %q", step, reason, want)
		}
		log, err := b.store.Log(ctx, &a, 1)
		b.check(err)
		if log[0].Action != "read_file" || log[0].Result != "refused" || log[0].Reason != want {
			t.Errorf("%s: logged %+v", step, log[0])
		}
	}
	b.grant(a, []string{numbered}, integrations.EventsMessages)
	refused("without media.read", "capability")
	b.grant(a, []string{"1@g.us"}, caps...)
	refused("a chat no longer granted", "chat_not_granted")
	b.grant(a, []string{numbered}, caps...)
	// Acknowledged, so that the pause has nothing waiting to drop.
	b.poll(a, `{"cursor": "`+cursor+`", "wait": 0}`)
	b.check(b.store.Pause(ctx, a, "enough"))
	refused("paused", "paused")
	if b.files.calls() != before {
		t.Error("a refused call reached the transport")
	}
}
