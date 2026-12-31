package clauderunner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fake runner answers on its socket like apps/claude/server.mjs, and exits when asked for /crash.
const fake = `
import http from 'node:http'
http.createServer((req, res) => {
  if (req.url === '/crash') process.exit(1)
  res.end(req.url === '/env' ? Object.keys(process.env).join(' ') : 'runner ' + process.pid)
}).listen(process.env.CLAUDE_SOCKET)
`

func start(t *testing.T) (*Runner, *http.Client) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	home := t.TempDir()
	script := filepath.Join(home, "server.mjs")
	if err := os.WriteFile(script, []byte(fake), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Home: home, Model: "haiku", Retry: 10 * time.Millisecond, Command: func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, node, script) //nolint:gosec // a script this test wrote
	}}
	r.Start()
	t.Cleanup(r.Stop)
	return r, &http.Client{Transport: r.Transport(), Timeout: 5 * time.Second}
}

func get(c *http.Client, url string) (string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func eventually(t *testing.T, c *http.Client, url string) string {
	t.Helper()
	var err error
	for range 200 {
		var got string
		if got, err = get(c, url); err == nil {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal(err)
	return ""
}

func TestTheClaudeAddressIsTheBuiltInRunner(t *testing.T) {
	_, c := start(t)
	if got := eventually(t, c, Address+"/health"); !strings.HasPrefix(got, "runner ") {
		t.Fatalf("%q", got)
	}
}

func TestOtherAddressesAreReachedAsUsual(t *testing.T) {
	_, c := start(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("elsewhere")) }))
	defer srv.Close()
	if got := eventually(t, c, srv.URL); got != "elsewhere" {
		t.Fatalf("%q", got)
	}
}

func TestARunnerThatDiesIsStartedAgain(t *testing.T) {
	_, c := start(t)
	first := eventually(t, c, Address+"/")
	_, _ = get(c, Address+"/crash")
	if second := eventually(t, c, Address+"/"); second == first {
		t.Fatalf("still %q", second)
	}
}

func TestTheRunnerNeverSeesTheServersEnvironment(t *testing.T) {
	t.Setenv("ASSISTANT_SECRET_KEY", "secret")
	_, c := start(t)
	got := eventually(t, c, Address+"/env")
	if strings.Contains(got, "ASSISTANT") || !strings.Contains(got, "CLAUDE_MODEL") {
		t.Fatalf("%q", got)
	}
}

func TestStopEndsTheRunner(t *testing.T) {
	r, c := start(t)
	eventually(t, c, Address+"/")
	r.Stop()
	if got, err := get(c, Address+"/"); err == nil {
		t.Fatalf("still answers %q", got)
	}
}
