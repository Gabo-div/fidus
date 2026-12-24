package gateway

import "sync"

// Files are held in memory while they pass through, and the server may be small.
const (
	maxTransfersEach = 2
	maxTransfers     = 4
)

// transfers counts the files being moved, in either direction.
type transfers struct {
	mu   sync.Mutex
	all  int
	each map[int64]int
}

// begin takes a place for one file, if there is one; done gives it back.
func (t *transfers) begin(integrationID int64) (done func(), ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.all >= maxTransfers || t.each[integrationID] >= maxTransfersEach {
		return nil, false
	}
	if t.each == nil {
		t.each = map[int64]int{}
	}
	t.all++
	t.each[integrationID]++
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.all--
		if t.each[integrationID]--; t.each[integrationID] == 0 {
			delete(t.each, integrationID)
		}
	}, true
}
