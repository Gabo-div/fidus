package whatsapp

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	_ "modernc.org/sqlite"

	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/private"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

var ErrConnected = errors.New("whatsapp: source is already linked")

var (
	webAddress = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s"']+`)
	// longNumber finds phone numbers, LIDs and group ids.
	longNumber = regexp.MustCompile(`[0-9]{7,}`)
	// nodeStart is where the library begins to print an XML node, and nodeTag one of its tags with its attributes.
	nodeStart = regexp.MustCompile(`</?[a-z]`)
	nodeTag   = regexp.MustCompile(`<(/?[a-z][a-z0-9_:.-]*)(?:\s+[a-z0-9_:.-]+="[^"]*")*\s*(/?)>`)
)

// redacted drops from the library's words what names a person, a chat or the address of a file.
func redacted(s string) string {
	return longNumber.ReplaceAllString(webAddress.ReplaceAllString(withoutNodes(s), "[address]"), "[number]")
}

// withoutNodes keeps only the tags of the nodes a line prints: their attributes and content hold names and words.
func withoutNodes(s string) string {
	start := nodeStart.FindStringIndex(s)
	if start == nil {
		return s
	}
	nodes := s[start[0]:]
	var out strings.Builder
	out.WriteString(s[:start[0]])
	end := 0
	for _, t := range nodeTag.FindAllStringSubmatchIndex(nodes, -1) {
		out.WriteString("<" + nodes[t[2]:t[3]] + nodes[t[4]:t[5]] + ">")
		end = t[1]
	}
	// What follows the last tag is kept unless it may be the rest of a tag that could not be read.
	if rest := nodes[end:]; !strings.ContainsAny(rest, `<>="`) {
		out.WriteString(rest)
	}
	return out.String()
}

const loggedOut = "WhatsApp logged this device out; reconnect the source"

type pairSession struct {
	state  Pairing
	cancel context.CancelFunc
	client *whatsmeow.Client
}

// Manager keeps one linked-device session per WhatsApp source.
type Manager struct {
	db        *sql.DB
	container *sqlstore.Container
	sources   *sources.Store
	box       *secretbox.Box
	inbox     *inbox.Store
	log       waLog.Logger
	base      context.Context
	stop      context.CancelFunc

	mu      sync.Mutex
	clients map[int64]*whatsmeow.Client
	pairing map[int64]*pairSession

	groupsMu sync.Mutex
	// groups caches the names of groups and channels, which are not in the contact list.
	groups map[types.JID]string
	// following marks the clients whose channels are being polled.
	following map[*whatsmeow.Client]bool
	// syncs follows the chat list arriving after each link.
	syncs map[int64]*chatSync
	// download fetches a message's media; tests swap it so nothing reaches WhatsApp.
	download func(context.Context, *whatsmeow.Client, whatsmeow.DownloadableMessage) ([]byte, error)
	// publisher is nil unless integrations are on.
	publisher transport.Publisher
	// kept is what arrived while there is a publisher, the oldest first; guarded by mu.
	kept []heard
	// online gives what a connected client sends through.
	online func(*whatsmeow.Client) (wire, bool)
	// patience is how long handling one event may take; tests shorten it.
	patience time.Duration
}

func NewManager(path string, s *sources.Store, box *secretbox.Box, in *inbox.Store) (*Manager, error) {
	if err := private.File(path); err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	conn, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	log := slogLogger{slog.Default().With("component", "whatsapp")}
	container := sqlstore.NewWithDB(conn, "sqlite3", log)
	if err := container.Upgrade(context.Background()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("whatsapp store: %w", err)
	}
	store.SetOSInfo("Fidus", [3]uint32{1, 0, 0})
	base, stop := context.WithCancel(context.Background())
	return &Manager{
		db: conn, container: container, sources: s, box: box, inbox: in, log: log, base: base, stop: stop,
		clients: map[int64]*whatsmeow.Client{}, pairing: map[int64]*pairSession{}, groups: map[types.JID]string{},
		following: map[*whatsmeow.Client]bool{}, syncs: map[int64]*chatSync{}, patience: 10 * time.Second, online: online,
		download: func(ctx context.Context, cli *whatsmeow.Client, file whatsmeow.DownloadableMessage) ([]byte, error) {
			return cli.Download(ctx, file)
		},
	}, nil
}

