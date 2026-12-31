// Package clauderunner keeps the Claude Code runner (apps/claude) running beside the server, confined to a folder of
// its own, and lets agents reach it at the address they always had.
package clauderunner

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/confine"
)

// Address is what agents have stored as the runner's. It is answered by the runner's socket, not by the network.
const (
	Address = "http://claude:8080"
	host    = "claude:8080"
)

const maxRetry = time.Minute

// Runner starts the program again when it ends, waiting Retry at first and longer each time it ends early.
type Runner struct {
	Home, Model string
	Retry       time.Duration
	Command     func(ctx context.Context) *exec.Cmd

	cancel context.CancelFunc
	done   sync.WaitGroup
}

// New runs script with Node. It needs the network for Claude's API; Home is all it can write.
func New(script, home, model string) *Runner {
	rules := confine.Rules{Read: []string{filepath.Dir(script), "/proc", "/sys/fs/cgroup"}, Write: []string{home}, Network: true}
	return &Runner{Home: home, Model: model, Retry: time.Second, Command: func(ctx context.Context) *exec.Cmd {
		return rules.Cmd(ctx, "/usr/local/bin/node", script)
	}}
}

func (r *Runner) socket() string { return filepath.Join(r.Home, "runner.sock") }

func (r *Runner) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done.Go(func() {
		wait := r.Retry
		for ctx.Err() == nil {
			started := time.Now()
			err := r.run(ctx)
			if ctx.Err() != nil {
				return
			}
			if time.Since(started) > maxRetry {
				wait = r.Retry
			}
			slog.Warn("the Claude Code runner ended; starting it again", "err", err, "in", wait)
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait = min(wait*2, maxRetry)
		}
	})
}

func (r *Runner) run(ctx context.Context) error {
	// A runner that was killed leaves its socket behind, and the next one could not listen on it.
	if err := os.Remove(r.socket()); err != nil && !os.IsNotExist(err) {
		return err
	}
	cmd := r.Command(ctx)
	cmd.Dir = r.Home
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + r.Home, "TMPDIR=" + r.Home, "CLAUDE_SOCKET=" + r.socket(), "CLAUDE_MODEL=" + r.Model,
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	// A run of Claude Code in progress ends with the runner.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

// Stop ends the runner and waits for it.
func (r *Runner) Stop() {
	r.cancel()
	r.done.Wait()
}

// Transport sends what goes to Address to the runner's socket, and everything else over the network.
func (r *Runner) Transport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == host {
			return (&net.Dialer{}).DialContext(ctx, "unix", r.socket())
		}
		return dial(ctx, network, addr)
	}
	return t
}
