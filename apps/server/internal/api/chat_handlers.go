package api

import (
	"context"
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
	case errors.Is(err, chat.ErrSettled):
		fail(c, http.StatusConflict, "that action was already applied or dismissed")
	case errors.Is(err, chat.ErrCannotChat):
		fail(c, http.StatusUnprocessableEntity, "this agent cannot chat")
	case errors.Is(err, chat.ErrEmpty):
		fail(c, http.StatusUnprocessableEntity, "write a message")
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
	// The server's write timeout is shorter than an agent that reads before it answers.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(chatTurn + 10*time.Second))
	ctx, cancel := context.WithTimeout(c.Request.Context(), chatTurn)
	defer cancel()
	if strings.Contains(c.GetHeader("Accept"), "text/event-stream") {
		h.streamChat(c, ctx, id, req.Text)
		return
	}
	msgs, err := h.d.Chat.Send(ctx, id, req.Text)
	switch {
	case err == nil:
		c.JSON(http.StatusOK, SendChatResponse{Messages: msgs})
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, chat.ErrEmpty), errors.Is(err, chat.ErrCannotChat), errors.Is(err, providers.ErrNotFound):
		chatFailed(c, err)
	default:
		slog.Warn("an agent did not answer in a chat", "conversation", id, "err", err)
		fail(c, http.StatusBadGateway, unanswered(err))
	}
}

// streamChat sends the turn as server-sent events: each kept message, what the agent reads, the reply as it is
// written, then done or error. What can be refused is checked before the stream starts, so it keeps its status.
func (h *handlers) streamChat(c *gin.Context, ctx context.Context, id int64, text string) {
	if strings.TrimSpace(text) == "" {
		chatFailed(c, chat.ErrEmpty)
		return
	}
	if _, _, err := h.d.Chat.Get(ctx, id); err != nil {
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
	_, err := h.d.Chat.SendStream(ctx, id, text, func(e chat.Event) { send(string(e.Type), e) })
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
