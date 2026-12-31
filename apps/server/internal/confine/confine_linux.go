package confine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/landlock-lsm/go-landlock/landlock"
	llsyscall "github.com/landlock-lsm/go-landlock/landlock/syscall"
)

// Main is the child's side of Cmd: it takes the rules and the program with its arguments, and returns only when the
// program could not start.
func Main(args []string) int {
	err := run(args)
	fmt.Fprintln(os.Stderr, "confined:", err)
	return 126
}

func run(args []string) error {
	if len(args) < 2 {
		return errors.New("rules and a program are required")
	}
	var r Rules
	if err := json.Unmarshal([]byte(args[0]), &r); err != nil {
		return err
	}
	// Best effort below would run the program with no limits at all on a kernel without Landlock.
	if abi, err := llsyscall.LandlockGetABIVersion(); err != nil || abi < 1 {
		return errors.New("this kernel does not offer Landlock (Linux 5.13 or newer, with landlock among its security modules)")
	}
	rules := []landlock.Rule{
		landlock.RODirs(append([]string{"/usr", "/lib", "/lib64", "/bin", "/etc"}, r.Read...)...).IgnoreIfMissing(),
		landlock.RWDirs(r.Write...).IgnoreIfMissing(),
		landlock.RWFiles("/dev/null").IgnoreIfMissing(),
		landlock.ROFiles("/dev/urandom", "/dev/random").IgnoreIfMissing(),
	}
	limits := landlock.V11.BestEffort()
	var err error
	if r.Network {
		err = errors.Join(limits.RestrictPaths(rules...), limits.RestrictScoped())
	} else {
		err = limits.Restrict(rules...)
	}
	if err != nil {
		return err
	}
	if r.Memory > 0 {
		if err := syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: r.Memory, Max: r.Memory}); err != nil {
			return err
		}
	}
	return syscall.Exec(args[1], args[1:], os.Environ()) //nolint:gosec // the server chose the program
}
