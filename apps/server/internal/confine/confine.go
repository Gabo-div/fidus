// Package confine runs a program that handles untrusted text or audio beside the server without letting it reach the
// server's data: Landlock limits it to the folders it is given, and it inherits no environment.
package confine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
)

// Command is the hidden subcommand of the server binary that confines itself and then becomes the program.
const Command = "confined"

// Rules are what a confined program may reach. Everything else on disk is refused, and so are the memory and the
// environment of processes outside.
type Rules struct {
	Read    []string `json:"read,omitempty"`
	Write   []string `json:"write,omitempty"`
	Network bool     `json:"network,omitempty"`
	// Memory caps the address space, in bytes; 0 leaves it as it is.
	Memory uint64 `json:"memory,omitempty"`
}

// Cmd prepares path to run confined, with an empty environment.
func (r Rules) Cmd(ctx context.Context, path string, args ...string) *exec.Cmd {
	self, _ := os.Executable()
	return r.command(ctx, self, path, args...)
}

func (r Rules) command(ctx context.Context, self, path string, args ...string) *exec.Cmd {
	rules, _ := json.Marshal(r)
	cmd := exec.CommandContext(ctx, self, append([]string{Command, string(rules), path}, args...)...) //nolint:gosec // the path is this binary or a test's
	cmd.Env = []string{}
	return cmd
}
