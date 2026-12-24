package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
)

const shownLogEntries = 100

// integrationsOn hides the routes that manage integrations while the feature is off.
func (h *handlers) integrationsOn(c *gin.Context) {
	if h.d.IntegrationsAPI == nil {
		fail(c, http.StatusNotFound, "not found")
	}
}

func integrationFailed(c *gin.Context, err error) {
	var grant integrations.GrantError
	var manifest integrations.ManifestError
	var clash integrations.ClashError
	// These errors are written for the owner, behind the name of their package.
	text := strings.TrimPrefix(strings.TrimPrefix(err.Error(), "integrations: "), "auth: ")
	switch {
	case errors.Is(err, integrations.ErrBotTaken):
		fail(c, http.StatusConflict, botTaken)
	case errors.Is(err, integrations.ErrNeedsCode), errors.Is(err, auth.ErrWrongCode):
		c.AbortWithStatusJSON(http.StatusForbidden, ErrorResponse{Error: text, CodeRequired: true})
	case errors.As(err, &grant), errors.As(err, &manifest), errors.Is(err, integrations.ErrName),
		errors.Is(err, integrations.ErrLimits), errors.Is(err, integrations.ErrKeepOld):
		fail(c, http.StatusUnprocessableEntity, text)
	case errors.As(err, &clash), errors.Is(err, integrations.ErrTooMany),
		errors.Is(err, integrations.ErrNoPending), errors.Is(err, integrations.ErrChanged):
		fail(c, http.StatusConflict, text)
	case errors.Is(err, integrations.ErrNotFound):
		fail(c, http.StatusNotFound, text)
	default:
		internal(c, err)
	}
}

// code verifies the authenticator code a request carries, if any. There is one owner, so one budget of attempts,
// wherever they come from.
func (h *handlers) code(c *gin.Context, code string) (integrations.Code, bool) {
	if code == "" {
		return integrations.NoCode, true
	}
	err := h.d.CodeLimiter.Try(func() error { return h.d.Auth.Confirm(c.Request.Context(), code) })
	if errors.Is(err, auth.ErrThrottled) {
		tooManyAttempts(c)
		return integrations.NoCode, false
	}
	if err != nil {
		integrationFailed(c, err)
		return integrations.NoCode, false
	}
	return integrations.WithCode, true
}

// widen runs a change that may need a code, and reports whether it was made. It is tried without one first, so a
// code is only counted and spent on a change that needs it and that nothing else refuses.
func (h *handlers) widen(c *gin.Context, code string, change func(integrations.Code) error) bool {
	err := change(integrations.NoCode)
	if errors.Is(err, integrations.ErrNeedsCode) {
		verified, ok := h.code(c, code)
		if !ok {
			return false
		}
		if verified == integrations.WithCode {
			err = change(verified)
		}
	}
	if err != nil {
		integrationFailed(c, err)
		return false
	}
	return true
}

// shownManifest has lists where a program left them out, never null.
func shownManifest(m integrations.Manifest) integrations.Manifest {
	m.Commands = append([]integrations.Command{}, m.Commands...)
	m.Capabilities = append([]integrations.Capability{}, m.Capabilities...)
	return m
}

func (h *handlers) integrationView(ctx context.Context, i integrations.Integration) (Integration, error) {
	grants, err := h.d.Integrations.Grants(ctx, i.ID)
	if err != nil {
		return Integration{}, err
	}
	keys, err := h.d.Integrations.Keys(ctx, i.ID)
	if err != nil {
		return Integration{}, err
	}
	bot, err := h.integrationBot(ctx, i.ID)
	if err != nil {
		return Integration{}, err
	}
	out := Integration{
		Bot: bot, ID: i.ID, Name: i.Name, Manifest: shownManifest(i.Manifest), Paused: i.Paused, PauseReason: i.PauseReason,
		Limits: IntegrationLimits(i.Limits), Grants: []IntegrationGrant{}, Keys: []IntegrationKey{}, CreatedAt: i.CreatedAt,
	}
	if i.Pending != nil {
		pending := shownManifest(*i.Pending)
		out.Pending = &pending
	}
	for _, g := range grants {
		out.Grants = append(out.Grants, IntegrationGrant{
			SourceID: g.SourceID, AllChats: g.AllChats, Chats: g.Chats, Capabilities: g.Capabilities,
			CommandsFrom: g.CommandsFrom, People: g.People, AskFirst: g.AskFirst,
		})
	}
	for _, k := range keys {
		out.Keys = append(out.Keys, IntegrationKey{ID: k.ID, CreatedAt: k.CreatedAt, ExpiresAt: k.ExpiresAt, LastUsedAt: k.LastUsedAt})
		if k.LastUsedAt != nil && (out.LastSeenAt == nil || k.LastUsedAt.After(*out.LastSeenAt)) {
			out.LastSeenAt = k.LastUsedAt
		}
	}
	return out, nil
}

