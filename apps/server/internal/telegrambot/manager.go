package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	rejected   = "Telegram rejected the bot's token"
	otherRead  = "Another program is reading this bot's messages"
	unreadable = "The stored token could not be read; set the bot again"
	connected  = "Connected."
	welcome    = connected + " You can write to me here."

	// pollSeconds is how long Telegram holds a request for updates that has none to give.
	pollSeconds    = 25
	firstWait      = time.Second
	longestWait    = time.Minute
	publishTimeout = 5 * time.Second
)

// Owners is what the integrations know of a bot: who owns it, and which of its chats they were granted.
type Owners interface {
	// Link makes userID the owner when code is the one the owner was given.
	Link(ctx context.Context, sourceID int64, code string, userID int64, name string) (bool, error)
	// Hears says whether what the owner writes to the bot is delivered.
	Hears(ctx context.Context, sourceID int64) (bool, error)
	// Owner is the Telegram user id of the owner, or 0.
	Owner(ctx context.Context, sourceID int64) (int64, error)
	// Meet lists a chat somebody wrote from among those the owner can grant, keeping only the latest of those
	// without a grant, and says whether this one has a grant.
	Meet(ctx context.Context, sourceID int64, c sources.Chat) (granted bool, err error)
}

// Manager reads every connected bot, one goroutine each, and sends as them.
type Manager struct {
	api       client
	sources   *sources.Store
	box       *secretbox.Box
	owners    Owners
	publisher transport.Publisher
	// pause waits between two tries, or until ctx ends; a field for tests.
	pause func(ctx context.Context, d time.Duration)

	// mu guards what follows. A reader never takes it, so that it can be held while one ends.
	mu      sync.Mutex
	ctx     context.Context // set by Start
	cancel  context.CancelFunc
	stopped bool
	readers map[int64]*reader
}

type reader struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *reader) end() {
	r.cancel()
	<-r.done
}

func NewManager(client *http.Client, base string, s *sources.Store, box *secretbox.Box, o Owners, p transport.Publisher) *Manager {
	return &Manager{api: newClient(client, base), sources: s, box: box, owners: o, publisher: p, pause: pause,
		readers: map[int64]*reader{}}
}

func pause(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// Start reads every connected bot until Stop, however long ctx lasts.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.ctx != nil {
		return nil
	}
	bots, err := m.sources.Bots(ctx)
	if err != nil {
		return fmt.Errorf("telegrambot: list bots: %w", err)
	}
	m.ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	for _, b := range bots {
		m.read(b.ID)
	}
	return nil
}

// Restart reads a bot afresh, after its token changed, or stops reading it when it was removed. Before Start, as
// when integrations are off, it does nothing.
func (m *Manager) Restart(sourceID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.ctx == nil {
		return
	}
	if r := m.readers[sourceID]; r != nil {
		r.end()
		delete(m.readers, sourceID)
	}
	m.read(sourceID)
}

// Stop ends every wait at once, and returns when nothing is read any more.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = true
	if m.cancel != nil {
		m.cancel()
	}
	for id, r := range m.readers {
		r.end()
		delete(m.readers, id)
	}
}

// read starts the reader of a source; mu is held. The reader finds out itself whether there is a bot to read.
func (m *Manager) read(sourceID int64) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &reader{cancel: cancel, done: make(chan struct{})}
	m.readers[sourceID] = r
	go func() {
		defer close(r.done)
		defer cancel()
		m.keep(ctx, sourceID)
	}()
}

// Check asks Telegram whose token this is; username has no "@". ErrBadToken when it is nobody's.
func (m *Manager) Check(ctx context.Context, token string) (id int64, username string, err error) {
	var me user
	err = m.api.call(ctx, strings.TrimSpace(token), "getMe", struct{}{}, &me, apiTimeout)
	switch code := codeOf(err); {
	case code == http.StatusUnauthorized || code == http.StatusNotFound:
		return 0, "", ErrBadToken
	case err != nil:
		return 0, "", err
	case !me.IsBot || me.ID <= 0:
		return 0, "", ErrBadToken
	}
	return me.ID, me.Username, nil
}

func sealing(sourceID int64) string { return "telegrambot:token:" + strconv.FormatInt(sourceID, 10) }

