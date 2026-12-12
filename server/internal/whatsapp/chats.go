package whatsapp

import (
	"context"
	"log/slog"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// knownChats lists the account's groups and phone contacts so chats can be allowed before they send anything.
func knownChats(groups []*types.GroupInfo, contacts map[types.JID]types.ContactInfo) []sources.Chat {
	var out []sources.Chat
	for _, g := range groups {
		if g.Name != "" {
			out = append(out, sources.Chat{Ref: g.JID.ToNonAD().String(), Name: g.Name, Kind: sources.ChatGroup})
		}
	}
	for jid, c := range contacts {
		if jid.Server != types.DefaultUserServer {
			continue
		}
		name := c.FullName
		if name == "" {
			name = c.PushName
		}
		if name == "" {
			name = c.BusinessName
		}
		out = append(out, sources.Chat{Ref: jid.ToNonAD().String(), Name: fallbackName(jid, name), Kind: sources.ChatPerson})
	}
	return out
}

func (m *Manager) loadChats(id int64, cli *whatsmeow.Client) {
	ctx, cancel := context.WithTimeout(m.base, time.Minute)
	defer cancel()
	groups, err := cli.GetJoinedGroups(ctx)
	if err != nil {
		slog.Warn("whatsapp: list groups", "source", id, "err", err)
	}
	var contacts map[types.JID]types.ContactInfo
	if cli.Store.Contacts != nil {
		contacts, _ = cli.Store.Contacts.GetAllContacts(ctx)
	}
	if err := m.sources.UpsertChats(ctx, id, knownChats(groups, contacts)); err != nil {
		slog.Warn("whatsapp: save chats", "source", id, "err", err)
	}
}
