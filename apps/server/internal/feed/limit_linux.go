//go:build linux && !race

package feed

import (
	"runtime/debug"
	"syscall"
)

func limitMemory() {
	debug.SetMemoryLimit(scriptHeap)
	_ = syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: scriptMemory, Max: scriptMemory})
}