// Start reconnects every linked source; a source whose device is gone is marked so the owner can link it again.
func (m *Manager) Start(ctx context.Context) {
	list, err := m.sources.List(ctx)
	if err != nil {
		slog.Error("whatsapp: list sources", "err", err)
		return
	}
	for _, src := range list {
		if src.Kind != sources.KindWhatsApp || src.Status == sources.StatusDisconnected {
			continue
		}
		if err := m.resume(ctx, src.ID); err != nil {
			slog.Warn("whatsapp: resume failed", "source", src.ID, "err", err)
			m.fail(ctx, src.ID, err.Error())
		}
	}
}

func (m *Manager) device(ctx context.Context, id int64) (*store.Device, error) {
	sealed, err := m.sources.Credentials(ctx, id)
	if err != nil {
		return nil, err
	}
	raw, err := syncer.Open(m.box, id, sealed)
	if err != nil {
		return nil, errors.New("stored WhatsApp session could not be read; reconnect the source")
	}
	jid, err := types.ParseJID(string(raw))
	if err != nil {
		return nil, errors.New("stored WhatsApp session is invalid; reconnect the source")
	}
	return m.container.GetDevice(ctx, jid)
}

func (m *Manager) resume(ctx context.Context, id int64) error {
	dev, err := m.device(ctx, id)
	if err != nil {
		return err
	}
	if dev == nil {
		return errors.New("WhatsApp session is gone; reconnect the source")
	}
	cli := m.client(id, dev)
	m.mu.Lock()
	m.clients[id] = cli
	m.mu.Unlock()
	go m.connect(id, cli)
	return nil
}

// connect retries until the first connection works; after that whatsmeow reconnects on its own.
func (m *Manager) connect(id int64, cli *whatsmeow.Client) {
	backoff := 5 * time.Second
	for {
		m.mu.Lock()
		current := m.clients[id] == cli
		m.mu.Unlock()
		if !current {
			return
		}
		err := cli.Connect()
		if err == nil || errors.Is(err, whatsmeow.ErrAlreadyConnected) {
			return
		}
		slog.Warn("whatsapp: connection failed, retrying", "source", id, "err", err, "in", backoff)
		select {
		case <-m.base.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 10*time.Minute)
	}
}

// client builds a session that acknowledges a message only after it is in the inbox, so a failed write is delivered again.
func (m *Manager) client(id int64, dev *store.Device) *whatsmeow.Client {
	cli := whatsmeow.NewClient(dev, m.log)
	cli.SynchronousAck = true
	if m.publisher != nil {
		cli.SetMediaHTTPClient(mediaClient)
	}
	cli.AddEventHandlerWithSuccessStatus(m.handler(id, cli))
	return cli
}

// Pair starts linking a source; the QR code to scan shows up in Pairing.
// The network connect runs outside the lock so event handlers and status polls never wait on it.
func (m *Manager) Pair(id int64) error {
	m.mu.Lock()
	if m.clients[id] != nil {
		m.mu.Unlock()
		return ErrConnected
	}
	old := m.pairing[id]
	delete(m.pairing, id)
	m.mu.Unlock()
	if old != nil {
		old.cancel()
		old.client.Disconnect()
	}

	cli := m.client(id, m.container.NewDevice())
	ctx, cancel := context.WithTimeout(m.base, 5*time.Minute)
	qr, err := cli.GetQRChannel(ctx)
	if err != nil {
		cancel()
		return err
	}
	if err := cli.Connect(); err != nil {
		cancel()
		return fmt.Errorf("WhatsApp connection failed: %w", err)
	}
	sess := &pairSession{state: Pairing{Status: StatusWaiting}, cancel: cancel, client: cli}

	m.mu.Lock()
	if m.clients[id] != nil {
		m.mu.Unlock()
		cancel()
		cli.Disconnect()
		return ErrConnected
	}
	if other := m.pairing[id]; other != nil {
		other.cancel()
		go other.client.Disconnect()
	}
	m.pairing[id] = sess
	m.mu.Unlock()
	go m.watch(id, sess, qr)
	return nil
}

func (m *Manager) watch(id int64, sess *pairSession, qr <-chan whatsmeow.QRChannelItem) {
	defer sess.cancel()
	for item := range qr {
		if item.Event == whatsmeow.QRChannelSuccess.Event {
			m.finish(id, sess)
			return
		}
		m.mu.Lock()
		if m.pairing[id] == sess {
			sess.state = sess.state.next(item)
		}
		m.mu.Unlock()
	}
}

