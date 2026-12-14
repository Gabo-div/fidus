package slack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/syncer"
)

// state is the cursor: each conversation's position (the newest ts handed over or skipped), the last
// conversation the rotation read, the recently active threads of each conversation and when each conversation
// was last looked back at, in Unix seconds. A single global ts would skip messages of conversations not read in
// a round.
type state struct {
	Positions map[string]string   `json:"p"`
	Rotation  string              `json:"r,omitempty"`
	Threads   map[string][]thread `json:"t,omitempty"`
	Looked    map[string]int64    `json:"l,omitempty"`
}

// thread is a thread whose new replies are read even after its parent fell behind the conversation's position,
// since conversations.history only returns parents. Seen is the newest reply handed over or skipped, Active the
// newest reply known and Checked when it was last read, in Unix seconds.
type thread struct {
	TS      string `json:"t"`
	Seen    string `json:"s"`
	Active  string `json:"a"`
	Checked int64  `json:"c,omitempty"`
}

type conversation struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IsIM    bool   `json:"is_im"`
	IsMPIM  bool   `json:"is_mpim"`
	User    string `json:"user"`
	Updated int64  `json:"updated"`
}

type file struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type attachment struct {
	Fallback string `json:"fallback"`
	Pretext  string `json:"pretext"`
	Text     string `json:"text"`
}

type message struct {
	Subtype     string       `json:"subtype"`
	Hidden      bool         `json:"hidden"`
	User        string       `json:"user"`
	BotID       string       `json:"bot_id"`
	Username    string       `json:"username"`
	Text        string       `json:"text"`
	TS          string       `json:"ts"`
	ThreadTS    string       `json:"thread_ts"`
	ReplyCount  int          `json:"reply_count"`
	LatestReply string       `json:"latest_reply"`
	Files       []file       `json:"files"`
	Attachments []attachment `json:"attachments"`
	BotProfile  *struct {
		Name string `json:"name"`
	} `json:"bot_profile"`
}

// kept lists the subtypes that carry what someone wrote. Joins, leaves, topic changes, edits and deletions are
// noise; bot_message stays because integrations post useful notifications with it.
var kept = map[string]bool{"": true, "bot_message": true, "thread_broadcast": true, "file_share": true, "me_message": true}

var tsPattern = regexp.MustCompile(`^\d{1,12}\.\d{6}$`)

