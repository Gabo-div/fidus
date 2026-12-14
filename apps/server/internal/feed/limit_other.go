//go:build !linux || race

package feed

import "runtime/debug"

// Only Linux caps the address space, and not under the race detector, which needs far more of it; elsewhere the
// garbage collector limit is a soft guard.
func limitMemory() {
	debug.SetMemoryLimit(scriptHeap)
}
