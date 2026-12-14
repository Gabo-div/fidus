// Package discord reads the text channels a bot the owner created can see, through Discord's REST API only.
// Discord forbids automating user accounts, so the source is a bot invited with View Channels and Read Message History.
package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	API        = "https://discord.com/api/v10"
	FieldToken = "token"
)

const (
	administrator = 1 << 3
	viewChannel   = 1 << 10
	readHistory   = 1 << 16

	typeText               = 0
	typeAnnouncement       = 5
	typeAnnouncementThread = 10
	typePublicThread       = 11
	typePrivateThread      = 12

	messageDefault = 0
	messageReply   = 19

	discordEpochMs = 1420070400000

	maxGuilds   = 20
	maxPerPoll  = 100
	maxBody     = 4000
	maxRequests = 200
	maxResponse = 16 << 20
	// maxWait is the longest a poll sleeps for a rate limit; anything longer ends the poll and the next one resumes.
	maxWait  = time.Second
	lookBack = 24 * time.Hour
)

var (
	errBadToken     = connect.Refused("Discord refused the bot token")
	errNoIntent     = connect.Refused("Discord is hiding message text from the bot. Turn on Message Content Intent on the Bot page of your application at https://discord.com/developers/applications, then sync again.")
	errRateLimited  = errors.New("discord: rate limited; the next sync continues")
	errNoAccess     = errors.New("discord: the bot cannot read this")
	errBudgetSpent  = errors.New("discord: request budget for this sync spent; the next sync continues")
	mentionPattern  = regexp.MustCompile(`<(@[!&]?|#)(\d+)>`)
	userAgentHeader = "DiscordBot (https://discord.com/developers/docs, 1)"
)

type Connector struct {
	HTTP *http.Client
	// Base is the API root; empty means API. Tests point it at a local server.
	Base string
	Now  func() time.Time
}

var (
	_ connect.Connector = (*Connector)(nil)
	_ connect.Lister    = (*Connector)(nil)
)

func New(client *http.Client, now func() time.Time) *Connector {
	return &Connector{HTTP: client, Now: now}
}

func snowflakeAt(t time.Time) uint64 {
	ms := t.UnixMilli() - discordEpochMs
	if ms < 0 {
		return 0
	}
	return uint64(ms) << 22
}

func snowflakeTime(id uint64) time.Time {
	return time.UnixMilli(int64(id>>22) + discordEpochMs).UTC()
}

func parseID(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

func cleanToken(raw string) (string, error) {
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "Bot "))
	if token == "" {
		return "", connect.Refused("Paste the bot token from the Bot page of your Discord application")
	}
	if strings.IndexFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII }) >= 0 {
		return "", connect.Refused("That does not look like a Discord bot token")
	}
	return token, nil
}

type session struct {
	c        *Connector
	token    string
	requests int
}

func (c *Connector) session(token string) *session { return &session{c: c, token: token} }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func seconds(s string) (time.Duration, bool) {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, false
	}
	return time.Duration(f * float64(time.Second)), true
}

// get only ever reads. A 429 is waited out once when short; otherwise the poll stops and resumes next time.
func (s *session) get(ctx context.Context, path string, q url.Values, out any) error {
	base := s.c.Base
	if base == "" {
		base = API
	}
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	for attempt := 0; ; attempt++ {
		if s.requests >= maxRequests {
			return errBudgetSpent
		}
		s.requests++
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bot "+s.token)
		req.Header.Set("User-Agent", userAgentHeader)
		resp, err := s.c.HTTP.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return errBadToken
		case resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusNotFound:
			return errNoAccess
		case resp.StatusCode == http.StatusTooManyRequests:
			var limit struct {
				RetryAfter float64 `json:"retry_after"`
			}
			wait, ok := time.Duration(0), false
			if json.Unmarshal(body, &limit) == nil && limit.RetryAfter > 0 {
				wait, ok = time.Duration(limit.RetryAfter*float64(time.Second)), true
			} else {
				wait, ok = seconds(resp.Header.Get("Retry-After"))
			}
			if attempt > 0 || !ok || wait > maxWait {
				return errRateLimited
			}
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		case resp.StatusCode/100 != 2:
			return fmt.Errorf("discord answered %d", resp.StatusCode)
		}
		if len(body) > maxResponse {
			return errors.New("discord: response too large")
		}
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			if wait, ok := seconds(resp.Header.Get("X-RateLimit-Reset-After")); ok && wait <= maxWait {
				if err := sleep(ctx, wait); err != nil {
					return err
				}
			}
		}
		return json.Unmarshal(body, out)
	}
}

