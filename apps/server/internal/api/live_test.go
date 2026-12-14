package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegram"
	"github.com/Gabo-div/n8n-assistant/server/internal/whatsapp"
)

type fakeWhatsApp struct {
	paired       []int64
	state        whatsapp.Pairing
	err          error
	disconnected []int64
}

func (f *fakeWhatsApp) Pair(id int64) error {
	f.paired = append(f.paired, id)
	return f.err
}

func (f *fakeWhatsApp) Pairing(int64) whatsapp.Pairing { return f.state }

func (f *fakeWhatsApp) Disconnect(_ context.Context, id int64) error {
	f.disconnected = append(f.disconnected, id)
	return nil
}

type fakeTelegram struct {
	began        []int64
	submitted    []string
	qr           int
	login        telegram.Login
	err          error
	disconnected []int64
}

func (f *fakeTelegram) Begin(id int64) (telegram.Login, error) {
	f.began = append(f.began, id)
	return telegram.Login{Step: telegram.StepPhone}, f.err
}

func (f *fakeTelegram) Submit(_ context.Context, _ int64, value string) (telegram.Login, error) {
	f.submitted = append(f.submitted, value)
	return f.login, f.err
}

func (f *fakeTelegram) QR(context.Context, int64) (telegram.Login, error) {
	f.qr++
	return f.login, f.err
}

func (f *fakeTelegram) Login(int64) telegram.Login { return f.login }

func (f *fakeTelegram) Disconnect(_ context.Context, id int64) error {
	f.disconnected = append(f.disconnected, id)
	return nil
}