// loadIntegration reads one integration as the owner sees it, or answers why it cannot.
func (h *handlers) loadIntegration(c *gin.Context, id int64) (Integration, bool) {
	ctx := c.Request.Context()
	i, err := h.d.Integrations.Get(ctx, id)
	if err != nil {
		integrationFailed(c, err)
		return Integration{}, false
	}
	out, err := h.integrationView(ctx, i)
	if err != nil {
		integrationFailed(c, err)
		return Integration{}, false
	}
	return out, true
}

func (h *handlers) answerIntegration(c *gin.Context, id int64) {
	if out, ok := h.loadIntegration(c, id); ok {
		c.JSON(http.StatusOK, out)
	}
}

// answerSecret is the only answer that carries a key's secret; like every answer under /api/ it is not cached.
func (h *handlers) answerSecret(c *gin.Context, id int64, secret string) {
	if out, ok := h.loadIntegration(c, id); ok {
		c.JSON(http.StatusCreated, IntegrationSecret{Integration: out, Secret: secret})
	}
}

func (h *handlers) listIntegrations(c *gin.Context) {
	ctx := c.Request.Context()
	out := IntegrationList{Enabled: h.d.IntegrationsAPI != nil, Integrations: []Integration{}}
	if !out.Enabled {
		c.JSON(http.StatusOK, out)
		return
	}
	var err error
	if out.Paused, err = h.d.Integrations.AllPaused(ctx); err != nil {
		internal(c, err)
		return
	}
	list, err := h.d.Integrations.List(ctx)
	if err != nil {
		internal(c, err)
		return
	}
	for _, i := range list {
		view, err := h.integrationView(ctx, i)
		if errors.Is(err, integrations.ErrNotFound) {
			continue // deleted since the list was read
		}
		if err != nil {
			integrationFailed(c, err)
			return
		}
		out.Integrations = append(out.Integrations, view)
	}
	c.JSON(http.StatusOK, out)
}

func grantInput(source int64, g GrantChoice) integrations.GrantInput {
	return integrations.GrantInput{
		SourceID: source, AllChats: g.AllChats, Chats: g.Chats, Capabilities: g.Capabilities,
		CommandsFrom: g.CommandsFrom, People: g.People, AskFirst: g.AskFirst,
	}
}

func (h *handlers) createIntegration(c *gin.Context) {
	var req CreateIntegrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	setup := integrations.Setup{Name: req.Name, Manifest: req.Manifest}
	for _, g := range req.Grants {
		setup.Grants = append(setup.Grants, grantInput(g.SourceID, g.GrantChoice))
	}
	var made integrations.Integration
	var secret string
	if h.widen(c, req.Code, func(code integrations.Code) (err error) {
		made, secret, err = h.d.Integrations.Setup(c.Request.Context(), setup, code)
		return err
	}) {
		h.answerSecret(c, made.ID, secret)
	}
}

func (h *handlers) deleteIntegration(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	// What it says was its bot is read no more; a bot set just before is stopped too.
	bot, err := h.d.Integrations.Delete(c.Request.Context(), id)
	if err != nil {
		integrationFailed(c, err)
		return
	}
	if bot != 0 {
		h.d.Bots.Restart(bot)
	}
	c.Status(http.StatusNoContent)
}

// onIntegration makes a change that never needs a code and answers with the integration after it.
func (h *handlers) onIntegration(change func(context.Context, int64) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := pathID(c)
		if !ok {
			return
		}
		if err := change(c.Request.Context(), id); err != nil {
			integrationFailed(c, err)
			return
		}
		h.answerIntegration(c, id)
	}
}

