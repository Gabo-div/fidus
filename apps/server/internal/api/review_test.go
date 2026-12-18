package api

import (
	"net/http"
	"testing"
)

func TestTheOwnerSetsTheAutoAcceptThreshold(t *testing.T) {
	h := newHarness(t)
	h.login()
	if got := decode[ReviewSettings](t, h.do("GET", "/api/settings/review", nil)); got.AutoAccept != nil {
		t.Fatalf("default %+v", got)
	}
	if code := h.do("PUT", "/api/settings/review", map[string]any{"auto_accept": 30}).Code; code != http.StatusUnprocessableEntity {
		t.Fatalf("below 50: %d", code)
	}
	rec := h.do("PUT", "/api/settings/review", map[string]any{"auto_accept": 85})
	if got := decode[ReviewSettings](t, rec); rec.Code != http.StatusOK || got.AutoAccept == nil || *got.AutoAccept != 85 {
		t.Fatalf("set %d %+v", rec.Code, got)
	}
	if got := decode[ReviewSettings](t, h.do("GET", "/api/settings/review", nil)); got.AutoAccept == nil || *got.AutoAccept != 85 {
		t.Fatalf("kept %+v", got)
	}
	if got := decode[ReviewSettings](t, h.do("PUT", "/api/settings/review", map[string]any{"auto_accept": nil})); got.AutoAccept != nil {
		t.Fatalf("off %+v", got)
	}
}
