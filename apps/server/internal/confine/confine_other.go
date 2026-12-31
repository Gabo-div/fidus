//go:build !linux

package confine

import (
	"fmt"
	"os"
)

func Main([]string) int {
	fmt.Fprintln(os.Stderr, "confined: only Linux can confine a program")
	return 126
}
