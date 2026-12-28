package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegrambot"
)

const (
	unknownBotToken = "Telegram does not know this token"
	botTaken        = "Another integration or an output already uses this bot"
)

// integrationBot is the integration's bot as the owner sees it, or nil.
func (h *handlers) integrationBot(ctx context.Context, id int64) (*IntegrationBot, error) {
	b, err := h.d.Integrations.Bot(ctx, id)
	if errors.Is(err, integrations.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &IntegrationBot{SourceID: b.SourceID, Username: b.Username, OwnerName: b.OwnerName, Status: b.Status,
		LastError: b.LastError}, nil
}

// isIntegrationBot says whether some integration reads the bot with this Telegram id. One bot has one reader.
func (h *handlers) isIntegrationBot(ctx context.Context, botID int64) (bool, error) {
	list, err := h.d.Sources.Bots(ctx)
	if err != nil {
		return false, err
	}
	ids := make([]string, 0, len(list))
	for _, b := range list {
		id, err := h.d.Sources.Identity(ctx, b.ID)
		if err != nil && !errors.Is(err, sources.ErrNotFound) {
			return false, err
		}
		ids = append(ids, id)
	}
	return slices.Contains(ids, strconv.FormatInt(botID, 10)), nil
}

func botStartLink(b integrations.Bot, s integrations.BotStart) *BotStartLink {
	return &BotStartLink{
		URL:       "https://t.me/" + url.PathEscape(strings.TrimPrefix(b.Username, "@")) + "?start=" + s.Code,
		ExpiresAt: s.Expires,
	}
}

func (h *handlers) setIntegrationBot(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req SetBotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	ctx := c.Request.Context()
	asking, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	botID, username, err := h.d.Bots.Check(asking, req.Token)
	switch {
	case errors.Is(err, telegrambot.ErrBadToken):
		fail(c, http.StatusUnprocessableEntity, unknownBotToken)
		return
	case err != nil:
		// The transport's errors are fixed texts, and even so none of them is passed on.
		fail(c, http.StatusBadGateway, "Telegram could not be reached, try again")
		return
	}
	h.oneReader.Lock()
	defer h.oneReader.Unlock()
	// Another integration's is for the store to refuse; it knows nothing of outputs.
	used, err := h.d.Outputs.UsesBot(ctx, botID)
	if err != nil {
		internal(c, err)
		return
	}
	if used {
		fail(c, http.StatusConflict, botTaken)
		return
	}
	var bot integrations.Bot
	var start integrations.BotStart
	seal := func(source int64) ([]byte, error) { return h.d.Bots.Seal(source, req.Token) }
	if !h.widen(c, req.Code, func(code integrations.Code) (err error) {
		bot, start, err = h.d.Integrations.SetBot(ctx, id, integrations.BotIdentity{ID: botID, Username: username}, seal, code)
		return err
	}) {
		return
	}
	// Also for the same token: a reader that gave up on it starts again.
	h.d.Bots.Restart(bot.SourceID)
	view, ok := h.loadIntegration(c, id)
	if !ok {
		return
	}
	out := SetBotAnswer{Integration: view}
	if start.Code != "" {
		out.Start = botStartLink(bot, start)
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) startIntegrationBot(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req BotStartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	ctx := c.Request.Context()
	var start integrations.BotStart
	if !h.widen(c, req.Code, func(code integrations.Code) (err error) {
		start, err = h.d.Integrations.BotStartCode(ctx, id, code)
		return err
	}) {
		return
	}
	bot, err := h.d.Integrations.Bot(ctx, id)
	if err != nil {
		integrationFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, botStartLink(bot, start))
}

func (h *handlers) removeIntegrationBot(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	// So that the bot removed is the one read here.
	h.oneReader.Lock()
	defer h.oneReader.Unlock()
	bot, err := h.d.Integrations.Bot(ctx, id)
	if err == nil {
		err = h.d.Integrations.RemoveBot(ctx, id)
	}
	if err != nil {
		integrationFailed(c, err)
		return
	}
	h.d.Bots.Restart(bot.SourceID)
	c.Status(http.StatusNoContent)
}

// integrationBotChats lists what the bot could be granted: the chats that wrote to it or added it.
func (h *handlers) integrationBotChats(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	bot, err := h.d.Integrations.Bot(ctx, id)
	if err != nil {
		integrationFailed(c, err)
		return
	}
	chats, err := h.d.Sources.Chats(ctx, bot.SourceID)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, ChatList{Chats: chats, Closed: closedRefs(sources.KindTelegramBot, chats)})
}
