package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegrambot"
)

func outputFailed(c *gin.Context, err error) {
	var api *outputs.APIError
	switch {
	case errors.Is(err, outputs.ErrNotFound):
		fail(c, http.StatusNotFound, "output not found")
	case errors.Is(err, outputs.ErrBadToken):
		fail(c, http.StatusUnprocessableEntity, "Telegram rejected that bot token")
	case errors.Is(err, outputs.ErrBadSchedule):
		fail(c, http.StatusUnprocessableEntity, "choose 1 to 8 different times as HH:MM and at least one day")
	case errors.Is(err, outputs.ErrBotInUse):
		fail(c, http.StatusConflict, "this bot already has an output; change that output's schedule instead")
	case errors.Is(err, outputs.ErrNotLinked):
		fail(c, http.StatusConflict, "press Start in the bot chat first")
	case errors.As(err, &api):
		fail(c, http.StatusBadGateway, api.Error())
	default:
		fail(c, http.StatusBadGateway, err.Error())
	}
}

func (h *handlers) listOutputs(c *gin.Context) {
	list, err := h.d.Outputs.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, OutputList{Outputs: list})
}

func (h *handlers) createOutput(c *gin.Context) {
	var req CreateOutputRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	h.oneReader.Lock()
	defer h.oneReader.Unlock()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	// An integration's bot is refused here; the service refuses one that already has an output.
	botID, _ := telegrambot.TokenID(req.Token)
	used, err := h.isIntegrationBot(ctx, botID)
	if err != nil {
		internal(c, err)
		return
	}
	if used {
		fail(c, http.StatusConflict, botTaken)
		return
	}
	out, err := h.d.Outputs.Create(ctx, outputs.Create{Name: req.Name, Token: req.Token, Times: req.Times, Days: req.Days})
	if err != nil {
		outputFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handlers) updateOutput(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req UpdateOutputRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	out, err := h.d.Outputs.Update(c.Request.Context(), id, outputs.Patch{Name: req.Name, Enabled: req.Enabled, Times: req.Times, Days: req.Days})
	if err != nil {
		outputFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) deleteOutput(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Outputs.Delete(c.Request.Context(), id); err != nil {
		outputFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) outputLink(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	status, err := h.d.Outputs.Link(ctx, id)
	if err != nil {
		outputFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

func (h *handlers) sendOutput(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	if err := h.d.Outputs.SendNow(ctx, id); err != nil {
		outputFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
