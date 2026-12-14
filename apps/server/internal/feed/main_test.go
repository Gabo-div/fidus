package feed

import (
	"os"
	"testing"
)

// The script runs in a child process of this binary, so the test binary serves it as the real one does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == RunScriptCommand {
		os.Exit(ServeScript(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}
