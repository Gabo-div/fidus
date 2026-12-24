package gateway

import "sync"

// Files are held in memory while they pass through, and the server may be small.
const (
	maxTransfersEach = 2
	maxTransfers     = 4
)

// places counts what is under way for each integration: files being moved, or reads waiting for the owner.
type places struct {
	perOne, inAll int // inAll is 0 when only each integration is limited

	mu   sync.Mutex
	all  int
	each map[int64]int
}

// begin takes a place, if there is one; done gives it back.
func (p *places) begin(integrationID int64) (done func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inAll > 0 && p.all >= p.inAll || p.each[integrationID] >= p.perOne {
		return nil, false
	}
	if p.each == nil {
		p.each = map[int64]int{}
	}
	p.all++
	p.each[integrationID]++
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.all--
		if p.each[integrationID]--; p.each[integrationID] == 0 {
			delete(p.each, integrationID)
		}
	}, true
}

func (p *places) count(integrationID int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.each[integrationID]
}
