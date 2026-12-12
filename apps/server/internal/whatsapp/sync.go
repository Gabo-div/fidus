package whatsapp

import (
	"cmp"
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// displayName names a person: their name in the owner's contacts, otherwise their number followed by the name
// they chose for themselves. A LID has no number to show.
func displayName(jid types.JID, saved, push string) string {
	if saved = strings.TrimSpace(saved); saved != "" {
		return saved
	}
	push = strings.TrimSpace(push)
	if jid.Server != types.DefaultUserServer {
		return cmp.Or(push, "Unknown contact")
	}
	if push == "" {
		return "+" + jid.User
	}
	return "+" + jid.User + " (" + push + ")"
}

// historyChats takes, from the history WhatsApp sends after linking, each chat and when it was last active.
// Only names and times are kept; the old messages are not read.
func historyChats(data *waHistorySync.HistorySync, name func(types.JID) string) []sources.Chat {
	var out []sources.Chat
	for _, conv := range data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil || jid.User == "" {
			continue
		}
		jid = jid.ToNonAD()
		c := sources.Chat{Ref: jid.String()}
		switch jid.Server {
		case types.GroupServer:
			c.Kind, c.Name = sources.ChatGroup, cmp.Or(conv.GetName(), conv.GetDisplayName(), name(jid))
		case types.DefaultUserServer, types.HiddenUserServer:
			c.Kind, c.Name = sources.ChatPerson, name(jid)
		default:
			continue
		}
		if ts := max(conv.GetConversationTimestamp(), conv.GetLastMsgTimestamp()); ts > 0 {
			at := time.Unix(int64(ts), 0).UTC() //nolint:gosec // a Unix time in seconds
			c.LastMessageAt = &at
		}
		out = append(out, c)
	}
	return out
}

// syncGiveUp is when a sync that never reports its end stops being shown as in progress.
const syncGiveUp = 15 * time.Minute

// chatSync follows the first history sync after linking, which is when the chat list fills in.
type chatSync struct {
	mu      sync.Mutex
	started time.Time
	percent int
	done    bool
}

func newSync(now time.Time) *chatSync { return &chatSync{started: now} }

func (s *chatSync) progress(percent int, _ time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.percent = max(s.percent, min(percent, 100))
	s.done = s.done || s.percent >= 100
}

func (s *chatSync) state(now time.Time) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.done && now.Sub(s.started) < syncGiveUp, s.percent
}

// ChatSync tells whether the source is still receiving its chat list after linking, and how far along it is.
func (m *Manager) ChatSync(id int64) (bool, int) {
	m.mu.Lock()
	s := m.syncs[id]
	m.mu.Unlock()
	if s == nil {
		return false, 0
	}
	return s.state(time.Now())
}

func (m *Manager) startSync(id int64) *chatSync {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.syncs[id]
	if s == nil {
		s = newSync(time.Now())
		m.syncs[id] = s
	}
	return s
}

func (m *Manager) history(id int64, cli *whatsmeow.Client, data *waHistorySync.HistorySync) {
	s := m.startSync(id)
	if data.GetSyncType() == waHistorySync.HistorySync_INITIAL_BOOTSTRAP || data.GetProgress() > 0 {
		s.progress(int(data.GetProgress()), time.Now())
	}
	ctx, cancel := context.WithTimeout(m.base, time.Minute)
	defer cancel()
	push := map[string]string{}
	for _, p := range data.GetPushnames() {
		push[p.GetID()] = p.GetPushname()
	}
	chats := historyChats(data, func(j types.JID) string {
		if j.Server == types.HiddenUserServer && cli.Store.LIDs != nil {
			if pn, err := cli.Store.LIDs.GetPNForLID(ctx, j); err == nil && !pn.IsEmpty() {
				j = pn
			}
		}
		return personName(ctx, cli, j, push[j.String()])
	})
	for i, c := range chats {
		if jid, err := types.ParseJID(c.Ref); err == nil && jid.Server == types.HiddenUserServer && cli.Store.LIDs != nil {
			if pn, err := cli.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
				chats[i].Ref = pn.ToNonAD().String()
			}
		}
	}
	if err := m.sources.UpsertChats(ctx, id, chats); err != nil {
		slog.Warn("whatsapp: save chats from history", "source", id, "err", err)
	}
}
