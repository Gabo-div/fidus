package telegram

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/private"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var (
	ErrNoLogin   = errors.New("telegram: no sign-in in progress; start connecting again")
	ErrConnected = errors.New("telegram: source is already signed in")
	errRevoked   = errors.New("Telegram ended this session; reconnect the source") //nolint:staticcheck // shown to the owner as written
	phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
)

const signInTimeout = 15 * time.Minute

// InputError is a sign-in failure the owner can fix by typing something else.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// input is what the owner sent to a sign-in: a typed value, or a request to sign in with a QR code instead.
type input struct {
	value string
	qr    bool
	reply chan reply
}

type reply struct {
	login Login
	err   error
}

type conn struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	inputs chan input
	mu     sync.Mutex
	login  Login
	// files is what the integrations download through while a run is signed in.
	files *tg.Client
	// api and photos are set once the chats are listed, for downloading chat pictures.
	api    *tg.Client
	photos map[string]tg.InputFileLocationClass
	// peers is how each chat seen so far is written to.
	peers map[string]tg.InputPeerClass
	// drops counts the times the connection was lost, after each of which the library asks again.
	drops atomic.Int64
}

func (c *conn) state() Login {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.login
}

func (c *conn) set(l Login) {
	c.mu.Lock()
	c.login = l
	c.mu.Unlock()
}

func (c *conn) noteState(s telegram.ConnectionState) {
	if s == telegram.ConnectionStateDisconnected {
		c.drops.Add(1)
	}
}

func (c *conn) serve(files *tg.Client) {
	c.mu.Lock()
	c.files = files
	c.mu.Unlock()
}

// Manager keeps one signed-in client per Telegram source.
type Manager struct {
	appID   int
	appHash string
	dir     string
	sources *sources.Store
	box     *secretbox.Box
	inbox   *inbox.Store
	now     func() time.Time
	base    context.Context
	stop    context.CancelFunc
	// options are the client defaults; tests swap the resolver so nothing reaches Telegram.
	options telegram.Options

	mu    sync.Mutex
	conns map[int64]*conn
	// publisher and resolver are nil unless integrations are on.
	publisher transport.Publisher
	resolver  transport.Resolver
}

func NewManager(appID int, appHash, dir string, s *sources.Store, box *secretbox.Box, in *inbox.Store, now func() time.Time) *Manager {
	base, stop := context.WithCancel(context.Background())
	return &Manager{appID: appID, appHash: appHash, dir: dir, sources: s, box: box, inbox: in, now: now, base: base, stop: stop, conns: map[int64]*conn{}}
}

func (m *Manager) client(opts telegram.Options) *telegram.Client {
	if opts.Resolver == nil {
		opts.Resolver = m.options.Resolver
	}
	return telegram.NewClient(m.appID, m.appHash, opts)
}

// signInEnded explains a sign-in whose connection ended before it finished.
func signInEnded(l Login) Login {
	if l.Step == StepFailed {
		return l
	}
	return Login{Step: StepFailed, Error: "Could not reach Telegram; try again"}
}

func (m *Manager) statePath(id int64) string {
	return filepath.Join(m.dir, strconv.FormatInt(id, 10)+".json")
}

func (m *Manager) Start(ctx context.Context) {
	if err := private.Dir(m.dir); err != nil {
		slog.Error("telegram: state dir", "err", err)
		return
	}
	list, err := m.sources.List(ctx)
	if err != nil {
		slog.Error("telegram: list sources", "err", err)
		return
	}
	for _, src := range list {
		if src.Kind != sources.KindTelegram || src.Status == sources.StatusDisconnected {
			continue
		}
		st, err := m.stored(ctx, src.ID)
		if err != nil {
			m.fail(ctx, src.ID, err.Error())
			continue
		}
		m.launch(src.ID, st, false)
	}
}

func (m *Manager) stored(ctx context.Context, id int64) (*storage, error) {
	sealed, err := m.sources.Credentials(ctx, id)
	if err != nil {
		return nil, err
	}
	raw, err := syncer.Open(m.box, id, sealed)
	if err != nil || len(raw) == 0 {
		return nil, errors.New("stored Telegram session could not be read; reconnect the source")
	}
	st := &storage{data: raw}
	st.persist(m.saver(id))
	return st, nil
}

