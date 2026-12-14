// Package bitbucket reads pull request activity from a Bitbucket Cloud workspace with an Atlassian API token.
// It only sends GET requests.
package bitbucket

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const API = "https://api.bitbucket.org/2.0"

// Scopes are the API token scopes the connector needs, all read-only.
var Scopes = []string{"read:user:bitbucket", "read:repository:bitbucket", "read:pullrequest:bitbucket"}

const (
	maxMessages = 100
	// The API allows 1,000 requests an hour per account, so one poll reads at most maxRepos repositories and the
	// activity of maxPullRequests pull requests, a few pages each.
	maxRepos         = 20
	maxPullRequests  = 30
	maxActivityPages = 4
	pageLen          = 50
	maxBody          = 4000
	maxResponse      = 8 << 20
	lookback         = 24 * time.Hour
	// Reviews are listed per repository. A repository's updated_on is documented only as its last update, not as
	// moving with pull request comments or approvals, so repositories without a push since the cursor are checked
	// together every sweepEvery, from where the last such check left off.
	sweepEvery   = 15 * time.Minute
	maxChatPages = 3
	repoPageLen  = 100
)

var errNotFound = errors.New("bitbucket: not found")

type Connector struct {
	HTTP *http.Client
	Base string
	Now  func() time.Time

	mu     sync.Mutex
	sweeps map[int64]sweep
}

// sweep is where the last check of every recent repository's reviews left off for a source. It lives in memory:
// after a restart the first poll checks them all from its own cursor.
type sweep struct {
	at, from time.Time
}

// sweepFrom reports whether this poll checks reviews in every recent repository, and from when.
func (c *Connector) sweepFrom(id int64, since, now time.Time) (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, ok := c.sweeps[id]
	if !ok {
		return since, true
	}
	if now.Sub(last.at) < sweepEvery {
		return time.Time{}, false
	}
	if last.from.After(since) {
		return since, true
	}
	return last.from, true
}

func (c *Connector) swept(id int64, s sweep) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sweeps == nil {
		c.sweeps = map[int64]sweep{}
	}
	c.sweeps[id] = s
}

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Lister    = (*Connector)(nil)
)

func New(client *http.Client, now func() time.Time) *Connector {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &Connector{HTTP: client, Now: now}
}

func (c *Connector) base() string {
	if c.Base == "" {
		return API
	}
	return strings.TrimRight(c.Base, "/")
}

func (c *Connector) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

type login struct {
	email, token, workspace string
}

func readFields(f connect.Fields) (login, error) {
	l := login{email: strings.TrimSpace(f["email"]), token: strings.TrimSpace(f["token"]), workspace: strings.TrimSpace(f["workspace"])}
	for _, field := range []struct{ name, value string }{{"email", l.email}, {"token", l.token}, {"workspace", l.workspace}} {
		if field.value == "" {
			return login{}, connect.Refused("Fill in the " + field.name + " field.")
		}
	}
	return l, nil
}

var scopeName = regexp.MustCompile(`^[a-z:_]+$`)

