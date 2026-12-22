package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/bitbucket"
	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/discord"
	"github.com/Gabo-div/n8n-assistant/server/internal/feed"
	"github.com/Gabo-div/n8n-assistant/server/internal/github"
	"github.com/Gabo-div/n8n-assistant/server/internal/jira"
	"github.com/Gabo-div/n8n-assistant/server/internal/slack"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
	"github.com/Gabo-div/n8n-assistant/server/internal/api"
	"github.com/Gabo-div/n8n-assistant/server/internal/archive"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/chat"
	"github.com/Gabo-div/n8n-assistant/server/internal/compaction"
	"github.com/Gabo-div/n8n-assistant/server/internal/config"
	"github.com/Gabo-div/n8n-assistant/server/internal/db"
	"github.com/Gabo-div/n8n-assistant/server/internal/gmail"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/mcpserver"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
	"github.com/Gabo-div/n8n-assistant/server/internal/private"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
	"github.com/Gabo-div/n8n-assistant/server/internal/web"
	"github.com/Gabo-div/n8n-assistant/server/internal/whatsapp"
)

// Core wires storage and services; commands that don't serve HTTP use only this.
func Core() fx.Option {
	return fx.Module("core",
		fx.Provide(
			func() (config.Config, error) { return config.Load(os.Getenv) },
			func() func() time.Time { return time.Now },
			openDB,
			func(cfg config.Config) (*secretbox.Box, error) { return secretbox.New(cfg.SecretKey) },
			auth.NewService,
			auth.NewTokens,
			func(conn *sql.DB, cfg config.Config, now func() time.Time) *tasks.Store {
				return tasks.NewStore(conn, now).In(cfg.Location)
			},
			memory.NewStore,
			providers.NewStore,
			sources.NewStore,
			activity.NewStore,
			inbox.NewStore,
			outputs.NewStore,
			modes.NewStore,
			newGoogle,
			newConnectors,
			newClients,
			newPipeline,
			archive.New,
			newChat,
			compaction.New,
			newSyncer,
		),
	)
}

// Serve adds the HTTP server on top of Core.
func Serve() fx.Option {
	return fx.Options(
		Core(),
		fx.Module("http",
			fx.Provide(
				func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(5, time.Minute, now) },
				fx.Annotate(
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(10, time.Minute, now) },
					fx.ResultTags(`name:"oauth"`),
				),
				fx.Annotate(
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(10, time.Minute, now) },
					fx.ResultTags(`name:"mcp_failures"`),
				),
				fx.Annotate(
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(120, time.Minute, now) },
					fx.ResultTags(`name:"mcp_calls"`),
				),
				fx.Annotate(
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(20, time.Minute, now) },
					fx.ResultTags(`name:"mcp_sends"`),
				),
				newMCP,
				func(p *providers.Store) *providers.Checker {
					return providers.NewChecker(p, &http.Client{Timeout: 15 * time.Second})
				},
				newWhatsApp,
				newTelegram,
				newOutputs,
				newHealth,
				newHandler,
				listen,
			),
			fx.Invoke(runServer, runSyncer, runOutputs, runCompaction),
		),
	)
}

func Logger() fx.Option {
	return fx.WithLogger(func() fxevent.Logger {
		l := &fxevent.SlogLogger{Logger: slog.Default()}
		l.UseLogLevel(slog.LevelDebug)
		return l
	})
}

func openDB(lc fx.Lifecycle, cfg config.Config) (*sql.DB, error) {
	if err := private.Dir(cfg.DataDir); err != nil {
		return nil, err
	}
	conn, err := db.Open(filepath.Join(cfg.DataDir, "assistant.db"))
	if err != nil {
		return nil, err
	}
	lc.Append(fx.StopHook(conn.Close))
	return conn, nil
}

