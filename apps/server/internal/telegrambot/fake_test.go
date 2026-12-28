package telegrambot

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	token   = "42:secret-token"
	botName = "helper_bot"
	ownerID = 7
)

// asked is one request the Bot API received.
type asked struct {
	token, method string
	params        map[string]any // JSON values, or the fields of a form as strings
	files         map[string]upload
}

type upload struct{ name, data string }

// reply is a scripted answer; drop closes the connection without one.
type reply struct {
	status int
	body   string
	header http.Header
	drop   bool
	hang   bool
	after  chan struct{} // the answer waits until it is closed
}

func result(v string) reply { return reply{body: `{"ok":true,"result":` + v + `}`} }

func refusal(code int, description string) reply {
	body, _ := json.Marshal(map[string]any{"ok": false, "error_code": code, "description": description})
	return reply{status: code, body: string(body)}
}

// fakeAPI is the Bot API: it serves the updates it was given, and answers the rest as scripted or with success.
type fakeAPI struct {
	*httptest.Server
	mu      sync.Mutex
	calls   []asked
	script  map[string][]reply // by method, or "file" for a download
	updates []map[string]any
	arrived chan struct{}
	closing chan struct{}
}

func newAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{script: map[string][]reply{}, arrived: make(chan struct{}), closing: make(chan struct{})}
	f.Server = httptest.NewServer(f)
	t.Cleanup(func() {
		close(f.closing)
		f.Close()
	})
	return f
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := asked{params: map[string]any{}, files: map[string]upload{}}
	rest, download := strings.CutPrefix(r.URL.Path, "/file/bot")
	if !download {
		rest = strings.TrimPrefix(r.URL.Path, "/bot")
	}
	a.token, a.method, _ = strings.Cut(rest, "/")
	switch {
	case download:
		a.method, a.params["path"] = "file", a.method
	case strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/"):
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			panic(err)
		}
		for key, values := range r.MultipartForm.Value {
			a.params[key] = values[0]
		}
		for key, list := range r.MultipartForm.File {
			file, _ := list[0].Open()
			data, _ := io.ReadAll(file)
			a.files[key] = upload{name: list[0].Filename, data: string(data)}
		}
	default:
		_ = json.NewDecoder(r.Body).Decode(&a.params)
	}
	f.mu.Lock()
	f.calls = append(f.calls, a)
	var next *reply
	if list := f.script[a.method]; len(list) > 0 {
		next, f.script[a.method] = &list[0], list[1:]
	}
	f.mu.Unlock()
	switch {
	case next != nil:
		f.write(w, r, *next)
	case a.method == "getUpdates":
		f.poll(w, r, a)
	case a.method == "getMe":
		f.write(w, r, result(`{"id":42,"is_bot":true,"first_name":"Helper","username":"`+botName+`"}`))
	case strings.HasPrefix(a.method, "send"):
		f.write(w, r, result(`{"message_id":501}`))
	default:
		f.write(w, r, result("true"))
	}
}

func (f *fakeAPI) write(w http.ResponseWriter, r *http.Request, p reply) {
	if p.after != nil {
		select {
		case <-p.after:
		case <-r.Context().Done():
			return
		case <-f.closing:
			return
		}
	}
	switch {
	case p.drop:
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
		return
	case p.hang:
		select {
		case <-r.Context().Done():
		case <-f.closing:
		}
		return
	}
	for key, values := range p.header {
		w.Header()[key] = values
	}
	if p.status != 0 {
		w.WriteHeader(p.status)
	}
	_, _ = io.WriteString(w, p.body)
}

// poll holds the request until there is an update at or past its offset.
func (f *fakeAPI) poll(w http.ResponseWriter, r *http.Request, a asked) {
	offset, _ := a.params["offset"].(float64)
	for {
		f.mu.Lock()
		var list []map[string]any
		for _, u := range f.updates {
			if u["update_id"].(float64) >= offset {
				list = append(list, u)
			}
		}
		arrived := f.arrived
		f.mu.Unlock()
		if len(list) > 0 {
			body, _ := json.Marshal(list)
			f.write(w, r, result(string(body)))
			return
		}
		select {
		case <-arrived:
		case <-r.Context().Done():
			return
		case <-f.closing:
			return
		}
	}
}

func (f *fakeAPI) push(updates ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, raw := range updates {
		var u map[string]any
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			panic(err)
		}
		f.updates = append(f.updates, u)
	}
	close(f.arrived)
	f.arrived = make(chan struct{})
}

func (f *fakeAPI) plan(method string, replies ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script[method] = append(f.script[method], replies...)
}

// asks lists the requests of a method; "" lists all of them.
func (f *fakeAPI) asks(method string) []asked {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.calls), func(a asked) bool { return method != "" && a.method != method })
}

// fakeOwners stands for the integrations: one code, and the chats that have a grant.
type fakeOwners struct {
	mu       sync.Mutex
	accounts *sources.Store
	owner    int64
	code     string
	granted  map[string]bool
	linked   []string // "code user name" of each attempt
	met      []sources.Chat
	linkErr  int  // how many attempts to link fail
	deaf     bool // the grant of the owner delivers nothing of theirs
}