type user struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Bot        bool   `json:"bot"`
}

func (u user) name() string {
	if u.GlobalName != "" {
		return u.GlobalName
	}
	return u.Username
}

type guild struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Owner       bool   `json:"owner"`
	Permissions string `json:"permissions"`
}

func (s *session) me(ctx context.Context) (user, error) {
	var u user
	err := s.get(ctx, "/users/@me", nil, &u)
	return u, err
}

func (s *session) guilds(ctx context.Context) ([]guild, error) {
	var g []guild
	err := s.get(ctx, "/users/@me/guilds", url.Values{"limit": {strconv.Itoa(maxGuilds)}}, &g)
	if len(g) > maxGuilds {
		g = g[:maxGuilds]
	}
	return g, err
}

// Verify only reads: who the token is, and which servers the bot was added to. A bot in no server is accepted;
// it has nothing to read until the owner invites it.
func (c *Connector) Verify(ctx context.Context, fields connect.Fields) (connect.Account, error) {
	token, err := cleanToken(fields[FieldToken])
	if err != nil {
		return connect.Account{}, err
	}
	s := c.session(token)
	me, err := s.me(ctx)
	if err != nil {
		return connect.Account{}, err
	}
	if !me.Bot {
		return connect.Account{}, connect.Refused("This is not a bot token: create a bot for your application and paste the token from its Bot page")
	}
	if _, err := s.guilds(ctx); err != nil {
		return connect.Account{}, err
	}
	return connect.Account{ID: me.ID, Name: me.Username + " (bot)"}, nil
}

type overwrite struct {
	ID    string `json:"id"`
	Allow string `json:"allow"`
	Deny  string `json:"deny"`
}

type channel struct {
	ID            string      `json:"id"`
	Type          int         `json:"type"`
	Name          string      `json:"name"`
	ParentID      string      `json:"parent_id"`
	LastMessageID string      `json:"last_message_id"`
	Overwrites    []overwrite `json:"permission_overwrites"`
}

// canRead follows Discord's documented order: @everyone overwrite, then role overwrites together, then the bot's own.
func canRead(base uint64, guildID, botID string, roles []string, ch channel) bool {
	const need = viewChannel | readHistory
	if base&administrator != 0 {
		return true
	}
	byID := map[string]overwrite{}
	for _, o := range ch.Overwrites {
		byID[o.ID] = o
	}
	perms := base
	if o, ok := byID[guildID]; ok {
		perms = perms&^parseID(o.Deny) | parseID(o.Allow)
	}
	var allow, deny uint64
	for _, r := range roles {
		if o, ok := byID[r]; ok {
			allow |= parseID(o.Allow)
			deny |= parseID(o.Deny)
		}
	}
	perms = perms&^deny | allow
	if o, ok := byID[botID]; ok {
		perms = perms&^parseID(o.Deny) | parseID(o.Allow)
	}
	return perms&need == need
}

type target struct {
	guild guild
	ch    channel
	name  string
	last  uint64
	start uint64
}

type guildView struct {
	guild    guild
	names    map[string]string
	roles    map[string]string
	targets  []target
	rolesSet bool
}

