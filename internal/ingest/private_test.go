package ingest

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

const ip, ua = "203.0.113.77", "Mozilla/5.0 test"

// clock is a settable time source for Private.
type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock(tz *time.Location, h, m int) *clock {
	return &clock{time.Date(2026, 11, 20, h, m, 0, 0, tz)}
}

func TestPrivateSameDaySameVisitor(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	a1, s1 := p.Identify("s1", ip, ua)
	c.add(10 * time.Minute)
	a2, s2 := p.Identify("s1", ip, ua)
	if a1 != a2 || s1 != s2 {
		t.Errorf("got (%s,%s) then (%s,%s), want same visitor and session", a1, s1, a2, s2)
	}
	c.add(5 * time.Hour) // idle: new session, same visitor
	a3, s3 := p.Identify("s1", ip, ua)
	if a3 != a1 || s3 == s1 {
		t.Errorf("after idle: anon %s (want %s), session %s (want new)", a3, a1, s3)
	}
	if a4, _ := p.Identify("s1", ip, "other UA"); a4 == a1 {
		t.Error("different UA must be a different visitor")
	}
}

func TestPrivateDifferentSiteDifferentVisitor(t *testing.T) {
	p := NewPrivate(time.UTC, newClock(time.UTC, 9, 0).now)
	a1, _ := p.Identify("s1", ip, ua)
	a2, _ := p.Identify("s2", ip, ua)
	if a1 == a2 {
		t.Errorf("same anon %s across sites", a1)
	}
}

func TestPrivateNextDayNewVisitor(t *testing.T) {
	tz := time.FixedZone("IST", 5*3600+1800)
	c := newClock(tz, 22, 0)
	p := NewPrivate(tz, c.now)
	a1, _ := p.Identify("s1", ip, ua)
	c.add(3 * time.Hour) // 01:00 next day in tz, 2 h idle
	a2, _ := p.Identify("s1", ip, ua)
	if a1 == a2 {
		t.Errorf("anon %s carried across days", a1)
	}
}

func TestPrivateMidnightStraddleKeepsSession(t *testing.T) {
	tz := time.FixedZone("IST", 5*3600+1800)
	c := newClock(tz, 23, 59)
	p := NewPrivate(tz, c.now)
	a1, s1 := p.Identify("s1", ip, ua)
	c.add(2 * time.Minute) // 00:01 next day
	a2, s2 := p.Identify("s1", ip, ua)
	if a1 != a2 || s1 != s2 {
		t.Errorf("got (%s,%s) then (%s,%s), want the same visit", a1, s1, a2, s2)
	}
	// A visitor first seen after midnight gets today's salt.
	b1, _ := p.Identify("s1", "198.51.100.1", ua)
	c.add(24 * time.Hour)
	b2, _ := p.Identify("s1", "198.51.100.1", ua)
	if b1 == b2 {
		t.Error("salt did not rotate")
	}
}

func TestPrivateSession30MinIdle(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	_, s1 := p.Identify("s1", ip, ua)
	c.add(29 * time.Minute)
	_, s2 := p.Identify("s1", ip, ua)
	c.add(31 * time.Minute)
	_, s3 := p.Identify("s1", ip, ua)
	if s1 != s2 {
		t.Errorf("29 min idle split the session: %s, %s", s1, s2)
	}
	if s3 == s2 {
		t.Errorf("31 min idle kept the session %s", s3)
	}
}

func TestPrivateSessionMax24h(t *testing.T) {
	c := newClock(time.UTC, 0, 1)
	p := NewPrivate(time.UTC, c.now)
	_, first := p.Identify("s1", ip, ua)
	var last string
	for range 24 * 4 { // active every 15 min for a day
		c.add(15 * time.Minute)
		_, last = p.Identify("s1", ip, ua)
	}
	if last == first {
		t.Error("session lasted over 24 h")
	}
}