type handlerDeps struct {
	fx.In
	Config       config.Config
	Auth         *auth.Service
	Limiter      *auth.Limiter
	OAuthLimiter *auth.Limiter `name:"oauth"`
	Tasks        *tasks.Store
	Memory       *memory.Store
	Modes        *modes.Store
	Providers    *providers.Store
	Sources      *sources.Store
	Activity     *activity.Store
	Checker      *providers.Checker
	Box          *secretbox.Box
	OAuth        *gmail.OAuth `optional:"true"`
	Syncer       *syncer.Syncer
	WhatsApp     *whatsapp.Manager
	Telegram     *telegram.Manager
	Outputs      *outputs.Service
	Health       *health.Checker
	Connectors   map[sources.Kind]connect.Connector
	Chat         *chat.Service
	Tokens       *auth.Tokens
	MCP          *mcpserver.Server
	MCPFailures  *auth.Limiter `name:"mcp_failures"`
	MCPCalls     *auth.Limiter `name:"mcp_calls"`
}

type mcpDeps struct {
	fx.In
	Config      config.Config
	Tasks       *tasks.Store
	Memory      *memory.Store
	Sources     *sources.Store
	Providers   *providers.Store
	Modes       *modes.Store
	Activity    *activity.Store
	Health      *health.Checker
	WhatsApp    *whatsapp.Manager
	Telegram    *telegram.Manager
	SendLimiter *auth.Limiter `name:"mcp_sends"`
	Now         func() time.Time
}

// newMCP builds the MCP server over the same stores the app uses.
// WhatsApp and Telegram messaging tools are only registered for tokens explicitly granted write access at creation.
func newMCP(d mcpDeps) *mcpserver.Server {
	var wa, tg mcpserver.Messenger
	if d.WhatsApp != nil {
		wa = waMessenger{m: d.WhatsApp}
	}
	if d.Telegram != nil {
		tg = tgMessenger{m: d.Telegram}
	}
	return mcpserver.New(mcpserver.Deps{
		Tasks: d.Tasks, Facts: d.Memory, Sources: d.Sources, Agents: d.Providers, Modes: d.Modes,
		Activity: d.Activity, ActivityWrite: d.Activity, WhatsApp: wa, Telegram: tg, SendLimiter: d.SendLimiter,
		Health: d.Health.Run, Location: d.Config.Location, Now: d.Now,
	})
}

type waMessenger struct{ m *whatsapp.Manager }

func (w waMessenger) SendText(ctx context.Context, sourceID int64, chatRef, text, replyToID string) (string, error) {
	return w.m.SendText(ctx, sourceID, chatRef, text, replyToID)
}

func (w waMessenger) SendMedia(ctx context.Context, sourceID int64, chatRef string, u mcpserver.PlatformMediaUpload) (string, error) {
	return w.m.SendMedia(ctx, sourceID, chatRef, whatsapp.MediaUpload{
		Kind: u.Kind, Data: u.Data, MimeType: u.MimeType, Filename: u.Filename, Caption: u.Caption,
		AudioData: u.AudioData, Seconds: u.Seconds, Animated: u.Animated, Width: u.Width, Height: u.Height, ReplyToID: u.ReplyToID,
	})
}

func (w waMessenger) React(ctx context.Context, sourceID int64, chatRef, messageID, emoji string) error {
	return w.m.React(ctx, sourceID, chatRef, messageID, emoji)
}

func (w waMessenger) RecentMessages(ctx context.Context, sourceID int64, chatRef string, limit int) ([]mcpserver.PlatformMessage, error) {
	list, err := w.m.RecentMessages(ctx, sourceID, chatRef, limit)
	if err != nil {
		return nil, err
	}
	out := make([]mcpserver.PlatformMessage, 0, len(list))
	for _, m := range list {
		out = append(out, mcpserver.PlatformMessage{
			ID: m.ID, Author: m.Author, FromMe: m.FromMe, SentAt: m.SentAt, Text: m.Text, ReplyToID: m.ReplyToID,
			MediaKind: m.MediaKind, MediaMime: m.MediaMime, MediaSize: m.MediaSize, MediaFilename: m.MediaFilename,
			QuotedMediaKind: m.QuotedMediaKind, QuotedMediaMime: m.QuotedMediaMime, QuotedMediaSize: m.QuotedMediaSize,
		})
	}
	return out, nil
}

func (w waMessenger) DownloadMedia(ctx context.Context, sourceID int64, chatRef, messageID string, quoted bool) (mcpserver.PlatformMediaDownload, error) {
	dl, err := w.m.DownloadMedia(ctx, sourceID, chatRef, messageID, quoted)
	if err != nil {
		return mcpserver.PlatformMediaDownload{}, err
	}
	return mcpserver.PlatformMediaDownload{Kind: dl.Kind, MimeType: dl.MimeType, Filename: dl.Filename, Data: dl.Data}, nil
}

