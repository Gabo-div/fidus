package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const token = "xoxp-test-token"

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

type fake struct {
	t           *testing.T
	mu          sync.Mutex
	authError   string
	scopeError  string
	failStatus  int
	convs       []map[string]any
	history     map[string][]map[string]any
	users       map[string]string
	limited     map[string]bool
	calls       map[string]int
	oldest      map[string]string
	historyRead []string
	// historyOldest is the oldest of every first-page history read, in order.
	historyOldest []string

	replies        map[string][]map[string]any
	limitedReplies bool
	repliesRead    []string
	repliesOldest  map[string]string
}

func newFake(t *testing.T) *fake {
	return &fake{t: t, history: map[string][]map[string]any{}, users: map[string]string{}, limited: map[string]bool{}, calls: map[string]int{}, oldest: map[string]string{}, replies: map[string][]map[string]any{}, repliesOldest: map[string]string{}}
}

func (f *fake) write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	method := strings.TrimPrefix(r.URL.Path, "/")
	f.calls[method]++
	if got := r.Header.Get("Authorization"); got != "Bearer "+token {
		f.t.Errorf("%s: Authorization = %q", method, got)
	}
	if strings.Contains(r.URL.RawQuery, "xoxp") {
		f.t.Errorf("%s: token sent in the query", method)
	}
	if f.failStatus != 0 {
		w.WriteHeader(f.failStatus)
		return
	}
	if f.authError != "" {
		f.write(w, map[string]any{"ok": false, "error": f.authError})
		return
	}
	q := r.URL.Query()
	switch method {
	case "auth.test":
		f.write(w, map[string]any{"ok": true, "url": "https://acme.slack.com/", "team": "Acme", "user": "gabo", "team_id": "T1", "user_id": "UME"})
	case "users.conversations":
		if f.scopeError != "" {
			f.write(w, map[string]any{"ok": false, "error": "missing_scope", "needed": f.scopeError, "provided": "channels:read"})
			return
		}
		if q.Get("types") != "public_channel,private_channel,mpim,im" || q.Get("exclude_archived") != "true" {
			f.t.Errorf("users.conversations params = %v", q)
		}
		start, _ := strconv.Atoi(q.Get("cursor"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 999 {
			f.t.Errorf("users.conversations limit = %d", limit)
		}
		limit = min(limit, 2)
		end := min(start+limit, len(f.convs))
		next := ""
		if end < len(f.convs) {
			next = strconv.Itoa(end)
		}
		f.write(w, map[string]any{"ok": true, "channels": f.convs[start:end], "response_metadata": map[string]any{"next_cursor": next}})
	case "conversations.history":
		ch := q.Get("channel")
		f.historyRead = append(f.historyRead, ch)
		if f.limited[ch] {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if q.Get("cursor") == "" {
			f.oldest[ch] = q.Get("oldest")
			f.historyOldest = append(f.historyOldest, q.Get("oldest"))
		}
		oldest, _ := strconv.ParseFloat(q.Get("oldest"), 64)
		var msgs []map[string]any
		for _, m := range f.history[ch] {
			ts, _ := strconv.ParseFloat(m["ts"].(string), 64)
			if ts > oldest {
				msgs = append(msgs, f.decorate(ch, m))
			}
		}
		slices.SortFunc(msgs, func(a, b map[string]any) int { return strings.Compare(b["ts"].(string), a["ts"].(string)) })
		start, _ := strconv.Atoi(q.Get("cursor"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		end := min(start+limit, len(msgs))
		next := ""
		if end < len(msgs) {
			next = strconv.Itoa(end)
		}
		f.write(w, map[string]any{"ok": true, "messages": msgs[start:end], "has_more": next != "", "response_metadata": map[string]any{"next_cursor": next}})
	case "conversations.replies":
		ch, parent := q.Get("channel"), q.Get("ts")
		key := ch + ":" + parent
		f.repliesRead = append(f.repliesRead, key)
		if f.limitedReplies {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if q.Get("cursor") == "" {
			f.repliesOldest[key] = q.Get("oldest")
		}
		var head map[string]any
		for _, m := range f.history[ch] {
			if m["ts"] == parent {
				head = f.decorate(ch, m)
			}
		}
		rs, ok := f.replies[key]
		if !ok || head == nil {
			f.write(w, map[string]any{"ok": false, "error": "thread_not_found"})
			return
		}
		oldest, _ := strconv.ParseFloat(q.Get("oldest"), 64)
		var later []map[string]any
		for _, r := range rs {
			ts, _ := strconv.ParseFloat(r["ts"].(string), 64)
			if ts > oldest {
				later = append(later, r)
			}
		}
		slices.SortFunc(later, func(a, b map[string]any) int { return strings.Compare(a["ts"].(string), b["ts"].(string)) })
		msgs := append([]map[string]any{head}, later...)
		start, _ := strconv.Atoi(q.Get("cursor"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 || limit > 999 {
			f.t.Errorf("conversations.replies limit = %d", limit)
		}
		end := min(start+limit, len(msgs))
		next := ""
		if end < len(msgs) {
			next = strconv.Itoa(end)
		}
		f.write(w, map[string]any{"ok": true, "messages": msgs[start:end], "has_more": next != "", "response_metadata": map[string]any{"next_cursor": next}})
	case "users.info":
		id := q.Get("user")
		name, ok := f.users[id]
		if !ok {
			f.write(w, map[string]any{"ok": false, "error": "user_not_found"})
			return
		}
		f.write(w, map[string]any{"ok": true, "user": map[string]any{"id": id, "name": strings.ToLower(name), "real_name": name, "profile": map[string]any{"real_name": name, "display_name": ""}}})
	default:
		f.t.Errorf("unexpected Slack method %q: the connector only reads", method)
		w.WriteHeader(http.StatusNotFound)
	}
}

// decorate adds the thread fields Slack puts on a parent: thread_ts, reply_count and latest_reply.
func (f *fake) decorate(ch string, m map[string]any) map[string]any {
	rs := f.replies[ch+":"+m["ts"].(string)]
	if len(rs) == 0 {
		return m
	}
	out := maps.Clone(m)
	latest := ""
	for _, r := range rs {
		latest = max(latest, r["ts"].(string))
	}
	out["thread_ts"], out["reply_count"], out["latest_reply"] = m["ts"], len(rs), latest
	return out
}

func (f *fake) connector(t *testing.T) *Connector {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := New(srv.Client(), func() time.Time { return now })
	c.Base = srv.URL
	return c
}

func creds() []byte {
	b, _ := json.Marshal(connect.Fields{"token": token})
	return b
}

func ts(t time.Time, seq int) string {
	return fmt.Sprintf("%d.%06d", t.Unix(), seq)
}

func TestVerifyRefusesTokensThatAreNotUserTokens(t *testing.T) {
	f := newFake(t)
	c := f.connector(t)
	for _, tok := range []string{"", "xoxb-bot", "abc"} {
		_, err := c.Verify(context.Background(), connect.Fields{"token": tok})
		if !connect.IsRefused(err) || !strings.Contains(err.Error(), "xoxp-") {
			t.Fatalf("Verify(%q) = %v, want a refusal asking for xoxp-", tok, err)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v, want none", f.calls)
	}
}

func TestVerifyNamesTheAccount(t *testing.T) {
	f := newFake(t)
	acc, err := f.connector(t).Verify(context.Background(), connect.Fields{"token": token})
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != "T1:UME" || acc.Name != "gabo (Acme)" {
		t.Fatalf("account = %+v", acc)
	}
}

func TestVerifyRefusesRevokedTokens(t *testing.T) {
	for _, code := range []string{"invalid_auth", "not_authed", "token_revoked"} {
		f := newFake(t)
		f.authError = code
		_, err := f.connector(t).Verify(context.Background(), connect.Fields{"token": token})
		if !connect.IsRefused(err) || strings.Contains(err.Error(), token) {
			t.Fatalf("%s: err = %v, want a refusal without the token", code, err)
		}
	}
}

func TestVerifyNamesAMissingScope(t *testing.T) {
	f := newFake(t)
	f.scopeError = "im:read"
	_, err := f.connector(t).Verify(context.Background(), connect.Fields{"token": token})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "im:read") {
		t.Fatalf("err = %v, want a refusal naming im:read", err)
	}
}

func TestVerifyReportsOtherFailuresAsErrors(t *testing.T) {
	f := newFake(t)
	f.failStatus = http.StatusInternalServerError
	_, err := f.connector(t).Verify(context.Background(), connect.Fields{"token": token})
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v, want a plain error", err)
	}
	f.failStatus = 0
	f.authError = "fatal_error"
	_, err = f.connector(t).Verify(context.Background(), connect.Fields{"token": token})
	if err == nil || connect.IsRefused(err) {
		t.Fatalf("err = %v, want a plain error", err)
	}
}

func workspace(t *testing.T) *fake {
	f := newFake(t)
	f.users = map[string]string{"UME": "Gabriel", "UANA": "Ana Ruiz", "UBOB": "Bob Lee"}
	f.convs = []map[string]any{
		{"id": "C1", "name": "general", "is_channel": true},
		{"id": "D1", "is_im": true, "user": "UANA"},
		{"id": "G1", "name": "mpdm-gabo--ana--bob-1", "is_mpim": true},
	}
	hour := now.Add(-time.Hour)
	f.history["C1"] = []map[string]any{
		{"type": "message", "user": "UANA", "text": "Hi <@UBOB>, see <#C2|random> and <https://x.example/doc|the doc> &amp; <https://y.example>", "ts": ts(hour, 1)},
		{"type": "message", "subtype": "channel_join", "user": "UBOB", "text": "<@UBOB> has joined the channel", "ts": ts(hour, 2)},
		{"type": "message", "subtype": "bot_message", "bot_id": "B1", "username": "Deploy Bot", "text": "Deploy finished", "ts": ts(hour, 3)},
		{"type": "message", "user": "UME", "text": "Here", "files": []any{map[string]any{"name": "plan.pdf"}}, "ts": ts(hour, 4)},
	}
	f.history["D1"] = []map[string]any{
		{"type": "message", "user": "UANA", "text": "Can you send the report by Friday?", "ts": ts(hour.Add(time.Minute), 1)},
	}
	f.history["G1"] = []map[string]any{
		{"type": "message", "user": "UBOB", "text": "Lunch?", "ts": ts(hour.Add(2*time.Minute), 1)},
	}
	return f
}

func byID(msgs []ingest.Message) map[string]ingest.Message {
	out := map[string]ingest.Message{}
	for _, m := range msgs {
		out[m.ExternalID] = m
	}
	return out
}

func TestPollReadsNewMessagesFromEveryConversation(t *testing.T) {
	f := workspace(t)
	c := f.connector(t)
	batch, err := c.Poll(context.Background(), sources.Source{ID: 1, Kind: sources.KindSlack}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if batch.Credentials != nil {
		t.Fatal("credentials must not change")
	}
	if len(batch.Messages) != 5 {
		t.Fatalf("got %d messages, want 5 (join skipped): %+v", len(batch.Messages), batch.Messages)
	}
	for i := 1; i < len(batch.Messages); i++ {
		if batch.Messages[i].SentAt.Before(batch.Messages[i-1].SentAt) {
			t.Fatal("messages are not oldest first")
		}
	}
	hour := now.Add(-time.Hour)
	got := byID(batch.Messages)
	first := got["C1:"+ts(hour, 1)]
	want := ingest.Message{
		ExternalID: "C1:" + ts(hour, 1), ChatRef: "C1", ChatName: "#general", ChatKind: sources.ChatGroup,
		Author: "Ana Ruiz", Body: "Hi @Bob Lee, see #random and the doc (https://x.example/doc) & https://y.example",
		Link: "https://acme.slack.com/archives/C1/p" + strings.ReplaceAll(ts(hour, 1), ".", ""), SentAt: time.Unix(hour.Unix(), 1000), Kind: tasks.ContextMessage,
	}
	if !first.SentAt.Equal(want.SentAt) {
		t.Fatalf("SentAt = %v, want %v", first.SentAt, want.SentAt)
	}
	first.SentAt = want.SentAt
	if fmt.Sprint(first) != fmt.Sprint(want) {
		t.Fatalf("message =\n%+v\nwant\n%+v", first, want)
	}
	if bot := got["C1:"+ts(hour, 3)]; bot.Author != "Deploy Bot" || bot.Body != "Deploy finished" {
		t.Fatalf("bot message = %+v", bot)
	}
	if mine := got["C1:"+ts(hour, 4)]; !mine.FromOwner || mine.Author != "Gabriel" || mine.Body != "Here\n[file: plan.pdf]" {
		t.Fatalf("own message = %+v", mine)
	}
	if dm := got["D1:"+ts(hour.Add(time.Minute), 1)]; dm.ChatName != "Ana Ruiz" || dm.ChatKind != sources.ChatPerson || dm.FromOwner {
		t.Fatalf("dm = %+v", dm)
	}
	if g := got["G1:"+ts(hour.Add(2*time.Minute), 1)]; g.ChatName != "ana, bob" || g.ChatKind != sources.ChatGroup || g.Author != "Bob Lee" {
		t.Fatalf("group dm = %+v", g)
	}
	since := ts(now.Add(-24*time.Hour), 0)
	for _, ch := range []string{"C1", "D1", "G1"} {
		if f.oldest[ch] != since {
			t.Fatalf("%s oldest = %q, want 24 hours back %q", ch, f.oldest[ch], since)
		}
	}
	if len(batch.Cursor) > 300 {
		t.Fatalf("cursor is too large: %d bytes", len(batch.Cursor))
	}
	if f.calls["users.conversations"] != 2 {
		t.Fatalf("users.conversations pages = %d, want 2", f.calls["users.conversations"])
	}
}

func TestPollResumesEachConversationWhereItStopped(t *testing.T) {
	f := workspace(t)
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(-time.Minute)
	f.history["D1"] = append(f.history["D1"], map[string]any{"type": "message", "user": "UANA", "text": "Any news?", "ts": ts(later, 1)})
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 1 || second.Messages[0].Body != "Any news?" {
		t.Fatalf("second poll = %+v, want only the new message", second.Messages)
	}
	if f.oldest["C1"] != ts(now.Add(-time.Hour), 4) {
		t.Fatalf("C1 resumed from %q", f.oldest["C1"])
	}
	if f.calls["users.info"] != 3 {
		t.Fatalf("users.info calls = %d, want 3 (cached across polls)", f.calls["users.info"])
	}
}

func TestPollCapsMessagesWithoutGaps(t *testing.T) {
	f := workspace(t)
	f.convs = f.convs[:1]
	f.history["C1"] = nil
	start := now.Add(-3 * time.Hour)
	for i := range 150 {
		f.history["C1"] = append(f.history["C1"], map[string]any{"type": "message", "user": "UANA", "text": "m" + strconv.Itoa(i), "ts": ts(start.Add(time.Duration(i)*time.Second), 0)})
	}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != MaxMessages || first.Messages[0].Body != "m0" || first.Messages[99].Body != "m99" {
		t.Fatalf("first poll: %d messages, from %q", len(first.Messages), first.Messages[0].Body)
	}
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 50 || second.Messages[0].Body != "m100" {
		t.Fatalf("second poll: %d messages, from %+v", len(second.Messages), second.Messages[:1])
	}
}

func TestPollKeepsOtherConversationsInPlaceWhenCapped(t *testing.T) {
	f := workspace(t)
	f.history["C1"] = nil
	start := now.Add(-3 * time.Hour)
	for i := range 120 {
		f.history["C1"] = append(f.history["C1"], map[string]any{"type": "message", "user": "UANA", "text": "m" + strconv.Itoa(i), "ts": ts(start.Add(time.Duration(i)*time.Second), 0)})
	}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != MaxMessages {
		t.Fatalf("first poll: %d messages", len(first.Messages))
	}
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range append(first.Messages, second.Messages...) {
		seen[m.ExternalID] = true
	}
	if len(seen) != 122 {
		t.Fatalf("read %d distinct messages over two polls, want 122", len(seen))
	}
}

func TestPollRotatesWhenThereAreManyConversations(t *testing.T) {
	f := workspace(t)
	f.convs = nil
	for i := range MaxConversations + 5 {
		f.convs = append(f.convs, map[string]any{"id": fmt.Sprintf("C%03d", i), "name": fmt.Sprintf("c%d", i), "is_channel": true})
	}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.historyRead) != MaxConversations {
		t.Fatalf("read %d conversations, want %d", len(f.historyRead), MaxConversations)
	}
	f.historyRead = nil
	if _, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor); err != nil {
		t.Fatal(err)
	}
	for i := MaxConversations; i < MaxConversations+5; i++ {
		if !slices.Contains(f.historyRead, fmt.Sprintf("C%03d", i)) {
			t.Fatalf("second poll did not reach C%03d: %v", i, f.historyRead)
		}
	}
}

func TestPollStopsReadingWhenRateLimited(t *testing.T) {
	f := workspace(t)
	f.limited["D1"] = true
	c := f.connector(t)
	batch, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range batch.Messages {
		if m.ChatRef == "D1" {
			t.Fatal("got messages from a rate limited conversation")
		}
	}
	f.limited["D1"] = false
	again, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), batch.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(again.Messages, func(m ingest.Message) bool { return m.ChatRef == "D1" }) {
		t.Fatal("the rate limited conversation was not read on the next poll")
	}
}

func TestPollFailsWithoutLeakingTheToken(t *testing.T) {
	f := workspace(t)
	f.authError = "token_revoked"
	_, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
	_, err = f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, []byte("{}"), "")
	if err == nil {
		t.Fatal("polled without a token")
	}
}

func TestPollTrimsTheStoredTokenLikeVerify(t *testing.T) {
	f := workspace(t)
	stored, _ := json.Marshal(connect.Fields{"token": " " + token + "\n"})
	batch, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, stored, "")
	if err != nil {
		t.Fatalf("Poll with a token Verify accepted: %v", err)
	}
	if len(batch.Messages) != 5 {
		t.Fatalf("got %d messages, want 5", len(batch.Messages))
	}
	blank, _ := json.Marshal(connect.Fields{"token": " \n"})
	if _, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, blank, ""); err == nil {
		t.Fatal("polled with a blank token")
	}
}

func TestPollCutsLongBodies(t *testing.T) {
	f := workspace(t)
	f.convs = f.convs[1:2]
	f.history["D1"] = []map[string]any{{"type": "message", "user": "UANA", "text": strings.Repeat("é", 5000), "ts": ts(now.Add(-time.Hour), 1)}}
	batch, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(batch.Messages[0].Body)); n > MaxBody+1 {
		t.Fatalf("body has %d runes", n)
	}
}

