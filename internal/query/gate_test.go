package query

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// No more than n reports of a site are inside at once, however many arrive, and every one gets a turn.
func TestGateBoundsHowManyRunAtOnce(t *testing.T) {
	const n, callers = 3, 60
	g := NewGate(n, time.Minute)
	var inside, most, done atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			leave, err := g.Enter(context.Background(), "s", "", nil)
			if err != nil {
				t.Error(err)
				return
			}
			now := inside.Add(1)
			for {
				m := most.Load()
				if now <= m || most.CompareAndSwap(m, now) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			inside.Add(-1)
			leave()
			leave() // giving a turn back twice must not free a second one
			done.Add(1)
		}()
	}
	wg.Wait()
	if most.Load() != n || done.Load() != callers {
		t.Fatalf("%d ran at once (limit %d), %d of %d finished", most.Load(), n, done.Load(), callers)
	}
}

// A caller whose context ends while it waits leaves the queue with the context's error and
// holds no turn; one caller's reports get their turns in the order of arrival.
func TestGateWaitersGiveUpAndKeepTheirOrder(t *testing.T) {
	g := NewGate(1, time.Minute)
	leave, err := g.Enter(context.Background(), "s", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := g.Enter(ctx, "s", "", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a waiter past its deadline got %v", err)
	}
	gone, stop := context.WithCancel(context.Background())
	stop()
	if _, err := g.Enter(gone, "s", "", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a caller that had already gone got %v", err)
	}
	// Three waiters arrive one after another; they must run in that order.
	order := make(chan int, 3)
	arrived := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arrived <- struct{}{}
			l, err := g.Enter(context.Background(), "s", "", nil)
			if err != nil {
				t.Error(err)
				return
			}
			order <- i
			l()
		}()
		<-arrived                         // waiter i is running and its next step is Enter
		time.Sleep(50 * time.Millisecond) // let it queue before the next arrives
	}
	leave()
	wg.Wait()
	close(order)
	want := 0
	for got := range order {
		if got != want {
			t.Fatalf("waiter %d ran in place %d", got, want)
		}
		want++
	}
	// The waiters that gave up took nothing with them: the one turn is free again, and a free
	// turn is taken whatever the context says (the error only ever means "full").
	free, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	for _, ctx := range []context.Context{free, gone} {
		if l, err := g.Enter(ctx, "s", "", nil); err != nil {
			t.Fatalf("the turn was not given back: %v", err)
		} else {
			l()
		}
	}
	if l, err := (*Gate)(nil).Enter(free, "s", "", nil); err != nil {
		t.Fatalf("a nil gate must not limit: %v", err)
	} else {
		l()
	}
	if DefaultSlots() < 2 {
		t.Fatalf("DefaultSlots = %d", DefaultSlots())
	}
}

// gateRig drives a gate by hand, on a clock that only moves when told to.
type gateRig struct {
	t   *testing.T
	g   *Gate
	now time.Time
	ran chan gateRun
}

type gateRun struct {
	name  string
	leave func()
}

func newGateRig(t *testing.T, n int) *gateRig {
	r := &gateRig{t: t, g: NewGate(n, time.Minute), now: time.Unix(1_800_000_000, 0), ran: make(chan gateRun, 100)}
	r.g.now = func() time.Time { return r.now }
	return r
}

// ask sends one report of site for caller and returns once it runs or waits in the queue.
func (r *gateRig) ask(site, caller string) {
	r.t.Helper()
	in := make(chan struct{}, 1)
	go func() {
		leave, err := r.g.Enter(context.Background(), site, caller, func() { in <- struct{}{} })
		if err != nil {
			r.t.Error(err)
			return
		}
		r.ran <- gateRun{site + caller, leave}
		select {
		case in <- struct{}{}:
		default:
		}
	}()
	select {
	case <-in:
	case <-time.After(10 * time.Second):
		r.t.Fatalf("%s neither ran nor waited", site+caller)
	}
}

// next is the report that got a turn; none says that nothing did.
func (r *gateRig) next() gateRun {
	r.t.Helper()
	select {
	case x := <-r.ran:
		return x
	case <-time.After(10 * time.Second):
		r.t.Fatal("nobody got the free turn")
		return gateRun{}
	}
}