// Seal closes a token for one source; only this package opens it.
func (m *Manager) Seal(sourceID int64, token string) ([]byte, error) {
	return m.box.Seal([]byte(strings.TrimSpace(token)), sealing(sourceID))
}

var errNoToken = errors.New("telegrambot: there is no token that can be read")

// token is the stored token of a bot, and its sealed form, which is given with errNoToken too.
func (m *Manager) token(ctx context.Context, sourceID int64) (string, []byte, error) {
	sealed, err := m.sources.Credentials(ctx, sourceID)
	if errors.Is(err, sources.ErrNotFound) || (err == nil && len(sealed) == 0) {
		return "", sealed, errNoToken
	}
	if err != nil {
		return "", nil, err
	}
	plain, err := m.box.Open(sealed, sealing(sourceID))
	if err != nil {
		return "", sealed, errNoToken
	}
	return string(plain), sealed, nil
}

// backoff is the wait after a failure, twice the last one each time.
type backoff time.Duration

func (b *backoff) next() time.Duration {
	*b = backoff(min(max(time.Duration(*b)*2, firstWait), longestWait))
	return time.Duration(*b)
}

// errNoBot is a source with nothing to read: no bot any more, or one that is disconnected.
var errNoBot = errors.New("telegrambot: there is no bot to read")

// session is what the reading of one bot begins with.
type session struct {
	token  string
	sealed []byte // as stored: what is written back holds only while this is still the token
	me     identity
	offset int64
}

func (m *Manager) open(ctx context.Context, id int64) (session, error) {
	bots, err := m.sources.Bots(ctx)
	if err != nil {
		return session{}, err
	}
	i := slices.IndexFunc(bots, func(b sources.Source) bool { return b.ID == id })
	if i < 0 || bots[i].Status == sources.StatusDisconnected {
		return session{}, errNoBot
	}
	s := session{me: identity{username: strings.TrimPrefix(bots[i].Account, "@")}}
	if s.token, s.sealed, err = m.token(ctx, id); err != nil {
		return s, err
	}
	number, _, _ := strings.Cut(s.token, ":")
	s.me.id, _ = strconv.ParseInt(number, 10, 64)
	cursor, err := m.sources.Cursor(ctx, id)
	s.offset, _ = strconv.ParseInt(cursor, 10, 64) // 0 before the first update
	return s, err
}

// fail marks the bot broken, unless its token is no longer sealed; false then.
func (m *Manager) fail(ctx context.Context, id int64, sealed []byte, reason string) (current bool) {
	current, err := m.sources.FailCurrent(ctx, id, sealed, reason)
	m.note("mark the bot failed", id, err)
	return current || err != nil
}

// keep reads one bot until ctx ends, its token is rejected, or the token is no longer the one it began with.
func (m *Manager) keep(ctx context.Context, id int64) {
	var wait backoff
	failed := func(what string, err error) {
		if ctx.Err() == nil {
			slog.Warn("telegrambot: "+what, "source", id, "err", err)
			m.pause(ctx, wait.next())
		}
	}
	var s session
	for {
		var err error
		if s, err = m.open(ctx, id); err == nil {
			break
		}
		if errors.Is(err, errNoToken) {
			m.fail(ctx, id, s.sealed, unreadable)
			return
		}
		if errors.Is(err, errNoBot) || ctx.Err() != nil {
			return
		}
		failed("read the bot", err)
	}
	wait = 0
	// Until a first read succeeds, the account may still show what an earlier one said.
	healthy := false
	for ctx.Err() == nil {
		updates, err := m.updates(ctx, s.token, s.offset)
		if ctx.Err() != nil {
			return
		}
		var refused *apiError
		errors.As(err, &refused)
		switch code := codeOf(err); {
		case code == http.StatusUnauthorized || code == http.StatusNotFound || errors.Is(err, ErrBadToken):
			slog.Warn("telegrambot: token rejected", "source", id)
			m.fail(ctx, id, s.sealed, rejected)
			return
		case code == http.StatusConflict:
			healthy = false
			if !m.fail(ctx, id, s.sealed, otherRead) {
				return
			}
			failed("poll", err)
			continue
		case refused != nil && refused.retryAfter > 0:
			slog.Warn("telegrambot: poll", "source", id, "err", err)
			m.pause(ctx, refused.retryAfter)
			continue
		case err != nil:
			failed("poll", err)
			continue
		}
		if !healthy {
			healthy = true
			for _, reason := range []string{rejected, otherRead, unreadable} {
				m.note("clear the bot's error", id, m.sources.ClearError(ctx, id, reason))
			}
		}
		handled := true
		for _, u := range updates {
			// Not confirmed until handled: the same offset asks for it again, after a restart too.
			if err := m.handle(ctx, id, s.token, s.me, u); err != nil {
				failed("handle an update", err)
				handled = false
				break
			}
			s.offset = u.ID + 1
			// The update is handled even if Fidus is stopping. A token changed meanwhile has another cursor.
			current, err := m.sources.AdvanceCursor(context.WithoutCancel(ctx), id, s.sealed, strconv.FormatInt(s.offset, 10))
			m.note("store the cursor", id, err)
			if err == nil && !current {
				return
			}
		}
		if handled {
			wait = 0
		}
	}
}

