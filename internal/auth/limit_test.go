package auth

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiterBounded(t *testing.T) {
	var l loginLimiter
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i <= maxClients; i++ {
		l.fail("k"+strconv.Itoa(i), now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(l.fails) > maxClients {
		t.Fatalf("%d clients tracked", len(l.fails))
	}
}

// The slow-down needs only the newest failures; a flood must not grow a list.
func TestLimiterGlobalBounded(t *testing.T) {
	var l loginLimiter
	now := time.Unix(1_800_000_000, 0)
	for i := range 5000 {
		l.attempt([]limit{{"k" + strconv.Itoa(i), clientFails}}, false, now)
	}
	if len(l.global) > globalSlowAt {
		t.Fatalf("%d global failures kept, want at most %d", len(l.global), globalSlowAt)
	}
}
