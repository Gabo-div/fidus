package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	// historyPath is not there at all without a history.
	historyPath                = "/chats/*/messages"
	defaultHistory, maxHistory = 30, 50
)

// line is a message read back from a chat, each part as in an event.
type line struct {
	MessageID string  `json:"message_id,omitempty"` // of one the program received or sent
	SentAt    string  `json:"sent_at"`
	Forwarded bool    `json:"forwarded"`
	Trigger   trigger `json:"trigger"`
	Sender    *sender `json:"sender,omitempty"`
	Content   content `json:"content"`
	Quoted    *quoted `json:"quoted,omitempty"`
}

func (s *Server) past(w http.ResponseWriter, r *http.Request, c caller) {
	limit := defaultHistory
	if asked := r.URL.Query().Get("limit"); asked != "" {
		n, err := strconv.Atoi(asked)
		if err != nil || n < 1 || n > maxHistory {
			fail(w, http.StatusBadRequest, "limit goes from 1 to 50")
			return
		}
		limit = n
	}
	id := c.integration.ID
	out, err := s.readBack(r.Context(), id, r.PathValue("id"), limit)
	var denied integrations.RefusedError
	switch {
	case errors.As(err, &denied):
		refused(w, denied.Reason)
	case errors.Is(err, integrations.ErrNotFound), errors.Is(err, transport.ErrUnknownChat):
		notFound(w)
	case errors.Is(err, transport.ErrNotConnected):
		fail(w, http.StatusServiceUnavailable, "the account is not connected")
	case errors.Is(err, integrations.ErrNotRead):
		fail(w, http.StatusBadGateway, "the platform could not be read")
	case err != nil:
		serverFault(w, "history", id, err)
	default:
		write(w, http.StatusOK, map[string][]line{"messages": out})
	}
}

func (s *Server) readBack(ctx context.Context, integrationID int64, chatID string, limit int) ([]line, error) {
	found, err := s.history.Read(ctx, integrationID, chatID, limit)
	if err != nil {
		return nil, err
	}
	_, source, _, err := s.hub.Ref(ctx, integrationID, chatID)
	if err != nil {
		return nil, err
	}
	identity, err := s.identity(ctx, integrationID, source)
	if err != nil {
		return nil, err
	}
	out := []line{}
	for _, l := range found {
		words, err := s.words(ctx, integrationID, l.Message, l.By, l.EventID, identity)
		if err != nil {
			return nil, err
		}
		out = append(out, line{
			MessageID: l.MessageID(), SentAt: l.SentAt.UTC().Format(time.RFC3339), Forwarded: l.Forwarded,
			Trigger: trigger{By: l.By}, Sender: words.sender, Content: words.content, Quoted: words.quoted,
		})
	}
	return out, nil
}

// identity says whether the integration may now see who people are on this account.
func (s *Server) identity(ctx context.Context, integrationID, sourceID int64) (bool, error) {
	in, err := s.store.Get(ctx, integrationID)
	if err != nil {
		return false, err
	}
	grants, err := s.store.Grants(ctx, integrationID)
	if err != nil {
		return false, err
	}
	for _, g := range grants {
		if g.SourceID == sourceID {
			return integrations.Allows(g, in.Manifest, integrations.IdentityRead), nil
		}
	}
	return false, nil
}
