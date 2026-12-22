package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/health"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

// syncBuffer is a log sink the server can write to while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fixtureData is a database with a work lane and a personal lane. Every text of the work lane contains WORK, every
// text of the personal lane PERSONAL, every secret SECRET and every chat ref starts with REF-.
type fixtureData struct {
	server *Server
	deps   Deps
	db     *sql.DB
	log    *syncBuffer
	clock  *testutil.Clock

	tasks    *tasks.Store
	memory   *memory.Store
	sources  *sources.Store
	agents   *providers.Store
	activity *activity.Store

	everything, work, personal auth.Token

	workAgent, personalAgent    providers.Provider
	jira, whatsapp              sources.Source
	deploy, dentist, milk, trip tasks.Task
	healthRuns                  *int
}

var owner = time.FixedZone("ART", -3*60*60)

func fixture(t *testing.T) fixtureData {
	t.Helper()
	ctx := context.Background()
	db := testutil.DB(t)
	clock := testutil.NewClock()
	box, err := secretbox.New(bytes.Repeat([]byte{7}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	f := fixtureData{
		db: db, clock: clock, log: &syncBuffer{},
		tasks: tasks.NewStore(db, clock.Now), memory: memory.NewStore(db, clock.Now), sources: sources.NewStore(db, clock.Now),
		agents: providers.NewStore(db, box, clock.Now), activity: activity.NewStore(db, clock.Now),
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	f.workAgent, err = f.agents.Create(ctx, providers.New{Name: "Work", Kind: providers.KindOpenAI, BaseURL: "http://work", Model: "m", APIKey: "sk-SECRET-work", Areas: []string{"Work"}})
	must(err)
	f.personalAgent, err = f.agents.Create(ctx, providers.New{Name: "Personal", Kind: providers.KindOpenAI, BaseURL: "http://home", Model: "m", APIKey: "sk-SECRET-personal", Areas: []string{"Home"}})
	must(err)

	f.jira, err = f.sources.Create(ctx, sources.New{Name: "WORK Jira", Kind: sources.KindJira, Enabled: true, ProviderID: &f.workAgent.ID})
	must(err)
	_, err = f.sources.Connect(ctx, f.jira.ID, "WORK-account", []byte("SECRET-jira"))
	must(err)
	must(f.sources.Fail(ctx, f.jira.ID, "WORK boom"))
	f.whatsapp, err = f.sources.Create(ctx, sources.New{Name: "PERSONAL WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &f.personalAgent.ID})
	must(err)
	_, err = f.sources.Connect(ctx, f.whatsapp.ID, "PERSONAL-account", []byte("SECRET-wa"))
	must(err)
	must(f.sources.UpsertChats(ctx, f.jira.ID, []sources.Chat{{Ref: "REF-work-1", Name: "WORK board", Kind: sources.ChatGroup}}))
	must(f.sources.UpsertChats(ctx, f.whatsapp.ID, []sources.Chat{{Ref: "REF-personal-1", Name: "PERSONAL chat", Kind: sources.ChatPerson}}))
	_, err = f.sources.SetFilter(ctx, f.whatsapp.ID, sources.FilterAllow, []string{"REF-personal-1"})
	must(err)

	sent := clock.Now().Add(-time.Hour)
	message := func(body string) []tasks.Context {
		return []tasks.Context{{Kind: tasks.ContextMessage, Author: body + " author", Body: body, SentAt: sent}}
	}
	f.deploy, err = f.tasks.Create(ctx, tasks.New{Title: "WORK deploy", Status: tasks.StatusReview, Area: "Work", SourceID: &f.jira.ID, Context: message("WORK message")})
	must(err)
	f.dentist, err = f.tasks.Create(ctx, tasks.New{Title: "PERSONAL dentist", Status: tasks.StatusTodo, Area: "Home", SourceID: &f.whatsapp.ID, Context: message("PERSONAL message")})
	must(err)
	due := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC) // midnight of December 18 for the owner
	f.milk, err = f.tasks.Create(ctx, tasks.New{Title: "PERSONAL milk", Status: tasks.StatusTodo, Area: "Home", Due: &due})
	must(err)
	f.trip, err = f.tasks.Create(ctx, tasks.New{Title: "Plan trip", Status: tasks.StatusTodo})
	must(err)
	_, err = f.tasks.AddUpdate(ctx, f.trip.ID, tasks.Update{Note: "WORK note", SourceID: &f.jira.ID, Context: message("WORK update")})
	must(err)
	_, err = f.tasks.AddUpdate(ctx, f.trip.ID, tasks.Update{Note: "PERSONAL note", SourceID: &f.whatsapp.ID, Context: message("PERSONAL update")})
	must(err)
	f.trip, err = f.tasks.Move(ctx, f.trip.ID, tasks.StatusDoing, nil)
	must(err)

	_, err = f.memory.Create(ctx, memory.New{Text: "WORK fact", Area: "Work", Status: memory.StatusConfirmed, SourceID: &f.jira.ID})
	must(err)
	_, err = f.memory.Create(ctx, memory.New{Text: "PERSONAL fact", Area: "Home", Status: memory.StatusProposed, SourceID: &f.whatsapp.ID})
	must(err)
	_, err = f.memory.Create(ctx, memory.New{Text: "Shared fact", Status: memory.StatusConfirmed})
	must(err)

	md := modes.NewStore(db, clock.Now)
	onCall, err := md.Create(ctx, modes.New{Name: "On call", Instructions: "Answer pages first."})
	must(err)
	_, err = md.SetActive(ctx, onCall.ID, true)
	must(err)
	_, err = md.Create(ctx, modes.New{Name: "WORK mode", Instructions: "WORK only.", ProviderID: &f.workAgent.ID})
	must(err)
	personalMode, err := md.Create(ctx, modes.New{Name: "PERSONAL mode", Instructions: "PERSONAL only.", ProviderID: &f.personalAgent.ID})
	must(err)
	_, err = md.SetActive(ctx, personalMode.ID, true)
	must(err)

	_, err = db.Exec(`INSERT INTO outputs (name, kind, times, days, account, credentials, created_at, updated_at)
		VALUES ('Phone', 'telegram', '["08:00"]', '[1]', '@bot', ?, 0, 0)`, []byte("SECRET-bot"))
	must(err)

	runs := 0
	f.healthRuns = &runs
	f.deps = Deps{
		Tasks: f.tasks, Facts: f.memory, Sources: f.sources, Agents: f.agents, Modes: md, Activity: f.activity,
		Health: func(context.Context) (health.Report, error) {
			runs++
			issue := health.Issue{Area: health.AreaSources, Severity: health.SeverityError, Subject: "WORK Jira",
				Message: "WORK boom", Fix: "Reconnect it.", Link: "/sources"}
			return health.Report{Issues: []health.Issue{issue}, Errors: 1, CheckedAt: clock.Now()}, nil
		},
		Location: owner,
		Now:      clock.Now,
		Log:      slog.New(slog.NewTextHandler(f.log, nil)),
	}
	f.server = New(f.deps)
	f.everything = auth.Token{ID: 1, Name: "Everything"}
	f.work = auth.Token{ID: 2, Name: "Work", ProviderID: &f.workAgent.ID}
	f.personal = auth.Token{ID: 3, Name: "Personal", ProviderID: &f.personalAgent.ID}
	return f
}

// serve answers MCP for one token, the way internal/api does after checking it.
func serve(t *testing.T, s *Server, tok auth.Token) *httptest.Server {
	t.Helper()
	h := s.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(WithToken(r.Context(), tok)))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// connect returns an SDK client connected to s as tok.
func connect(t *testing.T, s *Server, tok auth.Token) *mcp.ClientSession {
	t.Helper()
	srv := serve(t, s, tok)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// call runs a tool and returns its result as JSON text, and whether the tool reported an error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error(), true
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return text.String(), res.IsError
}

// result runs a tool that must succeed and decodes its result.
func result[T any](t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	text, failed := call(t, cs, name, args)
	if failed {
		t.Fatalf("%s failed: %s", name, text)
	}
	var out T
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return out
}

// toolNames lists the tools a client is offered.
func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}