// refusal explains a 401 or 403 without echoing anything the owner pasted.
func refusal(status int, body []byte) error {
	if status == http.StatusUnauthorized {
		return connect.Refused("Bitbucket did not accept the email and API token. Check the email of your Atlassian account, and create a new token if this one expired or was deleted.")
	}
	var e struct {
		Error struct {
			Detail json.RawMessage `json:"detail"`
		} `json:"error"`
	}
	var detail struct {
		Required []string `json:"required"`
	}
	if json.Unmarshal(body, &e) == nil && json.Unmarshal(e.Error.Detail, &detail) == nil {
		var missing []string
		for _, s := range detail.Required {
			if scopeName.MatchString(s) {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			return connect.Refused("The API token is missing the scope " + strings.Join(missing, ", ") + ". Create a new token with the scopes " + strings.Join(Scopes, ", ") + ".")
		}
	}
	return connect.Refused("Bitbucket refused the API token access. Make sure it has the scopes " + strings.Join(Scopes, ", ") + " and that your account belongs to the workspace.")
}

func (c *Connector) get(ctx context.Context, l login, rawURL string, out any) error {
	// Pagination links come from the response; credentials only ever go to the API itself.
	if !strings.HasPrefix(rawURL, c.base()+"/") {
		return errors.New("bitbucket: refusing to follow a link outside the API")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(l.email, l.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return refusal(resp.StatusCode, body)
	case resp.StatusCode == http.StatusNotFound:
		return errNotFound
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("bitbucket answered %d", resp.StatusCode)
	case len(body) > maxResponse:
		return errors.New("bitbucket: response too large")
	}
	return json.Unmarshal(body, out)
}

func (c *Connector) endpoint(q url.Values, parts ...string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = url.PathEscape(p)
	}
	u := c.base() + "/" + strings.Join(escaped, "/")
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// stamp keeps the API's own text of a time, so IDs built from it stay the same across polls.
type stamp struct {
	time.Time
	raw string
}

func (s *stamp) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if err := json.Unmarshal(b, &s.raw); err != nil {
		return err
	}
	t, err := time.Parse(time.RFC3339Nano, s.raw)
	if err != nil {
		return err
	}
	s.Time = t.UTC()
	return nil
}

type account struct {
	UUID        string `json:"uuid"`
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
}

func (a account) name() string {
	return cmp.Or(a.DisplayName, a.Nickname, "Someone")
}

type link struct {
	Href string `json:"href"`
}

type page[T any] struct {
	Values []T    `json:"values"`
	Next   string `json:"next"`
}

func (c *Connector) user(ctx context.Context, l login) (account, error) {
	var me account
	if err := c.get(ctx, l, c.endpoint(nil, "user"), &me); err != nil {
		return account{}, err
	}
	if me.UUID == "" {
		return account{}, errors.New("bitbucket: the current user has no id")
	}
	return me, nil
}

// Verify reads the account and checks that the token can list the workspace's repositories and pull requests.
func (c *Connector) Verify(ctx context.Context, fields connect.Fields) (connect.Account, error) {
	l, err := readFields(fields)
	if err != nil {
		return connect.Account{}, err
	}
	me, err := c.user(ctx, l)
	if err != nil {
		return connect.Account{}, err
	}
	one := url.Values{"pagelen": {"1"}}
	for _, u := range []string{
		c.endpoint(one, "workspaces", l.workspace, "pullrequests", me.UUID),
		c.endpoint(one, "repositories", l.workspace),
	} {
		var p page[json.RawMessage]
		if err := c.get(ctx, l, u, &p); err != nil {
			if errors.Is(err, errNotFound) {
				return connect.Account{}, unknownWorkspace(l.workspace)
			}
			return connect.Account{}, err
		}
	}
	return connect.Account{ID: me.UUID, Name: me.name() + " (" + l.workspace + ")", Scope: l.workspace}, nil
}

func unknownWorkspace(workspace string) error {
	return connect.Refused(fmt.Sprintf("Bitbucket has no workspace %q that this account can open. Use the workspace ID from its URL: bitbucket.org/<workspace>.", workspace))
}

// Chats lists the workspace's repositories, most recently updated first, named as Poll names their messages.
func (c *Connector) Chats(ctx context.Context, fields connect.Fields) ([]sources.Chat, error) {
	l, err := readFields(fields)
	if err != nil {
		return nil, err
	}
	u := c.endpoint(url.Values{"sort": {"-updated_on"}, "pagelen": {strconv.Itoa(repoPageLen)}}, "repositories", l.workspace)
	seen := map[string]bool{}
	var out []sources.Chat
	for i := 0; i < maxChatPages && u != ""; i++ {
		var p page[struct {
			FullName  string `json:"full_name"`
			UpdatedOn stamp  `json:"updated_on"`
		}]
		if err := c.get(ctx, l, u, &p); err != nil {
			if errors.Is(err, errNotFound) {
				return nil, unknownWorkspace(l.workspace)
			}
			return nil, err
		}
		for _, r := range p.Values {
			if r.FullName == "" || seen[r.FullName] {
				continue
			}
			seen[r.FullName] = true
			chat := sources.Chat{Ref: r.FullName, Name: r.FullName, Kind: sources.ChatGroup}
			if !r.UpdatedOn.IsZero() {
				t := r.UpdatedOn.Time
				chat.LastMessageAt = &t
			}
			out = append(out, chat)
		}
		u = p.Next
	}
	return out, nil
}

type pullRequest struct {
	ID          int     `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Author      account `json:"author"`
	CreatedOn   stamp   `json:"created_on"`
	UpdatedOn   stamp   `json:"updated_on"`
	Source      struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
	} `json:"source"`
	Destination struct {
		Branch struct {
			Name string `json:"name"`
		} `json:"branch"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	} `json:"destination"`
	Links struct {
		HTML link `json:"html"`
	} `json:"links"`
	// floor is the time after which the pull request's activity is read.
	floor time.Time
}