// finish links the source only while this pairing is still the current one; Disconnect and a newer Pair
// take the same lock, so a cancelled pairing can never mark the source connected.
func (m *Manager) finish(id int64, sess *pairSession) {
	ctx, cancel := context.WithTimeout(m.base, 30*time.Second)
	defer cancel()
	m.mu.Lock()
	current := m.pairing[id] == sess
	var err error
	if current {
		if err = m.link(ctx, id, sess.client); err == nil {
			sess.state = Pairing{Status: StatusConnected}
			m.clients[id] = sess.client
			m.syncs[id] = newSync(time.Now())
		} else {
			sess.state = Pairing{Status: StatusFailed, Error: "Linking failed; try again"}
			if errors.Is(err, sources.ErrAccountInUse) {
				sess.state.Error = "This WhatsApp account is already linked to another source"
			}
		}
	}
	m.mu.Unlock()
	if current && err == nil {
		return
	}
	if err != nil {
		slog.Warn("whatsapp: linking failed", "source", id, "err", err)
	}
	if err := sess.client.Logout(ctx); err != nil {
		slog.Warn("whatsapp: log out after a failed link", "source", id, "err", err)
	}
	sess.client.Disconnect()
	if current {
		if err := m.inbox.Clear(ctx, id); err != nil {
			slog.Warn("whatsapp: clear inbox", "source", id, "err", err)
		}
	}
}

func (m *Manager) link(ctx context.Context, id int64, cli *whatsmeow.Client) error {
	if cli.Store.ID == nil {
		return errors.New("paired without a device id")
	}
	jid := *cli.Store.ID
	sealed, err := syncer.Seal(m.box, id, []byte(jid.String()))
	if err != nil {
		return err
	}
	_, err = m.sources.Connect(ctx, id, "+"+jid.User, sealed)
	return err
}

func (m *Manager) Pairing(id int64) Pairing {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess := m.pairing[id]; sess != nil {
		return sess.state
	}
	if m.clients[id] != nil {
		return Pairing{Status: StatusConnected}
	}
	return Pairing{Status: StatusIdle}
}

// Disconnect logs the linked device out of WhatsApp and forgets what it buffered; the source row is reset by the caller.
func (m *Manager) Disconnect(ctx context.Context, id int64) error {
	m.mu.Lock()
	cli := m.clients[id]
	delete(m.clients, id)
	m.forget(id)
	if sess := m.pairing[id]; sess != nil {
		sess.cancel()
		sess.client.Disconnect()
		delete(m.pairing, id)
	}
	m.mu.Unlock()

	if cli == nil {
		if dev, err := m.device(ctx, id); err == nil && dev != nil {
			cli = whatsmeow.NewClient(dev, m.log)
		}
	}
	if cli != nil {
		if err := cli.Logout(ctx); err != nil {
			slog.Warn("whatsapp: logout failed, removing the local session only", "source", id, "err", err)
			if cli.Store.ID != nil {
				if err := cli.Store.Delete(ctx); err != nil {
					slog.Warn("whatsapp: delete local session", "source", id, "err", err)
				}
			}
		}
		cli.Disconnect()
	}
	return m.inbox.Clear(ctx, id)
}

func (m *Manager) Stop() {
	m.stop()
	m.mu.Lock()
	for _, cli := range m.clients {
		cli.Disconnect()
	}
	for _, sess := range m.pairing {
		sess.client.Disconnect()
	}
	m.mu.Unlock()
	m.db.Close()
}

