package health

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/config"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type world struct {
	c         *Checker
	sources   *sources.Store
	providers *providers.Store
	outputs   []outputs.Output
	clock     *testutil.Clock
	reach     map[int64]providers.CheckResult
	whisper   error
}

func setup(t *testing.T, cfg config.Config) *world {
	t.Helper()
	conn := testutil.DB(t)
	clock := testutil.NewClock()
	box, _ := secretbox.New(bytes.Repeat([]byte{4}, secretbox.KeySize))
	w := &world{
		sources:   sources.NewStore(conn, clock.Now),
		providers: providers.NewStore(conn, box, clock.Now),
		clock:     clock,
		reach:     map[int64]providers.CheckResult{},
	}
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	if cfg.SyncInterval == 0 {
		cfg.SyncInterval = 10 * time.Minute
	}
	w.c = &Checker{
		Config: cfg, Sources: w.sources, Providers: w.providers, Now: clock.Now,
		Outputs: func(context.Context) ([]outputs.Output, error) { return w.outputs, nil },
		Reach: func(_ context.Context, id int64) (providers.CheckResult, error) {
			if r, ok := w.reach[id]; ok {
				return r, nil
			}
			return providers.CheckResult{OK: true, Status: 200}, nil
		},
		Ping: func(context.Context, string) error { return w.whisper },
	}
	return w
}

var ready = config.Config{
	SecureCookies: true, PublicURL: "https://fidus.example", GoogleClientID: "id", GoogleClientSecret: "secret",
	TelegramAppID: 1, TelegramAppHash: "hash", WhisperURL: "http://whisper:8080", Location: time.FixedZone("Caracas", -4*3600),
}

func find(r Report, area Area, subject string) *Issue {
	for i := range r.Issues {
		if r.Issues[i].Area == area && r.Issues[i].Subject == subject {
			return &r.Issues[i]
		}
	}
	return nil
}