func TestPollIgnoresAMalformedCursor(t *testing.T) {
	f := workspace(t)
	if _, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, creds(), "not json"); err != nil {
		t.Fatal(err)
	}
	if f.oldest["C1"] != ts(now.Add(-24*time.Hour), 0) {
		t.Fatalf("oldest = %q", f.oldest["C1"])
	}
}

func TestPlainText(t *testing.T) {
	names := func(id string) string { return map[string]string{"U1": "Ana"}[id] }
	for in, want := range map[string]string{
		"<@U1> hi":                              "@Ana hi",
		"<@U2|bob> hi":                          "@bob hi",
		"<@U9>":                                 "@U9",
		"<#C1|general>":                         "#general",
		"<#C1>":                                 "#C1",
		"<!here> <!channel>":                    "@here @channel",
		"<!subteam^S1|@devs>":                   "@devs",
		"<!date^1392734382^{date}|Feb 18>":      "Feb 18",
		"<mailto:a@b.c|a@b.c>":                  "a@b.c",
		"<https://a.example|https://a.example>": "https://a.example",
		"1 &lt; 2 &amp;&amp; 3 &gt; 2":          "1 < 2 && 3 > 2",
		"unclosed <https://a.example":           "unclosed <https://a.example",
	} {
		if got := plainText(in, names); got != want {
			t.Errorf("plainText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestManifestOnlyAsksToRead(t *testing.T) {
	for _, scope := range []string{"channels:read", "channels:history", "groups:read", "groups:history", "im:read", "im:history", "mpim:read", "mpim:history", "users:read"} {
		if !strings.Contains(Manifest, "- "+scope+"\n") {
			t.Errorf("manifest lacks %s", scope)
		}
	}
	for _, bad := range []string{"write", "bot", "chat:", "reactions", "admin"} {
		if strings.Contains(Manifest, bad) {
			t.Errorf("manifest mentions %q", bad)
		}
	}
}

func reply(ch, parent, user, text, at string) map[string]any {
	return map[string]any{"type": "message", "user": user, "text": text, "ts": at, "thread_ts": parent, "parent_user_id": "UANA"}
}

func threadLink(ch, at, parent string) string {
	return "https://acme.slack.com/archives/" + ch + "/p" + strings.ReplaceAll(at, ".", "") + "?thread_ts=" + parent
}

func TestPollReadsThreadReplies(t *testing.T) {
	f := workspace(t)
	hour := now.Add(-time.Hour)
	parent := ts(hour, 1)
	first, second, broadcast := ts(hour.Add(10*time.Minute), 1), ts(hour.Add(20*time.Minute), 1), ts(hour.Add(30*time.Minute), 1)
	shipped := map[string]any{"type": "message", "subtype": "thread_broadcast", "user": "UBOB", "text": "Shipped", "ts": broadcast, "thread_ts": parent}
	f.replies["C1:"+parent] = []map[string]any{
		reply("C1", parent, "UBOB", "On it", first),
		reply("C1", parent, "UME", "Thanks", second),
		shipped,
	}
	f.history["C1"] = append(f.history["C1"], shipped)
	batch, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 8 {
		t.Fatalf("got %d messages, want 8 (5 top level, 2 replies, 1 broadcast once)", len(batch.Messages))
	}
	got := byID(batch.Messages)
	if len(got) != 8 {
		t.Fatalf("a message came twice: %d distinct", len(got))
	}
	r := got["C1:"+first]
	if r.Author != "Bob Lee" || r.Body != "On it" || r.ChatRef != "C1" || r.ChatName != "#general" || r.Link != threadLink("C1", first, parent) {
		t.Fatalf("reply = %+v", r)
	}
	if r.ReplyTo == nil || r.ReplyTo.Author != "Ana Ruiz" || !strings.HasPrefix(r.ReplyTo.Body, "Hi @Bob Lee") {
		t.Fatalf("reply to = %+v", r.ReplyTo)
	}
	if mine := got["C1:"+second]; !mine.FromOwner || mine.ReplyTo == nil {
		t.Fatalf("own reply = %+v", mine)
	}
	for i := 1; i < len(batch.Messages); i++ {
		if batch.Messages[i].SentAt.Before(batch.Messages[i-1].SentAt) {
			t.Fatal("messages are not oldest first")
		}
	}
}

func TestPollReadsNewRepliesInThreadsOlderThanThePosition(t *testing.T) {
	f := workspace(t)
	hour := now.Add(-time.Hour)
	parent, old := ts(hour, 1), ts(hour.Add(10*time.Minute), 1)
	key := "C1:" + parent
	f.replies[key] = []map[string]any{reply("C1", parent, "UBOB", "On it", old)}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	fresh := ts(now.Add(-time.Minute), 1)
	f.replies[key] = append(f.replies[key], reply("C1", parent, "UBOB", "Done", fresh))
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 1 || second.Messages[0].ExternalID != "C1:"+fresh {
		t.Fatalf("second poll = %+v, want only the new reply", second.Messages)
	}
	if m := second.Messages[0]; m.ReplyTo == nil || m.ReplyTo.Author != "Ana Ruiz" || m.Link != threadLink("C1", fresh, parent) {
		t.Fatalf("new reply = %+v", m)
	}
	if f.repliesOldest[key] != old {
		t.Fatalf("thread resumed from %q, want %q", f.repliesOldest[key], old)
	}
}

func TestPollCapsThreadReadsAndCatchesUpLater(t *testing.T) {
	f := workspace(t)
	f.convs = f.convs[:1]
	f.history["C1"] = nil
	start := now.Add(-3 * time.Hour)
	for i := range 30 {
		parent := ts(start.Add(time.Duration(i)*time.Minute), 0)
		f.history["C1"] = append(f.history["C1"], map[string]any{"type": "message", "user": "UANA", "text": "p" + strconv.Itoa(i), "ts": parent})
		f.replies["C1:"+parent] = []map[string]any{reply("C1", parent, "UBOB", "r"+strconv.Itoa(i), ts(start.Add(time.Duration(i)*time.Minute+time.Second), 0))}
	}
	c := f.connector(t)
	seen := map[string]bool{}
	cursor := ""
	for poll := range 2 {
		f.repliesRead = nil
		batch, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.repliesRead) > maxThreadReads {
			t.Fatalf("poll %d read %d threads, want at most %d", poll, len(f.repliesRead), maxThreadReads)
		}
		for _, m := range batch.Messages {
			seen[m.Body] = true
		}
		cursor = batch.Cursor
	}
	for i := range 30 {
		if !seen["r"+strconv.Itoa(i)] {
			t.Fatalf("reply r%d was never read", i)
		}
	}
}

func TestPollCapsRepliesWithoutGaps(t *testing.T) {
	f := workspace(t)
	f.convs = f.convs[:1]
	start := now.Add(-3 * time.Hour)
	parent := ts(start, 0)
	f.history["C1"] = []map[string]any{{"type": "message", "user": "UANA", "text": "parent", "ts": parent}}
	for i := range 150 {
		f.replies["C1:"+parent] = append(f.replies["C1:"+parent], reply("C1", parent, "UBOB", "r"+strconv.Itoa(i), ts(start.Add(time.Duration(i+1)*time.Second), 0)))
	}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != MaxMessages || first.Messages[0].Body != "parent" || first.Messages[99].Body != "r98" {
		t.Fatalf("first poll: %d messages", len(first.Messages))
	}
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 51 || second.Messages[0].Body != "r99" || second.Messages[50].Body != "r149" {
		t.Fatalf("second poll: %d messages, from %+v", len(second.Messages), second.Messages[:min(1, len(second.Messages))])
	}
}

func TestPollStopsReadingRepliesWhenRateLimited(t *testing.T) {
	f := workspace(t)
	hour := now.Add(-time.Hour)
	parent := ts(hour, 1)
	f.replies["C1:"+parent] = []map[string]any{reply("C1", parent, "UBOB", "On it", ts(hour.Add(10*time.Minute), 1))}
	f.replies["D1:"+ts(hour.Add(time.Minute), 1)] = []map[string]any{reply("D1", ts(hour.Add(time.Minute), 1), "UME", "Yes", ts(hour.Add(11*time.Minute), 1))}
	f.limitedReplies = true
	c := f.connector(t)
	batch, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Messages) != 5 {
		t.Fatalf("got %d messages, want the 5 top level ones", len(batch.Messages))
	}
	if len(f.repliesRead) != 1 {
		t.Fatalf("read %d threads after a 429, want to stop after the first", len(f.repliesRead))
	}
	f.limitedReplies = false
	again, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), batch.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Messages) != 2 || again.Messages[0].Body != "On it" || again.Messages[1].Body != "Yes" {
		t.Fatalf("next poll = %+v, want both replies", again.Messages)
	}
}

