package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

func providerFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, providers.ErrNotFound):
		fail(c, http.StatusNotFound, "provider not found")
	case errors.Is(err, providers.ErrInUse):
		fail(c, http.StatusConflict, "provider is used by a source")
	default:
		internal(c, err)
	}
}

func (h *handlers) listProviders(c *gin.Context) {
	list, err := h.d.Providers.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, ProviderList{Providers: list})
}

func (h *handlers) createProvider(c *gin.Context) {
	var req CreateProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	p, err := h.d.Providers.Create(c.Request.Context(), providers.New{
		Name: req.Name, Kind: req.Kind, BaseURL: req.BaseURL, Model: req.Model, APIKey: req.APIKey,
	})
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (h *handlers) updateProvider(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	p, err := h.d.Providers.Update(c.Request.Context(), id, providers.Patch{
		Name: req.Name, BaseURL: req.BaseURL, Model: req.Model, APIKey: req.APIKey, ClearAPIKey: req.ClearAPIKey,
	})
	if err != nil {
		providerFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *handlers) deleteProvider(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Providers.Delete(c.Request.Context(), id); err != nil {
		providerFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func sourceFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sources.ErrNotFound):
		fail(c, http.StatusNotFound, "source not found")
	case errors.Is(err, sources.ErrNoProvider):
		fail(c, http.StatusUnprocessableEntity, "an enabled source needs a provider")
	case errors.Is(err, sources.ErrUnknownProvider):
		fail(c, http.StatusUnprocessableEntity, "unknown provider")
	case errors.Is(err, sources.ErrUnknownChat):
		fail(c, http.StatusUnprocessableEntity, "unknown chat")
	default:
		internal(c, err)
	}
}

func (h *handlers) listSources(c *gin.Context) {
	list, err := h.d.Sources.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, SourceList{Sources: list})
}

func (h *handlers) createSource(c *gin.Context) {
	var req CreateSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	s, err := h.d.Sources.Create(c.Request.Context(), sources.New{
		Name: req.Name, Kind: req.Kind, Enabled: req.Enabled, ProviderID: req.ProviderID, Area: req.Area,
	})
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, s)
}

func (h *handlers) updateSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	s, err := h.d.Sources.Update(c.Request.Context(), id, sources.Patch{
		Name: req.Name, Enabled: req.Enabled, ProviderID: req.ProviderID, ClearProvider: req.ClearProvider, Area: req.Area,
	})
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *handlers) deleteSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Sources.Delete(c.Request.Context(), id); err != nil {
		sourceFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) sourceChats(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	chats, err := h.d.Sources.Chats(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, ChatList{Chats: chats})
}

func (h *handlers) setSourceFilter(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req SetFilterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	s, err := h.d.Sources.SetFilter(c.Request.Context(), id, req.Mode, req.Chats)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *handlers) checkProvider(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := h.d.Checker.Check(c.Request.Context(), id)
	if err != nil {
		providerFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (h *handlers) connectSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	switch src.Kind {
	case sources.KindGmail:
		if h.d.Google == nil {
			fail(c, http.StatusServiceUnavailable, "google sign-in is not configured: set ASSISTANT_PUBLIC_URL, GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET")
			return
		}
		c.JSON(http.StatusOK, ConnectResponse{AuthURL: h.d.Google.Begin(id)})
	default:
		fail(c, http.StatusNotImplemented, "connecting this kind of source is not available yet")
	}
}

func (h *handlers) googleCallback(c *gin.Context) {
	back := func(query string) { c.Redirect(http.StatusSeeOther, "/sources?"+query) }
	if h.d.Google == nil || c.Query("error") != "" {
		back("error=denied")
		return
	}
	id, creds, account, err := h.d.Google.Finish(c.Request.Context(), c.Query("state"), c.Query("code"))
	if err != nil {
		slog.Warn("google sign-in failed", "err", err)
		back("error=expired")
		return
	}
	sealed, err := syncer.Seal(h.d.Box, id, creds)
	if err != nil {
		internal(c, err)
		return
	}
	if _, err := h.d.Sources.Connect(c.Request.Context(), id, account, sealed); errors.Is(err, sources.ErrAccountInUse) {
		back("error=account_in_use")
		return
	} else if err != nil {
		back("error=failed")
		return
	}
	if h.d.Syncer != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			if _, err := h.d.Syncer.SyncSource(ctx, id); err != nil {
				slog.Warn("first sync failed", "source", id, "err", err)
			}
		}()
	}
	back("connected=" + strconv.FormatInt(id, 10))
}

func (h *handlers) disconnectSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Disconnect(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, src)
}

func (h *handlers) syncSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Minute)
	defer cancel()
	res, err := h.d.Syncer.SyncSource(ctx, id)
	switch {
	case errors.Is(err, sources.ErrNotFound):
		sourceFailed(c, err)
		return
	case errors.Is(err, syncer.ErrNotConnected), errors.Is(err, syncer.ErrBusy):
		fail(c, http.StatusConflict, err.Error())
		return
	case errors.Is(err, syncer.ErrUnsupported):
		fail(c, http.StatusNotImplemented, err.Error())
		return
	case err != nil:
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, SyncResponse{New: res.New, Tasks: res.Tasks, Facts: res.Facts, Source: src})
}
