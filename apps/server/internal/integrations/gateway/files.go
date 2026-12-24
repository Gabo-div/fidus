package gateway

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	// maxFileBytes is the largest file a program can download.
	maxFileBytes = 16 << 20
	// fileTime is how long answering with a file may take: fetching it, then sending it over a slow link.
	fileTime = 5 * time.Minute
)

type file struct {
	ID   string         `json:"id"`
	Kind transport.Kind `json:"kind"`
	MIME string         `json:"mime"`
	Name string         `json:"name"`
	Size int64          `json:"size"`
}

// A file's id names its event and its place in it: file_<event>_<n>, or file_<event>_q<n> in the quoted message.
const quotedMark = "q"

func fileID(eventID string, ofQuoted bool, n int) string {
	place := strconv.Itoa(n)
	if ofQuoted {
		place = quotedMark + place
	}
	return "file_" + strings.TrimPrefix(eventID, "evt_") + "_" + place
}

func parseFileID(id string) (eventID string, ofQuoted bool, n int, ok bool) {
	rest, ok := strings.CutPrefix(id, "file_")
	event, place, cut := strings.Cut(rest, "_")
	place, ofQuoted = strings.CutPrefix(place, quotedMark)
	n, err := strconv.Atoi(place)
	// Only the way Fidus writes it, so that each file has one id.
	if !ok || !cut || err != nil || n < 0 || place != strconv.Itoa(n) {
		return "", false, 0, false
	}
	return "evt_" + event, ofQuoted, n, true
}

func showFiles(eventID string, ofQuoted bool, list []transport.File) []file {
	out := []file{}
	for n, f := range list {
		out = append(out, file{ID: fileID(eventID, ofQuoted, n), Kind: f.Kind, MIME: f.MIME, Name: f.Name, Size: f.Size})
	}
	return out
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, c caller) {
	ctx, id := r.Context(), c.integration.ID
	eventID, ofQuoted, n, ok := parseFileID(r.PathValue("id"))
	if !ok {
		notFound(w)
		return
	}
	// This says the event was handed to this integration, not that it may still have the file.
	e, err := s.hub.Received(ctx, id, eventID)
	if errors.Is(err, integrations.ErrNotFound) {
		notFound(w)
		return
	}
	if err != nil {
		serverFault(w, "file", id, err)
		return
	}
	list := e.Message.Files
	if ofQuoted {
		list = nil
		if e.Message.Quoted != nil {
			list = e.Message.Quoted.Files
		}
	}
	if n >= len(list) {
		notFound(w)
		return
	}
	// Taken before asking the gate, so that a call turned away here is not logged as an allowed one.
	done, ok := s.transfers.begin(id)
	if !ok {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "too many files at once")
		return
	}
	defer done()
	source := e.Message.SourceID
	verdict, err := s.gate.Authorize(ctx, integrations.Call{IntegrationID: id, SourceID: source, ChatRef: e.Message.ChatRef,
		Op: integrations.OpDownload, Event: e.Received()})
	if err != nil {
		serverFault(w, "file", id, err)
		return
	}
	if !verdict.Allowed() {
		refused(w, verdict.Reason)
		return
	}

	src, err := s.sources.Get(ctx, source)
	if err != nil {
		serverFault(w, "file", id, err)
		return
	}
	// The server's own limit for an answer is too short for this one. A writer that cannot move it keeps it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(fileTime))
	var data []byte
	if from := s.files[src.Kind]; from != nil {
		data, err = from.Download(ctx, source, list[n], maxFileBytes)
	} else {
		err = transport.ErrNotConnected
	}
	// The transport was told the limit; this holds even if it did not keep to it.
	if len(data) > maxFileBytes {
		err = transport.ErrTooLarge
	}
	switch {
	case errors.Is(err, transport.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "the file is too large")
	case errors.Is(err, transport.ErrGone):
		fail(w, http.StatusGone, "the file is no longer available")
	case errors.Is(err, transport.ErrNotConnected):
		fail(w, http.StatusServiceUnavailable, "the account is not connected")
	case err != nil:
		// What the platform says may hold who or where, so it goes neither to the program nor to the log.
		slog.Warn("integrations: download failed", "integration", id, "source", source)
		fail(w, http.StatusInternalServerError, "internal error")
	default:
		// Whatever the file claims to be, a browser only saves it.
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if _, err := w.Write(data); err != nil {
			slog.Debug("integrations: write", "err", err)
		}
	}
}
