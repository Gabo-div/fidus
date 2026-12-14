package feed

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/connect"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
)

func rssOf(items ...string) func(w http.ResponseWriter, r *http.Request) {
	return text(`<rss version="2.0"><channel><title>T</title>` + strings.Join(items, "") + `</channel></rss>`)
}

func item(id, date string) string {
	if date == "" {
		return fmt.Sprintf("<item><guid>%s</guid><title>%s</title></item>", id, id)
	}
	return fmt.Sprintf("<item><guid>%s</guid><title>%s</title><pubDate>%s</pubDate></item>", id, id, date)
}

func TestAnUndatedFeedItemIsReadWithoutMovingTheCursor(t *testing.T) {
	s := newServer(t, rssOf(item("dated", "Mon, 14 Dec 2026 11:00:00 GMT"), item("undated", "")))
	ids, cursor := poll(t, connect.Fields{FieldURL: s.srv.URL}, "2026-12-14T10:00:00Z")
	if strings.Join(ids, ",") != "undated,dated" && strings.Join(ids, ",") != "dated,undated" {
		t.Fatalf("ids %v", ids)
	}
	if cursor != "2026-12-14T11:00:00Z" {
		t.Fatalf("an undated item moved the cursor to %q", cursor)
	}
}

func TestABackdatedFeedItemThatAppearsLaterIsStillRead(t *testing.T) {
	s := newServer(t, rssOf(
		item("new", "Mon, 14 Dec 2026 11:30:00 GMT"),
		item("backdated", "Mon, 14 Dec 2026 10:50:00 GMT"),
		item("ancient", "Fri, 11 Dec 2026 09:00:00 GMT"),
	))
	ids, cursor := poll(t, connect.Fields{FieldURL: s.srv.URL}, "2026-12-14T11:00:00Z")
	got := strings.Join(ids, ",")
	if !strings.Contains(got, "new") || !strings.Contains(got, "backdated") || strings.Contains(got, "ancient") {
		t.Fatalf("ids %v", ids)
	}
	if cursor != "2026-12-14T11:30:00Z" {
		t.Fatalf("cursor %q", cursor)
	}
}

func TestNewFeedItemsComeBeforeOnesThatMayHaveBeenSeen(t *testing.T) {
	var items []string
	for i := range maxMessages {
		items = append(items, item(fmt.Sprint("old", i), now.Add(-2*time.Hour).Format(time.RFC1123Z)))
	}
	items = append(items, item("fresh", now.Add(-time.Minute).Format(time.RFC1123Z)))
	s := newServer(t, rssOf(items...))
	ids, cursor := poll(t, connect.Fields{FieldURL: s.srv.URL}, now.Add(-time.Hour).Format(time.RFC3339))
	if len(ids) != maxMessages || !strings.Contains(strings.Join(ids, ","), "fresh") {
		t.Fatalf("got %d ids, fresh missing: %v", len(ids), ids[:3])
	}
	if cursor != now.Add(-time.Minute).Format(time.RFC3339) {
		t.Fatalf("cursor %q", cursor)
	}
}

func TestFeedDatesInNamedZonesAndWithFractionsAreReadAtTheirRealTime(t *testing.T) {
	c := connector()
	for in, want := range map[string]time.Time{
		"Mon, 14 Dec 2026 10:00:00 PST":  time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC),
		"Mon, 14 Dec 2026 10:00:00 EDT":  time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC),
		"Mon, 14 Dec 2026 10:00:00 GMT":  time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
		"14 Dec 2026 10:00:00 CET":       time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC),
		"2026-12-14T10:00:00.000+0000":   time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
		"2026-12-14T10:00:00.123456789Z": time.Date(2026, 12, 14, 10, 0, 0, 123456789, time.UTC),
	} {
		got, ok := c.parseDate(in)
		if !ok || !got.Equal(want) {
			t.Errorf("%q: got %v %v, want %v", in, got, ok, want)
		}
	}
	if _, ok := c.parseDate("Mon, 14 Dec 2026 10:00:00 XYZ"); ok {
		t.Error("an unknown zone must not be read as UTC")
	}
}

func TestTheSameRequestWithOtherCredentialsIsAnotherAccount(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []any{}}))
	verify := func(headers string) string {
		acc, err := connector().Verify(context.Background(), connect.Fields{FieldURL: s.srv.URL, FieldHeaders: headers})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(acc.ID, "Bearer") {
			t.Fatal("the identity holds a header")
		}
		return acc.Identity()
	}
	a, b := verify("Authorization: Bearer A"), verify("Authorization: Bearer B")
	if a == b {
		t.Fatal("two credentials got the same identity")
	}
	if verify("X-B: 2\nX-A: 1") != verify("x-a: 1\nX-B: 2") {
		t.Fatal("the order or case of headers changed the identity")
	}
}

func TestAScriptThatUsesTooMuchMemoryIsStoppedWithoutTakingTheServerDown(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector lifts the memory cap it needs room above")
	}
	s := newServer(t, jsonAnswer(map[string]any{}))
	for name, script := range map[string]string{
		"growing": "function transform() { var a = []; for (;;) a.push('x'.repeat(1e7) + a.length) }",
		"at once": "function transform() { return { messages: [{ id: '1', text: 'x'.repeat(3e9) }] } }",
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL, FieldScript: script}), "")
			if !connect.IsRefused(err) || !strings.Contains(err.Error(), "memory") {
				t.Fatalf("got %v, want a refusal about memory", err)
			}
			if time.Since(start) > 10*time.Second {
				t.Fatal("the script was not stopped in time")
			}
		})
	}
}

