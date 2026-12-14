package telegram

import (
	"context"
	"errors"
	"sync"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type Step string

const (
	StepIdle      Step = "idle"
	StepPhone     Step = "phone"
	StepCode      Step = "code"
	StepPassword  Step = "password"
	StepQR        Step = "qr"
	StepConnected Step = "connected"
	StepFailed    Step = "failed"
)

// Login is where a sign-in stands: what the owner must type or scan next, or how it ended.
// Hint says where the code went at StepCode and is the password hint at StepPassword.
// QR is the tg://login link to show as a QR code at StepQR; it changes every 30 seconds or so.
type Login struct {
	Step  Step
	Hint  string
	Error string
	QR    string
}

func loginFor(st auth.State) Login {
	switch st := st.(type) {
	case auth.WaitCode:
		return Login{Step: StepCode, Hint: codeWhere(st.Type)}
	case auth.WaitPassword:
		return Login{Step: StepPassword, Hint: st.Hint}
	case auth.Ready:
		return Login{Step: StepConnected}
	}
	return Login{Step: StepFailed, Error: "Finish setting up this account in a Telegram app first"}
}

// codeWhere says where Telegram sent the sign-in code, so the owner knows where to look, or that it will never come.
func codeWhere(t tg.AuthSentCodeTypeClass) string {
	switch t.(type) {
	case *tg.AuthSentCodeTypeApp:
		return "Telegram sent the code to your Telegram app, in the chat named Telegram."
	case *tg.AuthSentCodeTypeSMS, *tg.AuthSentCodeTypeSMSWord, *tg.AuthSentCodeTypeSMSPhrase:
		return "Telegram sent the code by SMS."
	case *tg.AuthSentCodeTypeCall:
		return "Telegram is calling you with the code."
	case *tg.AuthSentCodeTypeMissedCall:
		return "Telegram will call you and hang up; the code is the end of the calling number."
	case *tg.AuthSentCodeTypeFragmentSMS:
		return "Telegram sent the code to your number on Fragment (fragment.com)."
	case *tg.AuthSentCodeTypeFirebaseSMS:
		return "Telegram wants a check only its phone apps can do, so no code will come; use a QR code instead."
	}
	return "Telegram did not say where it sent the code; if it does not come, use a QR code instead."
}

// readable turns a sign-in error into a message for the owner without echoing anything Telegram sent.
func readable(err error) string {
	if d, ok := tgerr.AsFloodWait(err); ok {
		return "Too many attempts; try again in " + d.String()
	}
	switch {
	case errors.Is(err, auth.ErrPasswordInvalid), tgerr.Is(err, "PASSWORD_HASH_INVALID"):
		return "That password is not right"
	case tgerr.Is(err, "PHONE_CODE_INVALID", "PHONE_CODE_EMPTY"):
		return "That code is not right"
	case tgerr.Is(err, "PHONE_CODE_EXPIRED"):
		return "The code expired; start again"
	case tgerr.Is(err, "PHONE_NUMBER_INVALID", "PHONE_NUMBER_BANNED", "PHONE_NUMBER_UNOCCUPIED"):
		return "That phone number is not valid"
	}
	return "Telegram did not answer; try again"
}

// storage keeps the session in memory and writes it through once the account is linked to a source.
type storage struct {
	mu   sync.Mutex
	data []byte
	save func(context.Context, []byte) error
}

func (s *storage) LoadSession(context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return nil, session.ErrNotFound
	}
	return append([]byte(nil), s.data...), nil
}

func (s *storage) StoreSession(ctx context.Context, data []byte) error {
	s.mu.Lock()
	s.data = append([]byte(nil), data...)
	save := s.save
	s.mu.Unlock()
	if save == nil {
		return nil
	}
	return save(ctx, data)
}

func (s *storage) persist(save func(context.Context, []byte) error) {
	s.mu.Lock()
	s.save = save
	s.mu.Unlock()
}

func (s *storage) snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.data...)
}
