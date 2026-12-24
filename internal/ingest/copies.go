package ingest

import (
	"hash/maphash"
	"sync"
	"time"
)

const (
	copyFor   = time.Minute
	maxCopies = 50_000 // /_t/e is unauthenticated: bound memory
)

// copies finds a request that arrives a second time, byte for byte. Chromium itself sends a POST again when a
// connection that it had used before breaks before the answer. The page does not know, so the events carry no retry
// count, and the server may have stored the first copy: a purchase would count twice.
type copies struct {
	now  func() time.Time
	seed maphash.Seed

	mu       sync.Mutex
	cur, old map[uint64]struct{} // hashes of the bodies since `since`, and of those in the period before it
	since    time.Time
}

func newCopies(now func() time.Time) *copies {
	return &copies{now: now, seed: maphash.MakeSeed(), cur: map[uint64]struct{}{}}
}

// add remembers body, and reports false when it came before, in the last minute at least.
func (c *copies) add(body []byte) bool {
	k := maphash.Bytes(c.seed, body)
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.now(); t.Sub(c.since) >= copyFor || len(c.cur) >= maxCopies {
		c.old, c.cur, c.since = c.cur, map[uint64]struct{}{}, t
	}
	_, a := c.cur[k]
	_, b := c.old[k]
	c.cur[k] = struct{}{}
	return !a && !b
}

// forget is for a request that was refused: it comes again, and counts then.
func (c *copies) forget(body []byte) {
	k := maphash.Bytes(c.seed, body)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.cur, k)
	delete(c.old, k)
}

// oneOfAKind reports whether no two requests of a visitor, or of two visitors, are equal by chance: the events in it
// waited on the page, and carry their ages in milliseconds. A pageview goes out at once, with age 0 and in private
// mode without any id, so a page that is loaded twice sends the same request twice and both count.
func oneOfAKind(ps []payload) bool {
	aged := false
	for i := range ps {
		if ps[i].T == "pageview" {
			return false
		}
		aged = aged || ps[i].C > 0
	}
	return aged
}