func TestWhatsAppLinksWithAQRCode(t *testing.T) {
	wa := &fakeWhatsApp{}
	h := newHarnessWith(t, func(d *Deps) { d.WhatsApp = wa })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Phone", "kind": "whatsapp"}))
	path := "/api/sources/" + itoa(src.ID)

	start := decode[ConnectResponse](t, h.do("POST", path+"/connect", nil))
	if start.Step != "qr" || len(wa.paired) != 1 || wa.paired[0] != src.ID {
		t.Fatalf("connect %+v paired %v", start, wa.paired)
	}

	wa.state = whatsapp.Pairing{Status: whatsapp.StatusWaiting, Code: "2@abc,def"}
	link := decode[LinkStatus](t, h.do("GET", path+"/link", nil))
	if link.Step != "qr" || !strings.HasPrefix(link.QR, "data:image/png;base64,") {
		t.Fatalf("waiting %+v", link)
	}
	wa.state = whatsapp.Pairing{Status: whatsapp.StatusFailed, Error: "nope"}
	if link := decode[LinkStatus](t, h.do("GET", path+"/link", nil)); link.Step != "failed" || link.Message != "nope" || link.QR != "" {
		t.Fatalf("failed %+v", link)
	}

	wa.err = whatsapp.ErrConnected
	if rec := h.do("POST", path+"/connect", nil); rec.Code != http.StatusConflict {
		t.Fatalf("already linked: %d", rec.Code)
	}
	if rec := h.do("POST", path+"/link", map[string]string{"value": "x"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("whatsapp takes no typed input: %d", rec.Code)
	}

	h.do("POST", path+"/disconnect", nil)
	if len(wa.disconnected) != 1 {
		t.Fatal("disconnect must log the device out")
	}
	h.do("DELETE", path, nil)
	if len(wa.disconnected) != 2 {
		t.Fatal("deleting a source must log the device out too")
	}
}

func TestTelegramSignsInStepByStep(t *testing.T) {
	tgm := &fakeTelegram{}
	h := newHarnessWith(t, func(d *Deps) { d.Telegram = tgm })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Telegram", "kind": "telegram"}))
	path := "/api/sources/" + itoa(src.ID)

	if start := decode[ConnectResponse](t, h.do("POST", path+"/connect", nil)); start.Step != "phone" {
		t.Fatalf("connect %+v", start)
	}
	tgm.login = telegram.Login{Step: telegram.StepPassword, Hint: "pet"}
	next := decode[LinkStatus](t, h.do("POST", path+"/link", map[string]string{"value": "+5491100000000"}))
	if next.Step != "password" || next.Hint != "pet" || tgm.submitted[0] != "+5491100000000" {
		t.Fatalf("submit %+v", next)
	}
	if got := decode[LinkStatus](t, h.do("GET", path+"/link", nil)); got.Step != "password" {
		t.Fatalf("status %+v", got)
	}

	tgm.err = &telegram.InputError{Msg: "That code is not right"}
	rec := h.do("POST", path+"/link", map[string]string{"value": "11111"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "That code is not right") {
		t.Fatalf("wrong code: %d %s", rec.Code, rec.Body)
	}
	tgm.err = telegram.ErrNoLogin
	if rec := h.do("POST", path+"/link", map[string]string{"value": "1"}); rec.Code != http.StatusConflict {
		t.Fatalf("no sign-in: %d", rec.Code)
	}
	if rec := h.do("POST", path+"/link", map[string]string{"value": ""}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty value: %d", rec.Code)
	}

	h.do("POST", path+"/disconnect", nil)
	if len(tgm.disconnected) != 1 {
		t.Fatal("disconnect must sign the session out")
	}
}

func TestLiveConnectorsNotConfigured(t *testing.T) {
	h := newHarness(t)
	h.login()
	tg := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Telegram", "kind": "telegram"}))
	rec := h.do("POST", "/api/sources/"+itoa(tg.ID)+"/connect", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "TELEGRAM_APP_ID") {
		t.Fatalf("telegram: %d %s", rec.Code, rec.Body)
	}
	wa := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Phone", "kind": "whatsapp"}))
	if rec := h.do("POST", "/api/sources/"+itoa(wa.ID)+"/connect", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("whatsapp: %d", rec.Code)
	}
	if link := decode[LinkStatus](t, h.do("GET", "/api/sources/"+itoa(wa.ID)+"/link", nil)); link.Step != "idle" {
		t.Fatalf("link without a connector %+v", link)
	}
}

func TestTelegramInputErrorsCarryTheStep(t *testing.T) {
	tgm := &fakeTelegram{}
	h := newHarnessWith(t, func(d *Deps) { d.Telegram = tgm })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Telegram", "kind": "telegram"}))
	tgm.login, tgm.err = telegram.Login{Step: telegram.StepPhone}, &telegram.InputError{Msg: "The code expired; start again"}
	rec := h.do("POST", "/api/sources/"+itoa(src.ID)+"/link", map[string]string{"value": "12345"})
	got := decode[LinkError](t, rec)
	if rec.Code != http.StatusUnprocessableEntity || got.Error != "The code expired; start again" || got.Step != "phone" {
		t.Fatalf("%d %+v", rec.Code, got)
	}
}

func TestTelegramSignsInWithAQRCode(t *testing.T) {
	tgm := &fakeTelegram{}
	h := newHarnessWith(t, func(d *Deps) { d.Telegram = tgm })
	h.login()
	src := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Telegram", "kind": "telegram"}))
	path := "/api/sources/" + itoa(src.ID)
	h.do("POST", path+"/connect", nil)

	tgm.login = telegram.Login{Step: telegram.StepQR, QR: "tg://login?token=abc"}
	got := decode[LinkStatus](t, h.do("POST", path+"/link/qr", nil))
	if got.Step != "qr" || !strings.HasPrefix(got.QR, "data:image/png;base64,") || tgm.qr != 1 {
		t.Fatalf("qr %+v asked %d", got, tgm.qr)
	}
	if poll := decode[LinkStatus](t, h.do("GET", path+"/link", nil)); poll.QR != got.QR {
		t.Fatalf("the status must carry the code: %+v", poll)
	}
	tgm.login = telegram.Login{Step: telegram.StepQR}
	if poll := decode[LinkStatus](t, h.do("GET", path+"/link", nil)); poll.Step != "qr" || poll.QR != "" {
		t.Fatalf("no code yet: %+v", poll)
	}

	tgm.err = telegram.ErrNoLogin
	if rec := h.do("POST", path+"/link/qr", nil); rec.Code != http.StatusConflict {
		t.Fatalf("no sign-in: %d", rec.Code)
	}
	wa := decode[sources.Source](t, h.do("POST", "/api/sources", map[string]any{"name": "Phone", "kind": "whatsapp"}))
	if rec := h.do("POST", "/api/sources/"+itoa(wa.ID)+"/link/qr", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("whatsapp: %d", rec.Code)
	}
}
