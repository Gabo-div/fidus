package media

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/confine"
)

const (
	voiceProgram  = "fidus-voice"
	voiceTimeout  = 10 * time.Minute
	voiceMemory   = 2 << 30
	maxTranscript = 1 << 20
	maxReason     = 300
)

// TinyASR transcribes with the program in apps/voice. It parses audio written by strangers, so each note gets a
// confined process of its own, with no network, and nothing stays in memory between notes.
type TinyASR struct {
	Dir     string
	Timeout time.Duration
	command func(ctx context.Context) *exec.Cmd
	// turn lets one note through at a time: each one already uses every core.
	turn chan struct{}
}

// NewTinyASR uses the program and the models in dir.
func NewTinyASR(dir string) TinyASR {
	models := filepath.Join(dir, "models")
	rules := confine.Rules{Read: []string{dir, "/sys/fs/cgroup", "/proc"}, Memory: voiceMemory}
	return TinyASR{Dir: dir, Timeout: voiceTimeout, turn: make(chan struct{}, 1), command: func(ctx context.Context) *exec.Cmd {
		return rules.Cmd(ctx, filepath.Join(dir, voiceProgram), models)
	}}
}

// Ready tells whether the program and its models are where they should be.
func (t TinyASR) Ready() error {
	for _, name := range []string{voiceProgram, "models/en-es-it-pt.tzf", "models/silero_vad.onnx", "models/tinylid.bin"} {
		if _, err := os.Stat(filepath.Join(t.Dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (t TinyASR) Transcribe(ctx context.Context, audio []byte, _ string) (string, error) {
	if t.turn != nil {
		select {
		case t.turn <- struct{}{}:
			defer func() { <-t.turn }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	cmd := t.command(ctx)
	cmd.Stdin = bytes.NewReader(audio)
	out, reason := &capped{max: maxTranscript}, &capped{max: maxReason}
	cmd.Stdout, cmd.Stderr = out, reason
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(reason.b.String()))
	}
	return strings.TrimSpace(out.b.String()), nil
}
