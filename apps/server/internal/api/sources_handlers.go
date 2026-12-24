package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"

	"github.com/gin-gonic/gin"
	"github.com/skip2/go-qrcode"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
	"github.com/Gabo-div/n8n-assistant/server/internal/whatsapp"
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
	if err := agents.CheckTemplates(req.SystemPrompt, req.ContextTemplate); err != nil {
		fail(c, http.StatusUnprocessableEntity, err.Error())
		return
	}
	p, err := h.d.Providers.Create(c.Request.Context(), providers.New{
		Name: req.Name, Kind: req.Kind, BaseURL: req.BaseURL, Model: req.Model, APIKey: req.APIKey, Areas: req.Areas,
		Instructions: req.Instructions, SystemPrompt: req.SystemPrompt, ContextTemplate: req.ContextTemplate,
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
	if req.SystemPrompt != nil || req.ContextTemplate != nil {
		current, err := h.d.Providers.Get(c.Request.Context(), id)
		if err != nil {
			providerFailed(c, err)
			return
		}
		system, context := current.SystemPrompt, current.ContextTemplate
		if req.SystemPrompt != nil {
			system = *req.SystemPrompt
		}
		if req.ContextTemplate != nil {
			context = *req.ContextTemplate
		}
		if err := agents.CheckTemplates(system, context); err != nil {
			fail(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}
	p, err := h.d.Providers.Update(c.Request.Context(), id, providers.Patch{
		Name: req.Name, BaseURL: req.BaseURL, Model: req.Model, APIKey: req.APIKey, ClearAPIKey: req.ClearAPIKey, Areas: req.Areas,
		Instructions: req.Instructions, SystemPrompt: req.SystemPrompt, ContextTemplate: req.ContextTemplate,
	})
	if err != nil {
		providerFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *handlers) promptDefaults(c *gin.Context) {
	res := PromptDefaults{System: agents.DefaultSystem, Context: agents.DefaultContext, AnswerFormat: agents.AnswerFormat}
	for _, p := range agents.Placeholders {
		res.Placeholders = append(res.Placeholders, PromptPlaceholder{Name: p.Name, Description: p.Description})
	}
	c.JSON(http.StatusOK, res)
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
	case errors.Is(err, sources.ErrBadArchive):
		fail(c, http.StatusUnprocessableEntity, "keep messages between 0 and 365 days")
	case errors.Is(err, sources.ErrBadInterval):
		fail(c, http.StatusUnprocessableEntity, "sync interval must be 1 to 1440 minutes")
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
	c.JSON(http.StatusOK, SourceList{Sources: list, DefaultSyncMinutes: int(h.d.DefaultSync / time.Minute)})
}

func (h *handlers) createSource(c *gin.Context) {
	var req CreateSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	s, err := h.d.Sources.Create(c.Request.Context(), sources.New{
		Name: req.Name, Kind: req.Kind, Enabled: req.Enabled, ProviderID: req.ProviderID, SyncMinutes: req.SyncMinutes, Instructions: req.Instructions,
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
		Name: req.Name, Enabled: req.Enabled, ProviderID: req.ProviderID, ClearProvider: req.ClearProvider,
		SyncMinutes: req.SyncMinutes, ClearSyncMinutes: req.ClearSyncMinutes, Instructions: req.Instructions, ArchiveDays: req.ArchiveDays,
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
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	h.unlink(c.Request.Context(), src)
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
	ctx := c.Request.Context()
	src, err := h.d.Sources.Get(ctx, id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	h.listChats(ctx, src)
	chats, err := h.d.Sources.Chats(ctx, id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	out := ChatList{Chats: chats, Closed: closedRefs(src.Kind, chats)}
	if s := h.d.ChatSync[src.Kind]; s != nil {
		out.Syncing, out.Progress = s.ChatSync(id)
	}
	c.JSON(http.StatusOK, out)
}

// closedRefs lists the chats that no integration may be given, which the picker shows as such.
func closedRefs(kind sources.Kind, chats []sources.Chat) []string {
	var out []string
	for _, chat := range chats {
		if transport.Closed(kind, chat.Ref) {
			out = append(out, chat.Ref)
		}
	}
	return out
}

// listEvery is how often opening the chat list asks the service again; the dialog polls every couple of seconds.
const listEvery = 5 * time.Minute

// listings remembers when each source last asked its service for what it can read.
type listings struct {
	mu   sync.Mutex
	last map[int64]time.Time
}

func (l *listings) due(id int64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at, ok := l.last[id]; ok && now.Sub(at) < listEvery {
		return false
	}
	if l.last == nil {
		l.last = map[int64]time.Time{}
	}
	l.last[id] = now
	return true
}

// listChats starts recording what a connected token source can read, so the owner can choose before any message
// arrives. The service is asked in the background, since the dialog polls the chats already stored.
// A failure only leaves the chats already known, and waits for the next turn too, so a service that is down is not asked every poll.
func (h *handlers) listChats(ctx context.Context, src sources.Source) {
	lister, ok := h.d.Connectors[src.Kind].(connect.Lister)
	if !ok || src.Status != sources.StatusConnected || !h.listed.due(src.ID, time.Now()) {
		return
	}
	failed := func(err error) {
		slog.Warn("could not list what a source reads", "source", src.ID, "err", err)
	}
	sealed, err := h.d.Sources.Credentials(ctx, src.ID)
	if err != nil {
		failed(err)
		return
	}
	raw, err := syncer.Open(h.d.Box, src.ID, sealed)
	if err != nil {
		failed(err)
		return
	}
	fields, err := connect.Decode(raw)
	if err != nil {
		failed(err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		chats, err := lister.Chats(ctx, fields)
		if err != nil {
			failed(err)
			return
		}
		if err := h.d.Sources.UpsertChats(ctx, src.ID, chats); err != nil {
			failed(err)
		}
	}()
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

func (h *handlers) listModels(c *gin.Context) {
	var req ModelsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	res, err := h.d.Checker.Models(c.Request.Context(), req.Kind, req.BaseURL, req.APIKey, req.ProviderID)
	if err != nil {
		providerFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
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
		token, _ := c.Cookie(h.cookie)
		c.JSON(http.StatusOK, ConnectResponse{AuthURL: h.d.Google.Begin(id, auth.SessionKey(token))})
	case sources.KindWhatsApp:
		if h.d.WhatsApp == nil {
			fail(c, http.StatusServiceUnavailable, "whatsapp is not available on this server")
			return
		}
		if err := h.d.WhatsApp.Pair(id); errors.Is(err, whatsapp.ErrConnected) {
			fail(c, http.StatusConflict, "already linked; disconnect first")
			return
		} else if err != nil {
			fail(c, http.StatusBadGateway, err.Error())
			return
		}
		c.JSON(http.StatusOK, ConnectResponse{Step: "qr"})
	case sources.KindTelegram:
		if h.d.Telegram == nil {
			fail(c, http.StatusServiceUnavailable, "telegram sign-in is not configured: set TELEGRAM_APP_ID and TELEGRAM_APP_HASH")
			return
		}
		login, err := h.d.Telegram.Begin(id)
		if errors.Is(err, telegram.ErrConnected) {
			fail(c, http.StatusConflict, "already signed in; disconnect first")
			return
		} else if err != nil {
			internal(c, err)
			return
		}
		c.JSON(http.StatusOK, ConnectResponse{Step: string(login.Step)})
	default:
		connector, ok := h.d.Connectors[src.Kind]
		if !ok {
			fail(c, http.StatusNotImplemented, "connecting this kind of source is not available yet")
			return
		}
		h.connectWithFields(c, src, connector)
	}
}

func (h *handlers) sourceManifest(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	m, ok := h.d.Connectors[src.Kind].(connect.Manifester)
	if !ok {
		fail(c, http.StatusNotFound, "this kind of source needs no app manifest")
		return
	}
	c.JSON(http.StatusOK, ManifestResponse{Manifest: m.Manifest()})
}

// testSource sends a source's request once with what the owner wrote, so they see the answer before connecting.
func (h *handlers) testSource(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	tester, ok := h.d.Connectors[src.Kind].(connect.Tester)
	if !ok {
		fail(c, http.StatusNotFound, "this kind of source sends a fixed request")
		return
	}
	var req TestRequest
	if err := c.ShouldBindJSON(&req); errors.Is(err, io.EOF) {
		fail(c, http.StatusUnprocessableEntity, "write the request to test")
		return
	} else if err != nil {
		bindFailed(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	p, err := tester.Test(ctx, connect.Fields(req.Fields), req.Cursor)
	if connect.IsRefused(err) {
		fail(c, http.StatusUnprocessableEntity, err.Error())
		return
	} else if err != nil {
		internal(c, err)
		return
	}
	res := TestResponse{
		Status: p.Status, DurationMS: float64(p.Duration.Microseconds()) / 1000, ContentType: p.ContentType, Size: p.Size, Headers: p.Headers,
		Body: p.Body, Clipped: p.Clipped, Cursor: p.Cursor, Logs: p.Logs, Error: p.Error, Messages: make([]TestMessage, len(p.Messages)),
	}
	for i, m := range p.Messages {
		res.Messages[i] = TestMessage{ID: m.ExternalID, Chat: m.ChatRef, ChatName: m.ChatName, From: m.Author, Subject: m.Subject, Text: m.Body, Link: m.Link, At: m.SentAt}
	}
	c.JSON(http.StatusOK, res)
}

// connectWithFields checks what the owner pasted with the service before keeping it, sealed for this source.
func (h *handlers) connectWithFields(c *gin.Context, src sources.Source, connector connect.Connector) {
	var req ConnectRequest
	if err := c.ShouldBindJSON(&req); errors.Is(err, io.EOF) {
		fail(c, http.StatusUnprocessableEntity, "paste the details this source signs in with")
		return
	} else if err != nil {
		bindFailed(c, err)
		return
	}
	for name, value := range req.Fields {
		req.Fields[name] = strings.TrimSpace(value)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	account, err := connector.Verify(ctx, connect.Fields(req.Fields))
	if connect.IsRefused(err) {
		fail(c, http.StatusUnprocessableEntity, err.Error())
		return
	} else if err != nil {
		slog.Warn("could not check a source's credentials", "source", src.ID, "err", err)
		fail(c, http.StatusBadGateway, "could not reach the service to check these details; try again")
		return
	}
	raw, err := json.Marshal(req.Fields)
	if err != nil {
		internal(c, err)
		return
	}
	sealed, err := syncer.Seal(h.d.Box, src.ID, raw)
	if err != nil {
		internal(c, err)
		return
	}
	if _, err := h.d.Sources.ConnectIdentity(c.Request.Context(), src.ID, account.Identity(), account.Name, sealed); errors.Is(err, sources.ErrAccountInUse) {
		fail(c, http.StatusConflict, "another source already reads this account")
		return
	} else if err != nil {
		internal(c, err)
		return
	}
	if h.d.Syncer != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			if _, err := h.d.Syncer.SyncSource(ctx, src.ID); err != nil {
				slog.Warn("first sync failed", "source", src.ID, "err", err)
			}
		}()
	}
	c.JSON(http.StatusOK, ConnectResponse{Step: "connected"})
}

func pairingStatus(p whatsapp.Pairing) LinkStatus {
	switch p.Status {
	case whatsapp.StatusWaiting:
		if p.Code == "" {
			return LinkStatus{Step: "qr"}
		}
		img, err := qrImage(p.Code)
		if err != nil {
			return LinkStatus{Step: "failed", Message: "could not draw the QR code"}
		}
		return LinkStatus{Step: "qr", QR: img}
	case whatsapp.StatusIdle:
		return LinkStatus{Step: "idle"}
	}
	return LinkStatus{Step: string(p.Status), Message: p.Error}
}

// qrImage draws a QR code as a PNG data URL for an <img>.
func qrImage(code string) (string, error) {
	png, err := qrcode.Encode(code, qrcode.Medium, 320)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

func loginStatus(l telegram.Login) LinkStatus {
	status := LinkStatus{Step: string(l.Step), Hint: l.Hint, Message: l.Error}
	if l.Step == telegram.StepQR {
		if l.QR == "" {
			return status
		}
		img, err := qrImage(l.QR)
		if err != nil {
			return LinkStatus{Step: "failed", Message: "could not draw the QR code"}
		}
		status.QR = img
	}
	return status
}

func (h *handlers) linkStatus(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	status := LinkStatus{Step: "idle"}
	switch {
	case src.Kind == sources.KindWhatsApp && h.d.WhatsApp != nil:
		status = pairingStatus(h.d.WhatsApp.Pairing(id))
	case src.Kind == sources.KindTelegram && h.d.Telegram != nil:
		status = loginStatus(h.d.Telegram.Login(id))
	}
	c.JSON(http.StatusOK, status)
}

func (h *handlers) submitLink(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req LinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	if src.Kind != sources.KindTelegram || h.d.Telegram == nil {
		fail(c, http.StatusBadRequest, "this source does not sign in with typed codes")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	login, err := h.d.Telegram.Submit(ctx, id, strings.TrimSpace(req.Value))
	answerLogin(c, login, err)
}

// linkWithQR switches a Telegram sign-in to a QR code; GET /link then keeps the code fresh until it is scanned.
func (h *handlers) linkWithQR(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	if src.Kind != sources.KindTelegram || h.d.Telegram == nil {
		fail(c, http.StatusBadRequest, "only Telegram sources sign in with a QR code this way")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	login, err := h.d.Telegram.QR(ctx, id)
	answerLogin(c, login, err)
}

func answerLogin(c *gin.Context, login telegram.Login, err error) {
	var input *telegram.InputError
	switch {
	case errors.As(err, &input):
		c.JSON(http.StatusUnprocessableEntity, LinkError{Error: input.Msg, Step: string(login.Step)})
	case errors.Is(err, telegram.ErrNoLogin):
		fail(c, http.StatusConflict, "no sign-in in progress; start connecting again")
	case err != nil:
		fail(c, http.StatusBadGateway, "telegram did not answer; try again")
	default:
		c.JSON(http.StatusOK, loginStatus(login))
	}
}

// unlink ends the live session of a WhatsApp or Telegram source; a failure is logged so the owner can still reset it.
func (h *handlers) unlink(ctx context.Context, src sources.Source) {
	var err error
	switch {
	case src.Kind == sources.KindWhatsApp && h.d.WhatsApp != nil:
		err = h.d.WhatsApp.Disconnect(ctx, src.ID)
	case src.Kind == sources.KindTelegram && h.d.Telegram != nil:
		err = h.d.Telegram.Disconnect(ctx, src.ID)
	}
	if err != nil {
		slog.Warn("unlink failed", "source", src.ID, "err", err)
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
	src, err := h.d.Sources.Get(c.Request.Context(), id)
	if err != nil {
		sourceFailed(c, err)
		return
	}
	h.unlink(c.Request.Context(), src)
	src, err = h.d.Sources.Disconnect(c.Request.Context(), id)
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
