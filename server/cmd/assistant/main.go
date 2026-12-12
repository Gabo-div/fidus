package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	"go.uber.org/fx"
	"golang.org/x/term"

	"github.com/Gabo-div/n8n-assistant/server/internal/app"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/notion"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const usage = `usage: assistant [serve | owner | import-notion TASKS_DATA_SOURCE MEMORY_DATA_SOURCE]

  serve          run the web app and API (default)
  owner          create or replace the owner account and its authenticator secret
  import-notion  bring open tasks and kept memory facts over from the n8n workflow's Notion;
                 asks for the integration secret (or reads NOTION_TOKEN); safe to run again`

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		fx.New(app.Serve(), app.Logger()).Run()
	case "import-notion":
		if len(os.Args) != 4 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		if err := importNotion(os.Args[2], os.Args[3]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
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

func importNotion(tasksSource, memorySource string) error {
	token := os.Getenv("NOTION_TOKEN")
	if token == "" {
		var err error
		if token, err = readSecret(bufio.NewReader(os.Stdin), "Notion integration secret: "); err != nil {
			return err
		}
	}
	var (
		db  *sql.DB
		ts  *tasks.Store
		mem *memory.Store
	)
	a := fx.New(app.Core(), fx.NopLogger, fx.Populate(&db, &ts, &mem))
	if err := a.Start(context.Background()); err != nil {
		return err
	}
	defer a.Stop(context.Background())
	imp := notion.Importer{
		Client: notion.Client{HTTP: &http.Client{Timeout: time.Minute}, Base: notion.API, Token: strings.TrimSpace(token)},
		DB:     db, Tasks: ts, Memory: mem,
	}
	res, err := imp.Run(context.Background(), tasksSource, memorySource)
	fmt.Fprintf(os.Stderr, "Imported %d tasks and %d facts; skipped %d done, rejected or untitled pages.\n", res.Tasks, res.Facts, res.Skipped)
	return err
}