func run(t *testing.T, w *world) Report {
	t.Helper()
	r, err := w.c.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnEmptyFidusSaysWhatToSetUpFirst(t *testing.T) {
	w := setup(t, ready)
	r := run(t, w)
	if i := find(r, AreaAgents, "Agents"); i == nil || i.Severity != SeverityError || i.Link != "/agents" {
		t.Fatalf("no agents: %+v", r.Issues)
	}
	if i := find(r, AreaSources, "Sources"); i == nil || i.Severity != SeverityWarning {
		t.Fatalf("no sources: %+v", r.Issues)
	}
	if i := find(r, AreaOutputs, "Outputs"); i == nil || i.Severity != SeverityInfo {
		t.Fatalf("no outputs: %+v", r.Issues)
	}
	if r.Errors != 1 || r.Warnings != 1 {
		t.Fatalf("counts %d %d", r.Errors, r.Warnings)
	}
}

func TestMissingSettingsMatterOnlyWhenSomethingNeedsThem(t *testing.T) {
	w := setup(t, config.Config{SecureCookies: true})
	r := run(t, w)
	if i := find(r, AreaSettings, "GOOGLE_CLIENT_ID"); i == nil || i.Severity != SeverityInfo {
		t.Fatalf("google off without gmail sources is only information: %+v", r.Issues)
	}
	if i := find(r, AreaSettings, "ASSISTANT_WHISPER_URL"); i == nil || i.Severity != SeverityInfo {
		t.Fatalf("whisper: %+v", r.Issues)
	}
	if i := find(r, AreaSettings, "ASSISTANT_TIMEZONE"); i == nil || i.Severity != SeverityWarning {
		t.Fatalf("utc: %+v", r.Issues)
	}

	ctx := context.Background()
	w.sources.Create(ctx, sources.New{Name: "Work mail", Kind: sources.KindGmail})
	w.sources.Create(ctx, sources.New{Name: "Telegram", Kind: sources.KindTelegram})
	r = run(t, w)
	for _, name := range []string{"GOOGLE_CLIENT_ID", "TELEGRAM_APP_ID"} {
		i := find(r, AreaSettings, name)
		if i == nil || i.Severity != SeverityError || i.Fix == "" {
			t.Fatalf("%s with a source that needs it: %+v", name, r.Issues)
		}
	}
}

func TestSettingsThatAreSetAreQuiet(t *testing.T) {
	w := setup(t, ready)
	for _, i := range run(t, w).Issues {
		if i.Area == AreaSettings {
			t.Fatalf("unexpected %+v", i)
		}
	}
	w.whisper = errors.New("connection refused")
	if i := find(run(t, w), AreaSettings, "ASSISTANT_WHISPER_URL"); i == nil || i.Severity != SeverityWarning {
		t.Fatal("an unreachable whisper service is reported")
	}
}

func TestInsecureCookiesAndAPlainHTTPAddressAreWarned(t *testing.T) {
	cfg := ready
	cfg.SecureCookies = false
	cfg.PublicURL = "http://192.168.1.5:8090"
	r := run(t, setup(t, cfg))
	if i := find(r, AreaSettings, "ASSISTANT_INSECURE_COOKIES"); i == nil || i.Severity != SeverityWarning {
		t.Fatalf("cookies: %+v", r.Issues)
	}
	if i := find(r, AreaSettings, "ASSISTANT_PUBLIC_URL"); i == nil || i.Severity != SeverityWarning {
		t.Fatalf("http: %+v", r.Issues)
	}
}

func TestAgentsAreReachedAndTheirKeysChecked(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	open, _ := w.providers.Create(ctx, providers.New{Name: "OpenRouter", Kind: providers.KindOpenAI, BaseURL: "https://openrouter.ai/api/v1", Model: "m"})
	down, _ := w.providers.Create(ctx, providers.New{Name: "Claude", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	w.reach[down.ID] = providers.CheckResult{Error: "unreachable"}
	w.reach[open.ID] = providers.CheckResult{Status: 401}
	r := run(t, w)
	if i := find(r, AreaAgents, "OpenRouter"); i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "key") {
		t.Fatalf("openrouter without key: %+v", r.Issues)
	}
	if i := find(r, AreaAgents, "Claude"); i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "unreachable") {
		t.Fatalf("claude down: %+v", r.Issues)
	}
}

func TestAnUnusedAgentIsMentioned(t *testing.T) {
	w := setup(t, ready)
	w.providers.Create(context.Background(), providers.New{Name: "Spare", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	if i := find(run(t, w), AreaAgents, "Spare"); i == nil || i.Severity != SeverityInfo {
		t.Fatal("an agent no source uses is mentioned")
	}
}

func TestSourceProblems(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	agent, _ := w.providers.Create(ctx, providers.New{Name: "Claude", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	w.sources.Create(ctx, sources.New{Name: "Unlinked", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &agent.ID})
	broken, _ := w.sources.Create(ctx, sources.New{Name: "Broken", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &agent.ID})
	w.sources.Connect(ctx, broken.ID, "+1", []byte("x"))
	w.sources.Fail(ctx, broken.ID, "logged out from the phone")
	w.sources.Create(ctx, sources.New{Name: "Orphan", Kind: sources.KindWhatsApp})
	picky, _ := w.sources.Create(ctx, sources.New{Name: "Picky", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &agent.ID})
	w.sources.Connect(ctx, picky.ID, "+2", []byte("x"))
	w.sources.MarkRead(ctx, picky.ID, w.clock.Now())
	w.sources.SetFilter(ctx, picky.ID, sources.FilterAllow, nil)
	stale, _ := w.sources.Create(ctx, sources.New{Name: "Stale", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &agent.ID})
	w.sources.Connect(ctx, stale.ID, "+3", []byte("x"))
	w.sources.MarkRead(ctx, stale.ID, w.clock.Now())
	w.clock.Advance(2 * time.Hour)
	w.sources.MarkRead(ctx, picky.ID, w.clock.Now())

	r := run(t, w)
	checks := map[string]Severity{"Unlinked": SeverityError, "Broken": SeverityError, "Orphan": SeverityWarning, "Picky": SeverityWarning, "Stale": SeverityWarning}
	for name, sev := range checks {
		i := find(r, AreaSources, name)
		if i == nil || i.Severity != sev || i.Link != "/sources" {
			t.Fatalf("%s: %+v", name, r.Issues)
		}
	}
	if i := find(r, AreaSources, "Broken"); !strings.Contains(i.Message, "logged out from the phone") {
		t.Fatalf("the source's own error is shown: %+v", i)
	}
}

func TestOutputProblems(t *testing.T) {
	w := setup(t, ready)
	w.outputs = []outputs.Output{
		{Name: "Phone", Enabled: false, Status: outputs.StatusPending},
		{Name: "Laptop", Enabled: true, Status: outputs.StatusError, LastError: "bot was blocked"},
		{Name: "Paused", Enabled: false, Status: outputs.StatusConnected},
		{Name: "Fine", Enabled: true, Status: outputs.StatusConnected},
	}
	r := run(t, w)
	if i := find(r, AreaOutputs, "Phone"); i == nil || i.Severity != SeverityWarning || !strings.Contains(i.Message, "Start") {
		t.Fatalf("pending: %+v", r.Issues)
	}
	if i := find(r, AreaOutputs, "Laptop"); i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "bot was blocked") {
		t.Fatalf("error: %+v", r.Issues)
	}
	if i := find(r, AreaOutputs, "Paused"); i == nil || i.Severity != SeverityInfo {
		t.Fatalf("paused: %+v", r.Issues)
	}
	if find(r, AreaOutputs, "Fine") != nil || find(r, AreaOutputs, "Outputs") != nil {
		t.Fatalf("a working output is quiet: %+v", r.Issues)
	}
}

func TestAClaudeAgentThatIsNotSignedInAsksForItsToken(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	none, _ := w.providers.Create(ctx, providers.New{Name: "Tokenless", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku"})
	bad, _ := w.providers.Create(ctx, providers.New{Name: "Expired", Kind: providers.KindClaudeCode, BaseURL: "http://claude:8080", Model: "haiku", APIKey: "sk-ant-oat-old"})
	w.reach[none.ID] = providers.CheckResult{Status: 503}
	w.reach[bad.ID] = providers.CheckResult{Status: 503}
	r := run(t, w)
	if i := find(r, AreaAgents, "Tokenless"); i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "no Claude Code token") || !strings.Contains(i.Fix, "claude setup-token") {
		t.Fatalf("without a token: %+v", r.Issues)
	}
	if i := find(r, AreaAgents, "Expired"); i == nil || i.Severity != SeverityError || !strings.Contains(i.Message, "did not accept its token") {
		t.Fatalf("with a rejected token: %+v", r.Issues)
	}
}

func TestAreasNoAgentOwnsAreReported(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	personal, _ := w.providers.Create(ctx, providers.New{Name: "DeepSeek", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"Personal"}})
	bare, _ := w.providers.Create(ctx, providers.New{Name: "Bare", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m"})
	w.sources.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &personal.ID})
	w.sources.Create(ctx, sources.New{Name: "Mail", Kind: sources.KindGmail, Enabled: true, ProviderID: &bare.ID})
	w.c.Areas = func(context.Context) ([]string, error) { return []string{"Personal", "Dolita", ""}, nil }
	r := run(t, w)
	if i := find(r, AreaAgents, "Dolita"); i == nil || i.Severity != SeverityWarning || !strings.Contains(i.Message, "No agent") || i.Link != "/agents" {
		t.Fatalf("unowned area: %+v", r.Issues)
	}
	if find(r, AreaAgents, "Personal") != nil || find(r, AreaAgents, "") != nil {
		t.Fatalf("owned or empty areas are quiet: %+v", r.Issues)
	}
	if i := find(r, AreaAgents, "Bare"); i == nil || !strings.Contains(i.Message, "no areas") {
		t.Fatalf("agent without areas: %+v", r.Issues)
	}
}

func TestOnlyOpenHandMadeItemsAndAgentsThatReadCountForAreas(t *testing.T) {
	w := setup(t, ready)
	ctx := context.Background()
	reader, _ := w.providers.Create(ctx, providers.New{Name: "Reader", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"Personal"}})
	w.providers.Create(ctx, providers.New{Name: "Idle", Kind: providers.KindOpenAI, BaseURL: "https://x/v1", Model: "m", Areas: []string{"Dolita"}})
	w.sources.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp, Enabled: true, ProviderID: &reader.ID})
	w.c.Areas = func(context.Context) ([]string, error) { return []string{"Personal", "Dolita"}, nil }
	r := run(t, w)
	if i := find(r, AreaAgents, "Dolita"); i == nil || !strings.Contains(i.Message, "No agent") {
		t.Fatalf("an area only an agent without sources owns: %+v", r.Issues)
	}

	conn := testutil.DB(t)
	for _, q := range []string{
		`INSERT INTO tasks (title, status, area, position, created_at, updated_at) VALUES ('old', 'done', 'Archive', 1, 0, 0), ('new', 'todo', 'Courses', 2, 0, 0)`,
		`INSERT INTO memory_facts (text, area, status, created_at, updated_at) VALUES ('fact', 'Health', 'confirmed', 0, 0)`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := HandMadeAreas(conn)(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if strings.Join(got, ",") != "Courses,Health" {
		t.Fatalf("areas %v", got)
	}
}

func TestItemsOfADeletedSourceAreNotHandMade(t *testing.T) {
	conn := testutil.DB(t)
	if _, err := conn.Exec(`INSERT INTO tasks (title, status, area, position, created_at, updated_at, agent_id) VALUES ('t', 'todo', 'Orphan', 1, 0, 0, 3)`); err != nil {
		t.Fatal(err)
	}
	got, err := HandMadeAreas(conn)(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("areas %v err %v", got, err)
	}
}

func TestIntegrationsAndWrongCodes(t *testing.T) {
	w := setup(t, ready)
	if r := run(t, w); len(r.Issues) == 0 || find(r, AreaIntegrations, "Helper") != nil ||
		find(r, AreaSettings, "Authenticator codes") != nil {
		t.Fatalf("without integrations: %+v", r.Issues)
	}
	before := run(t, w)

	wrong := 2
	w.c.WrongCodes = func() (int, time.Time) { return wrong, w.clock.Now() }
	w.c.Integrations = func(context.Context) ([]Attention, error) {
		return []Attention{
			{Subject: "Helper", Message: "It is paused.", Fix: "Resume it.", Severity: SeverityWarning},
			{Subject: "Other", Message: "You paused it.", Fix: "Resume it.", Severity: SeverityInfo},
		}, nil
	}
	r := run(t, w)
	if i := find(r, AreaIntegrations, "Helper"); i == nil || *i != (Issue{Area: AreaIntegrations, Severity: SeverityWarning,
		Subject: "Helper", Message: "It is paused.", Fix: "Resume it.", Link: "/integrations"}) {
		t.Errorf("warning: %+v", i)
	}
	if i := find(r, AreaIntegrations, "Other"); i == nil || i.Severity != SeverityInfo {
		t.Errorf("info: %+v", i)
	}
	if r.Warnings != before.Warnings+1 || r.Errors != before.Errors || find(r, AreaSettings, "Authenticator codes") != nil {
		t.Errorf("two wrong codes: %+v", r)
	}

	wrong = 3
	r = run(t, w)
	if i := find(r, AreaSettings, "Authenticator codes"); i == nil || i.Severity != SeverityError || r.Errors != before.Errors+1 ||
		i.Message != "3 wrong authenticator codes were entered in the last day." ||
		i.Fix != "If it was not you, run `assistant owner` again: it replaces the owner account, signs out every session, and revokes every integration key and MCP token." {
		t.Errorf("three wrong codes: %+v", i)
	}
}
