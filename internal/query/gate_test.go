package query

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// No more than n callers are inside at once, however many arrive, and every one gets a turn.
func TestGateBoundsHowManyRunAtOnce(t *testing.T) {
	const n, callers = 3, 60
	g := NewGate(n)
	var inside, most, done atomic.Int32
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			leave, err := g.Enter(context.Background())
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
// holds no turn; turns are handed out in the order of arrival.
func TestGateWaitersGiveUpAndKeepTheirOrder(t *testing.T) {
	g := NewGate(1)
	leave, err := g.Enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := g.Enter(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a waiter past its deadline got %v", err)
	}
	gone, stop := context.WithCancel(context.Background())
	stop()
	if _, err := g.Enter(gone); !errors.Is(err, context.Canceled) {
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
			l, err := g.Enter(context.Background())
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
		if l, err := g.Enter(ctx); err != nil {
			t.Fatalf("the turn was not given back: %v", err)
		} else {
			l()
		}
	}
	if l, err := (*Gate)(nil).Enter(free); err != nil {
		t.Fatalf("a nil gate must not limit: %v", err)
	} else {
		l()
	}
	if DefaultSlots() < 2 {
		t.Fatalf("DefaultSlots = %d", DefaultSlots())
	}
}
