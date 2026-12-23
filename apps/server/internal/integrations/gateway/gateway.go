// Package gateway is the HTTP API outside programs call, under Prefix. Who is calling is
// settled before a request gets here.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// Prefix is the path the API lives under.
const Prefix = "/integrations/v1"

const allPausedReason = "All integrations are paused"

// SourceReader looks up the account a grant is on.
type SourceReader interface {
	Get(ctx context.Context, id int64) (sources.Source, error)
}

type Server struct {
	store   *integrations.Store
	sources SourceReader
}

func New(s *integrations.Store, src SourceReader) *Server {
	return &Server{store: s, sources: src}
}

type caller struct{}

// WithIntegration says whose key the request carried.
func WithIntegration(ctx context.Context, in integrations.Integration) context.Context {
	return context.WithValue(ctx, caller{}, in)
}

// Handler routes by hand, so that no answer is ever the redirect or plain text a mux would give.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != Prefix+"/me":
			fail(w, http.StatusNotFound, "not found")
		case r.Method != http.MethodGet:
			w.Header().Set("Allow", http.MethodGet)
			fail(w, http.StatusMethodNotAllowed, "only GET")
		default:
			s.me(w, r)
		}
	})
}

// The answers name accounts as the owner does: no ids, phone numbers or chat refs.
type me struct {
	Name          string  `json:"name"`
	Paused        bool    `json:"paused"`
	PauseReason   string  `json:"pause_reason"`
	ChangePending bool    `json:"change_pending"`
	Limits        limits  `json:"limits"`
	Grants        []grant `json:"grants"`
}

type limits struct {
	PerMinute       int `json:"per_minute"`
	PerDay          int `json:"per_day"`
	PerChatMinute   int `json:"per_chat_minute"`
	NewChatsPerHour int `json:"new_chats_per_hour"`
}

type grant struct {
	Account      string                    `json:"account"`
	Kind         sources.Kind              `json:"kind"`
	AllChats     bool                      `json:"all_chats"`
	Chats        int                       `json:"chats"`
	Capabilities []integrations.Capability `json:"capabilities"`
	CommandsFrom integrations.CommandsFrom `json:"commands_from"`
	AskFirst     bool                      `json:"ask_first"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	in, ok := r.Context().Value(caller{}).(integrations.Integration)
	if !ok {
		fail(w, http.StatusUnauthorized, "missing or invalid token")
		return
	}
	out, err := s.describe(r.Context(), in)
	if err != nil {
		slog.Error("integrations: describe", "integration", in.ID, "err", err)
		fail(w, http.StatusInternalServerError, "internal error")
		return
	}
	write(w, http.StatusOK, out)
}

func (s *Server) describe(ctx context.Context, in integrations.Integration) (me, error) {
	out := me{
		Name: in.Name, Paused: in.Paused, PauseReason: in.PauseReason, ChangePending: in.Pending != nil,
		Limits: limits(in.Limits), Grants: []grant{},
	}
	all, err := s.store.AllPaused(ctx)
	if err != nil {
		return me{}, err
	}
	if all {
		out.Paused, out.PauseReason = true, allPausedReason
	}
	grants, err := s.store.Grants(ctx, in.ID)
	if err != nil {
		return me{}, err
	}
	for _, g := range grants {
		src, err := s.sources.Get(ctx, g.SourceID)
		// Deleted since the grants were read, and the grant with it.
		if errors.Is(err, sources.ErrNotFound) {
			continue
		}
		if err != nil {
			return me{}, err
		}
		effective := slices.DeleteFunc(slices.Clone(g.Capabilities), func(c integrations.Capability) bool {
			return !integrations.Allows(g, in.Manifest, c)
		})
		out.Grants = append(out.Grants, grant{
			Account: src.Name, Kind: src.Kind, AllChats: g.AllChats, Chats: len(g.Chats),
			Capabilities: effective, CommandsFrom: g.CommandsFrom, AskFirst: g.AskFirst,
		})
	}
	return out, nil
}

func fail(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]string{"error": message})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Debug("integrations: write", "err", err)
	}
}
