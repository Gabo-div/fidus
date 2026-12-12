package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	_ "time/tzdata"

	"go.uber.org/fx"
	"golang.org/x/term"

	"github.com/Gabo-div/n8n-assistant/server/internal/app"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
)

const usage = `usage: assistant [serve | owner]

  serve    run the web app and API (default)
  owner    create or replace the owner account and its authenticator secret`

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		fx.New(app.Serve(), app.Logger()).Run()
	case "owner":
		if err := owner(); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func owner() error {
	var svc *auth.Service
	a := fx.New(app.Core(), fx.NopLogger, fx.Populate(&svc))
	if err := a.Start(context.Background()); err != nil {
		return err
	}
	defer a.Stop(context.Background())

	in := bufio.NewReader(os.Stdin)
	fmt.Fprint(os.Stderr, "Username: ")
	username, err := in.ReadString('\n')
	if err != nil {
		return err
	}
	password, err := readSecret(in, "Password: ")
	if err != nil {
		return err
	}
	again, err := readSecret(in, "Repeat password: ")
	if err != nil {
		return err
	}
	if password != again {
		return errors.New("passwords do not match")
	}

	e, err := svc.SetOwner(context.Background(), strings.TrimSpace(username), password)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "\nAdd this account to your authenticator app, then sign in with a code from it.")
	fmt.Fprintln(os.Stderr, "Every previous session has been signed out.")
	fmt.Println("Secret:", e.Secret)
	fmt.Println("URL:   ", e.URL)
	return nil
}

func readSecret(in *bufio.Reader, prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := in.ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err
}