func TestPollForgetsQuietThreads(t *testing.T) {
	f := workspace(t)
	hour := now.Add(-time.Hour)
	parent := ts(hour, 1)
	f.replies["C1:"+parent] = []map[string]any{reply("C1", parent, "UBOB", "On it", ts(hour.Add(10*time.Minute), 1))}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	f.repliesRead = nil
	c.Now = func() time.Time { return now.Add(threadTTL + time.Hour) }
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.repliesRead) != 0 {
		t.Fatalf("read quiet threads %v", f.repliesRead)
	}
	var st state
	if err := json.Unmarshal([]byte(second.Cursor), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Threads) != 0 {
		t.Fatalf("cursor still tracks %v", st.Threads)
	}
}

func TestPollBoundsTrackedThreads(t *testing.T) {
	f := workspace(t)
	start := now.Add(-3 * time.Hour)
	for _, ch := range []string{"C1", "D1", "G1"} {
		f.history[ch] = nil
		for i := range 30 {
			parent := ts(start.Add(time.Duration(i)*time.Minute), 0)
			f.history[ch] = append(f.history[ch], map[string]any{"type": "message", "user": "UANA", "text": "p", "ts": parent})
			f.replies[ch+":"+parent] = []map[string]any{reply(ch, parent, "UBOB", "r", ts(start.Add(time.Duration(i)*time.Minute+time.Second), 0))}
		}
	}
	c := f.connector(t)
	cursor := ""
	for range 3 {
		batch, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		cursor = batch.Cursor
		var st state
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			t.Fatal(err)
		}
		total := 0
		for ch, threads := range st.Threads {
			if len(threads) > maxThreadsPerConversation {
				t.Fatalf("%s tracks %d threads", ch, len(threads))
			}
			total += len(threads)
		}
		if total > maxThreads {
			t.Fatalf("cursor tracks %d threads", total)
		}
		if len(cursor) > 8000 {
			t.Fatalf("cursor is %d bytes", len(cursor))
		}
	}
}

