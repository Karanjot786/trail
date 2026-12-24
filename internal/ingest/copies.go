package ingest

import (
	"hash/maphash"
	"sync"
	"time"
)

const (
	copyFor   = 10 * time.Minute // longer than the longest pause between two tries of the tracker
	maxCopies = 50_000           // /_t/e is unauthenticated: bound memory
)

// copies finds an event that arrives a second time, by the random id (i) that the tracker gives each one. The
// tracker sends an event again when it did not see an answer, and a page that is left leaves its batch for the next
// page too, so the copies come in any order. Chromium also sends a POST again by itself when a connection that it had
// used before breaks before the answer. Copies from before a restart are found by the store (resend.go).
type copies struct {
	now  func() time.Time
	seed maphash.Seed

	mu       sync.Mutex
	cur, old map[uint64]struct{} // hashes of the keys since `since`, and of those in the period before it
	since    time.Time
	from     time.Time // every key since then is in cur or old
}

func newCopies(now func() time.Time) *copies {
	t := now()
	return &copies{now: now, seed: maphash.MakeSeed(), cur: map[uint64]struct{}{}, since: t, from: t}
}

// add remembers key, and reports false when it came before, in the last copyFor at least.
func (c *copies) add(key string) bool {
	k := maphash.String(c.seed, key)
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.now(); t.Sub(c.since) >= copyFor || len(c.cur) >= maxCopies {
		c.old, c.from = c.cur, c.since
		c.cur, c.since = map[uint64]struct{}{}, t
	}
	_, a := c.cur[k]
	_, b := c.old[k]
	c.cur[k] = struct{}{}
	return !a && !b
}

// forget is for an event that was refused: it comes again, and counts then.
func (c *copies) forget(key string) {
	k := maphash.String(c.seed, key)
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.cur, k)
	delete(c.old, k)
}

// covers reports whether an event made at ts (ms) would be known if it had come before. The minute is for what ts can be
// wrong by: how long the request took, and a clock that was set right.
func (c *copies) covers(ts int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ts >= c.from.Add(time.Minute).UnixMilli()
}

// copyKey names an event of a site for copies, or is empty when the event has no id of its own. The tracker's are
// about 40 characters; a short value is another sender's field of the same name.
func copyKey(p *payload) string {
	if len(p.I) < 20 {
		return ""
	}
	return p.S + " " + string(p.I)
}
