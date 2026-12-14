// Package jira reads the Jira Cloud issues that involve the owner, and their new comments, with an API token.
// It only ever sends GET requests.
package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	maxPerPoll  = 100
	maxBody     = 4000
	maxResponse = 16 << 20
	maxPages    = 20
	pageSize    = 50
	lookback    = 24 * time.Hour
	maxProjects = 300
	projectPage = 100
	// JQL compares at minute precision and the search index lags a little; what the overlap brings back twice is
	// dropped here by exact timestamps or by ingest by ExternalID.
	overlap = time.Minute
	// unknownZoneMargin moves the JQL bound back far enough that any UTC offset still reads it as earlier.
	unknownZoneMargin = 14 * time.Hour
)

var (
	errAuth    = connect.Refused("Jira refused the email or token")
	errNotJira = connect.Refused("That address is not a Jira Cloud site")
	errNotJSON = errors.New("jira: the answer was not JSON")
)

type Connector struct {
	HTTP *http.Client
	Now  func() time.Time
}

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Lister    = (*Connector)(nil)
)

func New(client *http.Client, now func() time.Time) *Connector {
	return &Connector{HTTP: client, Now: now}
}

func (c *Connector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type client struct {
	http  *http.Client
	site  string
	email string
	token string
}

// normalizeSite accepts what the owner pastes (a bare host, a link to any page of the site) and keeps the origin.
// Plain http is allowed only for loopback addresses, which are test servers.
func normalizeSite(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", connect.Refused("Enter the Jira site address, like https://your-team.atlassian.net")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", connect.Refused("Enter the Jira site address, like https://your-team.atlassian.net")
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	switch scheme {
	case "https":
	case "http":
		if !loopback(u.Hostname()) {
			return "", connect.Refused("The Jira site address must start with https://")
		}
	default:
		return "", connect.Refused("The Jira site address must start with https://")
	}
	return scheme + "://" + host, nil
}

func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Connector) client(f connect.Fields) (*client, error) {
	required := []struct{ name, prompt string }{
		{"site", "Enter the Jira site address"},
		{"email", "Enter the email of your Atlassian account"},
		{"token", "Enter the Jira API token"},
	}
	for _, r := range required {
		if strings.TrimSpace(f[r.name]) == "" {
			return nil, connect.Refused(r.prompt)
		}
	}
	site, err := normalizeSite(f["site"])
	if err != nil {
		return nil, err
	}
	h := c.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	return &client{http: h, site: site, email: strings.TrimSpace(f["email"]), token: strings.TrimSpace(f["token"])}, nil
}

func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := c.site + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.email, c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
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
		return errAuth
	case resp.StatusCode == http.StatusNotFound:
		return errNotJira
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("jira answered %d", resp.StatusCode)
	case len(body) > maxResponse:
		return errors.New("jira: response too large")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errNotJSON
	}
	return nil
}

type user struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	TimeZone    string `json:"timeZone"`
}

func (c *client) myself(ctx context.Context) (user, error) {
	var me user
	err := c.get(ctx, "/rest/api/3/myself", nil, &me)
	if errors.Is(err, errNotJSON) || (err == nil && me.AccountID == "") {
		return user{}, errNotJira
	}
	return me, err
}

func (c *Connector) Verify(ctx context.Context, f connect.Fields) (connect.Account, error) {
	cl, err := c.client(f)
	if err != nil {
		return connect.Account{}, err
	}
	me, err := cl.myself(ctx)
	if err != nil {
		return connect.Account{}, err
	}
	site := strings.TrimPrefix(strings.TrimPrefix(cl.site, "https://"), "http://")
	return connect.Account{ID: me.AccountID, Name: me.DisplayName + " (" + site + ")", Scope: site}, nil
}

// Chats lists the projects the owner can browse, most recently active first, so the owner can choose among them
// before any issue arrives. The ref is the project key, the same one Poll gives each message.
func (c *Connector) Chats(ctx context.Context, f connect.Fields) ([]sources.Chat, error) {
	cl, err := c.client(f)
	if err != nil {
		return nil, err
	}
	out := []sources.Chat{}
	for len(out) < maxProjects {
		q := url.Values{
			"action":     {"browse"},
			"orderBy":    {"-lastIssueUpdatedDate"},
			"expand":     {"insight"},
			"startAt":    {strconv.Itoa(len(out))},
			"maxResults": {strconv.Itoa(min(projectPage, maxProjects-len(out)))},
		}
		var page struct {
			Values []struct {
				Key     string `json:"key"`
				Name    string `json:"name"`
				Insight *struct {
					LastIssueUpdateTime string `json:"lastIssueUpdateTime"`
				} `json:"insight"`
			} `json:"values"`
			IsLast bool `json:"isLast"`
		}
		if err := cl.get(ctx, "/rest/api/3/project/search", q, &page); err != nil {
			return nil, err
		}
		for _, p := range page.Values {
			chat := sources.Chat{Ref: p.Key, Name: p.Name, Kind: sources.ChatGroup}
			if p.Insight != nil {
				if t, err := parseTime(p.Insight.LastIssueUpdateTime); err == nil {
					chat.LastMessageAt = &t
				}
			}
			out = append(out, chat)
		}
		if page.IsLast || len(page.Values) == 0 {
			break
		}
	}
	return out[:min(len(out), maxProjects)], nil
}

