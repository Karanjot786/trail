package auth

import (
	"net/netip"
	"slices"
	"sync"
	"time"

	"trail/internal/netx"
)

const (
	clientFails  = 5                // failures from one client inside failWindow that lock it
	failWindow   = 15 * time.Minute // observation window and lock length
	globalSlowAt = 20               // failures from anyone inside failWindow that slow every failed login
	slowDelay    = time.Second
	maxClients   = 10_000 // bound on tracked clients
)

// wideLimits are the failures that lock the IPv6 networks around a client's /64,
// up to a /48, the largest one customer gets. There is a step for each size that
// providers hand out, and each allows twice the one before, so that one customer
// alone cannot lock a wider network, and with it the neighbours.
var wideLimits = []struct{ bits, max int }{{60, 10}, {56, 20}, {52, 40}, {48, 80}}

// loginLimiter throttles failed logins. A client with clientFails failures in
// failWindow is locked out. Many failures overall (an attacker rotating
// addresses) only delay the answer to failed logins; they never lock the owner
// out. mu is held for the bookkeeping only, never while a login waits.
type loginLimiter struct {
	mu     sync.Mutex
	fails  map[string][]time.Time
	global []time.Time // the newest globalSlowAt failures
}

// limit is one bucket a login counts in and the failures that lock it.
type limit struct {
	key string
	max int
}

// limits returns the buckets of a client address, narrowest first. An IPv6
// client also counts in the networks of wideLimits, since one customer can hold
// up to 65,536 /64s.
func limits(ip string) []limit {
	ls := []limit{{netx.Bucket(ip), clientFails}}
	a, err := netip.ParseAddr(ip)
	if a = a.Unmap().WithZone(""); err != nil || a.Is4() {
		return ls
	}
	for _, w := range wideLimits {
		ls = append(ls, limit{netip.PrefixFrom(a, w.bits).Masked().String(), w.max})
	}
	return ls
}

// prune drops entries older than failWindow. Caller holds mu.
func prune(ts []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= failWindow {
		i++
	}
	return ts[i:]
}

// attempt counts one login whose password was right or wrong. ok is false when
// a bucket is locked: the password must then be ignored, and retry says how
// long the lock lasts. Test and count are one step, so a parallel burst gets no
// more guesses than the limits allow. full names the bucket that this failure
// locked, if any.
func (l *loginLimiter) attempt(ls []limit, right bool, now time.Time) (ok bool, retry time.Duration, full string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ok = true
	for _, b := range ls {
		if ts := prune(l.fails[b.key], now); len(ts) >= b.max {
			ok, retry = false, max(retry, ts[0].Add(failWindow).Sub(now))
		}
	}
	if !ok || right {
		return ok, retry, ""
	}
	for _, b := range ls {
		l.fail(b.key, now)
		if len(l.fails[b.key]) >= b.max {
			full = b.key
		}
	}
	l.global = append(prune(l.global, now), now)
	if len(l.global) > globalSlowAt {
		l.global = l.global[1:]
	}
	return true, 0, full
}

// fail records a failure in one bucket. Caller holds mu.
func (l *loginLimiter) fail(key string, now time.Time) {
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	if _, known := l.fails[key]; !known && len(l.fails) >= maxClients {
		l.evict(now)
	}
	l.fails[key] = append(prune(l.fails[key], now), now)
}

// evict makes room: expired keys first, then the tenth of the keys whose last
// failure is oldest, so that a flood of new addresses rarely pays for the scan.
// Caller holds mu.
func (l *loginLimiter) evict(now time.Time) {
	last := make([]time.Time, 0, len(l.fails))
	for k, ts := range l.fails {
		if ts = prune(ts, now); len(ts) == 0 {
			delete(l.fails, k)
			continue
		}
		last = append(last, ts[len(ts)-1])
	}
	if len(l.fails) < maxClients {
		return
	}
	slices.SortFunc(last, time.Time.Compare)
	cut, drop := last[maxClients/10], maxClients/10
	for k, ts := range l.fails {
		if drop > 0 && !ts[len(ts)-1].After(cut) {
			delete(l.fails, k)
			drop--
		}
	}
}

// delay is how long a failed login waits before answering.
func (l *loginLimiter) delay(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(prune(l.global, now)) >= globalSlowAt {
		return slowDelay
	}
	return failDelay
}
