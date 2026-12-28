// Package gateway is the HTTP API outside programs call, under Prefix. Who is calling is
// settled before a request gets here.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

// Prefix is the path the API lives under.
const Prefix = "/integrations/v1"

const allPausedReason = "All integrations are paused"

// SourceReader looks up the accounts grants are on, and their chats.
type SourceReader interface {
	// Account finds a bot account too, which is granted like any other.
	Account(ctx context.Context, id int64) (sources.Source, error)
	Chats(ctx context.Context, id int64) ([]sources.Chat, error)
}

type Deps struct {
	Store   *integrations.Store
	Gate    *integrations.Gate
	Hub     *integrations.Hub
	Sources SourceReader
	// Files downloads from each kind of account that is connected live.
	Files map[sources.Kind]transport.Downloader
	// Outbox is what sends.
	Outbox *integrations.Outbox
	// History reads chats back; without it that call answers 404.
	History *integrations.History
}

type Server struct {
	store     *integrations.Store
	gate      *integrations.Gate
	hub       *integrations.Hub
	sources   SourceReader
	files     map[sources.Kind]transport.Downloader
	outbox    *integrations.Outbox
	history   *integrations.History
	wait      time.Duration // sendWait, but for tests
	transfers places        // files being moved, in either direction
	waits     places        // reads of confirmations that wait
}

func New(d Deps) *Server {
	return &Server{store: d.Store, gate: d.Gate, hub: d.Hub, sources: d.Sources, files: d.Files, outbox: d.Outbox,
		history: d.History, wait: sendWait, transfers: places{perOne: maxTransfersEach, inAll: maxTransfers},
		waits: places{perOne: maxConfirmationWaits}}
}

type callerKey struct{}

type caller struct {
	integration integrations.Integration
	again       func(context.Context) error
}

// WithIntegration says whose key the request carried, and how to check that key again while a call waits.
func WithIntegration(ctx context.Context, in integrations.Integration, again func(context.Context) error) context.Context {
	return context.WithValue(ctx, callerKey{}, caller{in, again})
}

type route struct {
	method string
	// path is under Prefix; a "*" in it stands for one id, which the handler reads as "id".
	path   string
	handle func(*Server, http.ResponseWriter, *http.Request, caller)
}

var routes = []route{
	{http.MethodGet, "/me", (*Server).me},
	{http.MethodPut, "/manifest", (*Server).declare},
	{http.MethodPost, "/events/poll", (*Server).poll},
	{http.MethodGet, "/chats", (*Server).chats},
	{http.MethodGet, historyPath, (*Server).past},
	{http.MethodGet, "/files/*", (*Server).file},
	{http.MethodPost, "/files", (*Server).upload},
	{http.MethodPost, "/messages", (*Server).send},
	{http.MethodGet, "/messages/*", (*Server).sent},
	{http.MethodPatch, "/messages/*", (*Server).edit},
	{http.MethodDelete, "/messages/*", (*Server).remove},
	{http.MethodPut, "/messages/*/reaction", (*Server).react},
	{http.MethodPost, "/confirmations", (*Server).confirm},
	{http.MethodGet, "/confirmations/*", (*Server).confirmed},
}

func match(shape, path string) (id string, ok bool) {
	head, tail, one := strings.Cut(shape, "*")
	if !one {
		return "", path == shape
	}
	rest, starts := strings.CutPrefix(path, head)
	id, ends := strings.CutSuffix(rest, tail)
	return id, starts && ends && id != "" && !strings.Contains(id, "/")
}

// Handler routes by hand, so that no answer is ever the redirect or plain text a mux would give.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, under := strings.CutPrefix(r.URL.Path, Prefix)
		var allowed []string
		for _, to := range routes {
			id, ok := match(to.path, path)
			if !under || !ok || (to.path == historyPath && s.history == nil) {
				continue
			}
			if r.Method != to.method {
				allowed = append(allowed, to.method)
				continue
			}
			c, ok := r.Context().Value(callerKey{}).(caller)
			if !ok {
				unauthorized(w)
				return
			}
			r.SetPathValue("id", id)
			to.handle(s, w, r, c)
			return
		}
		if len(allowed) == 0 {
			notFound(w)
			return
		}
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		fail(w, http.StatusMethodNotAllowed, "only "+strings.Join(allowed, ", "))
	})
}

// The answers name accounts as the owner does: no ids of Fidus's own, phone numbers or chat refs.
type me struct {
	Name          string  `json:"name"`
	Paused        bool    `json:"paused"`
	PauseReason   string  `json:"pause_reason"`
	ChangePending bool    `json:"change_pending"`
	MaxFileBytes  int64   `json:"max_file_bytes"`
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
	SourceID     string                    `json:"source_id"`
	Account      string                    `json:"account"`
	Kind         sources.Kind              `json:"kind"`
	AllChats     bool                      `json:"all_chats"`
	Chats        int                       `json:"chats"`
	Capabilities []integrations.Capability `json:"capabilities"`
	CommandsFrom integrations.CommandsFrom `json:"commands_from"`
	AskFirst     bool                      `json:"ask_first"`
	// FileKinds is what this account can send as a file.
	FileKinds []transport.Kind `json:"file_kinds"`
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, c caller) {
	out, err := s.describe(r.Context(), c.integration)
	if err != nil {
		serverFault(w, "describe", c.integration.ID, err)
		return
	}
	write(w, http.StatusOK, out)
}