func (m *Manager) handler(id int64, cli *whatsmeow.Client) whatsmeow.EventHandlerWithSuccessStatus {
	return func(e any) bool {
		ctx, cancel := context.WithTimeout(m.base, m.patience)
		defer cancel()
		switch evt := e.(type) {
		case *events.Message:
			name := m.chatName(ctx, cli, evt)
			msg, keep := toMessage(evt, name)
			var pub transport.Message
			var publishable bool
			if m.publisher != nil {
				pub, publishable = describe(evt, own(cli))
				m.amend(ctx, id, cli, evt)
			}
			if !keep && !publishable {
				return true
			}
			chat := phoneOf(ctx, cli, evt.Info.Chat.ToNonAD())
			if keep {
				// The push name is whatever the sender chose; the saved contact or the number tells who it really is.
				if !msg.FromOwner && msg.ChatKind != sources.ChatChannel {
					msg.Author = personName(ctx, cli, evt.Info.Sender.ToNonAD(), evt.Info.PushName)
				}
				msg = onPhone(msg, chat)
				msg.ReplyTo = quote(evt.Message, own(cli), func(j types.JID) string { return personName(ctx, cli, j, "") })
			}
			on, err := m.sources.Enabled(ctx, id)
			if err != nil {
				slog.Warn("whatsapp: read source state", "source", id, "err", err)
			}
			var claimed bool
			if on && publishable {
				pub.SourceID, pub.ChatRef, pub.ChatName = id, chat.String(), name
				pub.SenderRef, pub.SenderName, pub.SenderPhone = sender(ctx, cli, evt)
				if pub.SenderPhone == "" {
					pub.SenderPhone = m.linkedPhone(pub.SenderRef)
				}
				// Before publishing, so that a program woken by the event can read it back.
				m.remember(cli, evt, pub)
				claimed = m.publish(pub)
			}
			if !keep {
				return true
			}
			if on && !claimed {
				msg = m.attach(id, cli, evt, msg)
			}
			// Publishing and downloading may have used up the time of the first context.
			ctx, done := context.WithTimeout(m.base, m.patience)
			defer done()
			// A claimed command is the integration's, not news for the agent.
			if !claimed {
				if _, err := m.inbox.AddIfEnabled(ctx, id, msg); err != nil {
					slog.Error("whatsapp: buffer message", "source", id, "err", err)
					return false
				}
			}
			recordActivity(ctx, m.sources, id, msg)
		case *events.Connected:
			if err := m.sources.ClearError(ctx, id, loggedOut); err != nil {
				slog.Warn("whatsapp: clear error", "source", id, "err", err)
			}
			if cli != nil {
				go m.loadChats(id, cli)
				m.mu.Lock()
				started := m.following[cli]
				m.following[cli] = true
				m.mu.Unlock()
				if !started {
					go m.followChannels(id, cli)
				}
			}
		case *events.HistorySync:
			if cli != nil {
				m.history(id, cli, evt.Data)
			}
		case *events.AppStateSyncComplete:
			// Contacts arrive some time after linking; list the chats again once they are in.
			if cli != nil {
				go m.loadChats(id, cli)
			}
		case *events.DeleteForMe:
			if m.publisher != nil && cli != nil {
				m.unhear(ctx, id, cli, evt.ChatJID, func(old transport.Message) bool { return old.ID == evt.MessageID })
			}
		// A clearing may be replayed long after, so it takes only what was there then.
		case *events.ClearChat:
			if m.publisher != nil && cli != nil {
				m.unhear(ctx, id, cli, evt.JID, func(old transport.Message) bool { return !old.SentAt.After(evt.Timestamp) })
			}
		case *events.DeleteChat:
			if m.publisher != nil && cli != nil {
				m.unhear(ctx, id, cli, evt.JID, func(old transport.Message) bool { return !old.SentAt.After(evt.Timestamp) })
			}
		case *events.LoggedOut:
			m.mu.Lock()
			if m.clients[id] == cli {
				delete(m.clients, id)
				m.forget(id)
			}
			m.mu.Unlock()
			m.fail(ctx, id, loggedOut)
		}
		return true
	}
}

func (m *Manager) chatName(ctx context.Context, cli *whatsmeow.Client, evt *events.Message) string {
	chat := evt.Info.Chat.ToNonAD()
	if chat.Server == types.GroupServer {
		m.groupsMu.Lock()
		name, ok := m.groups[chat]
		m.groupsMu.Unlock()
		if ok {
			return name
		}
		info, err := cli.GetGroupInfo(ctx, chat)
		if err != nil || info.Name == "" {
			return "Group"
		}
		m.groupsMu.Lock()
		m.groups[chat] = info.Name
		m.groupsMu.Unlock()
		return info.Name
	}
	if chat.Server == types.NewsletterServer {
		m.groupsMu.Lock()
		name, ok := m.groups[chat]
		m.groupsMu.Unlock()
		if ok {
			return name
		}
		info, err := cli.GetNewsletterInfo(ctx, chat)
		if err != nil || info.ThreadMeta.Name.Text == "" {
			return "Channel"
		}
		m.groupsMu.Lock()
		m.groups[chat] = info.ThreadMeta.Name.Text
		m.groupsMu.Unlock()
		return info.ThreadMeta.Name.Text
	}
	push := ""
	if !evt.Info.IsFromMe {
		push = evt.Info.PushName
	}
	return personName(ctx, cli, chat, push)
}

