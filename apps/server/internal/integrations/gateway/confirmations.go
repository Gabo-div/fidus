package gateway

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

// maxConfirmationWaits is how many reads of one integration may wait for the owner at once.
const maxConfirmationWaits = 2

type confirmation struct {
	ID          string                         `json:"id"`
	Status      integrations.ConfirmationState `json:"status"`
	Description string                         `json:"description"`
	ExpiresAt   string                         `json:"expires_at"`
}

func showConfirmation(c integrations.Confirmation) confirmation {
	return confirmation{ID: c.ID, Status: c.State, Description: c.Description, ExpiresAt: c.ExpiresAt.Format(time.RFC3339)}
}

func (s *Server) confirm(w http.ResponseWriter, r *http.Request, c caller) {
	var req struct {
		Description string `json:"description"`
	}
	if err := decode(r, &req); err != nil {
		badBody(w, err)
		return
	}
	asked, err := s.outbox.Confirm(r.Context(), c.integration.ID, req.Description)
	if err != nil {
		confirmationFault(w, "confirm", c.integration.ID, err)
		return
	}
	write(w, http.StatusCreated, showConfirmation(asked))
}

func (s *Server) confirmed(w http.ResponseWriter, r *http.Request, c caller) {
	seconds := 0
	if asked := r.URL.Query().Get("wait"); asked != "" {
		n, err := strconv.Atoi(asked)
		if err != nil || n < 0 || n > maxWait {
			fail(w, http.StatusBadRequest, "wait goes from 0 to 25 seconds")
			return
		}
		seconds = n
	}
	id := c.integration.ID
	if seconds > 0 {
		done, ok := s.waits.begin(id)
		if !ok {
			w.Header().Set("Retry-After", "1")
			fail(w, http.StatusTooManyRequests, "too many waits at once")
			return
		}
		defer done()
	}
	// The key may stop working while this waits, and then nothing is told to it. Without a wait the door has just
	// checked it.
	alive := c.again
	if seconds == 0 {
		alive = nil
	}
	got, err := s.outbox.Confirmation(r.Context(), id, r.PathValue("id"), time.Duration(seconds)*time.Second, alive)
	if r.Context().Err() != nil { // the program has gone
		return
	}
	if errors.Is(err, integrations.ErrNoKey) {
		unauthorized(w)
		return
	}
	if err != nil {
		confirmationFault(w, "confirmation", id, err)
		return
	}
	write(w, http.StatusOK, showConfirmation(got))
}

// confirmationFault is outboxFault, but for the limit of confirmations, which counts by the hour.
func confirmationFault(w http.ResponseWriter, doing string, integrationID int64, err error) {
	var denied integrations.RefusedError
	if errors.As(err, &denied) && denied.Reason == "rate" {
		write(w, http.StatusTooManyRequests, map[string]string{"error": "too many confirmations in an hour", "reason": "rate"})
		return
	}
	outboxFault(w, doing, integrationID, err)
}
