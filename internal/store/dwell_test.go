package store

import "testing"

// dwell_ms is how long a pageview stayed active, and reports take a session's length from it.
// A late engage folds into its pageview whenever it arrives (BUGS.md #121, #355), so the hours
// a tab sat hidden before it must not become part of the visit: a session ends after 30 idle
// minutes.
func TestFoldDoesNotCountIdleHoursAsDwell(t *testing.T) {
	const sec, min, hour = 1000, 60_000, 3_600_000
	cases := []struct {
		name    string
		engages []Event
		dwell   int
		engaged int
	}{
		{"read 20 s, hidden for 10 hours, read 3 s more",
			[]Event{eng("/", 1000+20*sec, 20*sec, 0), eng("/", 1000+10*hour, 23*sec, 0)}, 23 * sec, 23 * sec},
		{"opened in a background tab, read for 40 s three hours later",
			[]Event{eng("/", 1000+3*hour, 40*sec, 0)}, 40 * sec, 40 * sec},
		{"read for 45 minutes without a break",
			[]Event{eng("/", 1000+45*min, 45*min, 0)}, 45 * min, 45 * min},
		{"hidden for 20 minutes between two reads",
			[]Event{eng("/", 1000+2*min, 2*min, 0), eng("/", 1000+23*min, 3*min, 0)}, 23 * min, 3 * min},
		{"hidden for exactly 30 minutes: still the same visit",
			[]Event{eng("/", 1000+2*min, 2*min, 0), eng("/", 1000+33*min, 3*min, 0)}, 33 * min, 3 * min},
		{"hidden for 30 minutes and a second: the idle time is left out",
			[]Event{eng("/", 1000+2*min, 2*min, 0), eng("/", 1000+33*min+sec, 3*min, 0)}, 3 * min, 3 * min},
		{"three breaks of 20 minutes: none is over the limit, all count",
			[]Event{eng("/", 1000+min, min, 0), eng("/", 1000+22*min, 2*min, 0), eng("/", 1000+43*min, 3*min, 0), eng("/", 1000+64*min, 4*min, 0)}, 64 * min, 4 * min},
		{"the same engage sent again after hours adds nothing",
			[]Event{eng("/", 1000+20*sec, 20*sec, 0), eng("/", 1000+10*hour, 20*sec, 0)}, 20 * sec, 20 * sec},
		{"the late engage stored first, the early one after it",
			[]Event{eng("/", 1000+10*hour, 23*sec, 0), eng("/", 1000+20*sec, 20*sec, 0)}, 23 * sec, 23 * sec},
		{"a long read after the idle hours counts from where the page was",
			[]Event{eng("/", 1000+20*sec, 20*sec, 0), eng("/", 1000+10*hour, 20*sec+45*min, 0)}, 20*sec + 45*min, 20*sec + 45*min},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := openTest(t)
			s.Enqueue(pv("/", 1000))
			for _, e := range c.engages {
				s.Enqueue(e)
				if err := s.Flush(); err != nil {
					t.Fatal(err)
				}
			}
			if n := count(t, s, "SELECT count(*) FROM events"); n != 1 {
				t.Fatalf("rows %d, want the one pageview", n)
			}
			if d, e := count(t, s, "SELECT dwell_ms FROM events"), count(t, s, "SELECT engaged_ms FROM events"); d != c.dwell || e != c.engaged {
				t.Errorf("dwell_ms=%d engaged_ms=%d, want %d and %d", d, e, c.dwell, c.engaged)
			}
		})
	}
}