func (p pullRequest) repo() string { return p.Destination.Repository.FullName }

func (p pullRequest) key() string { return p.repo() + "#" + strconv.Itoa(p.ID) }

// listed is a set of pull requests read oldest-updated first. When the listing stopped early, bound is the
// update time from which pull requests were left unread; the cursor must stay below it so they are listed again.
type listed struct {
	prs   []pullRequest
	bound time.Time
}

func (ls *listed) lower(t time.Time) {
	if ls.bound.IsZero() || t.Before(ls.bound) {
		ls.bound = t
	}
}

func (c *Connector) listPullRequests(ctx context.Context, l login, u string, pages int, floor time.Time) (listed, error) {
	var out listed
	defer func() {
		for i := range out.prs {
			out.prs[i].floor = floor
		}
	}()
	for i := 0; u != ""; i++ {
		if i == pages {
			if n := len(out.prs); n > 0 {
				out.lower(out.prs[n-1].UpdatedOn.Time)
			}
			break
		}
		var p page[pullRequest]
		if err := c.get(ctx, l, u, &p); err != nil {
			return listed{}, err
		}
		out.prs = append(out.prs, p.Values...)
		u = p.Next
		if len(out.prs) > maxPullRequests {
			if u != "" {
				out.lower(out.prs[len(out.prs)-1].UpdatedOn.Time)
			}
			break
		}
	}
	return out, nil
}

func quoted(s string) string {
	return `"` + strings.NewReplacer(`"`, "", `\`, "").Replace(s) + `"`
}

// pullRequests lists the pull requests the owner wrote anywhere in the workspace updated after since, and those
// they review. Reviews are read in the repositories pushed after since; when sweeping, in all of the maxRepos most
// recently pushed repositories, updated after from. Reviews in quieter repositories wait until they are among them.
func (c *Connector) pullRequests(ctx context.Context, l login, me string, since, from time.Time, sweeping bool) (listed, error) {
	after := func(t time.Time) string { return "updated_on > " + t.UTC().Format(time.RFC3339Nano) }
	query := func(q string) url.Values {
		return url.Values{"q": {q}, "state": {"OPEN", "MERGED", "DECLINED"}, "sort": {"updated_on"}, "pagelen": {strconv.Itoa(pageLen)}}
	}
	all, err := c.listPullRequests(ctx, l, c.endpoint(query(after(since)), "workspaces", l.workspace, "pullrequests", me), 2, since)
	if err != nil {
		return listed{}, err
	}
	var repos page[struct {
		FullName  string `json:"full_name"`
		UpdatedOn stamp  `json:"updated_on"`
	}]
	q := url.Values{"sort": {"-updated_on"}, "pagelen": {strconv.Itoa(maxRepos)}}
	if err := c.get(ctx, l, c.endpoint(q, "repositories", l.workspace), &repos); err != nil {
		return listed{}, err
	}
	floor := since
	if sweeping {
		floor = from
	}
	for _, r := range repos.Values {
		if !sweeping && !r.UpdatedOn.IsZero() && !r.UpdatedOn.After(since) {
			break
		}
		owner, slug, ok := strings.Cut(r.FullName, "/")
		if !ok {
			continue
		}
		u := c.endpoint(query("reviewers.uuid="+quoted(me)+" AND "+after(floor)), "repositories", owner, slug, "pullrequests")
		reviewed, err := c.listPullRequests(ctx, l, u, 1, floor)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return listed{}, err
		}
		all.prs = append(all.prs, reviewed.prs...)
		if !reviewed.bound.IsZero() {
			all.lower(reviewed.bound)
		}
	}
	// A pull request listed twice keeps the earlier floor, so neither listing's events are skipped.
	first := map[string]int{}
	unique := all.prs[:0]
	for _, p := range all.prs {
		if p.repo() == "" {
			continue
		}
		if j, ok := first[p.key()]; ok {
			if p.floor.Before(unique[j].floor) {
				unique[j].floor = p.floor
			}
			continue
		}
		first[p.key()] = len(unique)
		unique = append(unique, p)
	}
	all.prs = unique
	slices.SortStableFunc(all.prs, func(a, b pullRequest) int { return a.UpdatedOn.Compare(b.UpdatedOn.Time) })
	if len(all.prs) > maxPullRequests {
		all.lower(all.prs[maxPullRequests].UpdatedOn.Time)
		all.prs = all.prs[:maxPullRequests]
	}
	return all, nil
}