// note logs a write to the store that failed, unless it only failed because the reading ended.
func (m *Manager) note(what string, id int64, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("telegrambot: "+what, "source", id, "err", err)
	}
}

func (m *Manager) updates(ctx context.Context, token string, offset int64) ([]update, error) {
	in := map[string]any{"timeout": pollSeconds, "allowed_updates": []string{"message", "edited_message", "my_chat_member"}}
	if offset != 0 {
		in["offset"] = offset
	}
	var list []update
	err := m.api.call(ctx, token, "getUpdates", in, &list, pollSeconds*time.Second+10*time.Second)
	return list, err
}

// handle takes one update. An error asks for it again.
func (m *Manager) handle(ctx context.Context, id int64, token string, me identity, u update) error {
	switch {
	case u.Message != nil:
		return m.receive(ctx, id, token, me, u.Message, false)
	case u.Edited != nil:
		return m.receive(ctx, id, token, me, u.Edited, true)
	case u.MyChatMember != nil:
		c, ok := chatOf(u.MyChatMember.Chat)
		state := u.MyChatMember.New
		in := state.Status == "member" || state.Status == "administrator" || state.Status == "creator" ||
			(state.Status == "restricted" && state.IsMember)
		// In a private chat this only says that the person blocked the bot, or no longer does.
		if !ok || !in || c.Kind == sources.ChatPerson {
			return nil
		}
		_, err := m.meet(ctx, id, c, u.MyChatMember.Date)
		return err
	}
	return nil
}

func (m *Manager) meet(ctx context.Context, id int64, c sources.Chat, date int64) (bool, error) {
	at := time.Unix(date, 0).UTC()
	c.LastMessageAt = &at
	return m.owners.Meet(ctx, id, c)
}

// receive lists the message's chat and publishes the message if the chat was granted. Of anyone else nothing is
// kept but the chat, and nothing is answered.
func (m *Manager) receive(ctx context.Context, id int64, token string, me identity, msg *message, edited bool) error {
	c, ok := chatOf(msg.Chat)
	if !ok {
		return nil
	}
	// A code is for Fidus alone: it is never published, whatever becomes of it.
	if code := startCode(msg.Text, me.username); code != "" && c.Kind == sources.ChatPerson {
		if from := person(msg); from != nil && !from.IsBot && !edited && !relayed(msg) {
			linked, err := m.owners.Link(ctx, id, code, from.ID, nameOf(from.ID, from.FirstName, from.LastName, from.Username))
			if err != nil {
				return err
			}
			if linked {
				// The owner is linked whether or not this arrives, and is invited to write only when someone reads.
				text := connected
				hears, err := m.owners.Hears(ctx, id)
				m.note("read the owner's grant", id, err)
				if hears {
					text = welcome
				}
				if _, err := m.send(ctx, token, "sendMessage", map[string]any{"chat_id": msg.Chat.ID, "text": text}); err != nil {
					slog.Warn("telegrambot: greet the owner", "source", id, "err", err)
				}
				return nil
			}
		}
		_, err := m.meet(ctx, id, c, msg.Date)
		return err
	}
	granted, err := m.meet(ctx, id, c, msg.Date)
	if err != nil || !granted {
		return err
	}
	owner, err := m.owners.Owner(ctx, id)
	if err != nil {
		return err
	}
	out, ok := describe(msg, edited, owner, me)
	if !ok {
		return nil
	}
	out.SourceID = id
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	_, err = m.publisher.Publish(ctx, out)
	return err
}