func (h *handlers) pauseIntegration(ctx context.Context, id int64) error {
	// No reason: the owner knows why.
	return h.d.Integrations.Pause(ctx, id, "")
}

func (h *handlers) pauseIntegrations(c *gin.Context) {
	var req PauseIntegrationsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if err := h.d.Integrations.PauseAll(c.Request.Context(), *req.Paused); err != nil {
		internal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) setIntegrationLimits(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req SetLimitsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if h.widen(c, req.Code, func(code integrations.Code) error {
		return h.d.Integrations.SetLimits(c.Request.Context(), id, integrations.Limits(req.IntegrationLimits), code)
	}) {
		h.answerIntegration(c, id)
	}
}

// grantPath reads the integration and the source a grant's route names.
func grantPath(c *gin.Context) (id, source int64, ok bool) {
	if id, ok = pathID(c); !ok {
		return 0, 0, false
	}
	var p struct {
		Source int64 `uri:"source" binding:"required,min=1"`
	}
	if err := c.ShouldBindUri(&p); err != nil {
		fail(c, http.StatusNotFound, "not found")
		return 0, 0, false
	}
	return id, p.Source, true
}

func (h *handlers) setIntegrationGrant(c *gin.Context) {
	id, source, ok := grantPath(c)
	if !ok {
		return
	}
	var req GrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if h.widen(c, req.Code, func(code integrations.Code) error {
		_, err := h.d.Integrations.SetGrant(c.Request.Context(), id, grantInput(source, req.GrantChoice), code)
		return err
	}) {
		h.answerIntegration(c, id)
	}
}

func (h *handlers) removeIntegrationGrant(c *gin.Context) {
	id, source, ok := grantPath(c)
	if !ok {
		return
	}
	if err := h.d.Integrations.RemoveGrant(c.Request.Context(), id, source); err != nil {
		integrationFailed(c, err)
		return
	}
	h.answerIntegration(c, id)
}

func (h *handlers) issueIntegrationKey(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req IssueKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	var secret string
	if h.widen(c, req.Code, func(code integrations.Code) (err error) {
		_, secret, err = h.d.Integrations.IssueKey(c.Request.Context(), id, time.Duration(*req.KeepOldHours)*time.Hour, code)
		return err
	}) {
		h.answerSecret(c, id, secret)
	}
}

// decision reads the answer to a change request.
func decision(c *gin.Context) (int64, DecideChangeRequest, bool) {
	var req DecideChangeRequest
	id, ok := pathID(c)
	if !ok {
		return 0, req, false
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return 0, req, false
	}
	return id, req, true
}

func (h *handlers) approveChange(c *gin.Context) {
	id, req, ok := decision(c)
	if !ok {
		return
	}
	if h.widen(c, req.Code, func(code integrations.Code) error {
		return h.d.Integrations.ApprovePending(c.Request.Context(), id, *req.Seen, code)
	}) {
		h.answerIntegration(c, id)
	}
}

func (h *handlers) rejectChange(c *gin.Context) {
	id, req, ok := decision(c)
	if !ok {
		return
	}
	if err := h.d.Integrations.RejectPending(c.Request.Context(), id, *req.Seen); err != nil {
		integrationFailed(c, err)
		return
	}
	h.answerIntegration(c, id)
}

func (h *handlers) integrationLog(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := h.d.Integrations.Get(ctx, id); err != nil {
		integrationFailed(c, err)
		return
	}
	entries, err := h.d.Integrations.Log(ctx, &id, shownLogEntries)
	if err != nil {
		internal(c, err)
		return
	}
	out := IntegrationLog{Entries: []IntegrationLogEntry{}}
	for _, e := range entries {
		out.Entries = append(out.Entries, IntegrationLogEntry{
			ID: e.ID, At: e.At, Action: e.Action, Result: e.Result, Reason: e.Reason, SourceID: e.SourceID,
			ChatRef: e.ChatRef, ChatName: e.ChatName,
		})
	}
	c.JSON(http.StatusOK, out)
}
