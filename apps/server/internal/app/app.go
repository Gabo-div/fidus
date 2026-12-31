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
	"github.com/Gabo-div/n8n-assistant/server/internal/clauderunner"
	"github.com/Gabo-div/n8n-assistant/server/internal/compaction"
	"github.com/Gabo-div/n8n-assistant/server/internal/config"
	"github.com/Gabo-div/n8n-assistant/server/internal/db"
	"github.com/Gabo-div/n8n-assistant/server/internal/gmail"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/inbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/integrations/gateway"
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
	"github.com/Gabo-div/n8n-assistant/server/internal/telegrambot"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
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
			integrations.NewStore,
			activity.NewStore,
			inbox.NewStore,
			outputs.NewStore,
			modes.NewStore,
			newGoogle,
			newConnectors,
			newRunner,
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
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(10, time.Minute, now) },
					fx.ResultTags(`name:"integration_failures"`),
				),
				fx.Annotate(
					func(now func() time.Time) *auth.Limiter { return auth.NewLimiter(120, time.Minute, now) },
					fx.ResultTags(`name:"integration_calls"`),
				),
				auth.NewCodeLimiter,
				newMCP,
				integrations.NewGate,
				newHub,
				func() botAPI { return botAPI(outputs.BotAPI) },
				newBots,
				newSenders,
				newOutbox,
				newHistoryReaders,
				newHistory,
				newGateway,
				func(p *providers.Store, r *clauderunner.Runner) *providers.Checker {
					return providers.NewChecker(p, &http.Client{Timeout: 15 * time.Second, Transport: agentTransport(r)})
				},
				newWhatsApp,
				newTelegram,
				newOutputs,
				newHealth,
				newHandler,
				listen,
			),
			fx.Invoke(tidyIntegrations, startRunner, runServer, runSyncer, runOutputs, runCompaction),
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

// botAPI is where the integrations' bots are read and written. It is a type so that a test can stand for Telegram.
type botAPI string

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
	Bots         *telegrambot.Manager
	Outputs      *outputs.Service
	Health       *health.Checker
	Connectors   map[sources.Kind]connect.Connector
	Chat         *chat.Service
	Tokens       *auth.Tokens
	MCP          *mcpserver.Server
	MCPFailures  *auth.Limiter `name:"mcp_failures"`
	MCPCalls     *auth.Limiter `name:"mcp_calls"`

	Integrations        *integrations.Store
	Gateway             *gateway.Server
	IntegrationFailures *auth.Limiter `name:"integration_failures"`
	IntegrationCalls    *auth.Limiter `name:"integration_calls"`
	CodeLimiter         *auth.CodeLimiter
	Outbox              *integrations.Outbox
}

// newMCP builds the read-only MCP server over the same stores the app uses.
func newMCP(cfg config.Config, t *tasks.Store, m *memory.Store, s *sources.Store, p *providers.Store, md *modes.Store, a *activity.Store, h *health.Checker, now func() time.Time) *mcpserver.Server {
	return mcpserver.New(mcpserver.Deps{
		Tasks: t, Facts: m, Sources: s, Agents: p, Modes: md, Activity: a,
		Health: h.Run, Location: cfg.Location, Now: now,
	})
}

// newHub returns nil when integrations are off, so that no connection reports to anyone.
func newHub(cfg config.Config, s *integrations.Store, g *integrations.Gate, box *secretbox.Box, now func() time.Time) *integrations.Hub {
	if !cfg.Integrations {
		return nil
	}
	return integrations.NewHub(s, g, box, now)
}

// newSenders is what writes from each kind of account. Only the outbox may be given it.
func newSenders(wa *whatsapp.Manager, tg *telegram.Manager, bots *telegrambot.Manager) map[sources.Kind]transport.Sender {
	senders := map[sources.Kind]transport.Sender{sources.KindWhatsApp: wa}
	if tg != nil {
		senders[sources.KindTelegram] = tg
	}
	if bots != nil {
		senders[sources.KindTelegramBot] = bots
	}
	return senders
}

// botOwners is what the bots' transport asks of the integrations.
type botOwners struct{ store *integrations.Store }

func (o botOwners) Link(ctx context.Context, sourceID int64, code string, userID int64, name string) (bool, error) {
	return o.store.LinkBotOwner(ctx, sourceID, code, userID, name)
}

func (o botOwners) Hears(ctx context.Context, sourceID int64) (bool, error) {
	return o.store.BotHearsOwner(ctx, sourceID)
}

