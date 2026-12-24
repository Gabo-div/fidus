package api

import (
	"cmp"
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
)

// These routes are the owner's side of what waits for a click. They are under the session, so that no program and no
// agent can see or decide anything.

// shownInPlace are the files a browser may show rather than save, told by their first bytes and not by what the
// program called them.
var shownInPlace = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

func (h *handlers) listApprovals(c *gin.Context) {
	out := ApprovalList{Approvals: []Approval{}}
	if h.d.IntegrationsAPI == nil {
		c.JSON(http.StatusOK, out)
		return
	}
	waiting, err := h.d.Outbox.Approvals(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	for _, a := range waiting {
		shown := Approval{
			ID: a.ID, Kind: a.Kind, IntegrationID: a.IntegrationID, IntegrationName: a.IntegrationName,
			SourceName: a.SourceName, ChatName: a.ChatName, ChatKind: string(a.ChatKind), Text: a.Text, Quoted: approvalQuote(a.Quoted),
			AskedAt: a.AskedAt, ExpiresAt: a.ExpiresAt,
		}
		if f := a.File; f != nil {
			_, preview := shownAs(a.FileHead)
			shown.File = &ApprovalFile{Kind: string(f.Kind), MIME: f.MIME, Name: f.Name, Size: f.Size, Preview: preview}
		}
		out.Approvals = append(out.Approvals, shown)
	}
	c.JSON(http.StatusOK, out)
}

func approvalQuote(q *integrations.QuotedMessage) *ApprovalQuote {
	if q == nil {
		return nil
	}
	out := &ApprovalQuote{By: q.By, Text: q.Text, Files: []string{}}
	for _, kind := range q.Files {
		out.Files = append(out.Files, string(kind))
	}
	return out
}

// shownAs is the type a waiting file is served as, told by its bytes, and whether a browser may show it in place.
func shownAs(data []byte) (kind string, inPlace bool) {
	if sniffed := http.DetectContentType(data); slices.Contains(shownInPlace, sniffed) {
		return sniffed, true
	}
	return "application/octet-stream", false
}

// approvalFile gives the file of a waiting message. It is a program's own, so it is only ever saved, but for pictures.
func (h *handlers) approvalFile(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	file, data, err := h.d.Outbox.ApprovalFile(c.Request.Context(), id)
	if err != nil {
		approvalFailed(c, err)
		return
	}
	kind, inPlace := shownAs(data)
	disposition := "attachment"
	if inPlace {
		disposition = "inline"
	}
	var params map[string]string
	if file.Name != "" {
		params = map[string]string{"filename": file.Name}
	}
	c.Header("Content-Disposition", cmp.Or(mime.FormatMediaType(disposition, params), disposition))
	c.Data(http.StatusOK, kind, data)
}

// decideApproval is the owner's yes or no.
func decideApproval(decide func(context.Context, int64) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		if err := decide(c.Request.Context(), id); err != nil {
			approvalFailed(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func approvalFailed(c *gin.Context, err error) {
	var denied integrations.RefusedError
	switch {
	case errors.As(err, &denied):
		fail(c, http.StatusForbidden, gateway.Explain(denied.Reason))
	case errors.Is(err, integrations.ErrDecided):
		fail(c, http.StatusConflict, "it was already decided")
	case errors.Is(err, integrations.ErrExpired):
		fail(c, http.StatusConflict, "it expired")
	case errors.Is(err, integrations.ErrNotFound):
		fail(c, http.StatusNotFound, "not found")
	default:
		internal(c, err)
	}
}