func TestConnectorServesItsManifest(t *testing.T) {
	var c connect.Connector = New(nil, nil)
	m, ok := c.(connect.Manifester)
	if !ok {
		t.Fatal("the Slack connector does not serve a manifest")
	}
	if m.Manifest() != Manifest {
		t.Fatal("served manifest differs from Manifest")
	}
}

func TestPollLooksBackForThreadsThatStartLater(t *testing.T) {
	f := workspace(t)
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	parent := ts(now.Add(-time.Hour), 1)
	clock := now.Add(lookbackEvery + time.Minute)
	c.Now = func() time.Time { return clock }
	answer := ts(clock.Add(-time.Minute), 1)
	f.replies["C1:"+parent] = []map[string]any{reply("C1", parent, "UBOB", "Late answer", answer)}
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 1 || second.Messages[0].ExternalID != "C1:"+answer {
		t.Fatalf("second poll = %+v, want only the late reply", second.Messages)
	}
	if m := second.Messages[0]; m.ReplyTo == nil || m.ReplyTo.Author != "Ana Ruiz" || m.Link != threadLink("C1", answer, parent) {
		t.Fatalf("late reply = %+v", m)
	}
	if !slices.Contains(f.historyOldest, formatTS(clock.Add(-lookbackWindow))) {
		t.Fatalf("no look-back over the last %v: %v", lookbackWindow, f.historyOldest)
	}
	var before, after state
	_ = json.Unmarshal([]byte(first.Cursor), &before)
	_ = json.Unmarshal([]byte(second.Cursor), &after)
	if fmt.Sprint(before.Positions) != fmt.Sprint(after.Positions) {
		t.Fatalf("look-back moved positions: %v -> %v", before.Positions, after.Positions)
	}
	f.historyOldest = nil
	third, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), second.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Messages) != 0 || slices.Contains(f.historyOldest, formatTS(clock.Add(-lookbackWindow))) {
		t.Fatalf("third poll looked back again or repeated: %+v, %v", third.Messages, f.historyOldest)
	}
}