func (o *fakeOwners) Link(_ context.Context, _ int64, code string, userID int64, name string) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.linked = append(o.linked, code+" "+strconv.FormatInt(userID, 10)+" "+name)
	if o.linkErr > 0 {
		o.linkErr--
		return false, errBroken
	}
	if code != o.code || code == "" {
		return false, nil
	}
	o.code, o.owner = "", userID
	o.granted["user:"+strconv.FormatInt(userID, 10)] = true
	return true, nil
}

func (o *fakeOwners) Hears(context.Context, int64) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return !o.deaf, nil
}

func (o *fakeOwners) Owner(context.Context, int64) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.owner, nil
}

func (o *fakeOwners) Meet(ctx context.Context, sourceID int64, c sources.Chat) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.met = append(o.met, c)
	return o.granted[c.Ref], o.accounts.UpsertChats(ctx, sourceID, []sources.Chat{c})
}

func (o *fakeOwners) seen() ([]sources.Chat, []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.met), slices.Clone(o.linked)
}

type errText string

func (e errText) Error() string { return string(e) }

const errBroken = errText("broken")

type fakePublisher struct {
	mu   sync.Mutex
	got  []transport.Message // every attempt
	fail int
	on   func()
	hold bool // a publish lasts until it is given up
}

func (p *fakePublisher) Publish(ctx context.Context, m transport.Message) (bool, error) {
	p.mu.Lock()
	hold := p.hold
	p.got = append(p.got, m)
	p.mu.Unlock()
	if hold {
		<-ctx.Done()
		return false, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.on != nil {
		p.on()
	}
	if p.fail > 0 {
		p.fail--
		return false, errBroken
	}
	return false, nil
}

func (p *fakePublisher) texts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []string{}
	for _, m := range p.got {
		out = append(out, m.Text)
	}
	return out
}

type rig struct {
	m      *Manager
	db     *sql.DB
	srcs   *sources.Store
	box    *secretbox.Box
	api    *fakeAPI
	owners *fakeOwners
	pub    *fakePublisher
	id     int64

	mu     sync.Mutex
	pauses []time.Duration
}

// newRig is a connected bot, "@helper_bot" with id 42, whose owner is user 7 and whose private chat with the bot
// is granted. Nothing reads it until Start.
func newRig(t *testing.T) *rig {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, err := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{db: conn, srcs: sources.NewStore(conn, clock.Now), box: box, api: newAPI(t), pub: &fakePublisher{}}
	r.owners = &fakeOwners{accounts: r.srcs, owner: ownerID, granted: map[string]bool{"user:7": true}}
	if err := conn.QueryRow(`INSERT INTO sources (name, kind, enabled, status, account, account_id, created_at, updated_at)
		VALUES ('@helper_bot', 'telegram_bot', 1, 'connected', '@helper_bot', '42', 0, 0) RETURNING id`).Scan(&r.id); err != nil {
		t.Fatal(err)
	}
	r.m = r.manager(t)
	r.seal(t, token)
	return r
}

// manager makes another manager over the same account, as a restart of Fidus does.
func (r *rig) manager(t *testing.T) *Manager {
	m := NewManager(&http.Client{Timeout: time.Second}, r.api.URL, r.srcs, r.box, r.owners, r.pub)
	m.pause = func(_ context.Context, d time.Duration) {
		// Short, but not so short that a test cannot get to the database between two tries.
		defer time.Sleep(time.Millisecond)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.pauses = append(r.pauses, d)
	}
	t.Cleanup(m.Stop)
	return m
}

func (r *rig) seal(t *testing.T, tok string) {
	t.Helper()
	sealed, err := r.m.Seal(r.id, tok)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(tok)) {
		t.Fatal("the token is stored as it is")
	}
	if err := r.srcs.SetCredentials(context.Background(), r.id, sealed); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) start(t *testing.T) {
	t.Helper()
	if err := r.m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) account(t *testing.T) sources.Source {
	t.Helper()
	list, err := r.srcs.Bots(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("Bots = %v, %v", list, err)
	}
	return list[0]
}

func (r *rig) cursor() string {
	c, _ := r.srcs.Cursor(context.Background(), r.id)
	return c
}

func (r *rig) waited() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.pauses)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// change replaces the stored token, as setting the bot again does, from any goroutine.
func (r *rig) change(t *testing.T) {
	sealed, err := r.m.Seal(r.id, "42:other-token")
	if err == nil {
		err = r.srcs.SetCredentials(context.Background(), r.id, sealed)
	}
	if err != nil {
		t.Error(err)
	}
}

// private is an update with a message of a person in their chat with the bot.
func private(updateID, userID int64, name, text string) string {
	return marshal(map[string]any{"update_id": updateID, "message": map[string]any{
		"message_id": updateID + 100, "date": 1797076800, "text": text,
		"from": map[string]any{"id": userID, "first_name": name},
		"chat": map[string]any{"id": userID, "type": "private", "first_name": name},
	}})
}

func marshal(v any) string {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(body)
}