func (s *Server) describe(ctx context.Context, in integrations.Integration) (me, error) {
	out := me{
		Name: in.Name, Paused: in.Paused, PauseReason: in.PauseReason, ChangePending: in.Pending != nil,
		MaxFileBytes: MaxFileBytes, Limits: limits(in.Limits), Grants: []grant{},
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
		src, err := s.sources.Account(ctx, g.SourceID)
		// Deleted since the grants were read, and the grant with it.
		if errors.Is(err, sources.ErrNotFound) {
			continue
		}
		if err != nil {
			return me{}, err
		}
		public, err := s.hub.PublicID(ctx, in.ID, integrations.RefSource, g.SourceID, "")
		if err != nil {
			return me{}, err
		}
		effective := slices.DeleteFunc(slices.Clone(g.Capabilities), func(c integrations.Capability) bool {
			return !integrations.Allows(g, in.Manifest, c)
		})
		out.Grants = append(out.Grants, grant{
			SourceID: public, Account: src.Name, Kind: src.Kind, AllChats: g.AllChats, Chats: len(g.Chats),
			Capabilities: effective, CommandsFrom: g.CommandsFrom, AskFirst: g.AskFirst,
			FileKinds: append([]transport.Kind{}, s.outbox.Kinds(src.Kind)...),
		})
	}
	return out, nil
}

// declaration is a manifest as a program ships it; its name is for the owner, who has already chosen one.
type declaration struct {
	Name string `json:"name"`
	integrations.Manifest
}

func (s *Server) declare(w http.ResponseWriter, r *http.Request, c caller) {
	var d declaration
	if err := decode(r, &d); err != nil {
		badBody(w, err)
		return
	}
	id := c.integration.ID
	var invalid integrations.ManifestError
	switch err := s.store.Declare(r.Context(), id, d.Manifest); {
	case errors.As(err, &invalid):
		fail(w, http.StatusUnprocessableEntity, invalid.Error())
		return
	case errors.Is(err, integrations.ErrDeclares):
		fail(w, http.StatusTooManyRequests, "too many changes to the manifest, try again later")
		return
	case err != nil:
		serverFault(w, "declare", id, err)
		return
	}
	now, err := s.store.Get(r.Context(), id)
	if err != nil {
		serverFault(w, "declare", id, err)
		return
	}
	status := "rejected"
	switch {
	case now.Pending != nil:
		status = "pending"
	case d.Same(now.Manifest):
		status = "approved"
	}
	write(w, http.StatusOK, map[string]string{"status": status})
}

var errTrailing = errors.New("gateway: more than one value in the body")

// decode reads one JSON value and refuses fields it does not know. An empty body leaves into as it was.
func decode(r *http.Request, into any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(into); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errTrailing
	}
	return nil
}

func badBody(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		fail(w, http.StatusRequestEntityTooLarge, "the body is too large")
		return
	}
	fail(w, http.StatusBadRequest, "malformed request")
}

var refusals = map[integrations.Reason]string{
	"paused":           "the integration is paused",
	"source_off":       "the account is off or not connected",
	"chat_not_granted": "it has no access to that chat",
	"capability":       "it does not have that permission",
	"expired":          "it is too late to answer that",
	"rate":             "too many calls in a minute",
	"daily":            "the limit for the day is reached",
	"source_rate":      "the account reached its limit for a minute",
	"new_chats":        "too many new chats in an hour",
	"approval":         "it needs the owner's approval",
	"approvals":        "too many requests wait for the owner",
}

// Explain is why a call is refused, in the words its program gets.
func Explain(reason integrations.Reason) string { return refusals[reason] }

// refused answers what the gate would not allow.
func refused(w http.ResponseWriter, reason integrations.Reason) {
	status := http.StatusForbidden
	switch reason {
	case "rate", "daily", "source_rate", "new_chats", "approvals":
		status = http.StatusTooManyRequests
	}
	write(w, status, map[string]string{"error": refusals[reason], "reason": string(reason)})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	fail(w, http.StatusUnauthorized, "missing or invalid token")
}

func notFound(w http.ResponseWriter) {
	fail(w, http.StatusNotFound, "not found")
}

// serverFault is for errors of Fidus's own storage, which hold no refs, names or numbers.
func serverFault(w http.ResponseWriter, doing string, integrationID int64, err error) {
	slog.Error("integrations: "+doing, "integration", integrationID, "err", err)
	fail(w, http.StatusInternalServerError, "internal error")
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