func TestAMethodThatMayWriteNeedsTheOwnersConsentAndIsNeverSentJustToListChats(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{{"id": "1", "text": "hi", "chat": "c"}}}))
	for _, m := range []string{"GET", "HEAD", "OPTIONS", "QUERY"} {
		if _, err := parseTarget(connect.Fields{FieldURL: s.srv.URL, FieldMethod: m}); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "PURGE"} {
		_, err := parseTarget(connect.Fields{FieldURL: s.srv.URL, FieldMethod: m})
		if !connect.IsRefused(err) || !strings.Contains(err.Error(), m) {
			t.Errorf("%s without consent: %v", m, err)
		}
		if _, err := parseTarget(connect.Fields{FieldURL: s.srv.URL, FieldMethod: m, FieldUnsafe: AllowUnsafe}); err != nil {
			t.Errorf("%s with consent: %v", m, err)
		}
	}
	before := len(s.got)
	chats, err := connector().Chats(context.Background(), connect.Fields{FieldURL: s.srv.URL, FieldMethod: "POST", FieldUnsafe: AllowUnsafe})
	if err != nil || len(chats) != 0 || len(s.got) != before {
		t.Fatalf("listing chats sent a POST: %v %v %d", chats, err, len(s.got)-before)
	}
}

func TestAMessageTooLongSaysHowToTrimIt(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{{"id": "1", "text": strings.Repeat("a", maxBody+1)}}}))
	_, err := connector().Poll(context.Background(), sources.Source{ID: 1}, credentials(t, connect.Fields{FieldURL: s.srv.URL}), "")
	if !connect.IsRefused(err) || !strings.Contains(err.Error(), "slice(0, 4000)") {
		t.Fatalf("got %v", err)
	}
}

func decodeCursor(t *testing.T, raw string) state {
	t.Helper()
	return parseState(raw)
}

func TestSinceFollowsTheNewestMessageEvenWhenTheAPIGivesItsOwnCursorOrNone(t *testing.T) {
	s := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{
		{"id": "1", "text": "a", "at": "2026-12-14T09:00:00Z"},
		{"id": "2", "text": "b", "at": "2026-12-14T11:00:00Z"},
		{"id": "3", "text": "c"},
	}}))
	f := connect.Fields{FieldURL: s.srv.URL + "/x?after={{cursor}}&updated_after={{since}}"}
	_, cursor := poll(t, f, "")
	if st := decodeCursor(t, cursor); st.Since != "2026-12-14T11:00:00Z" || st.Cursor != "" {
		t.Fatalf("no API cursor: %+v", st)
	}
	poll(t, f, cursor)
	if q := s.last().query; q.Get("updated_after") != "2026-12-14T11:00:00Z" || q.Get("after") != "" {
		t.Fatalf("second query %v", q)
	}

	o := newServer(t, jsonAnswer(map[string]any{"messages": []map[string]any{{"id": "1", "text": "a", "at": "2026-12-14T11:00:00Z"}}, "cursor": "opaque-7"}))
	g := connect.Fields{FieldURL: o.srv.URL + "/x?after={{cursor}}&updated_after={{since}}"}
	_, cursor = poll(t, g, "")
	poll(t, g, cursor)
	if q := o.last().query; q.Get("after") != "opaque-7" || q.Get("updated_after") != "2026-12-14T11:00:00Z" {
		t.Fatalf("with an API cursor %v", q)
	}

	script := `function transform(r, ctx) { console.log(ctx.cursor + "|" + ctx.since); return { messages: [], cursor: "next" } }`
	p, err := connector().Test(context.Background(), connect.Fields{FieldURL: o.srv.URL, FieldScript: script}, cursor)
	if err != nil || len(p.Logs) != 1 || p.Logs[0] != "opaque-7|2026-12-14T11:00:00Z" {
		t.Fatalf("the script sees both apart: %+v %v", p.Logs, err)
	}
	if st := decodeCursor(t, mustPollCursor(t, connect.Fields{FieldURL: o.srv.URL, FieldScript: script}, cursor)); st.Cursor != "next" || st.Since != "2026-12-14T11:00:00Z" {
		t.Fatalf("a script cursor keeps the since: %+v", st)
	}
}

func mustPollCursor(t *testing.T, f connect.Fields, cursor string) string {
	t.Helper()
	_, c := poll(t, f, cursor)
	return c
}

func TestACursorThatLooksLikeJSONSurvivesTheRoundTrip(t *testing.T) {
	for _, st := range []state{{Cursor: `{"page":2}`}, {Cursor: "abc", Since: "2026-12-14T11:00:00Z"}, {Cursor: "abc"}, {Since: "2026-12-14T11:00:00Z"}, {}} {
		if got := parseState(st.String()); got != st {
			t.Errorf("%+v came back as %+v", st, got)
		}
	}
	if got := (state{Cursor: "2026-12-14T11:00:00Z", Since: "2026-12-14T11:00:00Z"}).String(); got != "2026-12-14T11:00:00Z" {
		t.Errorf("a feed cursor stays a plain time: %q", got)
	}
}