type tgMessenger struct{ m *telegram.Manager }

func (t tgMessenger) SendText(ctx context.Context, sourceID int64, chatRef, text, replyToID string) (string, error) {
	return t.m.SendText(ctx, sourceID, chatRef, text, replyToID)
}

func (t tgMessenger) SendMedia(ctx context.Context, sourceID int64, chatRef string, u mcpserver.PlatformMediaUpload) (string, error) {
	return t.m.SendMedia(ctx, sourceID, chatRef, telegram.MediaUpload{
		Kind: u.Kind, Data: u.Data, MimeType: u.MimeType, Filename: u.Filename, Caption: u.Caption,
		Seconds: u.Seconds, Width: u.Width, Height: u.Height, ReplyToID: u.ReplyToID,
	})
}

func (t tgMessenger) React(ctx context.Context, sourceID int64, chatRef, messageID, emoji string) error {
	return t.m.React(ctx, sourceID, chatRef, messageID, emoji)
}

func (t tgMessenger) RecentMessages(ctx context.Context, sourceID int64, chatRef string, limit int) ([]mcpserver.PlatformMessage, error) {
	list, err := t.m.RecentMessages(ctx, sourceID, chatRef, limit)
	if err != nil {
		return nil, err
	}
	out := make([]mcpserver.PlatformMessage, 0, len(list))
	for _, m := range list {
		out = append(out, mcpserver.PlatformMessage{
			ID: m.ID, Author: m.Author, FromMe: m.FromMe, SentAt: m.SentAt, Text: m.Text, ReplyToID: m.ReplyToID,
			MediaKind: m.MediaKind, MediaMime: m.MediaMime, MediaSize: m.MediaSize, MediaFilename: m.MediaFilename,
			QuotedMediaKind: m.QuotedMediaKind, QuotedMediaMime: m.QuotedMediaMime, QuotedMediaSize: m.QuotedMediaSize,
		})
	}
	return out, nil
}

func (t tgMessenger) DownloadMedia(ctx context.Context, sourceID int64, chatRef, messageID string, quoted bool) (mcpserver.PlatformMediaDownload, error) {
	dl, err := t.m.DownloadMedia(ctx, sourceID, chatRef, messageID, quoted)
	if err != nil {
		return mcpserver.PlatformMediaDownload{}, err
	}
	return mcpserver.PlatformMediaDownload{Kind: dl.Kind, MimeType: dl.MimeType, Filename: dl.Filename, Data: dl.Data}, nil
}

// newConnectors reads the sources that sign in with a token or key the owner pastes.
func newConnectors(now func() time.Time) map[sources.Kind]connect.Connector {
	client := &http.Client{Timeout: 30 * time.Second}
	return map[sources.Kind]connect.Connector{
		sources.KindGitHub:    github.New(client, now),
		sources.KindJira:      jira.New(client, now),
		sources.KindBitbucket: bitbucket.New(client, now),
		sources.KindSlack:     slack.New(client, now),
		sources.KindDiscord:   discord.New(client, now),
		sources.KindFeed:      feed.New(client, now),
	}
}

func newHandler(d handlerDeps) http.Handler {
	pics := map[sources.Kind]api.ChatPictures{sources.KindWhatsApp: d.WhatsApp}
	if d.Telegram != nil {
		pics[sources.KindTelegram] = d.Telegram
	}
	return api.NewHandler(api.Deps{
		Pictures:      pics,
		ChatSync:      map[sources.Kind]api.ChatSyncer{sources.KindWhatsApp: d.WhatsApp},
		Connectors:    d.Connectors,
		PictureCache:  &pictures.Cache{Dir: filepath.Join(d.Config.DataDir, "pictures"), TTL: 7 * 24 * time.Hour, Now: time.Now},
		Auth:          d.Auth,
		Limiter:       d.Limiter,
		OAuthLimiter:  d.OAuthLimiter,
		Tasks:         d.Tasks,
		Memory:        d.Memory,
		Modes:         d.Modes,
		Providers:     d.Providers,
		Sources:       d.Sources,
		Activity:      d.Activity,
		Checker:       d.Checker,
		Location:      d.Config.Location,
		DefaultSync:   d.Config.SyncInterval,
		Box:           d.Box,
		Google:        googleAuth(d.OAuth),
		WhatsApp:      d.WhatsApp,
		Telegram:      telegramLink(d.Telegram),
		Outputs:       d.Outputs,
		Chat:          d.Chat,
		Health:        d.Health,
		Syncer:        d.Syncer,
		Static:        web.Files(),
		SecureCookies: d.Config.SecureCookies,
		Tokens:        d.Tokens,
		MCP:           d.MCP.Handler(),
		MCPFailures:   d.MCPFailures,
		MCPCalls:      d.MCPCalls,
	})
}

