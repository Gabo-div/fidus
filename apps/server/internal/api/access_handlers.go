package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/mcpserver"
)

// bearer reads "Authorization: Bearer <secret>", with the scheme in any case.
func bearer(r *http.Request) (string, bool) {
	scheme, secret, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || secret == "" {
		return "", false
	}
	return secret, true
}

// maxMCPWriteBodyBytes allows base64-encoded media uploads (up to 8 MiB raw) only for verified write-enabled tokens.
const maxMCPWriteBodyBytes = 16 << 20

// mcpAccess lets a request through to the MCP server only with a token the owner created. Bad tokens are throttled
// like logins: each client's own budget and a cap shared by every client. A good token has its own budget, so a
// stranger's failures never lock it out.
func (h *handlers) mcpAccess(c *gin.Context) {
	ctx := c.Request.Context()
	if secret, ok := bearer(c.Request); ok {
		tok, err := h.d.Tokens.Verify(ctx, secret)
		switch {
		case err == nil:
			if !h.d.MCPCalls.AllowMember(strconv.FormatInt(tok.ID, 10)) {
				c.Header("Retry-After", "1")
				fail(c, http.StatusTooManyRequests, "too many requests, slow down")
				return
			}
			limit := int64(maxBodyBytes)
			if tok.CanSend() {
				limit = maxMCPWriteBodyBytes
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
			c.Request = c.Request.WithContext(mcpserver.WithToken(ctx, tok))
			c.Next()
			return
		case !errors.Is(err, auth.ErrNoToken):
			internal(c, err)
			return
		}
	}
	key, member := identityBehind(c.Request, proxyPeer)
	allow := h.d.MCPFailures.Allow
	if member {
		allow = h.d.MCPFailures.AllowMember
	}
	if !allow(key) {
		tooManyAttempts(c)
		return
	}
	h.d.MCPFailures.Fail()
	c.Header("WWW-Authenticate", "Bearer")
	fail(c, http.StatusUnauthorized, "missing or invalid token")
}

// mcpOnlyPosts answers every other method on /mcp: the server is stateless, so there is no stream to open or end.
func mcpOnlyPosts(c *gin.Context) {
	c.Header("Allow", http.MethodPost)
	fail(c, http.StatusMethodNotAllowed, "only POST")
}

func accessToken(t auth.Token) AccessToken {
	chats := make([]AccessTokenChat, 0, len(t.WriteChats))
	for _, c := range t.WriteChats {
		chats = append(chats, AccessTokenChat{SourceID: c.SourceID, ChatRef: c.ChatRef})
	}
	return AccessToken{
		ID:                t.ID,
		Name:              t.Name,
		ProviderID:        t.ProviderID,
		AllowWhatsAppSend: t.AllowWhatsAppSend,
		AllowTelegramSend: t.AllowTelegramSend,
		WriteChats:        chats,
		CreatedAt:         t.CreatedAt,
		LastUsedAt:        t.LastUsedAt,
	}
}

func tokenFailed(c *gin.Context, err error) {
	switch {
	case errors.Is(err, auth.ErrTokenName):
		fail(c, http.StatusUnprocessableEntity, "the name must have 1 to 60 characters")
	case errors.Is(err, auth.ErrNoAgent):
		fail(c, http.StatusUnprocessableEntity, "agent not found")
	case errors.Is(err, auth.ErrWriteNotEnabled):
		fail(c, http.StatusUnprocessableEntity, "enable WhatsApp or Telegram send before picking writable chats")
	case errors.Is(err, auth.ErrWriteChatsRequired):
		fail(c, http.StatusUnprocessableEntity, "pick at least one chat for each enabled write platform")
	case errors.Is(err, auth.ErrTooManyWriteChats):
		fail(c, http.StatusUnprocessableEntity, "at most 50 chats can be allowlisted per token")
	case errors.Is(err, auth.ErrWriteChatOutsideLane):
		fail(c, http.StatusUnprocessableEntity, "a selected chat belongs to a source outside this token's lane")
	case errors.Is(err, auth.ErrInvalidWriteChat):
		fail(c, http.StatusUnprocessableEntity, "one or more selected chats are invalid for this token")
	case errors.Is(err, auth.ErrTooManyTokens):
		fail(c, http.StatusConflict, "there are already 20 tokens; revoke one first")
	case errors.Is(err, auth.ErrNoToken):
		fail(c, http.StatusNotFound, "token not found")
	default:
		internal(c, err)
	}
}

func (h *handlers) listAccessTokens(c *gin.Context) {
	list, err := h.d.Tokens.List(c.Request.Context())
	if err != nil {
		internal(c, err)
		return
	}
	out := AccessTokenList{Tokens: []AccessToken{}}
	for _, t := range list {
		out.Tokens = append(out.Tokens, accessToken(t))
	}
	c.JSON(http.StatusOK, out)
}

func (h *handlers) createAccessToken(c *gin.Context) {
	var req CreateAccessTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		bindFailed(c, err)
		return
	}
	chats := make([]auth.WriteChatInput, 0, len(req.WriteChats))
	for _, ch := range req.WriteChats {
		chats = append(chats, auth.WriteChatInput{SourceID: ch.SourceID, ChatRef: ch.ChatRef})
	}
	tok, secret, err := h.d.Tokens.CreateWithOptions(c.Request.Context(), req.Name, auth.TokenOptions{
		ProviderID:        req.ProviderID,
		AllowWhatsAppSend: req.AllowWhatsAppSend,
		AllowTelegramSend: req.AllowTelegramSend,
		WriteChats:        chats,
	})
	if err != nil {
		tokenFailed(c, err)
		return
	}
	c.JSON(http.StatusCreated, CreatedAccessToken{Token: accessToken(tok), Secret: secret})
}

func (h *handlers) revokeAccessToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.d.Tokens.Revoke(c.Request.Context(), id); err != nil {
		tokenFailed(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// noStore keeps MCP answers out of caches: the SDK sets its own Cache-Control, so it is replaced when the headers
// are written.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&noStoreWriter{ResponseWriter: w}, r)
	})
}

type noStoreWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *noStoreWriter) WriteHeader(code int) {
	if !w.wrote {
		w.wrote = true
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *noStoreWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *noStoreWriter) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *noStoreWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
