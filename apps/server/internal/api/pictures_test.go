package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/pictures"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/testutil"
)

type fakePictures struct{ calls []string }

func (f *fakePictures) Picture(_ context.Context, _ int64, ref string) ([]byte, error) {
	f.calls = append(f.calls, ref)
	if ref == "nopic@s.whatsapp.net" {
		return nil, pictures.ErrNone
	}
	return []byte("\xff\xd8\xff\xe0 jpeg"), nil
}

func TestChatPicturesAreServedForKnownChatsOnly(t *testing.T) {
	fake := &fakePictures{}
	var srcs *sources.Store
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		srcs = sources.NewStore(conn, testutil.NewClock().Now)
		d.Pictures = map[sources.Kind]ChatPictures{sources.KindWhatsApp: fake}
		d.PictureCache = &pictures.Cache{Dir: t.TempDir(), TTL: time.Hour, Now: testutil.NewClock().Now}
	})
	ctx := context.Background()
	wa, _ := srcs.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp})
	gm, _ := srcs.Create(ctx, sources.New{Name: "Gmail", Kind: sources.KindGmail})
	srcs.UpsertChats(ctx, wa.ID, []sources.Chat{{Ref: "ana@s.whatsapp.net", Name: "Ana", Kind: sources.ChatPerson}, {Ref: "nopic@s.whatsapp.net", Name: "No pic", Kind: sources.ChatPerson}})
	path := func(id int64, ref string) string {
		return "/api/sources/" + itoa(id) + "/chats/picture?ref=" + url.QueryEscape(ref)
	}

	if rec := h.do("GET", path(wa.ID, "ana@s.whatsapp.net"), nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	h.login()
	rec := h.do("GET", path(wa.ID, "ana@s.whatsapp.net"), nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("Cache-Control") == "" {
		t.Fatalf("picture: %d %v", rec.Code, rec.Header())
	}
	h.do("GET", path(wa.ID, "ana@s.whatsapp.net"), nil)
	if len(fake.calls) != 1 {
		t.Fatalf("the second view comes from the cache: %v", fake.calls)
	}
	for name, p := range map[string]string{
		"no picture":     path(wa.ID, "nopic@s.whatsapp.net"),
		"unknown chat":   path(wa.ID, "5491100000000@s.whatsapp.net"),
		"gmail":          path(gm.ID, "x"),
		"unknown source": path(999, "x"),
	} {
		if rec := h.do("GET", p, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
	for _, ref := range fake.calls {
		if ref == "5491100000000@s.whatsapp.net" {
			t.Fatal("a number that is not one of the chats is never looked up")
		}
	}
}

type fakeSync struct{}

func (fakeSync) ChatSync(int64) (bool, int) { return true, 40 }

func TestChatsSayWhetherTheyAreStillSyncing(t *testing.T) {
	var srcs *sources.Store
	h := newHarnessWithDB(t, func(d *Deps, conn *sql.DB) {
		srcs = sources.NewStore(conn, testutil.NewClock().Now)
		d.ChatSync = map[sources.Kind]ChatSyncer{sources.KindWhatsApp: fakeSync{}}
	})
	ctx := context.Background()
	wa, _ := srcs.Create(ctx, sources.New{Name: "WhatsApp", Kind: sources.KindWhatsApp})
	gm, _ := srcs.Create(ctx, sources.New{Name: "Gmail", Kind: sources.KindGmail})
	h.login()
	got := decode[ChatList](t, h.do("GET", "/api/sources/"+itoa(wa.ID)+"/chats", nil))
	if !got.Syncing || got.Progress != 40 {
		t.Fatalf("whatsapp %+v", got)
	}
	if got := decode[ChatList](t, h.do("GET", "/api/sources/"+itoa(gm.ID)+"/chats", nil)); got.Syncing {
		t.Fatalf("gmail %+v", got)
	}
}