type named struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	AccountID   string `json:"accountId"`
	Key         string `json:"key"`
}

type issue struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields struct {
		Summary  string `json:"summary"`
		Status   *named `json:"status"`
		Assignee *named `json:"assignee"`
		Reporter *named `json:"reporter"`
		Priority *named `json:"priority"`
		DueDate  string `json:"duedate"`
		Updated  string `json:"updated"`
		Project  *named `json:"project"`
	} `json:"fields"`
}

type comment struct {
	ID      string  `json:"id"`
	Author  *named  `json:"author"`
	Body    adfNode `json:"body"`
	Created string  `json:"created"`
}

func parseTime(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("jira: unreadable time %q", s)
}

// cursor holds where issues were read up to and, separately, since when comments are wanted: a run that stops
// early still owes the comments of the issues it did not reach, however old they are.
type cursor struct{ issues, comments time.Time }

func parseCursor(raw string, now time.Time) (cursor, error) {
	if raw == "" {
		t := now.Add(-lookback).UTC()
		return cursor{t, t}, nil
	}
	parts := strings.Split(raw, "|")
	if len(parts) > 2 {
		return cursor{}, errors.New("jira: unreadable cursor")
	}
	var ts []time.Time
	for _, p := range parts {
		t, err := time.Parse(time.RFC3339Nano, p)
		if err != nil {
			return cursor{}, errors.New("jira: unreadable cursor")
		}
		ts = append(ts, t.UTC())
	}
	if len(ts) == 1 {
		return cursor{ts[0], ts[0]}, nil
	}
	return cursor{ts[0], ts[1]}, nil
}

func (c cursor) String() string {
	if c.issues.Equal(c.comments) {
		return c.issues.Format(time.RFC3339Nano)
	}
	return c.issues.Format(time.RFC3339Nano) + "|" + c.comments.Format(time.RFC3339Nano)
}

// jqlTime writes since as JQL reads it: a minute-precision wall time in the account's time zone.
func jqlTime(since time.Time, zone string) string {
	since = since.Add(-overlap)
	loc, err := time.LoadLocation(zone)
	if zone == "" || err != nil {
		loc, since = time.UTC, since.Add(-unknownZoneMargin)
	}
	return since.In(loc).Format("2006/01/02 15:04")
}

func (c *Connector) Poll(ctx context.Context, _ sources.Source, credentials []byte, raw string) (syncer.Batch, error) {
	f, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	cl, err := c.client(f)
	if err != nil {
		return syncer.Batch{}, err
	}
	cur, err := parseCursor(raw, c.now())
	if err != nil {
		return syncer.Batch{}, err
	}
	me, err := cl.myself(ctx)
	if err != nil {
		return syncer.Batch{}, err
	}
	jql := `(assignee = currentUser() OR reporter = currentUser() OR watcher = currentUser()) AND updated >= "` +
		jqlTime(cur.issues, me.TimeZone) + `" ORDER BY updated ASC`

	out := []ingest.Message{}
	var reached time.Time
	stopped := false
	token := ""
pages:
	for page := 0; ; page++ {
		if page == maxPages {
			stopped = true
			break
		}
		q := url.Values{
			"jql":        {jql},
			"fields":     {"summary,status,assignee,reporter,priority,duedate,updated,project"},
			"maxResults": {strconv.Itoa(pageSize)},
		}
		if token != "" {
			q.Set("nextPageToken", token)
		}
		var res struct {
			Issues        []issue `json:"issues"`
			NextPageToken string  `json:"nextPageToken"`
			IsLast        bool    `json:"isLast"`
		}
		if err := cl.get(ctx, "/rest/api/3/search/jql", q, &res); err != nil {
			return syncer.Batch{}, err
		}
		for _, is := range res.Issues {
			updated, err := parseTime(is.Fields.Updated)
			if err != nil {
				return syncer.Batch{}, err
			}
			if updated.Before(cur.issues) {
				continue
			}
			group, err := cl.issueMessages(ctx, is, updated, cur.comments, me.AccountID)
			if err != nil {
				return syncer.Batch{}, err
			}
			if len(out)+len(group) > maxPerPoll {
				stopped = true
				break pages
			}
			out = append(out, group...)
			reached = updated
		}
		token = res.NextPageToken
		if token == "" || res.IsLast {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SentAt.Before(out[j].SentAt) })

	next := cur
	switch {
	case stopped:
		if reached.After(next.issues) {
			next.issues = reached
		}
	case len(out) > 0:
		newest := out[len(out)-1].SentAt
		if newest.Before(next.issues) {
			newest = next.issues
		}
		next = cursor{newest, newest}
	case raw != "" && next.issues.Equal(next.comments):
		return syncer.Batch{Messages: out, Cursor: raw}, nil
	default:
		next.comments = next.issues
	}
	return syncer.Batch{Messages: out, Cursor: next.String()}, nil
}

