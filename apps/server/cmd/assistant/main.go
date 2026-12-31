package main

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	"go.uber.org/fx"

	"github.com/Gabo-div/n8n-assistant/server/internal/app"
	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
	"github.com/Gabo-div/n8n-assistant/server/internal/confine"
	"github.com/Gabo-div/n8n-assistant/server/internal/feed"
	"github.com/Gabo-div/n8n-assistant/server/internal/media"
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
	case confine.Command:
		os.Exit(confine.Main(os.Args[2:]))
	case media.PDFCommand:
		os.Exit(media.ServePDF(os.Stdin, os.Stdout))
	case feed.RunScriptCommand:
		os.Exit(feed.ServeScript(os.Stdin, os.Stdout))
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
	defer stop(a)
	return enroll(context.Background(), terminal{in: bufio.NewReader(os.Stdin)}, os.Stderr, svc, time.Now)
}

func importNotion(tasksSource, memorySource string) error {
	token := os.Getenv("NOTION_TOKEN")
	if token == "" {
		var err error
		if token, err = (terminal{in: bufio.NewReader(os.Stdin)}).Secret("Notion integration secret: "); err != nil {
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
	defer stop(a)
	imp := notion.Importer{
		Client: notion.Client{HTTP: &http.Client{Timeout: time.Minute}, Base: notion.API, Token: strings.TrimSpace(token)},
		DB:     db, Tasks: ts, Memory: mem,
	}
	res, err := imp.Run(context.Background(), tasksSource, memorySource)
	fmt.Fprintf(os.Stderr, "Imported %d tasks and %d facts; skipped %d done, rejected or untitled pages.\n", res.Tasks, res.Facts, res.Skipped)
	return err
}

func stop(a *fx.App) {
	if err := a.Stop(context.Background()); err != nil {
		slog.Warn("shutdown", "err", err)
	}
}