func TestPrivateSaltNotDerivableFromIP(t *testing.T) {
	now := newClock(time.UTC, 9, 0).now
	a, s := NewPrivate(time.UTC, now).Identify("s1", ip, ua)
	if !strings.HasPrefix(a, "p_") || len(a) != 24 {
		t.Errorf("anon %q: want p_ prefix and length 24", a)
	}
	if !reID.MatchString(a) || !reID.MatchString(s) {
		t.Errorf("anon %q / session %q not in the id charset", a, s)
	}
	if strings.Contains(a, ip) || strings.Contains(s, ip) {
		t.Errorf("anon %q / session %q contains the IP", a, s)
	}
	// The salt is random per instance, so the same inputs give a different anon.
	if b, _ := NewPrivate(time.UTC, now).Identify("s1", ip, ua); a == b {
		t.Errorf("two instances derived the same anon %s", a)
	}
}

func TestPrivateSweepsIdleSessions(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	p.Identify("s1", ip, ua)
	c.add(time.Hour)
	p.Identify("s1", "198.51.100.1", ua)
	if n := len(p.sess); n != 1 {
		t.Errorf("%d sessions after sweep, want 1", n)
	}
}

func TestPrivateSessionMapCapped(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	p.max = 1000
	for i := 0; i < p.max+50; i++ {
		_, sid := p.Identify("s1", ip, fmt.Sprintf("ua-%d", i))
		if sid == "" {
			t.Fatalf("empty session id at %d", i)
		}
	}
	if len(p.sess) > p.max {
		t.Fatalf("sess size %d > cap %d", len(p.sess), p.max)
	}
	// a visitor beyond the cap has a stable session
	_, a := p.Identify("s1", ip, "overflow-ua")
	_, b := p.Identify("s1", ip, "overflow-ua")
	if a == "" || a != b {
		t.Errorf("session not stable: %q vs %q", a, b)
	}
	// after expiry and a minute-spaced sweep, space frees up
	c.add(sessIdle + 2*time.Minute)
	p.Identify("s1", ip, "fresh-ua")
	if len(p.sess) > 1 {
		t.Errorf("sweep did not free expired entries: %d left", len(p.sess))
	}
}

func TestPrivateSameSlash64SameVisitor(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	a1, _ := p.Identify("s1", "2001:db8::1", ua)
	a2, _ := p.Identify("s1", "2001:db8::ffff", ua)
	if a1 != a2 {
		t.Errorf("same /64 gave %s and %s", a1, a2)
	}
}

// BUGS.md #46: "a new UTM source or an outside referrer starts a new session"
// holds in private mode too.
func TestPrivateNewSourceStartsSession(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	a1, s1 := p.IdentifyFrom("s1", ip, ua, "google", p.now())
	c.add(time.Minute)
	_, s2 := p.IdentifyFrom("s1", ip, ua, "", p.now()) // next page, no source
	c.add(time.Minute)
	_, s3 := p.IdentifyFrom("s1", ip, ua, "google", p.now()) // the landing page again
	if s2 != s1 || s3 != s1 {
		t.Errorf("sessions %s %s %s, want one: nothing new arrived", s1, s2, s3)
	}
	c.add(time.Minute)
	a4, s4 := p.IdentifyFrom("s1", ip, ua, "facebook", p.now())
	if a4 != a1 || s4 == s1 {
		t.Errorf("second campaign: anon %s session %s, want the same visitor in a new session", a4, s4)
	}
	c.add(time.Minute)
	if _, s5 := p.Identify("s1", ip, ua); s5 != s4 {
		t.Errorf("an event after the second landing got session %s, want %s", s5, s4)
	}
	// a session that began with no source, then a campaign click
	_, d1 := p.IdentifyFrom("s1", "198.51.100.1", ua, "", p.now())
	_, d2 := p.IdentifyFrom("s1", "198.51.100.1", ua, "newsletter", p.now())
	if d1 == d2 {
		t.Error("a campaign click after a direct visit must start a new session")
	}
}