func name(n *named) string {
	if n == nil {
		return ""
	}
	if n.DisplayName != "" {
		return n.DisplayName
	}
	return n.Name
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// issueMessages returns one message for the issue's latest change and one per comment created since then,
// at most maxPerPoll in all; older comments beyond that are only counted.
func (c *client) issueMessages(ctx context.Context, is issue, updated, since time.Time, owner string) ([]ingest.Message, error) {
	link := c.site + "/browse/" + url.PathEscape(is.Key)
	subject := "[" + is.Key + "] " + is.Fields.Summary
	var chatRef, chatName string
	if p := is.Fields.Project; p != nil {
		chatRef, chatName = p.Key, p.Name
	}
	comments, skipped, err := c.comments(ctx, is.ID, since, maxPerPoll-1)
	if err != nil {
		return nil, err
	}
	lines := []string{
		"Status: " + orNone(name(is.Fields.Status)),
		"Assignee: " + orNone(name(is.Fields.Assignee)),
		"Reporter: " + orNone(name(is.Fields.Reporter)),
		"Priority: " + orNone(name(is.Fields.Priority)),
		"Due: " + orNone(is.Fields.DueDate),
	}
	if skipped {
		lines = append(lines, "[older comments not read]")
	}
	msgs := []ingest.Message{{
		ExternalID: "issue:" + is.ID + ":" + strconv.FormatInt(updated.UnixMilli(), 10),
		ChatRef:    chatRef,
		ChatName:   chatName,
		ChatKind:   sources.ChatGroup,
		Author:     "Jira",
		Subject:    subject,
		Body:       cut(strings.Join(lines, "\n")),
		Link:       link,
		SentAt:     updated,
		Kind:       tasks.ContextMessage,
	}}
	for _, cm := range comments {
		created, _ := parseTime(cm.Created)
		body := adfText(cm.Body)
		if body == "" {
			body = "[comment with no text]"
		}
		msgs = append(msgs, ingest.Message{
			ExternalID: "comment:" + cm.ID,
			ChatRef:    chatRef,
			ChatName:   chatName,
			ChatKind:   sources.ChatGroup,
			Author:     name(cm.Author),
			Subject:    subject,
			Body:       cut(body),
			Link:       link + "?focusedCommentId=" + url.QueryEscape(cm.ID),
			SentAt:     created,
			Kind:       tasks.ContextMessage,
			FromOwner:  cm.Author != nil && cm.Author.AccountID != "" && cm.Author.AccountID == owner,
		})
	}
	return msgs, nil
}

// comments returns up to limit comments created at or after since, newest first, and whether more were left out.
func (c *client) comments(ctx context.Context, issueID string, since time.Time, limit int) ([]comment, bool, error) {
	var out []comment
	for start := 0; ; {
		var page struct {
			Comments []comment `json:"comments"`
			Total    int       `json:"total"`
		}
		q := url.Values{"orderBy": {"-created"}, "startAt": {strconv.Itoa(start)}, "maxResults": {"100"}}
		if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(issueID)+"/comment", q, &page); err != nil {
			return nil, false, err
		}
		for _, cm := range page.Comments {
			created, err := parseTime(cm.Created)
			if err != nil {
				return nil, false, err
			}
			if created.Before(since) {
				return out, false, nil
			}
			if len(out) == limit {
				return out, true, nil
			}
			out = append(out, cm)
		}
		start += len(page.Comments)
		if len(page.Comments) == 0 || start >= page.Total {
			return out, false, nil
		}
	}
}

func cut(s string) string {
	r := []rune(s)
	if len(r) <= maxBody {
		return s
	}
	return string(r[:maxBody-1]) + "…"
}