func (m *Manager) saver(id int64) func(context.Context, []byte) error {
	return func(ctx context.Context, data []byte) error {
		sealed, err := syncer.Seal(m.box, id, data)
		if err != nil {
			return err
		}
		return m.sources.SetCredentials(ctx, id, sealed)
	}
}

func (m *Manager) newConn(signIn bool) *conn {
	ctx, cancel := context.WithCancel(m.base)
	c := &conn{ctx: ctx, cancel: cancel, done: make(chan struct{}), inputs: make(chan input), login: Login{Step: StepConnected}}
	if signIn {
		c.login = Login{Step: StepPhone}
	}
	return c
}

func (m *Manager) start(id int64, c *conn, st *storage, signIn bool) {
	go func() {
		defer close(c.done)
		m.keep(c.ctx, id, c, st, signIn)
	}()
}

func (m *Manager) launch(id int64, st *storage, signIn bool) {
	c := m.newConn(signIn)
	m.mu.Lock()
	m.conns[id] = c
	m.mu.Unlock()
	m.start(id, c, st, signIn)
}

// keep runs the client and reconnects after network failures; a revoked session or a failed sign-in ends it.
func (m *Manager) keep(ctx context.Context, id int64, c *conn, st *storage, signIn bool) {
	backoff := 5 * time.Second
	for {
		started := m.now()
		err := m.run(ctx, id, c, st, signIn)
		if ctx.Err() != nil {
			return
		}
		if signIn && c.state().Step != StepConnected {
			c.set(signInEnded(c.state()))
			return
		}
		signIn = false
		if errors.Is(err, errRevoked) || auth.IsUnauthorized(err) || tgerr.Is(err, "AUTH_KEY_UNREGISTERED", "SESSION_REVOKED", "USER_DEACTIVATED") {
			c.set(Login{Step: StepFailed, Error: errRevoked.Error()})
			fail, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			m.fail(fail, id, errRevoked.Error())
			cancel()
			return
		}
		slog.Warn("telegram: connection lost, retrying", "source", id, "err", err, "in", backoff)
		if m.now().Sub(started) > 10*time.Minute {
			backoff = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 10*time.Minute)
	}
}

func (m *Manager) run(ctx context.Context, id int64, c *conn, st *storage, signIn bool) error {
	var api *tg.Client
	d, selfID := m.dispatcher(ctx, id, signIn, &api)
	state := updates.NewFileStorage(m.statePath(id))
	// A message the inbox could not take stops the run before its position is saved, so the reconnect fetches it again.
	gaps := updates.New(updates.Config{Handler: d, Storage: state, AccessHasher: state, StopOnApplyError: true})
	watch := newLoginWatch(gaps)
	client := m.client(m.clientOptions(id, c, st, watch, gaps.Handle))
	api = client.API()
	return client.Run(ctx, func(ctx context.Context) error {
		if signIn {
			if err := m.signIn(ctx, id, c, client, st, watch.accepted); err != nil {
				return err
			}
		} else if status, err := client.Auth().Status(ctx); err != nil {
			return err
		} else if !status.Authorized {
			return errRevoked
		}
		self, err := client.Self(ctx)
		if err != nil {
			return err
		}
		selfID.Store(self.ID)
		m.signedIn(c, self.ID, client.API())
		defer c.serve(nil)
		c.set(Login{Step: StepConnected})
		if err := m.sources.ClearError(ctx, id, errRevoked.Error()); err != nil {
			slog.Warn("telegram: clear error", "source", id, "err", err)
		}
		if err := m.loadChats(ctx, id, c, client.API()); err != nil {
			slog.Warn("telegram: list chats", "source", id, "err", err)
		}
		return gaps.Run(ctx, client.API(), self.ID, updates.AuthOptions{})
	})
}

// clientOptions are the options of a source's run.
func (m *Manager) clientOptions(id int64, c *conn, st telegram.SessionStorage, handler telegram.UpdateHandler, updates hook.UpdateHook) telegram.Options {
	return telegram.Options{
		SessionStorage:    st,
		UpdateHandler:     handler,
		Middlewares:       m.middlewares(id, updates),
		OnConnectionState: c.noteState,
		Device:            telegram.DeviceConfig{DeviceModel: "Fidus", SystemVersion: "server", AppVersion: "1.0"},
	}
}

