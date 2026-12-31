//go:build linux

package confine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The test binary stands in for the server binary, which runs Command, and for the programs it confines.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case Command:
			os.Exit(Main(os.Args[2:]))
		case "probe":
			probe(os.Args[2], os.Args[3])
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

func probe(what, target string) {
	var err error
	switch what {
	case "read":
		_, err = os.ReadFile(target)
	case "write":
		err = os.WriteFile(target, []byte("x"), 0o600)
	case "dial":
		var c net.Conn
		if c, err = net.Dial("tcp", target); err == nil {
			_ = c.Close()
		}
	case "env":
		fmt.Print(strings.Join(os.Environ(), "\n"))
		return
	}
	if err != nil {
		fmt.Print("refused")
		return
	}
	fmt.Print("done")
}

func confined(t *testing.T, r Rules, what, target string) string {
	t.Helper()
	exe, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	r.Read = append(r.Read, filepath.Dir(exe))
	cmd := r.command(context.Background(), exe, exe, "probe", what, target)
	cmd.Env = []string{"GOCOVERDIR=" + t.TempDir()}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v %s", err, stderr(err))
	}
	return string(out)
}

func stderr(err error) string {
	if e, ok := err.(*exec.ExitError); ok { //nolint:errorlint // Output returns it unwrapped
		return string(e.Stderr)
	}
	return ""
}

func TestAConfinedProgramReachesOnlyItsFolders(t *testing.T) {
	data, own := t.TempDir(), t.TempDir()
	secret, mine := filepath.Join(data, "assistant.db"), filepath.Join(own, "note")
	for _, f := range []string{secret, mine} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		rules        Rules
		what, target string
		want         string
	}{
		{Rules{Write: []string{own}}, "read", secret, "refused"},
		{Rules{Write: []string{own}}, "write", secret, "refused"},
		{Rules{Write: []string{own}}, "read", mine, "done"},
		{Rules{Write: []string{own}}, "write", mine, "done"},
		{Rules{Read: []string{own}}, "read", mine, "done"},
		{Rules{Read: []string{own}}, "write", mine, "refused"},
	} {
		if got := confined(t, tc.rules, tc.what, tc.target); got != tc.want {
			t.Errorf("%+v %s %s: %s", tc.rules, tc.what, filepath.Base(tc.target), got)
		}
	}
}

func TestAConfinedProgramCannotReadTheServersEnvironment(t *testing.T) {
	environ := "/proc/" + strconv.Itoa(os.Getpid()) + "/environ"
	if got := confined(t, Rules{Read: []string{"/proc"}}, "read", environ); got != "refused" {
		t.Fatalf("the secret key is there: %s", got)
	}
}

func TestOnlyAProgramAllowedTheNetworkHasIt(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	if got := confined(t, Rules{}, "dial", addr); got != "refused" {
		t.Fatalf("no network: %s", got)
	}
	if got := confined(t, Rules{Network: true}, "dial", addr); got != "done" {
		t.Fatalf("network: %s", got)
	}
}

func TestAConfinedProgramGetsNoEnvironmentUnlessGiven(t *testing.T) {
	t.Setenv("ASSISTANT_SECRET_KEY", "secret")
	r := Rules{}
	if cmd := r.Cmd(context.Background(), "/bin/true"); len(cmd.Env) != 0 || cmd.Env == nil {
		t.Fatalf("an unset Env would inherit the server's: %v", cmd.Env)
	}
}

func TestAMissingProgramFails(t *testing.T) {
	exe, _ := filepath.Abs(os.Args[0])
	if err := (Rules{}).command(context.Background(), exe, "/nonexistent/program").Run(); err == nil {
		t.Fatal("expected an error")
	}
}
