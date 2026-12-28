// Package health tells the owner what is missing or misconfigured: settings in the environment, and agents,
// sources and outputs set up in the app. It only reads; agents and the whisper service are asked whether they answer.
package health

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/config"
	"github.com/Gabo-div/n8n-assistant/server/internal/outputs"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

const (
	reachTimeout = 8 * time.Second
	// staleAfter is how many read intervals may pass without a read before a source is reported.
	staleAfter = 3
	minStale   = 30 * time.Minute
)

type Checker struct {
	Config    config.Config
	Sources   *sources.Store
	Providers *providers.Store
	Outputs   func(context.Context) ([]outputs.Output, error)
	// Reach makes one cheap call to an agent with its key.
	Reach func(ctx context.Context, providerID int64) (providers.CheckResult, error)
	// Ping tells whether the whisper service answers.
	Ping func(ctx context.Context, url string) error
	// Areas lists the areas the tasks and facts use.
	Areas func(ctx context.Context) ([]string, error)
	// Integrations lists what outside programs need from the owner; nil while the feature is off.
	Integrations func(ctx context.Context) ([]Attention, error)
	// WrongCodes counts the wrong authenticator codes of the last day.
	WrongCodes func() (count int, last time.Time)
	Now        func() time.Time
}

// Attention is something about an integration for the report, told by whoever knows integrations.
type Attention struct {
	Subject, Message, Fix string
	Severity              Severity
}

type report struct{ issues []Issue }

func (r *report) add(area Area, sev Severity, subject, message, fix, link string) {
	r.issues = append(r.issues, Issue{Area: area, Severity: sev, Subject: subject, Message: message, Fix: fix, Link: link})
}

func (c *Checker) Run(ctx context.Context) (Report, error) {
	srcs, err := c.Sources.List(ctx)
	if err != nil {
		return Report{}, err
	}
	agents, err := c.Providers.List(ctx)
	if err != nil {
		return Report{}, err
	}
	outs, err := c.Outputs(ctx)
	if err != nil {
		return Report{}, err
	}
	r := &report{}
	c.settings(ctx, r, srcs)
	reads := map[int64]bool{}
	for _, s := range srcs {
		if s.ProviderID != nil {
			reads[*s.ProviderID] = true
		}
	}
	c.agents(ctx, r, agents, reads)
	if err := c.areas(ctx, r, agents, reads); err != nil {
		return Report{}, err
	}
	c.sources(r, srcs, agents)
	c.outputs(r, outs)
	if err := c.integrations(ctx, r); err != nil {
		return Report{}, err
	}
	out := Report{Issues: r.issues, CheckedAt: c.Now()}
	if out.Issues == nil {
		out.Issues = []Issue{}
	}
	for _, i := range out.Issues {
		switch i.Severity {
		case SeverityError:
			out.Errors++
		case SeverityWarning:
			out.Warnings++
		}
	}
	return out, nil
}

func uses(srcs []sources.Source, kind sources.Kind) bool {
	for _, s := range srcs {
		if s.Kind == kind {
			return true
		}
	}
	return false
}

func missing(pairs ...[2]string) []string {
	var out []string
	for _, p := range pairs {
		if p[1] == "" {
			out = append(out, p[0])
		}
	}
	return out
}