func (o botOwners) Owner(ctx context.Context, sourceID int64) (int64, error) {
	return o.store.BotOwner(ctx, sourceID)
}

func (o botOwners) Meet(ctx context.Context, sourceID int64, c sources.Chat) (bool, error) {
	return o.store.MeetBotChat(ctx, sourceID, c)
}

// newBots reads and writes as the integrations' own bots. It returns nil when integrations are off, so that no
// bot is read. What it publishes goes to the hub alone, never to the inbox.
func newBots(lc fx.Lifecycle, base botAPI, s *sources.Store, box *secretbox.Box, store *integrations.Store,
	hub *integrations.Hub) *telegrambot.Manager {
	if hub == nil {
		return nil
	}
	m := telegrambot.NewManager(&http.Client{}, string(base), s, box, botOwners{store}, hub)
	lc.Append(fx.Hook{
		OnStart: m.Start,
		OnStop: func(context.Context) error {
			m.Stop()
			return nil
		},
	})
	return m
}

// newOutbox returns nil when integrations are off. It is built after the connections it sends through, so that
// it stops before they do.
func newOutbox(lc fx.Lifecycle, s *integrations.Store, g *integrations.Gate, hub *integrations.Hub, box *secretbox.Box,
	senders map[sources.Kind]transport.Sender, accounts *sources.Store, now func() time.Time) *integrations.Outbox {
	if hub == nil {
		return nil
	}
	o := integrations.NewOutbox(s, g, hub, box, senders, accounts, now)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	lc.Append(fx.Hook{
		// The server starts after this returns, so nothing is asked of the outbox until it has settled what an
		// earlier run left behind.
		OnStart: func(start context.Context) error {
			go func() { ended <- o.Start(ctx) }()
			select {
			case <-o.Ready():
				return nil
			case err := <-ended:
				return err
			case <-start.Done():
				cancel()
				return start.Err()
			}
		},
		OnStop: func(stop context.Context) error {
			cancel()
			select {
			case err := <-ended:
				return err
			case <-stop.Done():
				return nil
			}
		},
	})
	return o
}

// newHistoryReaders is what reads a chat back from each kind of account.
func newHistoryReaders(wa *whatsapp.Manager, tg *telegram.Manager) map[sources.Kind]transport.Historian {
	readers := map[sources.Kind]transport.Historian{sources.KindWhatsApp: wa}
	if tg != nil {
		readers[sources.KindTelegram] = tg
	}
	return readers
}

// newHistory returns nil when integrations are off.
func newHistory(s *integrations.Store, g *integrations.Gate, hub *integrations.Hub,
	readers map[sources.Kind]transport.Historian, now func() time.Time) *integrations.History {
	if hub == nil {
		return nil
	}
	return integrations.NewHistory(s, g, hub, readers, now)
}

func newGateway(s *integrations.Store, g *integrations.Gate, hub *integrations.Hub, src *sources.Store,
	wa *whatsapp.Manager, tg *telegram.Manager, bots *telegrambot.Manager, outbox *integrations.Outbox,
	history *integrations.History) *gateway.Server {
	files := map[sources.Kind]transport.Downloader{sources.KindWhatsApp: wa}
	if tg != nil {
		files[sources.KindTelegram] = tg
	}
	if bots != nil {
		files[sources.KindTelegramBot] = bots
	}
	return gateway.New(gateway.Deps{Store: s, Gate: g, Hub: hub, Sources: src, Files: files, Outbox: outbox,
		History: history})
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
	// Left nil when the feature is off, so the routes are not there at all.
	var programs http.Handler
	if d.Config.Integrations {
		programs = d.Gateway.Handler()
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

		Integrations:        d.Integrations,
		IntegrationsAPI:     programs,
		IntegrationFailures: d.IntegrationFailures,
		IntegrationCalls:    d.IntegrationCalls,
		CodeLimiter:         d.CodeLimiter,
		Outbox:              d.Outbox,
		Bots:                botAccounts(d.Bots),
	})
}

func listen(cfg config.Config) (net.Listener, error) {
	return net.Listen("tcp", cfg.Addr)
}

// tidyIntegrations runs every hour whether integrations are on or off: messages kept for programs must not stay
// after the owner turns the feature off.
func tidyIntegrations(lc fx.Lifecycle, s *integrations.Store) {
	tidy := func(ctx context.Context) {
		if err := s.Tidy(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("integrations: tidy", "err", err)
		}
	}
	// The first time before anything starts, so that nothing expired is left once the app answers.
	lc.Append(fx.StartHook(tidy))
	background(lc, func(ctx context.Context) {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				tidy(ctx)
			}
		}
	})
}