// signedIn makes a signed-in connection ready to send and to download files.
func (m *Manager) signedIn(c *conn, self int64, api *tg.Client) {
	c.learn(map[string]tg.InputPeerClass{"user:" + strconv.FormatInt(self, 10): &tg.InputPeerSelf{}})
	c.serve(api)
}

// dispatcher hands new messages to receive, as the account whose id is in the value it returns. Updates can arrive
// before Telegram has said who that is, so a stored session starts from the id it was linked with; a sign-in may
// be for another account, and starts from none.
func (m *Manager) dispatcher(ctx context.Context, id int64, signIn bool, api **tg.Client) (tg.UpdateDispatcher, *atomic.Int64) {
	d := tg.NewUpdateDispatcher()
	selfID := &atomic.Int64{}
	if !signIn {
		identity, err := m.sources.Identity(ctx, id)
		if err != nil {
			slog.Warn("telegram: read the account", "source", id, "err", err)
		}
		if self, err := strconv.ParseInt(identity, 10, 64); err == nil {
			selfID.Store(self)
		}
	}
	d.OnNewMessage(func(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
		return m.receive(ctx, id, selfID.Load(), *api, e, u.Message)
	})
	d.OnNewChannelMessage(func(ctx context.Context, e tg.Entities, u *tg.UpdateNewChannelMessage) error {
		return m.receive(ctx, id, selfID.Load(), *api, e, u.Message)
	})
	// A send whose answer was lost is named here, ahead of its message, among the updates fetched afterwards.
	d.OnMessageID(func(ctx context.Context, _ tg.Entities, u *tg.UpdateMessageID) error {
		m.tell(ctx, id, u.RandomID, strconv.Itoa(u.ID))
		return nil
	})
	return d, selfID
}

func (m *Manager) signIn(ctx context.Context, id int64, c *conn, client *telegram.Client, st *storage, accepted chan struct{}) error {
	timeout := time.NewTimer(signInTimeout)
	defer timeout.Stop()
	var sess *auth.Session
	// qrDone is set while a QR code is shown; it tells how the scan ended.
	var qrDone chan error
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timeout.C:
			c.set(Login{Step: StepFailed, Error: "Sign-in timed out; start again"})
			return errors.New("sign-in timed out")
		case err := <-qrDone:
			qrDone = nil
			login, _ := m.finish(ctx, id, client, st, qrEnded(ctx, client.API(), err), nil)
			c.set(login)
		case in := <-c.inputs:
			var login Login
			var err error
			switch {
			case in.qr && qrDone != nil:
				login = c.state()
			case in.qr:
				login, qrDone, err = startQR(ctx, c, client, accepted)
			default:
				login, err = m.step(ctx, client, &sess, c.state(), in.value)
			}
			login, err = m.finish(ctx, id, client, st, login, err)
			c.set(login)
			in.reply <- reply{login: c.state(), err: err}
		}
		switch c.state().Step {
		case StepConnected:
			return nil
		case StepFailed:
			if _, err := client.API().AuthLogOut(ctx); err != nil {
				slog.Warn("telegram: log out after a failed sign-in", "source", id, "err", err)
			}
			return errors.New(c.state().Error)
		}
	}
}

// finish links the account to the source once a step signed it in.
func (m *Manager) finish(ctx context.Context, id int64, client *telegram.Client, st *storage, login Login, err error) (Login, error) {
	if err != nil || login.Step != StepConnected {
		return login, err
	}
	if err := m.link(ctx, id, client, st); err != nil {
		login = Login{Step: StepFailed, Error: err.Error()}
		return login, &InputError{Msg: login.Error}
	}
	return login, nil
}

func (m *Manager) step(ctx context.Context, client *telegram.Client, sess **auth.Session, at Login, value string) (Login, error) {
	switch at.Step {
	case StepPhone:
		if !phonePattern.MatchString(value) {
			return at, &InputError{Msg: "Type the number with its country code, like +5491100000000"}
		}
		s := auth.NewSession(client.Auth(), value, auth.SessionOptions{Now: m.now})
		st, err := s.Start(ctx)
		if err != nil {
			return at, &InputError{Msg: readable(err)}
		}
		*sess = s
		return loginFor(st), nil
	case StepCode:
		st, err := (*sess).Code(ctx, value)
		if tgerr.Is(err, "PHONE_CODE_EXPIRED") {
			*sess = nil
			return Login{Step: StepPhone}, &InputError{Msg: readable(err)}
		}
		if err != nil {
			return at, &InputError{Msg: readable(err)}
		}
		return loginFor(st), nil
	case StepPassword:
		if _, err := client.Auth().Password(ctx, value); err != nil {
			return at, &InputError{Msg: readable(err)}
		}
		return Login{Step: StepConnected}, nil
	}
	return at, ErrNoLogin
}