func TestPrivateResumeNewSource(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	a, s := p.IdentifyFrom("s1", ip, ua, "google", p.now())
	v := visit{Anon: a, Session: s, Issued: c.now()}
	c.add(time.Minute)
	if _, s2 := p.ResumeFrom("s1", v, "google", p.now()); s2 != s {
		t.Errorf("same source: session %s, want %s", s2, s)
	}
	if _, s3 := p.Resume("s1", v); s3 != s {
		t.Errorf("no source: session %s, want %s", s3, s)
	}
	_, s4 := p.ResumeFrom("s1", v, "facebook", p.now())
	if s4 == s {
		t.Error("a single-page-app pageview with a new utm_source must start a new session")
	}
	// after a restart the token's session is taken back, whatever source the pageview names
	p = NewPrivate(time.UTC, c.now)
	if _, s5 := p.ResumeFrom("s1", v, "google", p.now()); s5 != s {
		t.Errorf("after restart: session %s, want the token's %s", s5, s)
	}
	if _, s6 := p.ResumeFrom("s1", v, "google", p.now()); s6 != s {
		t.Errorf("after restart, same campaign again: session %s, want %s", s6, s)
	}
}

// Which visits were joined is kept in memory, and /_t/e takes requests from anyone: an entry
// must go once no token of its visit opens any more (24 hours), or the map only ever grows.
func TestJoinedVisitIsForgottenAfterADay(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	v := visit{Session: "0011223344556677"}
	p.Link("s1", v, "anon-new", "sess-new", c.now())
	p.Link("s1", visit{Session: "8899aabbccddeeff"}, "anon-two", "sess-two", c.now().Add(2*time.Hour))

	c.add(23 * time.Hour)
	p.Identify("s1", ip, ua) // any request sweeps
	if l, ok := p.Linked("s1", v); !ok || l.anon != "anon-new" || l.session != "sess-new" {
		t.Fatalf("after 23 hours the join is %+v, %v: a token of the visit still opens, so it must be known", l, ok)
	}
	c.add(time.Hour + 2*time.Minute)
	p.Identify("s1", ip, ua)
	if _, ok := p.Linked("s1", v); ok {
		t.Error("the join is still kept after 24 hours")
	}
	p.mu.Lock()
	n := len(p.links)
	p.mu.Unlock()
	if n != 1 {
		t.Errorf("%d joins kept, want 1: the one made two hours later", n)
	}
}

// The sessions of one visit are remembered for the join, in memory, and /_t/e takes requests
// from anyone: a visit keeps the last maxChain of them, the map is capped like the others, and
// an entry goes once its session is over and its last token no longer opens.
func TestSessionsBeforeAreBounded(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	var ids []string
	for i := range maxChain + 3 {
		_, s := p.IdentifyFrom("s1", ip, ua, "source-"+strconv.Itoa(i), p.now())
		ids = append(ids, s)
		c.add(time.Minute)
	}
	last := visit{Session: ids[len(ids)-1]}
	got := p.Before("s1", last)
	if len(got) != maxChain || got[0] != ids[len(ids)-2] || got[maxChain-1] != ids[len(ids)-1-maxChain] {
		t.Fatalf("before the last session: %v, want the %d sessions before it, newest first, of %v", got, maxChain, ids)
	}
	// one of them was joined before: it and what came before it are somebody else's
	p.Link("s1", visit{Session: ids[len(ids)-3]}, "anon-x", "sess-x", c.now())
	if got := p.Before("s1", last); len(got) != 1 || got[0] != ids[len(ids)-2] {
		t.Errorf("after a join of the session two back: %v, want only %s", got, ids[len(ids)-2])
	}
	// an idle gap ends the visit: the next session has nothing before it
	c.add(31 * time.Minute)
	_, s := p.IdentifyFrom("s1", ip, ua, "later", p.now())
	if got := p.Before("s1", visit{Session: s}); len(got) != 0 {
		t.Errorf("a session after 31 idle minutes has %v before it, want nothing", got)
	}

	p.max = len(p.before) // full: no new entry, and the visit is joined without its earlier sessions
	_, s2 := p.IdentifyFrom("s1", ip, ua, "one-more", p.now())
	if got := p.Before("s1", visit{Session: s2}); len(got) != 0 || len(p.before) != p.max {
		t.Errorf("at the cap: %v before the new session and %d entries, want none and %d", got, len(p.before), p.max)
	}
	c.add(sessMax + tokenMaxAge + 2*time.Minute)
	p.Identify("s1", ip, ua) // any request sweeps
	if n := len(p.before); n != 0 {
		t.Errorf("%d entries kept after two days, want 0", n)
	}
}

