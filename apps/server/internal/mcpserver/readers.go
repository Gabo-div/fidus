package mcpserver

import (
	"context"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/activity"
	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/modes"
	"github.com/Gabo-div/n8n-assistant/server/internal/providers"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

// These interfaces are the only way this package reaches the data. They hold reads only, so no tool can call a
// store's Create, Move or Delete. The stores satisfy them.

type TaskReader interface {
	List(ctx context.Context, f tasks.Filter) ([]tasks.Task, error)
	Detail(ctx context.Context, id int64) (tasks.Task, []tasks.Context, error)
}

type FactReader interface {
	List(ctx context.Context, f memory.Filter) ([]memory.Fact, error)
}

// SourceReader reads what Fidus stored about the sources; it never reaches a connector.
type SourceReader interface {
	List(ctx context.Context) ([]sources.Source, error)
	Chats(ctx context.Context, id int64) ([]sources.Chat, error)
}

type AgentReader interface {
	List(ctx context.Context) ([]providers.Provider, error)
}

type ModeReader interface {
	List(ctx context.Context) ([]modes.Mode, error)
}

type ActivityReader interface {
	List(ctx context.Context, limit int) ([]activity.Entry, error)
	OfTask(ctx context.Context, taskID int64) ([]activity.Entry, error)
	Proposals(ctx context.Context, days int, loc *time.Location) (activity.Proposals, error)
}