func (m *Manager) link(ctx context.Context, id int64, client *telegram.Client, st *storage) error {
	self, err := client.Self(ctx)
	if err != nil {
		return errors.New(readable(err))
	}
	account := "+" + self.Phone
	if self.Username != "" {
		account = "@" + self.Username
	}
	sealed, err := syncer.Seal(m.box, id, st.snapshot())
	if err != nil {
		return err
	}
	if _, err := m.sources.ConnectIdentity(ctx, id, strconv.FormatInt(self.ID, 10), account, sealed); errors.Is(err, sources.ErrAccountInUse) {
		return errors.New("This Telegram account is already linked to another source") //nolint:staticcheck // shown to the owner
	} else if err != nil {
		return errors.New("Linking failed; try again") //nolint:staticcheck // shown to the owner
	}
	st.persist(m.saver(id))
	return nil
}

func (m *Manager) receive(ctx context.Context, id, self int64, api *tg.Client, e tg.Entities, class tg.MessageClass) error {
	msg, ok := class.(*tg.Message)
	if !ok {
		return nil
	}
	if c := m.conn(id); c != nil {
		c.learn(seenPeer(e, msg.PeerID))
	}
	out, keep := toMessage(e, msg)
	if keep && ownChat(msg.PeerID, self) {
		out.ChatName = savedMessages
	}
	var pub transport.Message
	var publishable bool
	if m.publisher != nil {
		pub, publishable = describe(e, msg, self)
	}
	if !keep && !publishable {
		return nil
	}
	on, err := m.sources.Enabled(ctx, id)
	if err != nil {
		slog.Warn("telegram: read source state", "source", id, "err", err)
	}
	// The replied message is fetched once, for ingest's quote and for the integrations'.
	var known tg.Entities
	var old *tg.Message
	if api != nil && on {
		known, old = m.replied(ctx, api, e, msg)
	}
	var claimed bool
	if on && publishable {
		pub.SourceID, pub.Quoted = id, quotedFrom(known, msg, old, self)
		claimed = m.publish(ctx, pub)
	}
	if !keep {
		return nil
	}
	// A claimed command is the integration's, not news for the agent.
	if !claimed {
		if api != nil && on {
			if old != nil {
				out.ReplyTo = quoteOf(known, old)
			}
			out = m.attach(ctx, id, api, msg, out)
		}
		if _, err := m.inbox.AddIfEnabled(ctx, id, out); err != nil {
			slog.Error("telegram: buffer message", "source", id, "err", err)
			return err
		}
	}
	if err := m.sources.TouchChat(ctx, id, sources.Chat{Ref: out.ChatRef, Name: out.ChatName, Kind: out.ChatKind, LastMessageAt: &out.SentAt}); err != nil {
		slog.Warn("telegram: record chat activity", "source", id, "err", err)
	}
	return nil
}