// shutdownGrace is how long answers still being sent may take before their connections are closed.
const shutdownGrace = 5 * time.Second

func runServer(lc fx.Lifecycle, sd fx.Shutdowner, ln net.Listener, handler http.Handler, hub *integrations.Hub) {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	if hub != nil {
		// A program waiting for events must not hold up the shutdown.
		srv.RegisterOnShutdown(hub.Close)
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
		OnStop: func(ctx context.Context) error {
			grace, cancel := context.WithTimeout(ctx, shutdownGrace)
			defer cancel()
			if err := srv.Shutdown(grace); !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			// A file on its way to a slow program, or anything else still being sent, must not use up the time
			// the rest has to close.
			return srv.Close()
		},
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

// newRunner is nil when Claude Code runs elsewhere. Only the server starts it.
func newRunner(cfg config.Config) (*clauderunner.Runner, error) {
	if cfg.ClaudeRunner == "" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return clauderunner.New(cfg.ClaudeRunner, home, cfg.ClaudeModel), nil
}

func startRunner(lc fx.Lifecycle, r *clauderunner.Runner) {
	if r != nil {
		lc.Append(fx.StartStopHook(r.Start, r.Stop))
	}
}

func agentTransport(r *clauderunner.Runner) http.RoundTripper {
	if r == nil {
		return http.DefaultTransport
	}
	return r.Transport()
}

func newClients(r *clauderunner.Runner) ingest.ClientFor {
	client := &http.Client{Timeout: 10 * time.Minute, Transport: agentTransport(r)}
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
	if cfg.VoiceDir != "" {
		reader.Transcriber = media.NewTinyASR(cfg.VoiceDir)
	}
	pipeline := ingest.New(conn, s, t, m, p, clients, now).WithModes(md).WithMedia(reader)
	pipeline.Archive = a
	return pipeline
}

// newWhatsApp runs only with the HTTP server so a one-off command never opens a second session for the same device.
func newWhatsApp(lc fx.Lifecycle, cfg config.Config, s *sources.Store, box *secretbox.Box, in *inbox.Store,
	hub *integrations.Hub) (*whatsapp.Manager, error) {
	m, err := whatsapp.NewManager(filepath.Join(cfg.DataDir, "whatsapp.db"), s, box, in)
	if err != nil {
		return nil, err
	}
	// A nil hub inside the interface would not compare as nil.
	if hub != nil {
		m.PublishTo(hub)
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
func newTelegram(lc fx.Lifecycle, cfg config.Config, s *sources.Store, box *secretbox.Box, in *inbox.Store,
	hub *integrations.Hub, now func() time.Time) *telegram.Manager {
	if !cfg.TelegramEnabled() {
		return nil
	}
	m := telegram.NewManager(cfg.TelegramAppID, cfg.TelegramAppHash, filepath.Join(cfg.DataDir, "telegram"), s, box, in, now)
	if hub != nil {
		m.PublishTo(hub)
		// Telegram gives a sent message its id apart from the answer to the call.
		m.ResolveTo(hub)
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

func newHealth(cfg config.Config, conn *sql.DB, s *sources.Store, p *providers.Store, checker *providers.Checker,
	out *outputs.Service, integrated *integrations.Store, codes *auth.CodeLimiter, now func() time.Time) *health.Checker {
	c := &health.Checker{
		Config: cfg, Sources: s, Providers: p, Outputs: out.List, Reach: checker.Check,
		Voice: media.NewTinyASR(cfg.VoiceDir).Ready, Areas: health.HandMadeAreas(conn), WrongCodes: codes.Wrong, Now: now,
	}
	if cfg.Integrations {
		c.Integrations = attention(integrated, cfg.Location)
	}
	return c
}

// attention tells the health report about integrations, which it knows nothing of.
func attention(s *integrations.Store, zone *time.Location) func(context.Context) ([]health.Attention, error) {
	return func(ctx context.Context) ([]health.Attention, error) {
		list, err := s.Attention(ctx, zone)
		if err != nil {
			return nil, err
		}
		out := make([]health.Attention, 0, len(list))
		for _, a := range list {
			severity := health.SeverityInfo
			if a.Warning {
				severity = health.SeverityWarning
			}
			out = append(out, health.Attention{Subject: a.Subject, Message: a.Message, Fix: a.Fix, Severity: severity})
		}
		return out, nil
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

func botAccounts(m *telegrambot.Manager) api.BotAccounts {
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
