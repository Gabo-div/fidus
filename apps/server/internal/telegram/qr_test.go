package telegram

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

func TestHasLoginToken(t *testing.T) {
	cases := map[string]struct {
		u    tg.UpdatesClass
		want bool
	}{
		"short":    {&tg.UpdateShort{Update: &tg.UpdateLoginToken{}}, true},
		"list":     {&tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{}, &tg.UpdateLoginToken{}}}, true},
		"combined": {&tg.UpdatesCombined{Updates: []tg.UpdateClass{&tg.UpdateLoginToken{}}}, true},
		"other":    {&tg.UpdateShort{Update: &tg.UpdateNewMessage{}}, false},
		"too long": {&tg.UpdatesTooLong{}, false},
	}
	for name, c := range cases {
		if got := hasLoginToken(c.u); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

type countHandler struct{ n int }

func (h *countHandler) Handle(context.Context, tg.UpdatesClass) error {
	h.n++
	return nil
}

func TestLoginWatchSignalsOnceAndPassesEverythingOn(t *testing.T) {
	next := &countHandler{}
	w := newLoginWatch(next)
	ctx := context.Background()
	accepted := &tg.UpdateShort{Update: &tg.UpdateLoginToken{}}
	_ = w.Handle(ctx, accepted)
	_ = w.Handle(ctx, accepted) // a second signal must not block
	_ = w.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewMessage{}})
	if next.n != 3 {
		t.Fatalf("passed on %d updates", next.n)
	}
	select {
	case <-w.accepted:
	default:
		t.Fatal("an accepted token must be signalled")
	}
	select {
	case <-w.accepted:
		t.Fatal("the signal is a latch, not a queue")
	default:
	}
}

func TestQREnded(t *testing.T) {
	ctx := context.Background()
	if got := qrEnded(ctx, nil, nil); got.Step != StepConnected {
		t.Fatalf("success: %+v", got)
	}
	if got := qrEnded(ctx, nil, &tgerr.Error{Code: 400, Type: "AUTH_TOKEN_EXPIRED"}); got.Step != StepFailed || got.Error == "" {
		t.Fatalf("failure: %+v", got)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if got := qrEnded(done, nil, errors.New("wait for login: context canceled")); got.Error != "Sign-in timed out; start again" {
		t.Fatalf("ended: %+v", got)
	}
}

func TestCodeWhereNamesThePlace(t *testing.T) {
	if got := codeWhere(&tg.AuthSentCodeTypeApp{}); !strings.Contains(got, "chat named Telegram") {
		t.Fatalf("app: %q", got)
	}
	if got := codeWhere(&tg.AuthSentCodeTypeFirebaseSMS{}); !strings.Contains(got, "QR code") {
		t.Fatalf("firebase: %q", got)
	}
	if got := loginFor(auth.WaitCode{Type: &tg.AuthSentCodeTypeSMS{}}); got.Step != StepCode || got.Hint != "Telegram sent the code by SMS." {
		t.Fatalf("sms: %+v", got)
	}
}

func TestQRNeedsASignInAtThePhoneOrTheCode(t *testing.T) {
	m, _, src := managerFor(t)
	ctx := context.Background()
	if _, err := m.QR(ctx, src.ID); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("without a sign-in: %v", err)
	}
	m.mu.Lock()
	c := m.newConn(true)
	c.set(Login{Step: StepPassword})
	m.conns[src.ID] = c
	m.mu.Unlock()
	if _, err := m.QR(ctx, src.ID); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("at the password: %v", err)
	}
	c.set(Login{Step: StepQR, QR: "tg://login?token=x"})
	if _, err := m.Submit(ctx, src.ID, "12345"); !errors.Is(err, ErrNoLogin) {
		t.Fatalf("typing while a QR code is shown: %v", err)
	}
}

func TestStartQRRefusesLaterSteps(t *testing.T) {
	c := &conn{login: Login{Step: StepPassword}}
	_, done, err := startQR(context.Background(), c, nil, make(chan struct{}, 1))
	var input *InputError
	if !errors.As(err, &input) || done != nil {
		t.Fatalf("got %v %v", err, done)
	}
}
