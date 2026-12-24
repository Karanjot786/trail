package query

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

// Gate lets a fixed number of reports run at once and makes the others wait their turn. Every
// report holds its own SQLite connection, with its own page cache, sorters and temporary tables,
// outside the Go heap (GOMEMLIMIT does not see them), and uses a whole CPU core while it runs.
// Without a bound, the twenty requests of one dashboard page, or a burst through a share link,
// all run at the same moment: memory grows with their number, and on a small server they take
// longer together than in turn.
//
// One site can hold n turns, and there is one more than that, so while only one site is busy
// another site's report starts at once instead of waiting for a slow one to end.
//
// Turns are shared out fairly. The next free one goes to the site that has had the least running
// time since it began to ask, and within the site to the caller (the dashboard, one API token,
// one share link) that has had the least; one caller's reports run in the order they came. So a
// site whose reports are slow and many cannot keep a small site waiting for all of them. Time
// alone could leave a site behind for as long as others keep coming, so one that has had nothing
// running for maxIdle goes first.
type Gate struct {
	n    int // turns one site can hold
	wait time.Duration
	now  func() time.Time // tests replace it

	mu   sync.Mutex
	free int   // turns nobody holds; while one is free, only sites that hold n have reports waiting
	all  share // its kids are the sites, and theirs the callers
}

const (
	// DefaultWait is how long a report may wait for its turn by default. With the 25 seconds it
	// may then run, an answer comes within a minute, which is what proxies commonly allow.
	DefaultWait = 30 * time.Second
	// maxIdle is how long a site (or a caller) can wait with nothing running before it goes
	// ahead of the ones that have had less running time.
	maxIdle = 5 * time.Second
)

// ErrBusy is Enter's error when no turn came within the gate's wait.
var ErrBusy = errors.New("no turn: the server is busy with other reports")

// share is what one site, or one caller of a site, has at the gate. It exists while something
// of it runs or waits.
type share struct {
	kids    map[string]*share
	queue   []chan struct{} // a caller's reports that wait, in order; closed when the turn comes
	waiting int             // reports that wait, the kids' included
	running int             // the same for reports that run
	used    time.Duration   // running time up to at, added over reports that ran side by side
	at      time.Time
	idle    time.Time // when it last had something running, or first asked
}

// NewGate returns a gate that lets n reports (at least one) of a site run at once, n+1 in all,
// and lets one wait for its turn for at most wait.
func NewGate(n int, wait time.Duration) *Gate {
	n = max(n, 1)
	return &Gate{n: n, wait: wait, now: time.Now, free: n + 1}
}

// DefaultSlots is how many reports of a site run at once by default: one per CPU the process may use
// (GOMAXPROCS), and at least two so that a short report is not stuck behind one long one.
func DefaultSlots() int { return max(runtime.GOMAXPROCS(0), 2) }

// Wait is how long a report waits for its turn before Enter gives up.
func (g *Gate) Wait() time.Duration { return g.wait }

// Enter waits for a turn for one report of site, asked for by caller. It returns the function
// that gives the turn back (calling it more than once is harmless), ErrBusy when no turn came in
// the gate's wait, or ctx's error when ctx ended first; a caller that gave up holds no turn. A
// free turn is taken without looking at ctx. waits, when not nil, is called once if the report
// has to wait, before it does. A nil gate has no
// limit.
func (g *Gate) Enter(ctx context.Context, site, caller string, waits func()) (leave func(), err error) {
	if g == nil {
		return func() {}, nil
	}
	g.mu.Lock()
	now := g.now()
	s := g.all.kid(site, now)
	path := [2]*share{s, s.kid(caller, now)}
	leave = sync.OnceFunc(func() { g.leave(path, site, caller) })
	if g.free > 0 && s.running < g.n {
		g.take(path, now)
		g.mu.Unlock()
		return leave, nil
	}
	turn := make(chan struct{})
	path[1].queue = append(path[1].queue, turn)
	for _, x := range path {
		x.waiting++
	}
	g.mu.Unlock()

	if waits != nil {
		waits()
	}
	t := time.NewTimer(g.wait)
	defer t.Stop()
	select {
	case <-turn:
		return leave, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-t.C:
		err = ErrBusy
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, c := range path[1].queue {
		if c == turn {
			path[1].queue = append(path[1].queue[:i], path[1].queue[i+1:]...)
			for _, x := range path {
				x.waiting--
			}
			g.tidy(path, site, caller)
			return nil, err
		}
	}
	return leave, nil // the turn came at the same moment
}

// kid returns the share called key, made if it is new. A new one starts level with the one that
// has had the least: it neither pays for the time it did not ask nor saves it up.
func (s *share) kid(key string, now time.Time) *share {
	if k := s.kids[key]; k != nil {
		return k
	}
	k := &share{at: now, idle: now}
	first := true
	for _, o := range s.kids {
		if u := o.usedAt(now); first || u < k.used {
			k.used, first = u, false
		}
	}
	if s.kids == nil {
		s.kids = map[string]*share{}
	}
	s.kids[key] = k
	return k
}

func (s *share) usedAt(now time.Time) time.Duration {
	return s.used + time.Duration(s.running)*now.Sub(s.at)
}

// run adds d to the reports that run.
func (s *share) run(d int, now time.Time) {
	s.used, s.at = s.usedAt(now), now
	s.running += d
}

// take gives a free turn to path.
func (g *Gate) take(path [2]*share, now time.Time) {
	g.free--
	for _, s := range path {
		s.run(1, now)
	}
}

// leave gives path's turn back and hands it to the next report that waits.
func (g *Gate) leave(path [2]*share, site, caller string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	g.free++
	for _, s := range path {
		s.run(-1, now)
		s.idle = now
	}
	if s := g.all.next(now, g.n); s != nil {
		c := s.next(now, g.n)
		close(c.queue[0])
		c.queue = c.queue[1:]
		s.waiting--
		c.waiting--
		g.take([2]*share{s, c}, now)
	}
	g.tidy(path, site, caller)
}

// next picks the kid whose turn it is: one that waits and holds fewer than n turns, or nil.
func (s *share) next(now time.Time, n int) *share {
	var best *share
	for _, k := range s.kids {
		if k.waiting > 0 && k.running < n && (best == nil || k.before(best, now)) {
			best = k
		}
	}
	return best
}

// before reports whether a goes ahead of b: first the ones left idle too long, the longest
// first, then the one with the least running time.
func (a *share) before(b *share, now time.Time) bool {
	late := func(s *share) bool { return s.running == 0 && now.Sub(s.idle) >= maxIdle }
	switch la, lb := late(a), late(b); {
	case la != lb:
		return la
	case la:
		return a.idle.Before(b.idle)
	}
	if ua, ub := a.usedAt(now), b.usedAt(now); ua != ub {
		return ua < ub
	}
	return a.idle.Before(b.idle)
}

// tidy forgets the shares of path that have nothing left at the gate.
func (g *Gate) tidy(path [2]*share, site, caller string) {
	if s := path[1]; s.running+s.waiting == 0 {
		delete(path[0].kids, caller)
	}
	if s := path[0]; s.running+s.waiting == 0 {
		delete(g.all.kids, site)
	}
}