func listen(cfg config.Config) (net.Listener, error) {
	return net.Listen("tcp", cfg.Addr)
}

func runServer(lc fx.Lifecycle, sd fx.Shutdowner, ln net.Listener, handler http.Handler) {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					slog.Error("http server stopped", "err", err)
					if err := sd.Shutdown(fx.ExitCode(1)); err != nil {
						slog.Error("shutdown", "err", err)
					}
				}
			}()
			slog.Info("listening", "addr", ln.Addr().String(), "web", web.Files() != nil)
			return nil
		},
		OnStop: srv.Shutdown,
	})
}

// newGoogle returns nil when Google sign-in is not configured, which turns Gmail connections off.
func newGoogle(cfg config.Config, now func() time.Time, a *auth.Service) *gmail.OAuth {
	if !cfg.GoogleEnabled() {
		return nil
	}
	return gmail.NewOAuth(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.PublicURL+"/api/oauth/google/callback", now, a.Active)
}

type googleAdapter struct{ oauth *gmail.OAuth }

func googleAuth(o *gmail.OAuth) api.GoogleAuth {
	if o == nil {
		return nil
	}
	return googleAdapter{o}
}

func (g googleAdapter) Begin(id int64, session string) string { return g.oauth.Begin(id, session) }

func (g googleAdapter) Finish(ctx context.Context, state, code string) (int64, []byte, string, error) {
	id, tok, err := g.oauth.Finish(ctx, state, code)
	if err != nil {
		return 0, nil, "", err
	}
	client, _ := g.oauth.HTTPClient(ctx, tok)
	account, err := gmail.Client{HTTP: client, Base: gmail.API}.Profile(ctx)
	if err != nil {
		return 0, nil, "", err
	}
	creds, err := json.Marshal(tok) //nolint:gosec // the token is sealed before it is stored
	return id, creds, account, err
}

func newClients() ingest.ClientFor {
	client := &http.Client{Timeout: 10 * time.Minute}
	return func(prov providers.Provider, key string) agents.Client {
		if prov.Kind == providers.KindClaudeCode {
			return agents.ClaudeCode{BaseURL: prov.BaseURL, Model: prov.Model, Key: key, HTTP: client}
		}
		return agents.OpenAI{BaseURL: prov.BaseURL, Model: prov.Model, Key: key, HTTP: client}
	}
}

func newChat(conn *sql.DB, t *tasks.Store, m *memory.Store, s *sources.Store, p *providers.Store, md *modes.Store, clients ingest.ClientFor, a *archive.Store, now func() time.Time) *chat.Service {
	svc := chat.New(conn, t, m, s, p, md, clients, now)
	svc.Archive = a
	return svc
}

func newPipeline(cfg config.Config, conn *sql.DB, s *sources.Store, t *tasks.Store, m *memory.Store, p *providers.Store, md *modes.Store, clients ingest.ClientFor, a *archive.Store, now func() time.Time) *ingest.Pipeline {
	var reader media.Reader
	if cfg.WhisperURL != "" {
		reader.Transcriber = media.Whisper{URL: cfg.WhisperURL, HTTP: &http.Client{Timeout: 6 * time.Minute}}
	}
	pipeline := ingest.New(conn, s, t, m, p, clients, now).WithModes(md).WithMedia(reader)
	pipeline.Archive = a
	return pipeline
}