func (s *session) view(ctx context.Context, g guild, botID string) (*guildView, error) {
	var chans []channel
	if err := s.get(ctx, "/guilds/"+url.PathEscape(g.ID)+"/channels", nil, &chans); err != nil {
		return nil, err
	}
	var member struct {
		Roles []string `json:"roles"`
	}
	if err := s.get(ctx, "/guilds/"+url.PathEscape(g.ID)+"/members/"+url.PathEscape(botID), nil, &member); err != nil {
		return nil, err
	}
	var active struct {
		Threads []channel `json:"threads"`
		Members []struct {
			ID string `json:"id"`
		} `json:"members"`
	}
	if err := s.get(ctx, "/guilds/"+url.PathEscape(g.ID)+"/threads/active", nil, &active); err != nil && !errors.Is(err, errNoAccess) {
		return nil, err
	}
	base := parseID(g.Permissions)
	if g.Owner {
		base |= administrator
	}
	v := &guildView{guild: g, names: map[string]string{}}
	readable := map[string]bool{}
	for _, ch := range chans {
		v.names[ch.ID] = ch.Name
		readable[ch.ID] = canRead(base, g.ID, botID, member.Roles, ch)
		if (ch.Type == typeText || ch.Type == typeAnnouncement) && readable[ch.ID] {
			v.targets = append(v.targets, target{guild: g, ch: ch, name: g.Name + " / #" + ch.Name})
		}
	}
	joined := map[string]bool{}
	for _, m := range active.Members {
		joined[m.ID] = true
	}
	for _, th := range active.Threads {
		v.names[th.ID] = th.Name
		ok := readable[th.ParentID]
		switch th.Type {
		case typeAnnouncementThread, typePublicThread:
		case typePrivateThread:
			ok = ok && joined[th.ID]
		default:
			ok = false
		}
		if ok {
			v.targets = append(v.targets, target{guild: g, ch: th, name: g.Name + " / #" + v.names[th.ParentID] + " / " + th.Name})
		}
	}
	return v, nil
}

// discover finds the bot and the channels it can read in each server. A server it cannot open is skipped, and a
// rate limit or spent budget stops the search with what it has; skipped is the last such error, nil when every
// server was seen.
func (s *session) discover(ctx context.Context) (me user, views []*guildView, skipped, err error) {
	if me, err = s.me(ctx); err != nil {
		return user{}, nil, nil, err
	}
	guilds, err := s.guilds(ctx)
	if err != nil {
		return user{}, nil, nil, err
	}
	for _, g := range guilds {
		v, err := s.view(ctx, g, me.ID)
		if err != nil {
			if stops(err) || errors.Is(err, errNoAccess) {
				skipped = err
				if stops(err) {
					break
				}
				continue
			}
			return user{}, nil, nil, err
		}
		views = append(views, v)
	}
	return me, views, skipped, nil
}

// Chats lists the channels and active threads Poll reads, named as Poll names them, from the same calls Poll makes
// before reading messages.
func (c *Connector) Chats(ctx context.Context, fields connect.Fields) ([]sources.Chat, error) {
	token, err := cleanToken(fields[FieldToken])
	if err != nil {
		return nil, err
	}
	_, views, skipped, err := c.session(token).discover(ctx)
	if err != nil {
		return nil, err
	}
	var out []sources.Chat
	for _, v := range views {
		for _, t := range v.targets {
			ch := sources.Chat{Ref: t.ch.ID, Name: t.name, Kind: sources.ChatGroup}
			if id := parseID(t.ch.LastMessageID); id > 0 {
				at := snowflakeTime(id)
				ch.LastMessageAt = &at
			}
			out = append(out, ch)
		}
	}
	if len(out) == 0 && stops(skipped) {
		return nil, skipped
	}
	return out, nil
}

func (s *session) roleNames(ctx context.Context, v *guildView) map[string]string {
	if !v.rolesSet {
		v.rolesSet = true
		var roles []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := s.get(ctx, "/guilds/"+url.PathEscape(v.guild.ID)+"/roles", nil, &roles); err == nil {
			v.roles = map[string]string{}
			for _, r := range roles {
				v.roles[r.ID] = r.Name
			}
		}
	}
	return v.roles
}

