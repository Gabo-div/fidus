package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

// chatPicture serves the picture of a chat the source already listed; it never looks up anyone else.
func (h *handlers) chatPicture(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ref := c.Query("ref")
	ctx := c.Request.Context()
	src, err := h.d.Sources.Get(ctx, id)
	if errors.Is(err, sources.ErrNotFound) {
		fail(c, http.StatusNotFound, "source not found")
		return
	} else if err != nil {
		internal(c, err)
		return
	}
	fetcher := h.d.Pictures[src.Kind]
	if fetcher == nil || h.d.PictureCache == nil || ref == "" {
		fail(c, http.StatusNotFound, "no picture")
		return
	}
	if known, err := h.d.Sources.HasChat(ctx, id, ref); err != nil {
		internal(c, err)
		return
	} else if !known {
		fail(c, http.StatusNotFound, "no picture")
		return
	}
	data, err := h.d.PictureCache.Get(ctx, id, ref, func(ctx context.Context) ([]byte, error) { return fetcher.Picture(ctx, id, ref) })
	switch {
	case errors.Is(err, pictures.ErrNone):
		c.Header("Cache-Control", "private, max-age=3600")
		fail(c, http.StatusNotFound, "no picture")
	case err != nil:
		slog.Warn("chat picture", "source", id, "err", err)
		fail(c, http.StatusBadGateway, "picture not available now")
	default:
		c.Header("Cache-Control", "private, max-age=86400")
		c.Data(http.StatusOK, http.DetectContentType(data), data)
	}
}