// newWhatsApp runs only with the HTTP server so a one-off command never opens a second session for the same device.
func newWhatsApp(lc fx.Lifecycle, cfg config.Config, s *sources.Store, box *secretbox.Box, in *inbox.Store) (*whatsapp.Manager, error) {
	m, err := whatsapp.NewManager(filepath.Join(cfg.DataDir, "whatsapp.db"), s, box, in)
	if err != nil {
		return nil, err
	}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go m.Start(context.Background()) //nolint:gosec // the session outlives the start hook's context
			return nil
		},
		OnStop: func(context.Context) error {
			m.Stop()
			return nil
		},
	})
	return m, nil
}

// newTelegram returns nil when the app credentials are not set, which turns Telegram connections off.
func newTelegram(lc fx.Lifecycle, cfg config.Config, s *sources.Store, box *secretbox.Box, in *inbox.Store, now func() time.Time) *telegram.Manager {
	if !cfg.TelegramEnabled() {
		return nil
	}
	m := telegram.NewManager(cfg.TelegramAppID, cfg.TelegramAppHash, filepath.Join(cfg.DataDir, "telegram"), s, box, in, now)
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go m.Start(context.Background()) //nolint:gosec // the session outlives the start hook's context
			return nil
		},
		OnStop: func(context.Context) error {
			m.Stop()
			return nil
		},
	})
	return m
}

func newOutputs(cfg config.Config, s *outputs.Store, box *secretbox.Box, t *tasks.Store, m *memory.Store, src *sources.Store, md *modes.Store, sy *syncer.Syncer, now func() time.Time) *outputs.Service {
	bot := outputs.Bot{HTTP: &http.Client{Timeout: 30 * time.Second}, Base: outputs.BotAPI}
	return outputs.NewService(s, box, bot, t, m, cfg.Location, cfg.PublicURL, now).WithCommands(outputs.Commands{
		Sources: src,
		Modes:   md,
		Run: func(context.Context) {
			go func() { //nolint:gosec // reading continues after the bot command returns
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				sy.SyncAll(ctx)
			}()
		},
	})
}

func newHealth(cfg config.Config, conn *sql.DB, s *sources.Store, p *providers.Store, checker *providers.Checker, out *outputs.Service, now func() time.Time) *health.Checker {
	return &health.Checker{
		Config: cfg, Sources: s, Providers: p, Outputs: out.List, Reach: checker.Check,
		Ping: health.PingHTTP(&http.Client{}), Areas: health.HandMadeAreas(conn), Now: now,
	}
}

// background runs fn until the app stops, and waits for it to return on the way out.
func background(lc fx.Lifecycle, fn func(ctx context.Context)) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				fn(ctx)
			}()
			return nil
		},
		OnStop: func(stop context.Context) error {
			cancel()
			select {
			case <-done:
			case <-stop.Done():
			}
			return nil
		},
	})
}

func runOutputs(lc fx.Lifecycle, svc *outputs.Service) {
	background(lc, svc.Run)
}

// runCompaction checks every hour; each agent's memory is compacted at most once a day.
func runCompaction(lc fx.Lifecycle, c *compaction.Compactor) {
	background(lc, func(ctx context.Context) {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			if err := c.Run(ctx); err != nil {
				slog.Warn("compaction", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}

func telegramLink(m *telegram.Manager) api.TelegramLink {
	if m == nil {
		return nil
	}
	return m
}

type syncerDeps struct {
	fx.In
	Connectors map[sources.Kind]connect.Connector
	Sources    *sources.Store
	Box        *secretbox.Box
	Pipeline   *ingest.Pipeline
	Inbox      *inbox.Store
	OAuth      *gmail.OAuth `optional:"true"`
	Now        func() time.Time
}

func newSyncer(d syncerDeps) *syncer.Syncer {
	pollers := map[sources.Kind]syncer.Poller{sources.KindWhatsApp: d.Inbox, sources.KindTelegram: d.Inbox}
	for kind, c := range d.Connectors {
		pollers[kind] = c
	}
	if d.OAuth != nil {
		pollers[sources.KindGmail] = gmail.Poller{OAuth: d.OAuth, API: gmail.API, Now: d.Now}
	}
	return syncer.New(d.Sources, d.Box, d.Pipeline, pollers)
}

func runSyncer(lc fx.Lifecycle, cfg config.Config, s *syncer.Syncer, now func() time.Time) {
	background(lc, func(ctx context.Context) { s.Run(ctx, cfg.SyncInterval, now) })
}