func TestPollKeepsLookBackStateWhenRateLimited(t *testing.T) {
	f := workspace(t)
	f.convs = f.convs[:1]
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	parent := ts(now.Add(-time.Hour), 1)
	clock := now.Add(lookbackEvery + time.Minute)
	c.Now = func() time.Time { return clock }
	f.replies["C1:"+parent] = []map[string]any{reply("C1", parent, "UBOB", "Late answer", ts(clock.Add(-time.Minute), 1))}
	f.limited["C1"] = true
	second, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), first.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 0 {
		t.Fatalf("rate limited poll = %+v", second.Messages)
	}
	f.limited["C1"] = false
	third, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), second.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Messages) != 1 || third.Messages[0].Body != "Late answer" {
		t.Fatalf("poll after the 429 = %+v, want the late reply", third.Messages)
	}
}

func TestPollCapsLookBacks(t *testing.T) {
	f := workspace(t)
	f.convs = nil
	for i := range MaxConversations + 5 {
		f.convs = append(f.convs, map[string]any{"id": fmt.Sprintf("C%03d", i), "name": fmt.Sprintf("c%d", i), "is_channel": true})
	}
	c := f.connector(t)
	first, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	clock := now.Add(lookbackEvery + time.Minute)
	c.Now = func() time.Time { return clock }
	looked := map[string]bool{}
	cursor := first.Cursor
	for poll := range 10 {
		f.historyOldest, f.historyRead = nil, nil
		batch, err := c.Poll(context.Background(), sources.Source{ID: 1}, creds(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		cursor = batch.Cursor
		n := 0
		for i, oldest := range f.historyOldest {
			if oldest == formatTS(clock.Add(-lookbackWindow)) {
				n++
				looked[f.historyRead[i]] = true
			}
		}
		if n > maxLookbacks {
			t.Fatalf("poll %d looked back %d times, want at most %d", poll, n, maxLookbacks)
		}
	}
	if len(looked) != len(f.convs) {
		t.Fatalf("looked back at %d of %d conversations", len(looked), len(f.convs))
	}
}

func TestChatsListsConversationsAsPollNamesThem(t *testing.T) {
	f := workspace(t)
	updated := now.Add(-2 * time.Hour).Truncate(time.Millisecond)
	f.convs[0]["updated"] = updated.UnixMilli()
	c := f.connector(t)
	chats, err := c.Chats(context.Background(), connect.Fields{"token": " " + token + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls["conversations.history"] != 0 || f.calls["conversations.replies"] != 0 {
		t.Fatalf("calls = %v, listing must not read messages", f.calls)
	}
	got := map[string]sources.Chat{}
	for _, ch := range chats {
		got[ch.Ref] = ch
	}
	if len(chats) != 3 || len(got) != 3 {
		t.Fatalf("chats = %+v, want C1, D1 and G1", chats)
	}
	if ch := got["C1"]; ch.Name != "#general" || ch.Kind != sources.ChatGroup || ch.LastMessageAt == nil || !ch.LastMessageAt.Equal(updated) {
		t.Fatalf("channel = %+v, want last activity %v", ch, updated)
	}
	if ch := got["D1"]; ch.Name != "Ana Ruiz" || ch.Kind != sources.ChatPerson || ch.LastMessageAt != nil {
		t.Fatalf("dm = %+v", ch)
	}
	if ch := got["G1"]; ch.Name != "ana, bob" || ch.Kind != sources.ChatGroup {
		t.Fatalf("group dm = %+v", ch)
	}

	batch, err := f.connector(t).Poll(context.Background(), sources.Source{ID: 1}, creds(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range batch.Messages {
		ch, ok := got[m.ChatRef]
		if !ok || ch.Name != m.ChatName || ch.Kind != m.ChatKind {
			t.Fatalf("Poll names %s %q (%s), Chats has %+v", m.ChatRef, m.ChatName, m.ChatKind, ch)
		}
	}
}

func TestChatsRefusesWhatPollRefuses(t *testing.T) {
	f := workspace(t)
	c := f.connector(t)
	if _, err := c.Chats(context.Background(), connect.Fields{"token": " \n"}); err == nil {
		t.Fatal("listed with a blank token")
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %v, want none without a token", f.calls)
	}
	f.authError = "token_revoked"
	_, err := c.Chats(context.Background(), connect.Fields{"token": token})
	if !connect.IsRefused(err) || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v, want a refusal without the token", err)
	}
	f.authError = ""
	f.scopeError = "im:read"
	_, err = c.Chats(context.Background(), connect.Fields{"token": token})
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "im:read") {
		t.Fatalf("err = %v, want a refusal naming im:read", err)
	}
}
