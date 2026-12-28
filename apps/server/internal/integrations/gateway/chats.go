package gateway

import (
	"context"
	"net/http"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

// chats lists what is granted; which chats those are is for the gate to say.
func (s *Server) chats(w http.ResponseWriter, r *http.Request, c caller) {
	id := c.integration.ID
	listings, reason, err := s.gate.Chats(r.Context(), id, s.sources.Chats)
	if err != nil {
		serverFault(w, "chats", id, err)
		return
	}
	if reason != "" {
		refused(w, reason)
		return
	}
	out, err := s.opaque(r.Context(), id, listings)
	if err != nil {
		serverFault(w, "chats", id, err)
		return
	}
	write(w, http.StatusOK, map[string][]chat{"chats": out})
}

// opaque shows the chats under the ids and names this integration may see.
func (s *Server) opaque(ctx context.Context, integrationID int64, listings []integrations.Listing) ([]chat, error) {
	out := []chat{}
	for _, l := range listings {
		source, err := s.hub.PublicID(ctx, integrationID, integrations.RefSource, l.SourceID, "")
		if err != nil {
			return nil, err
		}
		for _, listed := range l.Chats {
			public, err := s.hub.PublicID(ctx, integrationID, integrations.RefChat, l.SourceID, listed.Ref)
			if err != nil {
				return nil, err
			}
			out = append(out, chat{ID: public, SourceID: source, Name: shownName(listed.Name, listed.Ref, l.Identity), Kind: listed.Kind})
		}
	}
	return out, nil
}
