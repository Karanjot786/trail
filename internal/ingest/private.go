package ingest

import (
	"container/list"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"sync"
	"time"

	"trail/internal/netx"
)

const (
	sessIdle    = 30 * time.Minute
	sessMax     = 24 * time.Hour
	sweepEvery  = time.Minute
	maxSessions = 200_000 // /_t/e is unauthenticated: bound memory
	dayLayout   = "2006-01-02"
)

// Private derives cookieless identities for private-mode visitors.
//
// A visitor is hash(site|ip|ua) keyed by a random salt that changes every day
// at midnight in tz. Salts and sessions live only in memory: a restart forgets
// them, and neither the salt nor the IP is ever logged or stored.
type Private struct {
	tz  *time.Location
	now func() time.Time

	mu        sync.Mutex
	salts     map[string]*[32]byte  // day (YYYY-MM-DD in tz) -> salt; today and yesterday only
	sess      map[string]*session   // anon -> current session
	sites     map[string]*list.List // site -> its sessions, the longest idle first
	lastSweep time.Time
	max       int       // session cap for all sites together; maxSessions unless a test lowers it
	fullSaid  time.Time // when the log last said that the cap was reached
}

type session struct {
	anon, site  string
	id          string
	start, last time.Time
	el          *list.Element // its place in sites
}

// NewPrivate returns a Private whose days roll over at midnight in tz.
func NewPrivate(tz *time.Location, now func() time.Time) *Private {
	return &Private{tz: tz, now: now, salts: map[string]*[32]byte{}, sess: map[string]*session{}, sites: map[string]*list.List{}, max: maxSessions}
}

// Identify returns the private-mode anon id ("p_" + 22 hex chars) and the
// server-side session id for a request.
func (p *Private) Identify(site, ip, ua string) (anon, sessionID string) {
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
	if !p.live(cur, t) {
		cur = p.begin(site, anon, randomID(), t)
	}
	p.touch(cur, t)
	return anon, cur.id
}

// begin starts a session of anon in place of the one it has. When there is no room, the site with the most
// sessions gives up its longest idle one, so a busy site cannot cut the visits on another one in pieces. A
// visitor who loses a session this way keeps its id through the visit token (Resume).
func (p *Private) begin(site, anon, id string, start time.Time) *session {
	if old := p.sess[anon]; old != nil {
		p.drop(old)
	}
	for len(p.sess) >= p.max {
		var big *list.List
		for _, l := range p.sites {
			if big == nil || l.Len() > big.Len() {
				big = l
			}
		}
		s := big.Front().Value.(*session)
		p.drop(s)
		if now := p.now(); now.Sub(p.fullSaid) >= time.Hour {
			p.fullSaid = now
			log.Printf("ingest: more than %d private visits at once, dropping the longest idle ones of the busiest website (%s now)", p.max, s.site)
		}
	}
	s := &session{anon: anon, site: site, id: id, start: start}
	l := p.sites[site]
	if l == nil {
		l = list.New()
		p.sites[site] = l
	}
	s.el = l.PushBack(s)
	p.sess[anon] = s
	return s
}

// touch notes that s was active at t.
func (p *Private) touch(s *session, t time.Time) {
	s.last = t
	p.sites[s.site].MoveToBack(s.el)
}

func (p *Private) drop(s *session) {
	delete(p.sess, s.anon)
	l := p.sites[s.site]
	l.Remove(s.el)
	if l.Len() == 0 {
		delete(p.sites, s.site)
	}
}

// sweep drops expired sessions at most once per sweepEvery.
func (p *Private) sweep(t time.Time) {
	if t.Sub(p.lastSweep) >= sweepEvery {
		p.sweepNow(t)
	}
}

func (p *Private) sweepNow(t time.Time) {
	p.lastSweep = t
	for _, s := range p.sess {
		if !p.live(s, t) {
			p.drop(s)
		}
	}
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
