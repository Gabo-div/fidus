package outputs

import (
	"context"
	"strings"
	"testing"
)

func storedCode(t *testing.T, r *rig, id int64) string {
	t.Helper()
	var code string
	if err := r.store.db.QueryRow(`SELECT link_code FROM outputs WHERE id = ?`, id).Scan(&code); err != nil {
		t.Fatal(err)
	}
	return code
}

func TestTheStartCodeIsStoredSealed(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	out, err := r.svc.Create(ctx, Create{Name: "Phone", Token: token, Times: []string{"08:00"}, Days: daily})
	if err != nil {
		t.Fatal(err)
	}
	link, err := r.svc.Link(ctx, out.ID)
	if err != nil {
		t.Fatal(err)
	}
	code := strings.TrimPrefix(link.URL, "https://t.me/fidus_test_bot?start=")
	if len(code) < 16 {
		t.Fatalf("start link %q", link.URL)
	}
	if stored := storedCode(t, r, out.ID); stored == "" || strings.Contains(stored, code) {
		t.Fatalf("the code is stored in clear: %q", stored)
	}
	if again, _ := r.svc.Link(ctx, out.ID); again.URL != link.URL {
		t.Fatalf("the link changed while pending: %q then %q", link.URL, again.URL)
	}
}

func TestAClearStartCodeIsReplaced(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	out, _ := r.svc.Create(ctx, Create{Name: "Phone", Token: token, Times: []string{"08:00"}, Days: daily})
	r.store.db.Exec(`UPDATE outputs SET link_code = 'plaincode1234567' WHERE id = ?`, out.ID)
	link, err := r.svc.Link(ctx, out.ID)
	if err != nil {
		t.Fatal(err)
	}
	code := strings.TrimPrefix(link.URL, "https://t.me/fidus_test_bot?start=")
	if code == "plaincode1234567" || len(code) < 16 {
		t.Fatalf("start link %q", link.URL)
	}
	r.tg.start(42, "private", "/start plaincode1234567")
	if got, _ := r.svc.Link(ctx, out.ID); got.Status != StatusPending {
		t.Fatal("the old clear code must not link the output")
	}
	r.tg.start(42, "private", "/start "+code)
	if got, _ := r.svc.Link(ctx, out.ID); got.Status != StatusConnected {
		t.Fatalf("the new code links it: %+v", got)
	}
}

func TestASealedStartCodeOpensOnlyForItsOutput(t *testing.T) {
	r := setup(t)
	stored, err := SealStartCode(r.svc.box, 3)
	if err != nil {
		t.Fatal(err)
	}
	code, err := OpenStartCode(r.svc.box, 3, stored)
	if err != nil || len(code) < 16 || strings.Contains(stored, code) {
		t.Fatalf("code %q stored %q err %v", code, stored, err)
	}
	if _, err := OpenStartCode(r.svc.box, 4, stored); err == nil {
		t.Fatal("a code copied to another output must not open")
	}
}