func (r *gateRig) none() {
	r.t.Helper()
	time.Sleep(20 * time.Millisecond)
	select {
	case x := <-r.ran:
		r.t.Fatalf("%s got a turn there was not", x.name)
	default:
	}
}

// finish lets x run for d and gives its turn back.
func (r *gateRig) finish(x gateRun, d time.Duration) {
	r.g.mu.Lock()
	r.now = r.now.Add(d)
	r.g.mu.Unlock()
	x.leave()
}

// drain gives back the turns in held and every later one, until nothing waits.
func (r *gateRig) drain(held ...gateRun) {
	r.t.Helper()
	for _, x := range held {
		x.leave()
	}
	for {
		r.g.mu.Lock()
		left := len(r.g.all.kids)
		r.g.mu.Unlock()
		if left == 0 {
			return
		}
		r.next().leave()
	}
}

func (r *gateRig) empty() {
	r.t.Helper()
	r.g.mu.Lock()
	defer r.g.mu.Unlock()
	if len(r.g.all.kids) != 0 || r.g.free != r.g.n+1 {
		r.t.Errorf("the gate is idle but remembers %d sites and has %d of %d turns", len(r.g.all.kids), r.g.free, r.g.n+1)
	}
}

// One site's burst must not hold up another site: its report starts at once while only the one
// site is busy, and gets the next free turn when every turn is taken, however long the queue.
func TestGateServesASmallSiteDuringABurst(t *testing.T) {
	r := newGateRig(t, 2)
	for range 20 {
		r.ask("big", "")
	}
	a, b := r.next(), r.next()
	r.none() // a site holds two turns at most
	r.ask("small", "")
	s := r.next()
	if s.name != "small" {
		t.Fatalf("%s ran, want the small site's report at once", s.name)
	}
	// A third site comes while all three turns are taken: the next one is its.
	r.ask("third", "")
	r.none()
	r.finish(a, 2*time.Second)
	c := r.next()
	if c.name != "third" {
		t.Fatalf("the turn went to %s, want the site that had none", c.name)
	}
	r.finish(s, time.Second)
	r.finish(c, time.Second)
	b.leave()
	for range 18 { // the burst goes on, two at a time
		if x := r.next(); x.name != "big" {
			t.Fatalf("%s ran", x.name)
		} else {
			x.leave()
		}
	}
	r.empty()
}

