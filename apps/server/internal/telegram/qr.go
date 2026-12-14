package telegram

import (
	"context"
	"sync"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// hasLoginToken reports whether Telegram says a QR login token was accepted on another device.
func hasLoginToken(u tg.UpdatesClass) bool {
	var list []tg.UpdateClass
	switch u := u.(type) {
	case *tg.UpdateShort:
		list = []tg.UpdateClass{u.Update}
	case *tg.Updates:
		list = u.Updates
	case *tg.UpdatesCombined:
		list = u.Updates
	}
	for _, x := range list {
		if _, ok := x.(*tg.UpdateLoginToken); ok {
			return true
		}
	}
	return false
}

// loginWatch passes every update on and signals when a QR login token is accepted.
// The update manager drops updates that come before the account is signed in, so it cannot see this one itself.
type loginWatch struct {
	next     telegram.UpdateHandler
	accepted chan struct{}
}

func newLoginWatch(next telegram.UpdateHandler) *loginWatch {
	return &loginWatch{next: next, accepted: make(chan struct{}, 1)}
}

func (w *loginWatch) Handle(ctx context.Context, u tg.UpdatesClass) error {
	if hasLoginToken(u) {
		select {
		case w.accepted <- struct{}{}:
		default:
		}
	}
	return w.next.Handle(ctx, u)
}

// qrEnded turns the end of a QR sign-in into the next step: signed in, the 2FA password, or a failure.
func qrEnded(ctx context.Context, api *tg.Client, err error) Login {
	if err == nil {
		return Login{Step: StepConnected}
	}
	if tgerr.Is(err, "SESSION_PASSWORD_NEEDED") {
		l := Login{Step: StepPassword}
		if p, perr := api.AccountGetPassword(ctx); perr == nil {
			l.Hint, _ = p.GetHint()
		}
		return l
	}
	if ctx.Err() != nil {
		return Login{Step: StepFailed, Error: "Sign-in timed out; start again"}
	}
	return Login{Step: StepFailed, Error: readable(err)}
}

// startQR shows a QR code in place of the phone or the code. The sign-in loop learns how it ended from the returned channel.
// It answers once the first code is ready, so the owner never waits on a blank dialog.
func startQR(ctx context.Context, c *conn, client *telegram.Client, accepted chan struct{}) (Login, chan error, error) {
	switch c.state().Step {
	case StepPhone, StepCode:
	default:
		return c.state(), nil, &InputError{Msg: "A QR code can only replace the phone number or the code; start again"}
	}
	// A stale signal would make Auth import a token nobody accepted.
	select {
	case <-accepted:
	default:
	}
	shown := make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := client.QR().Auth(ctx, qrlogin.LoggedIn(accepted), func(_ context.Context, t qrlogin.Token) error {
			c.set(Login{Step: StepQR, QR: t.URL()})
			once.Do(func() { close(shown) })
			return nil
		})
		done <- err
	}()
	select {
	case <-shown:
		return c.state(), done, nil
	case err := <-done:
		return qrEnded(ctx, client.API(), err), nil, nil
	case <-ctx.Done():
		return c.state(), nil, ctx.Err()
	}
}
