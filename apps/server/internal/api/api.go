package api

import (
	"context"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
	"github.com/Gabo-div/n8n-assistant/server/internal/whatsapp"
)

const maxBodyBytes = 1 << 20

// maxChatBody fits a chat message with its pictures in base64.
const maxChatBody = (chat.MaxImages*chat.MaxImageBytes)*4/3 + maxBodyBytes

const chatMessagesPath = "/api/chats/:id/messages"

// GoogleAuth starts and finishes the Google sign-in for a Gmail source. A sign-in belongs to the session that
// started it (auth.SessionKey) and cannot be finished once that session ends.
type GoogleAuth interface {
	Begin(sourceID int64, session string) string
	Finish(ctx context.Context, state, code string) (sourceID int64, credentials []byte, account string, err error)
}

// WhatsAppLink links WhatsApp accounts by QR code.
type WhatsAppLink interface {
	Pair(sourceID int64) error
	Pairing(sourceID int64) whatsapp.Pairing
	Disconnect(ctx context.Context, sourceID int64) error
}

// TelegramLink signs in to Telegram accounts with the phone and the code, or a QR code, then the 2FA password.
type TelegramLink interface {
	Begin(sourceID int64) (telegram.Login, error)
	Submit(ctx context.Context, sourceID int64, value string) (telegram.Login, error)
	QR(ctx context.Context, sourceID int64) (telegram.Login, error)
	Login(sourceID int64) telegram.Login
	Disconnect(ctx context.Context, sourceID int64) error
}

// BotAccounts is what reads the integrations' own bots.
type BotAccounts interface {
	// Check asks Telegram whose token this is; telegrambot.ErrBadToken when it is nobody's.
	Check(ctx context.Context, token string) (id int64, username string, err error)
	Seal(sourceID int64, token string) ([]byte, error)
	// Restart reads a bot afresh, or stops reading one that is gone.
	Restart(sourceID int64)
}

// ChatPictures downloads the profile picture of one of a source's chats; pictures.ErrNone means it has none.
type ChatPictures interface {
	Picture(ctx context.Context, sourceID int64, ref string) ([]byte, error)
}

// ChatSyncer reports whether a newly linked account is still sending its chat list.
type ChatSyncer interface {
	ChatSync(sourceID int64) (syncing bool, progress int)
}

type Deps struct {
	Auth          *auth.Service
	Limiter       *auth.Limiter
	OAuthLimiter  *auth.Limiter
	Tasks         *tasks.Store
	Memory        *memory.Store
	Modes         *modes.Store
	Providers     *providers.Store
	Sources       *sources.Store
	Activity      *activity.Store
	Checker       *providers.Checker
	Location      *time.Location
	DefaultSync   time.Duration
	Box           *secretbox.Box
	Google        GoogleAuth
	WhatsApp      WhatsAppLink
	Telegram      TelegramLink
	Syncer        *syncer.Syncer
	Outputs       *outputs.Service
	Chat          *chat.Service `optional:"true"`
	Health        *health.Checker
	Pictures      map[sources.Kind]ChatPictures
	PictureCache  *pictures.Cache
	ChatSync      map[sources.Kind]ChatSyncer
	Connectors    map[sources.Kind]connect.Connector
	Static        fs.FS
	SecureCookies bool

	// Tokens let outside agents read Fidus through MCP at /mcp; MCP is mcpserver.Server.Handler().
	Tokens *auth.Tokens
	MCP    http.Handler
	// MCPFailures throttles bad tokens per client and in all; MCPCalls limits each token's calls.
	MCPFailures *auth.Limiter
	MCPCalls    *auth.Limiter

	// Outside programs use the sources at /integrations/v1; IntegrationsAPI is gateway.Server.Handler(), or nil
	// when the feature is off.
	Integrations    *integrations.Store
	IntegrationsAPI http.Handler
	// IntegrationFailures throttles bad keys per client and in all; IntegrationCalls limits each integration's calls.
	IntegrationFailures *auth.Limiter
	IntegrationCalls    *auth.Limiter
	// CodeLimiter throttles the authenticator codes tried to widen an integration's access.
	CodeLimiter *auth.CodeLimiter
	// Outbox holds what waits for the owner's click; nil when integrations are off.
	Outbox *integrations.Outbox
	// Bots is the transport of the integrations' own bots; nil when integrations are off.
	Bots BotAccounts
}

