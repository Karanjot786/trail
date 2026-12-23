package query

import (
	"context"
	"runtime"
	"sync"
)

// Gate lets a fixed number of reports run at once and makes the others wait their turn, first
// come, first served. Every report holds its own SQLite connection, with its own page cache,
// sorters and temporary tables, outside the Go heap (GOMEMLIMIT does not see them), and uses a
// whole CPU core while it runs. Without a bound, the twenty requests of one dashboard page, or
// a burst through a share link, all run at the same moment: memory grows with their number,
// and on a small server they take longer together than in turn.
type Gate struct{ slots chan struct{} }

// NewGate returns a gate that lets n reports (at least one) run at once.
func NewGate(n int) *Gate { return &Gate{slots: make(chan struct{}, max(n, 1))} }

// DefaultSlots is how many reports run at once by default: one per CPU the process may use
// (GOMAXPROCS), and at least two so that a short report is not stuck behind one long one.
func DefaultSlots() int { return max(runtime.GOMAXPROCS(0), 2) }

// Enter waits for a turn. It returns the function that gives the turn back (calling it more
// than once is harmless), or ctx's error when ctx ends while it waits; a caller that gave up
// holds no turn. A free turn is taken without looking at ctx, so the error always means "the
// gate was full". A nil gate has no limit.
func (g *Gate) Enter(ctx context.Context) (leave func(), err error) {
	if g == nil {
		return func() {}, nil
	}
	select {
	case g.slots <- struct{}{}:
	default:
		select {
		case g.slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return func() { once.Do(func() { <-g.slots }) }, nil
}
