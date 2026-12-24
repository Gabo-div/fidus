package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
	"golang.org/x/term"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
)

const codeAttempts = 3

type prompter interface {
	Ask(label string) (string, error)
	// Secret reads without echoing on a terminal.
	Secret(label string) (string, error)
}

type ownerStore interface {
	Owner(ctx context.Context) (string, bool, error)
	SaveOwner(ctx context.Context, username, password string, e auth.Enrollment) error
}

// enroll walks the owner through creating the account and saves it only after the authenticator app proves it works.
func enroll(ctx context.Context, p prompter, out io.Writer, store ownerStore, now func() time.Time) error {
	existing, exists, err := store.Owner(ctx)
	if err != nil {
		return err
	}
	if exists {
		fmt.Fprintf(out, "Warning: Fidus already has an owner account, %q.\n", existing)
		fmt.Fprintln(out, "Going on replaces it: the old password and authenticator stop working, every session is signed out,")
		fmt.Fprintln(out, "and integration keys, MCP tokens, the links to your outputs and your connection to")
		fmt.Fprintln(out, "integrations' own bots have to be made again.")
		answer, err := p.Ask("Type yes to replace it: ")
		if err != nil {
			return err
		}
		if !strings.EqualFold(strings.TrimSpace(answer), "yes") {
			return errors.New("nothing changed; the existing account is kept")
		}
		fmt.Fprintln(out)
	} else {
		fmt.Fprintln(out, "Create the Fidus owner account.")
		fmt.Fprintln(out)
	}
	username, err := askUsername(p, out)
	if err != nil {
		return err
	}
	password, err := askPassword(p, out)
	if err != nil {
		return err
	}
	e, err := auth.NewEnrollment(username)
	if err != nil {
		return err
	}
	qr, err := qrcode.New(e.URL, qrcode.Medium)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "\nScan this QR code with your authenticator app (Google Authenticator, 1Password, Authy…):")
	fmt.Fprintln(out)
	fmt.Fprint(out, qr.ToSmallString(false))
	fmt.Fprintf(out, "Or add it by hand with this key: %s\n\n", e.Secret)
	for attempt := 1; ; attempt++ {
		code, err := p.Ask("Code from the app: ")
		if err != nil {
			return err
		}
		if e.Valid(code, now()) {
			break
		}
		if attempt == codeAttempts {
			return errors.New("the code did not match three times; nothing was saved, run the command again")
		}
		fmt.Fprintln(out, "  That code is not right. Use the 6 digits Fidus shows in the app now, and check that the phone's clock is set automatically.")
	}
	if err := store.SaveOwner(ctx, username, password, e); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nDone. Sign in as %s with your password and a code from the app.\n", username)
	return nil
}

func askUsername(p prompter, out io.Writer) (string, error) {
	for {
		username, err := p.Ask("Username: ")
		if err != nil {
			return "", err
		}
		username = strings.TrimSpace(username)
		if auth.CheckUsername(username) == nil {
			return username, nil
		}
		fmt.Fprintln(out, "  Write a username.")
	}
}

func askPassword(p prompter, out io.Writer) (string, error) {
	fmt.Fprintf(out, "\nChoose a password. %s It is not shown while you type.\n", auth.PasswordRules)
	for {
		password, err := p.Secret("Password: ")
		if err != nil {
			return "", err
		}
		if auth.CheckPassword(password) != nil {
			fmt.Fprintf(out, "  Too short: %d characters, it needs at least %d.\n", len([]rune(password)), auth.MinPasswordLength)
			continue
		}
		again, err := p.Secret("Repeat password: ")
		if err != nil {
			return "", err
		}
		if password == again {
			return password, nil
		}
		fmt.Fprintln(out, "  The passwords do not match. Type it again.")
	}
}

// terminal prompts on stderr; when stdin is not a terminal it reads plain lines, so the command can be scripted.
type terminal struct{ in *bufio.Reader }

func (t terminal) Ask(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, err := t.in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (t terminal) Secret(label string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return t.Ask(label)
	}
	fmt.Fprint(os.Stderr, label)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(b), err
}