// Turns are shared by running time, not by count: next to two sites whose reports take 4
// seconds, a page of quick reports is done after a few of theirs, not after one of theirs each.
func TestGateSharesRunningTime(t *testing.T) {
	r := newGateRig(t, 1)
	for range 20 {
		r.ask("slow1", "")
		r.ask("slow2", "")
	}
	type job struct {
		gateRun
		end time.Time
	}
	slow, quick := 0, 0
	start := func() job {
		x := r.next()
		if x.name == "quick" {
			quick++
			return job{x, r.now.Add(100 * time.Millisecond)}
		}
		slow++
		return job{x, r.now.Add(4 * time.Second)}
	}
	held := []job{start(), start()}
	for range 15 {
		r.ask("quick", "")
	}
	for len(held) > 0 {
		if held[len(held)-1].end.Before(held[0].end) { // the one that ends first
			held[0], held[len(held)-1] = held[len(held)-1], held[0]
		}
		x := held[0]
		held = held[1:]
		r.finish(x.gateRun, x.end.Sub(r.now))
		if quick < 15 && slow > 4 {
			t.Fatalf("%d slow reports started before the quick site had %d of its 15", slow, quick)
		}
		// Two sites with reports left fill both turns; the last one alone may hold one.
		select {
		case y := <-r.ran:
			r.ran <- y
			held = append(held, start())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if slow != 40 || quick != 15 {
		t.Errorf("%d slow and %d quick reports ran, want 40 and 15", slow, quick)
	}
	r.empty()
}

// Within a site the callers share the turns: a flood through a share link does not lock the
// owner's dashboard out.
func TestGateSharesASiteBetweenCallers(t *testing.T) {
	r := newGateRig(t, 1)
	for range 50 {
		r.ask("s", "/share")
	}
	x := r.next()
	r.ask("s", "")
	r.finish(x, time.Second)
	if x = r.next(); x.name != "s" {
		t.Fatalf("the turn went to %s, want the dashboard", x.name)
	}
	x.leave()
	for range 49 {
		r.next().leave()
	}
	r.empty()
}

// Quick reports that never stop coming cannot shut a slow site out: after maxIdle with nothing
// running it goes first.
func TestGateDoesNotStarveASlowSite(t *testing.T) {
	r := newGateRig(t, 1)
	r.ask("slow", "")
	r.ask("slow", "")
	first := r.next()
	r.ask("q0", "")
	held := []gateRun{r.next()}
	for i := range 6 { // every one a site of its own, so none has used anything
		r.ask("q"+string(rune('a'+i)), "")
		r.ask("p"+string(rune('a'+i)), "")
	}
	r.finish(first, 20*time.Second)
	held = append(held, r.next())
	var waited time.Duration
	for i := 0; ; i++ {
		if held[0].name == "slow" || held[1].name == "slow" {
			break
		}
		if waited > maxIdle+time.Second {
			t.Fatalf("the slow site has waited %v with nothing running", waited)
		}
		r.ask("q"+string(rune('g'+i)), "") // the quick ones keep coming
		r.finish(held[0], 500*time.Millisecond)
		waited += 500 * time.Millisecond
		held = []gateRun{held[1], r.next()}
	}
	if waited < maxIdle-time.Second {
		t.Errorf("the slow site went first after %v: the test never held it back", waited)
	}
	r.drain(held...)
	r.empty()
}

// A report that gets no turn in the gate's wait gets ErrBusy, waits is called only when there is
// a wait, and what gave up is forgotten.
func TestGateGivesUpAfterItsWait(t *testing.T) {
	g := NewGate(1, 30*time.Millisecond)
	waits := 0
	leave, err := g.Enter(context.Background(), "s", "", func() { waits++ })
	if err != nil || waits != 0 {
		t.Fatalf("a free turn: %v, waits called %d times", err, waits)
	}
	if _, err := g.Enter(context.Background(), "s", "x", func() { waits++ }); !errors.Is(err, ErrBusy) || waits != 1 {
		t.Fatalf("no turn: %v, waits called %d times", err, waits)
	}
	leave()
	if len(g.all.kids) != 0 || g.free != 2 {
		t.Errorf("%d sites remembered, %d turns free", len(g.all.kids), g.free)
	}
	if DefaultWait+25*time.Second >= time.Minute {
		t.Errorf("a report can take %v with its wait: past the minute a proxy allows", DefaultWait+25*time.Second)
	}
}

// Many sites and callers at random, some giving up: never more than n of a site or n+1 in all
// at once, nobody is lost, and nothing is left behind.
func TestGateUnderRandomLoad(t *testing.T) {
	const n = 2
	g := NewGate(n, time.Minute)
	var all atomic.Int32
	var site [5]atomic.Int32
	var wg sync.WaitGroup
	for i := range 600 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			if i%7 == 0 {
				c, cancel := context.WithTimeout(ctx, time.Duration(i%11)*time.Millisecond)
				defer cancel()
				ctx = c
			}
			k := i % len(site)
			leave, err := g.Enter(ctx, string(rune('a'+k)), string(rune('0'+i%3)), nil)
			if err != nil {
				if i%7 != 0 {
					t.Error(err)
				}
				return
			}
			if a, s := all.Add(1), site[k].Add(1); a > n+1 || s > n {
				t.Errorf("%d at once, %d of one site", a, s)
			}
			time.Sleep(time.Duration(i%5) * 100 * time.Microsecond)
			site[k].Add(-1)
			all.Add(-1)
			leave()
		}()
	}
	wg.Wait()
	if len(g.all.kids) != 0 || g.free != n+1 {
		t.Errorf("%d sites remembered, %d turns free", len(g.all.kids), g.free)
	}
}
