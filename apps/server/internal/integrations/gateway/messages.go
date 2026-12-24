package gateway

import (
	"errors"
	"net/http"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	// sendWait is how long the answer to a send waits for the platform, within the server's time to write one.
	sendWait = 20 * time.Second
)

type sendRequest struct {
	Chat    string         `json:"chat"`
	ReplyTo string         `json:"reply_to"`
	Quote   bool           `json:"quote"`
	Text    string         `json:"text"`
	File    string         `json:"file"`
	Audio   string         `json:"audio"`
	Kind    transport.Kind `json:"kind"`
	Seconds float64        `json:"seconds"`
	Width   uint32         `json:"width"`
	Height  uint32         `json:"height"`
}

type message struct {
	ID     string                 `json:"id"`
	Status integrations.SendState `json:"status"`
	Reason string                 `json:"reason"`
	At     string                 `json:"at"`
}

func showSent(s integrations.Sent) message {
	return message{ID: s.ID, Status: s.State, Reason: s.Reason, At: s.At.Format(time.RFC3339)}
}

func (s *Server) send(w http.ResponseWriter, r *http.Request, c caller) {
	var req sendRequest
	if err := decode(r, &req); err != nil {
		badBody(w, err)
		return
	}
	id := c.integration.ID
	sent, err := s.outbox.Send(r.Context(), id, integrations.SendInput{
		Key: r.Header.Get("Idempotency-Key"), Chat: req.Chat, ReplyTo: req.ReplyTo, Quote: req.Quote, Text: req.Text,
		File: req.File, Audio: req.Audio, Kind: req.Kind, Seconds: req.Seconds, Width: req.Width, Height: req.Height,
	}, s.wait)
	if err != nil {
		outboxFault(w, "send", id, err)
		return
	}
	status := http.StatusOK
	// Accepted, and nothing is done with it until the owner answers.
	if sent.State == integrations.StateWaiting {
		status = http.StatusAccepted
	}
	write(w, status, showSent(sent))
}

func (s *Server) sent(w http.ResponseWriter, r *http.Request, c caller) {
	sent, err := s.outbox.Get(r.Context(), c.integration.ID, r.PathValue("id"))
	if err != nil {
		outboxFault(w, "message", c.integration.ID, err)
		return
	}
	write(w, http.StatusOK, showSent(sent))
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request, c caller) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decode(r, &req); err != nil {
		badBody(w, err)
		return
	}
	done(w, "edit", c.integration.ID, s.outbox.Edit(r.Context(), c.integration.ID, r.PathValue("id"), req.Text))
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, c caller) {
	done(w, "delete", c.integration.ID, s.outbox.Delete(r.Context(), c.integration.ID, r.PathValue("id")))
}

func (s *Server) react(w http.ResponseWriter, r *http.Request, c caller) {
	var req struct {
		// A pointer, so that a body that forgot it does not clear the reaction.
		Emoji *string `json:"emoji"`
	}
	if err := decode(r, &req); err != nil {
		badBody(w, err)
		return
	}
	if req.Emoji == nil {
		fail(w, http.StatusUnprocessableEntity, `give one emoji, or "" to clear`)
		return
	}
	done(w, "react", c.integration.ID, s.outbox.React(r.Context(), c.integration.ID, r.PathValue("id"), *req.Emoji))
}

// done answers a call that has nothing to say when it works.
func done(w http.ResponseWriter, doing string, integrationID int64, err error) {
	if err != nil {
		outboxFault(w, doing, integrationID, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// outboxFault answers what the outbox did not do. Its errors hold nothing of a platform's own words.
func outboxFault(w http.ResponseWriter, doing string, integrationID int64, err error) {
	var input integrations.InputError
	var denied integrations.RefusedError
	switch {
	case errors.As(err, &input):
		fail(w, http.StatusUnprocessableEntity, input.Msg)
	case errors.As(err, &denied):
		refused(w, denied.Reason)
	case errors.Is(err, integrations.ErrNotFound):
		notFound(w)
	case errors.Is(err, integrations.ErrKeyReused):
		fail(w, http.StatusConflict, "the idempotency key was used for another request")
	case errors.Is(err, integrations.ErrUploads):
		fail(w, http.StatusTooManyRequests, "too many files are waiting")
	case errors.Is(err, transport.ErrUnsupported):
		fail(w, http.StatusUnprocessableEntity, "the platform cannot do that")
	case errors.Is(err, transport.ErrRefused):
		fail(w, http.StatusBadGateway, "the platform refused it")
	case errors.Is(err, transport.ErrNotConnected):
		fail(w, http.StatusServiceUnavailable, "the account is not connected")
	case errors.Is(err, transport.ErrNotSent):
		fail(w, http.StatusServiceUnavailable, "it could not be sent")
	case errors.Is(err, integrations.ErrNoAnswer):
		fail(w, http.StatusBadGateway, "no answer from the platform; it may have happened")
	default:
		serverFault(w, doing, integrationID, err)
	}
}