// personName is the saved contact's name for a person, looking a LID up under its phone number too.
func personName(ctx context.Context, cli *whatsmeow.Client, jid types.JID, push string) string {
	if cli.Store.Contacts == nil || cli.Store.LIDs == nil {
		return fallbackName(jid, push)
	}
	contact := jid
	if jid.Server == types.HiddenUserServer {
		if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			contact = pn
		}
	}
	for i, j := range []types.JID{jid, contact} {
		if i == 1 && contact == jid {
			break
		}
		if c, err := cli.Store.Contacts.GetContact(ctx, j); err == nil && (c.FullName != "" || c.PushName != "" || c.BusinessName != "") {
			return displayName(contact, c.FullName, cmp.Or(c.PushName, c.BusinessName, push))
		}
	}
	return fallbackName(contact, push)
}

// linkedPhone is the number of the account linked here whose LID ref is, so the owner's other account is
// recognised before WhatsApp has said which number is behind it.
func (m *Manager) linkedPhone(ref string) string {
	jid, err := types.ParseJID(ref)
	if err != nil || jid.Server != types.HiddenUserServer {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cli := range m.clients {
		if id := cli.Store.ID; id != nil && cli.Store.GetLID().User == jid.User {
			return "+" + id.User
		}
	}
	return ""
}

// own tells whether a sender is this linked account, by phone number or by LID.
func own(cli *whatsmeow.Client) func(types.JID) bool {
	return func(j types.JID) bool {
		if id := cli.Store.ID; id != nil && j.User == id.User && j.Server == types.DefaultUserServer {
			return true
		}
		lid := cli.Store.GetLID()
		return !lid.IsEmpty() && j.User == lid.User && j.Server == types.HiddenUserServer
	}
}

// attach downloads the message's picture, voice note or PDF, only for chats the source reads.
func (m *Manager) attach(id int64, cli *whatsmeow.Client, evt *events.Message, msg ingest.Message) ingest.Message {
	file, f, ok := wanted(evt.Message)
	if !ok {
		return msg
	}
	ctx, cancel := context.WithTimeout(m.base, 2*time.Minute)
	defer cancel()
	if reads, err := m.sources.Reads(ctx, id, msg.ChatRef); err != nil || !reads {
		return msg
	}
	data, err := m.download(ctx, cli, file)
	// A body over the media client's cap is oversize, not a failed download.
	var tooBig *http.MaxBytesError
	if err != nil && !errors.As(err, &tooBig) {
		slog.Warn("whatsapp: media not downloaded", "source", id, "err", redacted(err.Error()))
		return msg
	}
	if err != nil || !fits(f.Kind, data) {
		slog.Warn("whatsapp: media larger than declared", "source", id, "kind", f.Kind, "bytes", len(data))
		msg.Body = strings.TrimSpace(msg.Body + "\n" + media.NotRead(1))
		return msg
	}
	f.Data = data
	msg.Media = append(msg.Media, f)
	return msg
}

type slogLogger struct{ l *slog.Logger }

func (s slogLogger) Warnf(msg string, args ...any)  { s.l.Warn(redacted(fmt.Sprintf(msg, args...))) }
func (s slogLogger) Errorf(msg string, args ...any) { s.l.Error(redacted(fmt.Sprintf(msg, args...))) }
func (s slogLogger) Infof(string, ...any)           {}
func (s slogLogger) Debugf(string, ...any)          {}
func (s slogLogger) Sub(module string) waLog.Logger { return slogLogger{s.l.With("module", module)} }

func (m *Manager) fail(ctx context.Context, id int64, reason string) {
	if err := m.sources.Fail(ctx, id, reason); err != nil {
		slog.Error("whatsapp: mark source failed", "source", id, "err", err)
	}
}

// recordActivity moves the chat up the list as soon as a message arrives, even while the source is off and
// nothing is read; failing to record it only leaves the order as it was.
func recordActivity(ctx context.Context, s *sources.Store, id int64, msg ingest.Message) {
	if err := s.TouchChat(ctx, id, sources.Chat{Ref: msg.ChatRef, Name: msg.ChatName, Kind: msg.ChatKind, LastMessageAt: &msg.SentAt}); err != nil {
		slog.Warn("whatsapp: record chat activity", "source", id, "err", err)
	}
}