func list(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (c *Checker) settings(ctx context.Context, r *report, srcs []sources.Source) {
	cfg := c.Config
	if c.WrongCodes != nil {
		if n, _ := c.WrongCodes(); n >= manyWrongCodes {
			r.add(AreaSettings, SeverityError, "Authenticator codes",
				fmt.Sprintf("%d wrong authenticator codes were entered in the last day.", n),
				"If it was not you, run `assistant owner` again: it replaces the owner account, signs out every session, and revokes every integration key and MCP token.", "")
		}
	}
	if names := missing([2]string{"GOOGLE_CLIENT_ID", cfg.GoogleClientID}, [2]string{"GOOGLE_CLIENT_SECRET", cfg.GoogleClientSecret}, [2]string{"ASSISTANT_PUBLIC_URL", cfg.PublicURL}); len(names) > 0 {
		fix := "Create an OAuth client (Web application) in Google Cloud with the redirect URI <ASSISTANT_PUBLIC_URL>/api/oauth/google/callback and set " + list(names) + "."
		if uses(srcs, sources.KindGmail) {
			r.add(AreaSettings, SeverityError, names[0], "Gmail sources cannot connect: "+list(names)+" missing.", fix, "")
		} else {
			r.add(AreaSettings, SeverityInfo, names[0], "Gmail is off: "+list(names)+" not set.", fix, "")
		}
	}
	if !cfg.TelegramEnabled() {
		fix := "Create an app at my.telegram.org → API development tools and set TELEGRAM_APP_ID and TELEGRAM_APP_HASH."
		if uses(srcs, sources.KindTelegram) {
			r.add(AreaSettings, SeverityError, "TELEGRAM_APP_ID", "Telegram sources cannot sign in: TELEGRAM_APP_ID and TELEGRAM_APP_HASH are missing.", fix, "")
		} else {
			r.add(AreaSettings, SeverityInfo, "TELEGRAM_APP_ID", "Telegram is off: TELEGRAM_APP_ID and TELEGRAM_APP_HASH are not set.", fix, "")
		}
	}
	if cfg.WhisperURL == "" {
		r.add(AreaSettings, SeverityInfo, "ASSISTANT_WHISPER_URL", "Voice notes are not transcribed.", "Start the whisper service and set ASSISTANT_WHISPER_URL, for example http://whisper:8080.", "")
	} else if err := c.Ping(ctx, cfg.WhisperURL); err != nil {
		r.add(AreaSettings, SeverityWarning, "ASSISTANT_WHISPER_URL", "The whisper service does not answer at "+cfg.WhisperURL+", so voice notes are not transcribed.", "Start it with docker compose up -d whisper and check that its model file exists.", "")
	}
	if cfg.Location == nil || cfg.Location.String() == "UTC" {
		r.add(AreaSettings, SeverityWarning, "ASSISTANT_TIMEZONE", "Fidus uses UTC: summaries, reminders and \"today\" follow UTC, not your clock.", "Set ASSISTANT_TIMEZONE to your zone, for example America/Caracas.", "")
	}
	if !cfg.SecureCookies {
		r.add(AreaSettings, SeverityWarning, "ASSISTANT_INSECURE_COOKIES", "Session cookies are sent over plain HTTP.", "Remove ASSISTANT_INSECURE_COOKIES outside local development and open Fidus over HTTPS.", "")
	}
	if u, err := url.Parse(cfg.PublicURL); cfg.PublicURL != "" && err == nil && u.Scheme == "http" && !local(u.Hostname()) {
		r.add(AreaSettings, SeverityWarning, "ASSISTANT_PUBLIC_URL", "Fidus is reached over plain HTTP at "+cfg.PublicURL+"; Google sign-in and secure cookies need HTTPS.", "Publish it with tailscale serve, which gives it HTTPS, and use that address.", "")
	}
}

func (c *Checker) integrations(ctx context.Context, r *report) error {
	if c.Integrations == nil {
		return nil
	}
	list, err := c.Integrations(ctx)
	if err != nil {
		return err
	}
	for _, a := range list {
		r.add(AreaIntegrations, a.Severity, a.Subject, a.Message, a.Fix, "/integrations")
	}
	return nil
}

// manyWrongCodes is how many in a day are no longer a slip of the owner's fingers.
const manyWrongCodes = 3

// areas reports the areas nobody's lane covers: one that open tasks or facts use but no agent that reads a source
// owns, and an agent that reads sources but owns no area.
func (c *Checker) areas(ctx context.Context, r *report, agents []providers.Provider, reads map[int64]bool) error {
	owned := map[string]bool{}
	for _, a := range agents {
		if !reads[a.ID] {
			continue
		}
		for _, area := range a.Areas {
			owned[strings.ToLower(area)] = true
		}
		if len(a.Areas) == 0 {
			r.add(AreaAgents, SeverityWarning, a.Name, "It has no areas, so what it suggests gets none and, of the tasks and facts you add by hand, it only sees those without an area.", "Edit the agent in Agents and give it the areas its sources talk about.", "/agents")
		}
	}
	if c.Areas == nil {
		return nil
	}
	used, err := c.Areas(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, area := range used {
		key := strings.ToLower(strings.TrimSpace(area))
		if key == "" || owned[key] || seen[key] {
			continue
		}
		seen[key] = true
		r.add(AreaAgents, SeverityWarning, area, "No agent owns this area, so no agent sees the tasks and facts you added by hand in it.", "Add it to an agent in Agents, or move those items to another area.", "/agents")
	}
	return nil
}

// HandMadeAreas lists the areas of the open tasks and the facts the owner added by hand, the ones a lane is chosen
// for by area.
func HandMadeAreas(db *sql.DB) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		rows, err := db.QueryContext(ctx, `
			SELECT area FROM tasks WHERE source_id IS NULL AND agent_id IS NULL AND area != '' AND status != 'done'
			UNION SELECT area FROM memory_facts WHERE source_id IS NULL AND agent_id IS NULL AND area != ''`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var area string
			if err := rows.Scan(&area); err != nil {
				return nil, err
			}
			out = append(out, area)
		}
		return out, rows.Err()
	}
}