func NewHandler(d Deps) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	binding.EnableDecoderDisallowUnknownFields = true

	engine := gin.New()
	engine.Use(gin.Recovery(), limitBody)
	// Clients connect directly or through tailscale serve on loopback; Gin never trusts forwarded headers,
	// and only the login limiter reads them, for requests from loopback or the Docker gateway (clientIdentity).
	if err := engine.SetTrustedProxies(nil); err != nil {
		panic(err)
	}

	h := &handlers{d: d, cookie: cookieName(d.SecureCookies)}
	api := engine.Group("/api")
	api.GET("/health", h.health)
	api.POST("/auth/login", rateLimit(d.Limiter), h.login)
	// Google redirects here without the SameSite=Strict session cookie; the single-use state authenticates it, and
	// it is only valid while the session that started the sign-in is.
	api.GET("/oauth/google/callback", rateLimit(d.OAuthLimiter), h.googleCallback)

	private := api.Group("", h.requireSession)
	private.GET("/auth/me", h.me)
	private.POST("/auth/logout", h.logout)

	private.GET("/tasks", h.listTasks)
	private.POST("/tasks", h.createTask)
	private.GET("/tasks/:id", h.taskDetail)
	private.PATCH("/tasks/:id", h.updateTask)
	private.POST("/tasks/:id/accept", h.acceptTask)
	private.POST("/tasks/:id/discard", h.discardTask)
	private.PUT("/tasks/:id/discard", h.explainDiscard)
	private.PUT("/tasks/:id/snooze", h.snoozeTask)
	private.POST("/tasks/:id/move", h.moveTask)
	private.POST("/tasks/:id/reopen", h.reopenTask)
	private.POST("/tasks/:id/due/accept", h.acceptDue)
	private.POST("/tasks/:id/due/dismiss", h.dismissDue)
	private.DELETE("/tasks/:id", h.deleteTask)

	private.GET("/memory", h.listFacts)
	private.POST("/memory", h.createFact)
	private.PATCH("/memory/:id", h.updateFact)
	private.POST("/memory/:id/confirm", h.confirmFact)
	private.DELETE("/memory/:id", h.deleteFact)

	private.GET("/modes", h.listModes)
	private.POST("/modes", h.createMode)
	private.PATCH("/modes/:id", h.updateMode)
	private.DELETE("/modes/:id", h.deleteMode)

	private.GET("/chats", h.listConversations)
	private.POST("/chats", h.createConversation)
	private.GET("/chats/:id", h.conversationDetail)
	private.PATCH("/chats/:id", h.renameConversation)
	private.DELETE("/chats/:id", h.deleteConversation)
	private.GET("/chats/:id/context", h.conversationContext)
	private.POST("/chats/:id/messages", h.sendChat)
	private.GET("/chats/:id/images/:image", h.chatImage)
	private.PUT("/chats/:id/settled", h.settleConversation)
	private.PUT("/chats/:id/seen", h.seenConversation)
	private.POST("/chats/:id/actions/:action/apply", h.applyChatAction)
	private.POST("/chats/:id/actions/:action/dismiss", h.dismissChatAction)
	private.GET("/providers", h.listProviders)
	private.GET("/providers/prompts", h.promptDefaults)
	private.POST("/providers", h.createProvider)
	private.PATCH("/providers/:id", h.updateProvider)
	private.DELETE("/providers/:id", h.deleteProvider)
	private.POST("/providers/:id/check", h.checkProvider)
	private.GET("/providers/:id/discards", h.listDiscards)
	private.DELETE("/discards/:id", h.forgetDiscard)
	private.GET("/settings/review", h.reviewSettings)
	private.PUT("/settings/review", h.setReviewSettings)
	private.POST("/providers/models", h.listModels)

	private.GET("/sources", h.listSources)
	private.POST("/sources", h.createSource)
	private.PATCH("/sources/:id", h.updateSource)
	private.DELETE("/sources/:id", h.deleteSource)
	private.GET("/sources/:id/chats", h.sourceChats)
	private.GET("/sources/:id/chats/picture", h.chatPicture)
	private.PUT("/sources/:id/filter", h.setSourceFilter)
	private.POST("/sources/:id/connect", h.connectSource)
	private.GET("/sources/:id/manifest", h.sourceManifest)
	private.POST("/sources/:id/test", h.testSource)
	private.GET("/sources/:id/link", h.linkStatus)
	private.POST("/sources/:id/link", h.submitLink)
	private.POST("/sources/:id/link/qr", h.linkWithQR)
	private.POST("/sources/:id/disconnect", h.disconnectSource)
	private.POST("/sources/:id/sync", h.syncSource)

	private.GET("/outputs", h.listOutputs)
	private.POST("/outputs", h.createOutput)
	private.PATCH("/outputs/:id", h.updateOutput)
	private.DELETE("/outputs/:id", h.deleteOutput)
	private.GET("/outputs/:id/link", h.outputLink)
	private.POST("/outputs/:id/send", h.sendOutput)

	private.GET("/access/tokens", h.listAccessTokens)
	private.POST("/access/tokens", h.createAccessToken)
	private.DELETE("/access/tokens/:id", h.revokeAccessToken)

	private.GET("/integrations", h.listIntegrations)
	private.GET("/integrations/approvals", h.listApprovals)
	managed := private.Group("", h.integrationsOn)
	managed.GET("/integrations/approvals/:id/file", h.approvalFile)
	managed.POST("/integrations/approvals/:id/approve", decideApproval(d.Outbox.Approve))
	managed.POST("/integrations/approvals/:id/reject", decideApproval(d.Outbox.Reject))
	managed.POST("/integrations", h.createIntegration)
	managed.DELETE("/integrations/:id", h.deleteIntegration)
	managed.POST("/integrations/:id/pause", h.onIntegration(h.pauseIntegration))
	managed.POST("/integrations/:id/resume", h.onIntegration(d.Integrations.Resume))
	managed.PUT("/settings/integrations", h.pauseIntegrations)
	managed.PUT("/integrations/:id/limits", h.setIntegrationLimits)
	managed.PUT("/integrations/:id/grants/:source", h.setIntegrationGrant)
	managed.DELETE("/integrations/:id/grants/:source", h.removeIntegrationGrant)
	managed.POST("/integrations/:id/keys", h.issueIntegrationKey)
	managed.DELETE("/integrations/:id/keys", h.onIntegration(d.Integrations.RevokeKeys))
	managed.POST("/integrations/:id/change/approve", h.approveChange)
	managed.POST("/integrations/:id/change/reject", h.rejectChange)
	managed.GET("/integrations/:id/log", h.integrationLog)
	managed.PUT("/integrations/:id/bot", h.setIntegrationBot)
	managed.POST("/integrations/:id/bot/start", h.startIntegrationBot)
	managed.DELETE("/integrations/:id/bot", h.removeIntegrationBot)
	managed.GET("/integrations/:id/bot/chats", h.integrationBotChats)

	// Outside agents read Fidus here with a token the owner created, never with the session cookie.
	engine.POST("/mcp", h.mcpAccess, gin.WrapH(noStore(d.MCP)))
	engine.Match([]string{"GET", "HEAD", "PUT", "PATCH", "DELETE", "OPTIONS"}, "/mcp", mcpOnlyPosts)

	if d.IntegrationsAPI != nil {
		door := []gin.HandlerFunc{h.integrationAccess, gin.WrapH(d.IntegrationsAPI)}
		// The bare path too, or Gin redirects it to the one with a slash.
		engine.Any(gateway.Prefix, door...)
		engine.Any(gateway.Prefix+"/*path", door...)
	}

	private.GET("/health/checks", h.healthChecks)
	private.GET("/activity", h.listActivity)
	private.GET("/stats", h.stats)

	files := static(d.Static)
	engine.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") || forPrograms(c.Request.URL.Path) {
			c.JSON(http.StatusNotFound, ErrorResponse{Error: "not found"})
			return
		}
		files.ServeHTTP(c.Writer, c.Request)
	})

	return securityHeaders(d.SecureCookies, http.NewCrossOriginProtection().Handler(engine))
}

func limitBody(c *gin.Context) {
	limit := int64(maxBodyBytes)
	if c.FullPath() == chatMessagesPath {
		limit = maxChatBody
	}
	// The one call that carries a file. Its door checks the key before anything reads it.
	if c.Request.Method == http.MethodPost && c.Request.URL.Path == gateway.UploadPath {
		limit = gateway.MaxFileBytes
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	c.Next()
}

func cookieName(secure bool) string {
	if secure {
		return "__Host-session"
	}
	return "session"
}

func securityHeaders(secure bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || forPrograms(r.URL.Path) {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}