type actor struct {
	Date stamp   `json:"date"`
	User account `json:"user"`
}

type activity struct {
	Comment *struct {
		ID        int64   `json:"id"`
		User      account `json:"user"`
		CreatedOn stamp   `json:"created_on"`
		Deleted   bool    `json:"deleted"`
		Content   struct {
			Raw string `json:"raw"`
		} `json:"content"`
		Inline *struct {
			Path string `json:"path"`
		} `json:"inline"`
		Links struct {
			HTML link `json:"html"`
		} `json:"links"`
	} `json:"comment"`
	Approval       *actor `json:"approval"`
	ChangesRequest *actor `json:"changes_request"`
	Update         *struct {
		State  string  `json:"state"`
		Date   stamp   `json:"date"`
		Author account `json:"author"`
		Reason string  `json:"reason"`
	} `json:"update"`
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxBody {
		return s
	}
	return string([]rune(s)[:maxBody-1]) + "…"
}

// events turns a pull request and its activity after since into messages. The activity log is newest first, so
// reading stops after the first page that reaches since. complete reports whether the whole activity after since
// was read, rather than cut at maxActivityPages.
func (c *Connector) events(ctx context.Context, l login, p pullRequest, me string, since time.Time) (out []ingest.Message, complete bool, err error) {
	repo := p.repo()
	prefix := "pr:" + p.key() + ":"
	base := ingest.Message{
		ChatRef: repo, ChatName: repo, ChatKind: sources.ChatGroup, Kind: tasks.ContextMessage,
		Subject: fmt.Sprintf("[%s] PR #%d %s", repo, p.ID, p.Title), Link: p.Links.HTML.Href,
	}
	add := func(id string, by account, at time.Time, body, href string) {
		if !at.After(since) {
			return
		}
		m := base
		m.ExternalID, m.Author, m.FromOwner, m.SentAt, m.Body = prefix+id, by.name(), by.UUID == me, at, clip(body)
		if href != "" {
			m.Link = href
		}
		out = append(out, m)
	}
	opened := fmt.Sprintf("Opened the pull request (%s → %s).", p.Source.Branch.Name, p.Destination.Branch.Name)
	add("opened", p.Author, p.CreatedOn.Time, opened+"\n\n"+p.Description, "")

	owner, slug, _ := strings.Cut(repo, "/")
	u := c.endpoint(url.Values{"pagelen": {strconv.Itoa(pageLen)}}, "repositories", owner, slug, "pullrequests", strconv.Itoa(p.ID), "activity")
	for i := 0; i < maxActivityPages && u != ""; i++ {
		var pg page[activity]
		if err := c.get(ctx, l, u, &pg); err != nil {
			if errors.Is(err, errNotFound) {
				return out, true, nil
			}
			return nil, false, err
		}
		reached := false
		for _, a := range pg.Values {
			var at time.Time
			switch {
			case a.Comment != nil:
				cm := a.Comment
				at = cm.CreatedOn.Time
				if cm.Deleted {
					break
				}
				body := cm.Content.Raw
				if cm.Inline != nil && cm.Inline.Path != "" {
					body = "On " + cm.Inline.Path + ": " + body
				}
				add("comment:"+strconv.FormatInt(cm.ID, 10), cm.User, at, body, cm.Links.HTML.Href)
			case a.Approval != nil:
				at = a.Approval.Date.Time
				add("approval:"+a.Approval.User.UUID+":"+a.Approval.Date.raw, a.Approval.User, at, "Approved the pull request.", "")
			case a.ChangesRequest != nil:
				at = a.ChangesRequest.Date.Time
				add("changes_request:"+a.ChangesRequest.User.UUID+":"+a.ChangesRequest.Date.raw, a.ChangesRequest.User, at, "Requested changes on the pull request.", "")
			case a.Update != nil:
				up := a.Update
				at = up.Date.Time
				var body string
				switch up.State {
				case "MERGED":
					body = "Merged the pull request."
				case "DECLINED":
					body = strings.TrimSpace("Declined the pull request. " + up.Reason)
				}
				// Open updates are the creation, already reported, or pushed commits.
				if body != "" {
					add("update:"+up.Date.raw, up.Author, at, body, "")
				}
			default:
				continue
			}
			if !at.After(since) {
				reached = true
			}
		}
		if reached {
			return out, true, nil
		}
		u = pg.Next
	}
	return out, u == "", nil
}

