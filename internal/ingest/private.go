package ingest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"sync"
	"time"

	"trail/internal/netx"
)

const (
	sessIdle    = 30 * time.Minute
	sessMax     = 24 * time.Hour
	sweepEvery  = time.Minute
	joinSlack   = 5 * time.Second // how much later than the join a slow request may date an event made before it
	maxSessions = 200_000         // /_t/e is unauthenticated: bound memory
	dayLayout   = "2006-01-02"
)

// Private derives cookieless identities for private-mode visitors.
//
// A visitor is hash(site|ip|ua) keyed by a random salt that changes every day
// at midnight in tz. Salts and sessions live only in memory: a restart forgets
// them, and neither the salt nor the IP is ever logged or stored.
type Private struct {
	tz   *time.Location
	now  func() time.Time
	born time.Time // when this process started, in whole seconds as a token's issue time is

	mu        sync.Mutex
	salts     map[string]*[32]byte // day (YYYY-MM-DD in tz) -> salt; today and yesterday only
	sess      map[string]*session  // anon -> current session
	links     map[string]link      // site|private session -> where that visit was joined to
	lastSweep time.Time
	max       int // session cap; maxSessions unless a test lowers it
}

type session struct {
	id          string
	start, last time.Time
	src         string // landing source the session began with ("" for none)
}

// begins reports whether a pageview from src starts a new session although cur is live: a
// campaign or an outside site the session did not begin with, as in the first-party rule.
// Events other than pageviews pass "" and never do.
func (s *session) begins(src string) bool { return src != "" && src != s.src }

// link is where a private visit went when its visitor accepted consent or was
// identified: the ids the browser sends from then on.
type link struct {
	anon, session string
	at            time.Time // the visit's events made up to then went along
}

// NewPrivate returns a Private whose days roll over at midnight in tz.
func NewPrivate(tz *time.Location, now func() time.Time) *Private {
	return &Private{tz: tz, now: now, born: now().Truncate(time.Second), salts: map[string]*[32]byte{}, sess: map[string]*session{}, links: map[string]link{}, max: maxSessions}
}

// Link remembers that the private visit v of site was joined to (anon, session)
// at the time at. A visit is joined once: several people behind one address and
// browser share a private visit, and what the others do after one of them said
// yes must stay out of that person's journey.
func (p *Private) Link(site string, v visit, anon, session string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.links[site+"|"+v.Session]; !ok && len(p.links) < p.max {
		p.links[site+"|"+v.Session] = link{anon: anon, session: session, at: at}
	}
}

// Joinable reports whether the visit of token v may still be joined: it was not
// joined before, as far as this process can know. links is empty after a
// restart, so a token from before it is refused: its visit may have been joined
// then, and the pages others opened in it since would move with a second join.
func (p *Private) Joinable(site string, v visit) bool {
	_, linked := p.Linked(site, v)
	return !linked && !v.Issued.Before(p.born)
}

// Linked reports where the private visit v was joined to, if it was.
func (p *Private) Linked(site string, v visit) (link, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	l, ok := p.links[site+"|"+v.Session]
	return l, ok
}

// Identify returns the private-mode anon id ("p_" + 22 hex chars) and the
// server-side session id for a request.
func (p *Private) Identify(site, ip, ua string) (anon, sessionID string) {
	return p.IdentifyFrom(site, ip, ua, "")
}

// IdentifyFrom is Identify for a pageview that landed from src (a utm_source or
// an outside referrer host; "" for none): a source the live session did not
// begin with starts a new one.
func (p *Private) IdentifyFrom(site, ip, ua, src string) (anon, sessionID string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	t := p.now()
	local := t.In(p.tz)
	today, yday := local.Format(dayLayout), local.AddDate(0, 0, -1).Format(dayLayout)
	for k := range p.salts {
		if k != today && k != yday {
			delete(p.salts, k)
		}
	}

	// Keep a visit that started before midnight on yesterday's salt while its
	// session is still live; everyone else gets today's.
	if s := p.salts[yday]; s != nil {
		if a := anonID(s, site, ip, ua); p.live(p.sess[a], t) {
			anon = a
		}
	}
	if anon == "" {
		s := p.salts[today]
		if s == nil {
			s = new([32]byte)
			_, _ = rand.Read(s[:]) // never returns an error
			p.salts[today] = s
		}
		anon = anonID(s, site, ip, ua)
	}

	p.sweep(t)
	cur := p.sess[anon]
	if !p.live(cur, t) || cur.begins(src) {
		if cur == nil && len(p.sess) >= p.max {
			// Full of live sessions: keep the event with a stable fallback id.
			return anon, fallbackSession(anon, t)
		}
		cur = &session{id: randomID(), start: t, src: src}
		p.sess[anon] = cur
	}
	cur.last = t
	return anon, cur.id
}

// sweep drops expired sessions at most once per sweepEvery.
func (p *Private) sweep(t time.Time) {
	if t.Sub(p.lastSweep) >= sweepEvery {
		p.sweepNow(t)
	}
}

func (p *Private) sweepNow(t time.Time) {
	p.lastSweep = t
	for k, s := range p.sess {
		if !p.live(s, t) {
			delete(p.sess, k)
		}
	}
	for k, l := range p.links {
		if t.Sub(l.at) > tokenMaxAge { // no token of that visit opens any more
			delete(p.links, k)
		}
	}
}

// fallbackSession is a session id derived from the anon id and a 30-minute bucket.
func fallbackSession(anon string, t time.Time) string {
	sum := sha256.Sum256([]byte(anon + "|" + strconv.FormatInt(t.Unix()/int64(sessIdle/time.Second), 10)))
	return hex.EncodeToString(sum[:8])
}

func (p *Private) live(s *session, t time.Time) bool {
	return s != nil && t.Sub(s.last) <= sessIdle && t.Sub(s.start) < sessMax
}

func anonID(salt *[32]byte, site, ip, ua string) string {
	m := hmac.New(sha256.New, salt[:])
	m.Write([]byte(site + "|" + netx.Bucket(ip) + "|" + ua))
	return "p_" + hex.EncodeToString(m.Sum(nil))[:22]
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
