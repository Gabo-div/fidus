package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeBacklog lists n messages newest first, 2 per page; even ids are in Sent.
func fakeBacklog(t *testing.T, n int) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/gmail/v1/users/me/messages", func(w http.ResponseWriter, r *http.Request) {
		var after int
		q := r.URL.Query().Get("q")
		fmt.Sscanf(q, "after:%d", &after)
		before := 1 << 62
		if m := regexp.MustCompile(`before:(\d+)`).FindStringSubmatch(q); m != nil {
			before, _ = strconv.Atoi(m[1])
		}
		var match []string
		for i := n - 1; i >= 0; i-- {
			if at := 1765450000 + i; at > after && at < before {
				match = append(match, fmt.Sprintf("m%d", i))
			}
		}
		start, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
		var ids []any
		for _, id := range match[start:min(start+2, len(match))] {
			ids = append(ids, map[string]any{"id": id})
		}
		out := map[string]any{"messages": ids}
		if start+2 < len(match) {
			out["nextPageToken"] = strconv.Itoa(start + 2)
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/gmail/v1/users/me/messages/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")
		i, _ := strconv.Atoi(strings.TrimPrefix(id, "m"))
		labels := []string{"INBOX", "CATEGORY_PERSONAL"}
		from := "Ana <ana@example.com>"
		if i%2 == 0 {
			labels, from = []string{"SENT"}, "Owner <owner@example.com>"
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "internalDate": strconv.FormatInt(int64(1765450000000+i*1000), 10), "labelIds": labels, "snippet": "s",
			"payload": map[string]any{"headers": []any{map[string]any{"name": "From", "value": from}}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchMarksSentMailAsTheOwners(t *testing.T) {
	srv := fakeBacklog(t, 3)
	c := Client{HTTP: srv.Client(), Base: srv.URL + "/gmail/v1/users/me"}
	msgs, _, err := c.Fetch(context.Background(), "owner@example.com", time.UnixMilli(1765440000000))
	if err != nil || len(msgs) != 3 {
		t.Fatalf("%v %v", msgs, err)
	}
	if !msgs[0].FromOwner || msgs[0].Author != "Me" || msgs[1].FromOwner || msgs[1].Author != "Ana" {
		t.Fatalf("owner flags %+v", msgs)
	}
}

func TestFetchReadsABacklogOldestFirst(t *testing.T) {
	srv := fakeBacklog(t, maxPerRun+5)
	c := Client{HTTP: srv.Client(), Base: srv.URL + "/gmail/v1/users/me"}
	since := time.UnixMilli(1765440000000)
	first, newest, err := c.Fetch(context.Background(), "owner@example.com", since)
	if err != nil || len(first) != maxPerRun || first[0].ExternalID != "m0" {
		t.Fatalf("first run must start with the oldest: %d %v", len(first), err)
	}
	rest, _, _ := c.Fetch(context.Background(), "owner@example.com", newest)
	if len(rest) != 5 || rest[0].ExternalID != fmt.Sprintf("m%d", maxPerRun) {
		t.Fatalf("second run continues where the first stopped: %d", len(rest))
	}
}

func TestABacklogLargerThanTheScanIsReadInOrderWithoutGaps(t *testing.T) {
	defer func(run, scan int) { maxPerRun, maxScan = run, scan }(maxPerRun, maxScan)
	maxPerRun, maxScan = 3, 4
	srv := fakeBacklog(t, 13)
	c := Client{HTTP: srv.Client(), Base: srv.URL + "/gmail/v1/users/me", Now: func() time.Time { return time.Unix(1765460000, 0) }}
	since := time.Unix(1765449000, 0)
	var got []string
	for range 10 {
		msgs, newest, err := c.Fetch(context.Background(), "owner@example.com", since)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			got = append(got, m.ExternalID)
		}
		since = newest
	}
	want := []string{"m0", "m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9", "m10", "m11", "m12"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v", got)
	}
}