func micros(ts string) (int64, bool) {
	if !tsPattern.MatchString(ts) {
		return 0, false
	}
	sec, frac, _ := strings.Cut(ts, ".")
	s, err1 := strconv.ParseInt(sec, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return s*1_000_000 + f, true
}

func formatTS(t time.Time) string {
	return fmt.Sprintf("%d.%06d", t.Unix(), t.Nanosecond()/1000)
}

func later(a, b string) string {
	ma, _ := micros(a)
	mb, _ := micros(b)
	if mb > ma {
		return b
	}
	return a
}

func (c *Connector) list(ctx context.Context, token string) ([]conversation, bool, error) {
	var all []conversation
	next := ""
	for range maxListPages {
		q := url.Values{"types": {conversations}, "exclude_archived": {"true"}, "limit": {strconv.Itoa(listPageSize)}}
		if next != "" {
			q.Set("cursor", next)
		}
		var page struct {
			Channels []conversation `json:"channels"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := c.call(ctx, token, "users.conversations", q, &page); err != nil {
			return nil, false, refusal(err)
		}
		all = append(all, page.Channels...)
		if next = page.Meta.NextCursor; next == "" {
			return all, true, nil
		}
	}
	return all, false, nil
}

// history reads what a conversation has after oldest, oldest first. Slack pages newest first, so reaching the
// oldest new message means reading every page; past maxHistoryPages the oldest messages are skipped.
func (c *Connector) history(ctx context.Context, token, channel, oldest string) ([]message, error) {
	var out []message
	next := ""
	for range maxHistoryPages {
		q := url.Values{"channel": {channel}, "oldest": {oldest}, "limit": {strconv.Itoa(historyPageSize)}}
		if next != "" {
			q.Set("cursor", next)
		}
		var page struct {
			Messages []message `json:"messages"`
			HasMore  bool      `json:"has_more"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := c.call(ctx, token, "conversations.history", q, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Messages...)
		if next = page.Meta.NextCursor; !page.HasMore || next == "" {
			break
		}
	}
	oldestMicros, _ := micros(oldest)
	out = slices.DeleteFunc(out, func(m message) bool {
		at, ok := micros(m.TS)
		return !ok || at <= oldestMicros
	})
	slices.SortFunc(out, func(a, b message) int {
		ma, _ := micros(a.TS)
		mb, _ := micros(b.TS)
		return cmp.Compare(ma, mb)
	})
	return out, nil
}

// replies reads a thread's replies after oldest, oldest first, and its parent when Slack returns it. Slack pages
// oldest first, so stopping after maxReplyPages leaves only newer replies for the next read.
func (c *Connector) replies(ctx context.Context, token, channel, parent, oldest string) (*message, []message, error) {
	var head *message
	var out []message
	next := ""
	for range maxReplyPages {
		q := url.Values{"channel": {channel}, "ts": {parent}, "oldest": {oldest}, "limit": {strconv.Itoa(historyPageSize)}}
		if next != "" {
			q.Set("cursor", next)
		}
		var page struct {
			Messages []message `json:"messages"`
			HasMore  bool      `json:"has_more"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if err := c.call(ctx, token, "conversations.replies", q, &page); err != nil {
			return nil, nil, err
		}
		for _, m := range page.Messages {
			if m.TS == parent {
				head = &m
				continue
			}
			out = append(out, m)
		}
		if next = page.Meta.NextCursor; !page.HasMore || next == "" {
			break
		}
	}
	oldestMicros, _ := micros(oldest)
	out = slices.DeleteFunc(out, func(m message) bool {
		at, ok := micros(m.TS)
		return !ok || at <= oldestMicros
	})
	slices.SortFunc(out, func(a, b message) int {
		ma, _ := micros(a.TS)
		mb, _ := micros(b.TS)
		return cmp.Compare(ma, mb)
	})
	return head, out, nil
}

// lookback reads one page of a conversation's recent history, newest first, only to find threads that got
// replies after their parent was handed over.
func (c *Connector) lookback(ctx context.Context, token, channel, oldest string) ([]message, error) {
	q := url.Values{"channel": {channel}, "oldest": {oldest}, "limit": {strconv.Itoa(historyPageSize)}}
	var page struct {
		Messages []message `json:"messages"`
	}
	if err := c.call(ctx, token, "conversations.history", q, &page); err != nil {
		return nil, err
	}
	return page.Messages, nil
}

func updatedMicros(v int64) int64 {
	if v > 100_000_000_000 {
		return v * 1000
	}
	return v * 1_000_000
}

// pick chooses up to MaxConversations to read: first those whose updated time is past their position, newest
// first, then the rest in a ring by id after the last one the ring read, so every conversation gets its turn.
// It returns the chosen conversations and how many of them, at the end, came from the ring.
func pick(convs []conversation, st state, fallback string) ([]conversation, int) {
	if len(convs) <= MaxConversations {
		return convs, 0
	}
	var hot []conversation
	for _, cv := range convs {
		at, _ := micros(cmp.Or(st.Positions[cv.ID], fallback))
		if cv.Updated > 0 && updatedMicros(cv.Updated) > at {
			hot = append(hot, cv)
		}
	}
	slices.SortStableFunc(hot, func(a, b conversation) int { return cmp.Compare(b.Updated, a.Updated) })
	chosen := slices.Clone(hot[:min(len(hot), MaxConversations/2)])
	start, _ := slices.BinarySearchFunc(convs, st.Rotation, func(cv conversation, id string) int {
		if cv.ID <= id {
			return -1
		}
		return 1
	})
	ring := 0
	for i := 0; i < len(convs) && len(chosen) < MaxConversations; i++ {
		cv := convs[(start+i)%len(convs)]
		if slices.ContainsFunc(chosen, func(o conversation) bool { return o.ID == cv.ID }) {
			continue
		}
		chosen = append(chosen, cv)
		ring++
	}
	return chosen, ring
}

// skippable is a refusal about one conversation, such as channel_not_found, that should not stop the others.
func skippable(err error) bool {
	var api *apiError
	return errors.As(err, &api) && !revoked[api.code] && api.code != "missing_scope"
}

type pending struct {
	conv   conversation
	msg    message
	parent *message
	at     int64
	// thread is the parent's ts when the message was read from conversations.replies.
	thread string
}

// watch is a thread this Poll may read: one the cursor tracks or a parent history returned with replies.
type watch struct {
	conv   conversation
	th     thread
	parent *message
	read   string
	gone   bool
}

func threadKey(conv, ts string) string { return conv + " " + ts }

func unread(th thread) int {
	if later(th.Seen, th.Active) != th.Seen {
		return 1
	}
	return 0
}

// watches merges the threads the cursor tracks with the parents history returned, drops the quiet ones, and
// orders them to read: threads with replies not yet handed over first, then the least recently read. Threads
// of conversations missing from an incomplete listing are returned apart, to keep as they are.
func watches(tracked map[string][]thread, parents map[string]watch, listed map[string]conversation, cutoff int64) ([]watch, map[string][]thread) {
	var out []watch
	aside := map[string][]thread{}
	seen := map[string]bool{}
	for id, threads := range tracked {
		cv, ok := listed[id]
		for _, th := range threads {
			if active, _ := micros(th.Active); active < cutoff {
				continue
			}
			if !ok {
				aside[id] = append(aside[id], th)
				continue
			}
			w := watch{conv: cv, th: th}
			if p, ok := parents[threadKey(id, th.TS)]; ok {
				w.parent = p.parent
				w.th.Active = later(th.Active, p.th.Active)
			}
			seen[threadKey(id, th.TS)] = true
			out = append(out, w)
		}
	}
	for key, p := range parents {
		if active, _ := micros(p.th.Active); !seen[key] && active >= cutoff {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b watch) int {
		return cmp.Or(
			-cmp.Compare(unread(a.th), unread(b.th)),
			cmp.Compare(a.th.Checked, b.th.Checked),
			-strings.Compare(a.th.Active, b.th.Active),
			strings.Compare(threadKey(a.conv.ID, a.th.TS), threadKey(b.conv.ID, b.th.TS)),
		)
	})
	return out, aside
}

// bound keeps at most maxThreadsPerConversation threads per conversation and maxThreads in all, preferring those
// with replies not yet handed over, then the most recently active.
func bound(threads map[string][]thread) map[string][]thread {
	type entry struct {
		conv string
		th   thread
	}
	order := func(a, b entry) int {
		return cmp.Or(
			-cmp.Compare(unread(a.th), unread(b.th)),
			-strings.Compare(a.th.Active, b.th.Active),
			strings.Compare(a.conv, b.conv),
			strings.Compare(a.th.TS, b.th.TS),
		)
	}
	var all []entry
	for id, list := range threads {
		mine := make([]entry, 0, len(list))
		for _, th := range list {
			mine = append(mine, entry{id, th})
		}
		slices.SortFunc(mine, order)
		all = append(all, mine[:min(len(mine), maxThreadsPerConversation)]...)
	}
	slices.SortFunc(all, order)
	out := map[string][]thread{}
	for _, e := range all[:min(len(all), maxThreads)] {
		out[e.conv] = append(out[e.conv], e.th)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// lookBack re-reads the recent history of the conversations whose turn has come, least recently first, to find
// threads whose first reply came after their parent was handed over: history after the position never returns
// those parents again. It only adds such parents to parents; it hands nothing over and moves no position. A
// conversation seen for the first time starts its clock now, since its first read already covers its threads.
// It returns how many reads it made, which come out of the thread reads of this Poll.
func (c *Connector) lookBack(ctx context.Context, token string, convs []conversation, st *state, parents map[string]watch, limited bool) (int, error) {
	now := c.Now()
	if st.Looked == nil {
		st.Looked = map[string]int64{}
	}
	var due []conversation
	for _, cv := range convs {
		last, ok := st.Looked[cv.ID]
		if !ok {
			st.Looked[cv.ID] = now.Unix()
			continue
		}
		if now.Sub(time.Unix(last, 0)) >= lookbackEvery {
			due = append(due, cv)
		}
	}
	if limited {
		return 0, nil
	}
	slices.SortStableFunc(due, func(a, b conversation) int { return cmp.Compare(st.Looked[a.ID], st.Looked[b.ID]) })
	reads := 0
	for _, cv := range due[:min(len(due), maxLookbacks)] {
		reads++
		msgs, err := c.lookback(ctx, token, cv.ID, formatTS(now.Add(-lookbackWindow)))
		if errors.Is(err, errRateLimited) {
			break
		}
		if err != nil && !skippable(err) {
			return reads, refusal(err)
		}
		since, _ := micros(formatTS(time.Unix(st.Looked[cv.ID], 0)))
		st.Looked[cv.ID] = now.Unix()
		pos, ok := micros(st.Positions[cv.ID])
		if err != nil || !ok {
			continue
		}
		for _, m := range msgs {
			at, _ := micros(m.TS)
			latest, _ := micros(m.LatestReply)
			key := threadKey(cv.ID, m.TS)
			if _, known := parents[key]; known || m.ReplyCount == 0 || m.ThreadTS != m.TS || at > pos || latest <= since {
				// Parents after the position are found by the regular read.
				continue
			}
			parents[key] = watch{conv: cv, parent: &m, th: thread{TS: m.TS, Seen: m.TS, Active: m.LatestReply}}
		}
	}
	return reads, nil
}

func storedToken(fields connect.Fields) (string, error) {
	token := strings.TrimSpace(fields[FieldToken])
	if token == "" {
		return "", errors.New("the Slack token is missing; connect the source again")
	}
	return token, nil
}

// Chats lists the conversations Poll reads, named as Poll names them. Slack's updated time stands in for the last
// message, since the listing carries no message times.
func (c *Connector) Chats(ctx context.Context, fields connect.Fields) ([]sources.Chat, error) {
	token, err := storedToken(fields)
	if err != nil {
		return nil, err
	}
	me, err := c.whoami(ctx, token)
	if err != nil {
		return nil, err
	}
	convs, _, err := c.list(ctx, token)
	if err != nil {
		return nil, err
	}
	names := c.resolver(ctx, token, me.TeamID)
	out := make([]sources.Chat, 0, len(convs))
	for _, cv := range convs {
		ch := sources.Chat{Ref: cv.ID, Name: chatName(cv, me, names), Kind: chatKind(cv)}
		if cv.Updated > 0 {
			at := time.UnixMicro(updatedMicros(cv.Updated)).UTC()
			ch.LastMessageAt = &at
		}
		out = append(out, ch)
	}
	return out, nil
}

func (c *Connector) Poll(ctx context.Context, _ sources.Source, credentials []byte, cursor string) (syncer.Batch, error) {
	fields, err := connect.Decode(credentials)
	if err != nil {
		return syncer.Batch{}, err
	}
	token, err := storedToken(fields)
	if err != nil {
		return syncer.Batch{}, err
	}
	me, err := c.whoami(ctx, token)
	if err != nil {
		return syncer.Batch{}, err
	}
	convs, complete, err := c.list(ctx, token)
	if err != nil {
		return syncer.Batch{}, err
	}
	slices.SortFunc(convs, func(a, b conversation) int { return strings.Compare(a.ID, b.ID) })

	var st state
	if json.Unmarshal([]byte(cursor), &st) != nil || st.Positions == nil {
		st = state{Positions: map[string]string{}}
	}
	prev := maps.Clone(st.Positions)
	fallback := formatTS(c.Now().Add(-24 * time.Hour))
	chosen, ring := pick(convs, st, fallback)

	listed := map[string]conversation{}
	for _, cv := range convs {
		listed[cv.ID] = cv
	}
	parents := map[string]watch{}
	highest := map[string]string{}
	var found []pending
	limited := false
	for i, cv := range chosen {
		pos := cmp.Or(st.Positions[cv.ID], fallback)
		msgs, err := c.history(ctx, token, cv.ID, pos)
		if errors.Is(err, errRateLimited) {
			limited = true
			break
		}
		if err != nil && !skippable(err) {
			return syncer.Batch{}, refusal(err)
		}
		if i >= len(chosen)-ring {
			st.Rotation = cv.ID
		}
		if err != nil {
			// A conversation that went away or cannot be read is left for the next listing to drop.
			continue
		}
		highest[cv.ID] = pos
		byTS := map[string]*message{}
		for _, m := range msgs {
			highest[cv.ID] = later(highest[cv.ID], m.TS)
			byTS[m.TS] = &m
			if m.ReplyCount > 0 && m.ThreadTS == m.TS && m.LatestReply != "" {
				parents[threadKey(cv.ID, m.TS)] = watch{conv: cv, parent: &m, th: thread{TS: m.TS, Seen: m.TS, Active: m.LatestReply}}
			}
			if !kept[m.Subtype] || m.Hidden {
				continue
			}
			at, _ := micros(m.TS)
			p := pending{conv: cv, msg: m, at: at}
			if m.ThreadTS != "" && m.ThreadTS != m.TS {
				p.parent = byTS[m.ThreadTS]
			}
			found = append(found, p)
		}
	}

	lookbacks, err := c.lookBack(ctx, token, convs, &st, parents, limited)
	if err != nil {
		return syncer.Batch{}, err
	}

	cutoff, _ := micros(formatTS(c.Now().Add(-threadTTL)))
	threads, tracked := watches(st.Threads, parents, listed, cutoff)
	for i := range threads[:min(len(threads), maxThreadReads-lookbacks)] {
		w := &threads[i]
		head, msgs, err := c.replies(ctx, token, w.conv.ID, w.th.TS, w.th.Seen)
		if errors.Is(err, errRateLimited) {
			break
		}
		if err != nil && !skippable(err) {
			return syncer.Batch{}, refusal(err)
		}
		if err != nil {
			// A thread whose parent was deleted, or whose conversation cannot be read, is no longer watched.
			w.gone = true
			continue
		}
		w.th.Checked = c.Now().Unix()
		w.read = w.th.Seen
		if head == nil {
			head = w.parent
		}
		for _, m := range msgs {
			w.read = later(w.read, m.TS)
			if !kept[m.Subtype] || m.Hidden || m.Subtype == "thread_broadcast" {
				// Broadcasts also reach the channel, so history hands them over.
				continue
			}
			at, _ := micros(m.TS)
			found = append(found, pending{conv: w.conv, msg: m, parent: head, at: at, thread: w.th.TS})
		}
		w.th.Active = later(w.th.Active, w.read)
	}

	slices.SortStableFunc(found, func(a, b pending) int {
		return cmp.Or(cmp.Compare(a.at, b.at), strings.Compare(a.conv.ID, b.conv.ID))
	})
	taken := found[:min(len(found), MaxMessages)]
	maps.Copy(st.Positions, highest)
	lastTaken := map[string]string{}
	lastReply := map[string]string{}
	for _, p := range taken {
		if p.thread != "" {
			lastReply[threadKey(p.conv.ID, p.thread)] = p.msg.TS
			continue
		}
		lastTaken[p.conv.ID] = p.msg.TS
	}
	held := map[string]bool{}
	for _, p := range found[len(taken):] {
		if p.thread != "" {
			held[threadKey(p.conv.ID, p.thread)] = true
			continue
		}
		if ts, ok := lastTaken[p.conv.ID]; ok {
			st.Positions[p.conv.ID] = ts
		} else {
			st.Positions[p.conv.ID] = cmp.Or(prev[p.conv.ID], fallback)
		}
	}
	if complete {
		maps.DeleteFunc(st.Positions, func(id, _ string) bool {
			_, ok := listed[id]
			return !ok
		})
		maps.DeleteFunc(st.Looked, func(id string, _ int64) bool {
			_, ok := listed[id]
			return !ok
		})
		tracked = map[string][]thread{}
	}
	for _, w := range threads {
		if w.gone {
			continue
		}
		if w.read != "" {
			key := threadKey(w.conv.ID, w.th.TS)
			switch {
			case !held[key]:
				w.th.Seen = w.read
			case lastReply[key] != "":
				w.th.Seen = lastReply[key]
			}
		}
		tracked[w.conv.ID] = append(tracked[w.conv.ID], w.th)
	}
	st.Threads = bound(tracked)

	names := c.resolver(ctx, token, me.TeamID)
	out := make([]ingest.Message, 0, len(taken))
	for _, p := range taken {
		out = append(out, c.convert(p, me, names))
	}
	next, err := json.Marshal(st)
	if err != nil {
		return syncer.Batch{}, err
	}
	return syncer.Batch{Messages: out, Cursor: string(next)}, nil
}