func local(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (c *Checker) agents(ctx context.Context, r *report, agents []providers.Provider, reads map[int64]bool) {
	if len(agents) == 0 {
		r.add(AreaAgents, SeverityError, "Agents", "There is no agent, so no source can be read.", "Add an agent: an OpenAI-compatible API such as OpenRouter, or the claude service.", "/agents")
		return
	}
	results := make([]providers.CheckResult, len(agents))
	failed := make([]error, len(agents))
	var wg sync.WaitGroup
	for i, a := range agents {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, reachTimeout)
			defer cancel()
			results[i], failed[i] = c.Reach(ctx, a.ID)
		})
	}
	wg.Wait()
	for i, a := range agents {
		res := results[i]
		switch {
		case failed[i] != nil:
			r.add(AreaAgents, SeverityError, a.Name, "Could not check it: "+failed[i].Error()+".", "Open it in Agents and test the connection.", "/agents")
		case res.Error != "":
			r.add(AreaAgents, SeverityError, a.Name, "It is unreachable at "+a.BaseURL+" ("+res.Error+").", reachFix(a), "/agents")
		case res.Status == http.StatusUnauthorized || res.Status == http.StatusForbidden:
			msg := "It rejected the API key."
			if !a.HasAPIKey {
				msg = "It has no API key and the service asks for one."
			}
			r.add(AreaAgents, SeverityError, a.Name, msg, "Edit the agent and paste a valid key.", "/agents")
		case a.Kind == providers.KindClaudeCode && res.Status == http.StatusServiceUnavailable:
			msg := "Claude Code did not accept its token."
			if !a.HasAPIKey {
				msg = "It has no Claude Code token."
			}
			r.add(AreaAgents, SeverityError, a.Name, msg, "Run claude setup-token on a computer signed in to your Claude account and paste the token in the agent.", "/agents")
		case a.LastErrorAt != nil:
			r.add(AreaAgents, SeverityError, a.Name, failure(a), failureFix(a.LastErrorStatus), "/agents")
		case !res.OK:
			r.add(AreaAgents, SeverityWarning, a.Name, fmt.Sprintf("It answered %d when tested.", res.Status), "Check its address and model in Agents.", "/agents")
		}
		if !reads[a.ID] {
			r.add(AreaAgents, SeverityInfo, a.Name, "No source uses this agent.", "Route a source to it in Sources or Flow, or delete it.", "/agents")
		}
	}
}

func failure(a providers.Provider) string {
	if a.LastErrorStatus == 0 {
		return "Its last answer could not be used: " + a.LastError + "."
	}
	msg := fmt.Sprintf("Its provider refused the last request (%d)", a.LastErrorStatus)
	if a.LastError == "" {
		return msg + "."
	}
	return msg + ": " + strings.TrimSuffix(a.LastError, ".") + "."
}

func failureFix(status int) string {
	const after = " Its sources catch up on their own once it answers."
	switch status {
	case http.StatusPaymentRequired:
		return "Add credits with the provider, or raise the key's credit limit." + after
	case http.StatusUnauthorized, http.StatusForbidden:
		return "Edit the agent and paste a valid key." + after
	case http.StatusTooManyRequests:
		return "The provider is limiting it; wait, or raise the key's rate limit with the provider." + after
	}
	return "Open it in Agents and test the connection." + after
}