type apiMessage struct {
	ID        string `json:"id"`
	Type      int    `json:"type"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	WebhookID string `json:"webhook_id"`
	Author    user   `json:"author"`
	Member    *struct {
		Nick string `json:"nick"`
	} `json:"member"`
	Mentions     []user   `json:"mentions"`
	MentionRoles []string `json:"mention_roles"`
	Attachments  []struct {
		Filename string `json:"filename"`
	} `json:"attachments"`
	Embeds []struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"embeds"`
	StickerItems []struct {
		Name string `json:"name"`
	} `json:"sticker_items"`
	Poll *struct {
		Question struct {
			Text string `json:"text"`
		} `json:"question"`
	} `json:"poll"`
	Snapshots []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"message_snapshots"`
	Referenced *apiMessage `json:"referenced_message"`
}

func (m apiMessage) author() string {
	if m.Member != nil && m.Member.Nick != "" {
		return m.Member.Nick
	}
	return m.Author.name()
}

func (m apiMessage) blank() bool {
	return m.Content == "" && len(m.Attachments) == 0 && len(m.Embeds) == 0 && len(m.StickerItems) == 0 && m.Poll == nil && len(m.Snapshots) == 0
}

func cut(s string) string {
	if r := []rune(s); len(r) > maxBody {
		return string(r[:maxBody])
	}
	return s
}

func (m apiMessage) body(channels, roles map[string]string) string {
	users := map[string]string{}
	for _, u := range m.Mentions {
		users[u.ID] = u.name()
	}
	content := mentionPattern.ReplaceAllStringFunc(m.Content, func(tag string) string {
		parts := mentionPattern.FindStringSubmatch(tag)
		switch kind, id := parts[1], parts[2]; kind {
		case "#":
			if n, ok := channels[id]; ok {
				return "#" + n
			}
			return "#channel"
		case "@&":
			if n, ok := roles[id]; ok {
				return "@" + n
			}
			return "@role"
		default:
			if n, ok := users[id]; ok {
				return "@" + n
			}
			return "@user"
		}
	})
	var lines []string
	if content = strings.TrimSpace(content); content != "" {
		lines = append(lines, content)
	}
	for _, s := range m.Snapshots {
		if t := strings.TrimSpace(s.Message.Content); t != "" {
			lines = append(lines, "[forwarded] "+t)
		}
	}
	for _, a := range m.Attachments {
		lines = append(lines, "[file: "+a.Filename+"]")
	}
	for _, e := range m.Embeds {
		switch {
		case e.Title != "" && e.Description != "":
			lines = append(lines, "[embed: "+e.Title+" — "+e.Description+"]")
		case e.Title != "" || e.Description != "":
			lines = append(lines, "[embed: "+e.Title+e.Description+"]")
		}
	}
	for _, st := range m.StickerItems {
		lines = append(lines, "[sticker: "+st.Name+"]")
	}
	if m.Poll != nil {
		lines = append(lines, "[poll: "+m.Poll.Question.Text+"]")
	}
	return cut(strings.Join(lines, "\n"))
}

func (s *session) messages(ctx context.Context, channelID string, after uint64, limit int) ([]apiMessage, error) {
	var page []apiMessage
	q := url.Values{"after": {strconv.FormatUint(after, 10)}, "limit": {strconv.Itoa(limit)}}
	if err := s.get(ctx, "/channels/"+url.PathEscape(channelID)+"/messages", q, &page); err != nil {
		return nil, err
	}
	sort.Slice(page, func(i, j int) bool { return parseID(page[i].ID) < parseID(page[j].ID) })
	return page, nil
}

func stops(err error) bool { return errors.Is(err, errRateLimited) || errors.Is(err, errBudgetSpent) }

type fetched struct {
	m apiMessage
	t target
	v *guildView
}

// Poll reads, oldest first, at most maxPerPoll messages after each channel's last seen id. The cursor is JSON
// {channel id: last message id}; a channel it does not hold starts 24 hours back. A rate limit ends the poll early
// with what it has, and the next poll continues from there.
func (c *Connector) Poll(ctx context.Context, _ sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	fields, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	token, err := cleanToken(fields[FieldToken])
	if err != nil {
		return syncer.Batch{}, connect.Refused("The bot token is missing; connect the source again")
	}
	prev := map[string]string{}
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &prev); err != nil {
			slog.Warn("discord: unreadable cursor; starting 24 hours back")
			prev = map[string]string{}
		}
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	start := snowflakeAt(now().Add(-lookBack))

	s := c.session(token)
	me, found, skipped, err := s.discover(ctx)
	if err != nil {
		return syncer.Batch{}, err
	}

	next := map[string]string{}
	complete := skipped == nil
	var pending []target
	views := map[string]*guildView{}
	for _, v := range found {
		for _, t := range v.targets {
			t.start = start
			if p, ok := prev[t.ch.ID]; ok && parseID(p) > 0 {
				t.start = parseID(p)
			}
			t.last = parseID(t.ch.LastMessageID)
			next[t.ch.ID] = strconv.FormatUint(t.start, 10)
			if t.last > t.start {
				pending = append(pending, t)
			}
		}
		views[v.guild.ID] = v
	}

	// The channels furthest behind go first, so a busy channel cannot starve the rest across polls.
	sort.SliceStable(pending, func(i, j int) bool { return pending[i].start < pending[j].start })
	var got []fetched
	for _, t := range pending {
		room := maxPerPoll - len(got)
		if room == 0 {
			break
		}
		page, err := s.messages(ctx, t.ch.ID, t.start, room)
		if err != nil {
			if errors.Is(err, errNoAccess) {
				continue
			}
			if stops(err) {
				complete = false
				break
			}
			return syncer.Batch{}, err
		}
		pos := t.start
		for _, m := range page {
			pos = max(pos, parseID(m.ID))
			got = append(got, fetched{m: m, t: t, v: views[t.guild.ID]})
		}
		if len(page) < room {
			pos = max(pos, t.last)
		}
		next[t.ch.ID] = strconv.FormatUint(pos, 10)
	}

	blank, filled := 0, 0
	for _, f := range got {
		m := f.m
		if (m.Type != messageDefault && m.Type != messageReply) || m.Author.Bot || m.WebhookID != "" {
			continue
		}
		mentionsBot := false
		for _, u := range m.Mentions {
			mentionsBot = mentionsBot || u.ID == me.ID
		}
		switch {
		case m.blank():
			blank++
		case !mentionsBot:
			filled++
		}
	}
	if blank > 0 && blank >= filled {
		return syncer.Batch{}, errNoIntent
	}

	sort.SliceStable(got, func(i, j int) bool { return parseID(got[i].m.ID) < parseID(got[j].m.ID) })
	out := []ingest.Message{}
	for _, f := range got {
		m := f.m
		if m.Type != messageDefault && m.Type != messageReply {
			continue
		}
		var roles map[string]string
		if len(m.MentionRoles) > 0 || (m.Referenced != nil && len(m.Referenced.MentionRoles) > 0) {
			roles = s.roleNames(ctx, f.v)
		}
		body := m.body(f.v.names, roles)
		if body == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, m.Timestamp)
		if err != nil {
			at = snowflakeTime(parseID(m.ID))
		}
		msg := ingest.Message{
			ExternalID: m.ID,
			ChatRef:    f.t.ch.ID,
			ChatName:   f.t.name,
			ChatKind:   sources.ChatGroup,
			Author:     m.author(),
			Body:       body,
			Link:       "https://discord.com/channels/" + f.t.guild.ID + "/" + f.t.ch.ID + "/" + m.ID,
			SentAt:     at.UTC(),
			Kind:       tasks.ContextMessage,
		}
		if r := m.Referenced; r != nil {
			msg.ReplyTo = &ingest.Reply{Author: r.author(), Body: r.body(f.v.names, roles)}
		}
		out = append(out, msg)
	}

	if !complete {
		for k, v := range prev {
			if _, ok := next[k]; !ok {
				next[k] = v
			}
		}
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return syncer.Batch{}, err
	}
	return syncer.Batch{Messages: out, Cursor: string(encoded)}, nil
}
