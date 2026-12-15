package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

func modeFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, modes.ErrNotFound):
		fail(c, http.StatusNotFound, "mode not found")
	case errors.Is(err, modes.ErrNameTaken):
		fail(c, http.StatusConflict, "another mode has that name")
	case errors.Is(err, modes.ErrInvalid):
		fail(c, http.StatusUnprocessableEntity, err.Error())
	default:
		internal(c, err)
	}
}

// knownAgent answers 422 when a mode points at an agent that does not exist.
func (h *handlers) knownAgent(c *gin.Context, id *int64) bool {
	if id == nil {
		return true
	}
	if _, err := h.d.Providers.Get(c.Request.Context(), *id); err != nil {
		if errors.Is(err, providers.ErrNotFound) {
			fail(c, http.StatusUnprocessableEntity, "provider_id must be an existing agent")
		} else {
			internal(c, err)
		}
		return false
	}
	return true
}

func (h *handlers) listModes(c *gin.Context) {
	list, err := h.d.Modes.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, ModeList{Modes: list})
}

func (h *handlers) createMode(c *gin.Context) {
	var req CreateModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if !h.knownAgent(c, req.ProviderID) {
		return
	}
	m, err := h.d.Modes.Create(c.Request.Context(), modes.New{Name: req.Name, Instructions: req.Instructions, ProviderID: req.ProviderID})
	if err != nil {
		modeFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, m)
}

func (h *handlers) updateMode(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateModeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	if !h.knownAgent(c, req.ProviderID) {
		return
	}
	ctx := c.Request.Context()
	m, err := h.d.Modes.Update(ctx, id, modes.Patch{Name: req.Name, Instructions: req.Instructions, ProviderID: req.ProviderID, ClearProvider: req.ClearProvider})
	if err == nil && req.Active != nil {
		m, err = h.d.Modes.SetActive(ctx, id, *req.Active)
	}
	if err != nil {
		modeFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *handlers) deleteMode(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Modes.Delete(c.Request.Context(), id); err != nil {
		modeFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) acceptDue(c *gin.Context)  { h.settleDue(c, h.d.Tasks.AcceptDue) }
func (h *handlers) dismissDue(c *gin.Context) { h.settleDue(c, h.d.Tasks.DismissDue) }

func (h *handlers) settleDue(c *gin.Context, settle func(context.Context, int64) (tasks.Task, error)) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, err := settle(c.Request.Context(), id)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}

func (h *handlers) reopenTask(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, err := h.d.Tasks.Reopen(c.Request.Context(), id)
	if err != nil {
		taskFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, t)
}