// replied fetches the message a reply answers, with the entities that name its author.
func (m *Manager) replied(ctx context.Context, api *tg.Client, e tg.Entities, msg *tg.Message) (tg.Entities, *tg.Message) {
	replyID, ok := repliesTo(msg)
	if !ok {
		return e, nil
	}
	var channel tg.InputChannelClass
	if peer, ok := msg.PeerID.(*tg.PeerChannel); ok {
		c, known := e.Channels[peer.ChannelID]
		if !known {
			return e, nil
		}
		channel = c.AsInput()
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	old, users, err := fetch(ctx, api, channel, replyID)
	if err != nil {
		slog.Warn("telegram: replied message not read", "err", err)
		return e, nil
	}
	known := tg.Entities{Users: map[int64]*tg.User{}, Chats: e.Chats, Channels: e.Channels}
	for k, u := range e.Users {
		known.Users[k] = u
	}
	for _, u := range users {
		if user, ok := u.(*tg.User); ok {
			known.Users[user.ID] = user
		}
	}
	return known, old
}

// attach downloads the message's photo, voice note or PDF, only for chats the source reads.
func (m *Manager) attach(ctx context.Context, id int64, api *tg.Client, msg *tg.Message, out ingest.Message) ingest.Message {
	loc, f, ok := wanted(msg.Media)
	if !ok {
		return out
	}
	if reads, err := m.sources.Reads(ctx, id, out.ChatRef); err != nil || !reads {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var buf bytes.Buffer
	if _, err := downloader.NewDownloader().Download(api, loc).Stream(ctx, &buf); err != nil {
		slog.Warn("telegram: media not downloaded", "source", id, "err", err)
		return out
	}
	f.Data = buf.Bytes()
	out.Media = append(out.Media, f)
	return out
}

// Begin starts a sign-in; the owner then submits the phone, the code and, if set, the 2FA password.
// The check and the replacement happen under one lock, so two clicks never leave two sign-ins running.
func (m *Manager) Begin(id int64) (Login, error) {
	m.mu.Lock()
	old := m.conns[id]
	if old != nil && old.state().Step == StepConnected {
		m.mu.Unlock()
		return old.state(), ErrConnected
	}
	c := m.newConn(true)
	m.conns[id] = c
	m.mu.Unlock()
	if old != nil {
		m.halt(id, old)
	}
	m.start(id, c, &storage{}, true)
	return c.state(), nil
}

// Submit sends the phone number, the code or the 2FA password, whichever the sign-in is waiting for.
func (m *Manager) Submit(ctx context.Context, id int64, value string) (Login, error) {
	return m.send(ctx, id, input{value: value}, StepPhone, StepCode, StepPassword)
}

// QR switches a sign-in that waits for the phone number or the code to a QR code, scanned from a signed-in Telegram app.
// The code is in the answer and then in Login, which keeps it fresh until it is scanned.
func (m *Manager) QR(ctx context.Context, id int64) (Login, error) {
	return m.send(ctx, id, input{qr: true}, StepPhone, StepCode, StepQR)
}

func (m *Manager) send(ctx context.Context, id int64, in input, at ...Step) (Login, error) {
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c == nil {
		return Login{Step: StepIdle}, ErrNoLogin
	}
	if !slices.Contains(at, c.state().Step) {
		return c.state(), ErrNoLogin
	}
	in.reply = make(chan reply, 1)
	select {
	case c.inputs <- in:
	case <-c.done:
		return c.state(), ErrNoLogin
	case <-ctx.Done():
		return c.state(), ctx.Err()
	}
	select {
	case r := <-in.reply:
		return r.login, r.err
	case <-ctx.Done():
		return c.state(), ctx.Err()
	}
}

func (m *Manager) Login(id int64) Login {
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c == nil {
		return Login{Step: StepIdle}
	}
	return c.state()
}

func (m *Manager) halt(id int64, c *conn) {
	c.cancel()
	select {
	case <-c.done:
	case <-time.After(10 * time.Second):
	}
	m.mu.Lock()
	if m.conns[id] == c {
		delete(m.conns, id)
	}
	m.mu.Unlock()
}

// Disconnect stops the client, signs the session out of Telegram when it can and forgets local state.
func (m *Manager) Disconnect(ctx context.Context, id int64) error {
	m.mu.Lock()
	c := m.conns[id]
	m.mu.Unlock()
	if c != nil {
		m.halt(id, c)
	}
	if st, err := m.stored(ctx, id); err == nil {
		st.persist(nil)
		out, cancel := context.WithTimeout(ctx, 15*time.Second)
		client := m.client(telegram.Options{SessionStorage: st})
		if err := client.Run(out, func(ctx context.Context) error {
			_, err := client.API().AuthLogOut(ctx)
			return err
		}); err != nil {
			slog.Warn("telegram: log out failed, removing the local session only", "source", id, "err", err)
		}
		cancel()
	}
	if err := os.Remove(m.statePath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return m.inbox.Clear(ctx, id)
}

func (m *Manager) Stop() {
	m.stop()
	m.mu.Lock()
	conns := make(map[int64]*conn, len(m.conns))
	for id, c := range m.conns {
		conns[id] = c
	}
	m.mu.Unlock()
	for id, c := range conns {
		m.halt(id, c)
	}
}

// fail marks the source broken; a failure to record it is only logged, since the session is gone either way.
func (m *Manager) fail(ctx context.Context, id int64, reason string) {
	if err := m.sources.Fail(ctx, id, reason); err != nil {
		slog.Error("telegram: mark source failed", "source", id, "err", err)
	}
}