func reachFix(a providers.Provider) string {
	if a.Kind == providers.KindClaudeCode {
		return "Start the claude service (docker compose up -d claude). In development it is not reachable from outside compose."
	}
	return "Check the agent's address and your connection."
}

func (c *Checker) sources(r *report, srcs []sources.Source, agents []providers.Provider) {
	failing := map[int64]string{}
	for _, a := range agents {
		if a.LastErrorAt != nil {
			failing[a.ID] = a.Name
		}
	}
	if len(srcs) == 0 {
		r.add(AreaSources, SeverityWarning, "Sources", "There is nothing to read yet.", "Add Gmail, WhatsApp or Telegram in Sources.", "/sources")
		return
	}
	for _, s := range srcs {
		switch {
		case s.ProviderID == nil:
			r.add(AreaSources, SeverityWarning, s.Name, "It has no agent, so it is never read.", "Choose an agent for it in Sources.", "/sources")
		case s.Enabled && failing[*s.ProviderID] != "":
			r.add(AreaSources, SeverityWarning, s.Name, "It is waiting for its agent, "+failing[*s.ProviderID]+", which is failing.", "Fix the agent first; what this source read is not lost.", "/agents")
		case s.Status == sources.StatusError:
			r.add(AreaSources, SeverityError, s.Name, "It stopped working: "+s.LastError, "Reconnect it in Sources.", "/sources")
		case s.Status == sources.StatusDisconnected && s.Enabled:
			r.add(AreaSources, SeverityError, s.Name, "It is on but not connected.", "Connect it in Sources.", "/sources")
		case !s.Enabled:
			r.add(AreaSources, SeverityInfo, s.Name, "It is turned off.", "Turn it on in Sources when you want it read.", "/sources")
		case s.FilterMode == sources.FilterAllow && s.SelectedChats == 0:
			r.add(AreaSources, SeverityWarning, s.Name, "It only reads chosen chats, and none is chosen.", "Choose its chats in Sources, or let it read every chat.", "/sources")
		case c.stale(s):
			r.add(AreaSources, SeverityWarning, s.Name, "It has not been read since "+s.LastReadAt.In(c.location()).Format("Jan 2 15:04")+".", "Read it now from Sources and check the server log if it fails.", "/sources")
		}
	}
}

func (c *Checker) location() *time.Location {
	if c.Config.Location == nil {
		return time.UTC
	}
	return c.Config.Location
}

func (c *Checker) stale(s sources.Source) bool {
	if s.LastReadAt == nil {
		return false
	}
	every := c.Config.SyncInterval
	if s.SyncMinutes != nil {
		every = time.Duration(*s.SyncMinutes) * time.Minute
	}
	return c.Now().Sub(*s.LastReadAt) > max(staleAfter*every, minStale)
}

func (c *Checker) outputs(r *report, outs []outputs.Output) {
	if len(outs) == 0 {
		r.add(AreaOutputs, SeverityInfo, "Outputs", "No summary, reminder or proposal reaches your phone.", "Add your Telegram bot in Outputs.", "/outputs")
		return
	}
	for _, o := range outs {
		switch {
		case o.Status == outputs.StatusPending:
			r.add(AreaOutputs, SeverityWarning, o.Name, "It waits for you to press Start in the bot chat.", "Open it in Outputs and use Link.", "/outputs")
		case o.Status == outputs.StatusError:
			r.add(AreaOutputs, SeverityError, o.Name, "The last send failed: "+o.LastError, "Check that the bot still exists and that you did not block it, then send it again from Outputs.", "/outputs")
		case !o.Enabled:
			r.add(AreaOutputs, SeverityInfo, o.Name, "It is paused.", "Turn it on in Outputs.", "/outputs")
		}
	}
}

// PingHTTP reports whether anything answers at url.
func PingHTTP(client *http.Client) func(ctx context.Context, url string) error {
	return func(ctx context.Context, url string) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(url, "/")+"/", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
}
