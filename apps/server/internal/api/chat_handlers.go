package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
)

// chatTurn bounds one message: the agent may read its lane a few times before it answers.
const chatTurn = 5 * time.Minute

func chatFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, chat.ErrNotFound):
		fail(c, http.StatusNotFound, "conversation or action not found")
	case errors.Is(err, providers.ErrNotFound):
		fail(c, http.StatusUnprocessableEntity, "that agent does not exist")
	case errors.Is(err, chat.ErrBusy):
		fail(c, http.StatusConflict, "the agent is still answering in this conversation")
	case errors.Is(err, chat.ErrSettled):
		fail(c, http.StatusConflict, "that action was already applied or dismissed")
	case errors.Is(err, chat.ErrCannotChat):
		fail(c, http.StatusUnprocessableEntity, "this agent cannot chat")
	case errors.Is(err, chat.ErrEmpty):
		fail(c, http.StatusUnprocessableEntity, "write a message")
	case errors.Is(err, chat.ErrImage):
		fail(c, http.StatusUnprocessableEntity, strings.TrimPrefix(err.Error(), "chat: "))
	default:
		internal(c, err)
	}
}

func (h *handlers) chatReady(c *gin.Context) bool {
	if h.d.Chat == nil {
		fail(c, http.StatusServiceUnavailable, "chat is not available on this server")
		return false
	}
	return true
}

func (h *handlers) listConversations(c *gin.Context) {
	if !h.chatReady(c) {
		return
	}
	list, err := h.d.Chat.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	c.JSON(http.StatusOK, ConversationList{Conversations: list})
}

func (h *handlers) createConversation(c *gin.Context) {
	if !h.chatReady(c) {
		return
	}
	var req CreateChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	conv, err := h.d.Chat.Create(c.Request.Context(), req.ProviderID)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, conv)
}

func (h *handlers) conversationDetail(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	conv, msgs, err := h.d.Chat.Get(c.Request.Context(), id)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, ConversationDetail{Conversation: conv, Messages: msgs})
}

func (h *handlers) conversationContext(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	out, err := h.d.Chat.Context(c.Request.Context(), id)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) renameConversation(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	var req RenameChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	conv, err := h.d.Chat.Rename(c.Request.Context(), id, req.Title)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, conv)
}

func (h *handlers) deleteConversation(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	if err := h.d.Chat.Delete(c.Request.Context(), id); err != nil {
		chatFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) sendChat(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	var req SendChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	images := make([]chat.Image, len(req.Images))
	for i, raw := range req.Images {
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			chatFailed(c, chat.ErrImage)
			return
		}
		images[i] = chat.Image{Data: data}
	}
	// The server's write timeout is shorter than an agent that reads before it answers.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(chatTurn + 10*time.Second))
	// The turn goes on if the owner leaves: their message is kept and the answer is there when they come back.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), chatTurn)
	defer cancel()
	if strings.Contains(c.GetHeader("Accept"), "text/event-stream") {
		h.streamChat(c, ctx, id, req.Text, images)
		return
	}
	msgs, err := h.d.Chat.Send(ctx, id, req.Text, images...)
	switch {
	case err == nil:
		c.JSON(http.StatusOK, SendChatResponse{Messages: msgs})
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, chat.ErrEmpty), errors.Is(err, chat.ErrImage), errors.Is(err, chat.ErrBusy), errors.Is(err, chat.ErrCannotChat), errors.Is(err, providers.ErrNotFound):
		chatFailed(c, err)
	default:
		slog.Warn("an agent did not answer in a chat", "conversation", id, "err", err)
		fail(c, http.StatusBadGateway, unanswered(err))
	}
}

// streamChat sends the turn as server-sent events: each kept message, what the agent reads, the reply as it is
// written, then done or error. What can be refused is checked before the stream starts, so it keeps its status.
func (h *handlers) streamChat(c *gin.Context, ctx context.Context, id int64, text string, images []chat.Image) {
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		chatFailed(c, chat.ErrEmpty)
		return
	}
	if err := chat.CheckImages(images); err != nil {
		chatFailed(c, err)
		return
	}
	conv, _, err := h.d.Chat.Get(ctx, id)
	if err == nil && conv.WorkingSince != nil {
		err = chat.ErrBusy
	}
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	send := func(event string, data any) {
		raw, err := json.Marshal(data)
		if err != nil {
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, raw)
		c.Writer.Flush()
	}
	c.Writer.Flush()
	_, err = h.d.Chat.SendStream(ctx, id, text, func(e chat.Event) { send(string(e.Type), e) }, images...)
	switch {
	case err == nil:
		send("done", map[string]any{})
	case errors.Is(err, chat.ErrCannotChat):
		send("error", map[string]string{"error": "this agent cannot chat"})
	default:
		slog.Warn("an agent did not answer in a chat", "conversation", id, "err", err)
		send("error", map[string]string{"error": unanswered(err)})
	}
}

func (h *handlers) settleConversation(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	var req SettleChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	conv, err := h.d.Chat.Settle(c.Request.Context(), id, req.Settled)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, conv)
}

func (h *handlers) seenConversation(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	if err := h.d.Chat.Seen(c.Request.Context(), id); err != nil {
		chatFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handlers) chatImage(c *gin.Context) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	var p struct {
		Image int64 `uri:"image" binding:"required,min=1"`
	}
	if err := c.ShouldBindUri(&p); err != nil {
		fail(c, http.StatusNotFound, "picture not found")
		return
	}
	mime, data, err := h.d.Chat.Image(c.Request.Context(), id, p.Image)
	if errors.Is(err, chat.ErrNotFound) {
		fail(c, http.StatusNotFound, "picture not found")
		return
	}
	if err != nil {
		internal(c, err)
		return
	}
	// A picture never changes once kept.
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.Data(http.StatusOK, mime, data)
}

func (h *handlers) settleChatAction(c *gin.Context, apply bool) {
	id, ok := pathID(c)
	if !ok || !h.chatReady(c) {
		return
	}
	var p struct {
		Action int64 `uri:"action" binding:"required,min=1"`
	}
	if err := c.ShouldBindUri(&p); err != nil {
		fail(c, http.StatusNotFound, "action not found")
		return
	}
	settle := h.d.Chat.Dismiss
	if apply {
		settle = h.d.Chat.Apply
	}
	a, err := settle(c.Request.Context(), id, p.Action)
	if err != nil {
		chatFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, a)
}

func (h *handlers) applyChatAction(c *gin.Context)   { h.settleChatAction(c, true) }
func (h *handlers) dismissChatAction(c *gin.Context) { h.settleChatAction(c, false) }

func unanswered(err error) string {
	if refused, ok := errors.AsType[*agents.Refused](err); ok {
		msg := fmt.Sprintf("the agent's provider refused (%d)", refused.Status)
		if refused.Message != "" {
			msg += ": " + refused.Message
		}
		return msg
	}
	return "the agent did not answer; try again"
}