func (c *Connector) since(cursor string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, cursor); err == nil {
		return t.UTC()
	}
	return c.now().Add(-lookback).UTC()
}

// Poll returns events after the cursor on pull requests the owner wrote or reviews, oldest first and at most
// maxMessages, with a cursor that continues without gaps.
func (c *Connector) Poll(ctx context.Context, src sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	fields, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	l, err := readFields(fields)
	if err != nil {
		return syncer.Batch{}, err
	}
	since := c.since(cursor)
	me, err := c.user(ctx, l)
	if err != nil {
		return syncer.Batch{}, err
	}
	start := c.now()
	from, sweeping := c.sweepFrom(src.ID, since, start)
	lower := since
	if sweeping {
		lower = from
	}
	prs, err := c.pullRequests(ctx, l, me.UUID, since, from, sweeping)
	if err != nil {
		return syncer.Batch{}, err
	}
	msgs := []ingest.Message{}
	// read is the newest update among pull requests whose activity was read completely.
	var read time.Time
	for _, p := range prs.prs {
		evs, complete, err := c.events(ctx, l, p, me.UUID, p.floor)
		if err != nil {
			return syncer.Batch{}, err
		}
		msgs = append(msgs, evs...)
		if complete && p.UpdatedOn.After(read) {
			read = p.UpdatedOn.Time
		}
	}
	slices.SortStableFunc(msgs, func(a, b ingest.Message) int {
		return cmp.Or(a.SentAt.Compare(b.SentAt), strings.Compare(a.ExternalID, b.ExternalID))
	})
	next := lower
	if len(msgs) > maxMessages {
		next = msgs[maxMessages-1].SentAt
		// Events that share the last returned time come back next poll; ingest drops the ones it already has.
		if msgs[maxMessages].SentAt.Equal(next) {
			next = next.Add(-time.Nanosecond)
		}
		msgs = msgs[:maxMessages]
	} else if len(msgs) > 0 {
		next = msgs[len(msgs)-1].SentAt
	} else {
		// Nothing to report, such as pull requests updated only by pushed commits: every event was read, so the
		// cursor passes them, or the same pull requests would be listed again on every poll.
		next = read
	}
	if !prs.bound.IsZero() && !next.Before(prs.bound) {
		slog.Warn("bitbucket: more pull requests changed than one poll reads; the rest come next poll")
		next = prs.bound.Add(-time.Nanosecond)
	}
	if next.Before(lower) {
		next = lower
	}
	if sweeping {
		// A sweep that could not reach since resumes on the next poll.
		s := sweep{at: start, from: next}
		if next.Before(since) {
			s.at = time.Time{}
		}
		c.swept(src.ID, s)
	}
	if next.Before(since) {
		next = since
	}
	return syncer.Batch{Messages: msgs, Cursor: next.UTC().Format(time.RFC3339Nano)}, nil
}