// One website with more live sessions than there is room for must not touch the visits on another website, with or
// without a visit token.
func TestFullTableSparesTheQuietSite(t *testing.T) {
	c := newClock(time.UTC, 12, 20)
	p := NewPrivate(time.UTC, c.now)
	p.max = 100
	flood := func(n int) {
		for i := range n {
			p.Identify("noisy", ip, fmt.Sprintf("ua-%d-%d", i, c.now().Unix()))
		}
	}
	flood(150)
	_, first := p.Identify("quiet", ip, ua)
	_, noisy := p.Identify("noisy", ip, ua)
	v := visit{Anon: "p_" + strings.Repeat("ab", 11), Session: strings.Repeat("cd", 8), Issued: c.now()}
	for range 6 {
		c.add(5 * time.Minute) // over 12:30, where the old fallback id changed
		flood(150)
		if _, s := p.Identify("quiet", ip, ua); s != first {
			t.Fatalf("the visit on the quiet site was split at %s", c.now().Format("15:04"))
		}
		// On the noisy site itself the token keeps the visit together, also when its session had to go.
		if _, s := p.Resume("noisy", v); s != v.Session {
			t.Fatalf("the visit with a token was split at %s", c.now().Format("15:04"))
		}
		v.Issued = c.now()
	}
	if len(p.sess) != 100 {
		t.Fatalf("%d sessions, want 100", len(p.sess))
	}
	if _, s := p.Identify("noisy", ip, ua); s == noisy {
		t.Error("the longest idle session of the busiest site did not go")
	}
	c.add(sessIdle + time.Minute)
	p.Identify("quiet", ip, ua)
	if len(p.sess) != 1 || len(p.sites) != 1 {
		t.Errorf("%d sessions of %d sites are left after the sweep", len(p.sess), len(p.sites))
	}
}

// A visit whose session had to go for room comes back with its token: same session, and the campaign of the
// pageview that brings it back does not split it. The sessions before it and a join of it are still known.
func TestVisitThatGaveWayKeepsItsHistory(t *testing.T) {
	c := newClock(time.UTC, 9, 0)
	p := NewPrivate(time.UTC, c.now)
	p.max = 10
	_, first := p.IdentifyFrom("s1", ip, ua, "google", p.now())
	c.add(time.Second)
	a, second := p.IdentifyFrom("s1", ip, ua, "login.example", p.now())
	v := visit{Anon: a, Session: second, Issued: c.now()}
	c.add(time.Minute)
	for i := range 20 {
		p.Identify("s1", ip, fmt.Sprint("other-", i))
	}
	if p.sess[a] != nil {
		t.Fatal("the session did not give way")
	}
	if got := p.Before("s1", v); len(got) != 1 || got[0] != first {
		t.Errorf("sessions before it: %v, want %s", got, first)
	}
	p.Link("s1", v, "anon-new", "sess-new", c.now())
	for range 2 {
		if _, s := p.ResumeFrom("s1", v, "login.example", p.now()); s != second {
			t.Errorf("back with its token: session %s, want %s", s, second)
		}
	}
	if l, ok := p.Linked("s1", v); !ok || l.session != "sess-new" {
		t.Errorf("the join is forgotten: %+v %v", l, ok)
	}
	n := 0
	for _, l := range p.sites {
		n += l.Len()
	}
	if len(p.sess) > p.max || n != len(p.sess) {
		t.Errorf("%d sessions, %d in the lists by site, room for %d", len(p.sess), n, p.max)
	}
}
