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
	joinSlack   = 5 * time.Second // how much later than the join a slow request may date an event made before it
	maxSessions = 200_000         // /_t/e is unauthenticated: bound memory
	maxChain    = 4               // how many earlier sessions of a visit a join takes along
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
	salts     map[string]*[32]byte  // day (YYYY-MM-DD in tz) -> salt; today and yesterday only
	sess      map[string]*session   // anon -> current session
	sites     map[string]*list.List // site -> its sessions, the longest idle first
	links     map[string]link       // site|private session -> where that visit was joined to
	before    map[string]chain      // private session -> the sessions of the same visit before it
	lastSweep time.Time
	max       int       // session cap for all sites together; maxSessions unless a test lowers it
	fullSaid  time.Time // when the log last said that the cap was reached
}

type session struct {
	anon, site  string
	id          string
	start, last time.Time
	el          *list.Element // its place in sites
	src         string        // landing source the session began with ("" for none)
}

// begins reports whether a pageview from src starts a new session although cur is live: a
// campaign or an outside site the session did not begin with, as in the first-party rule.
// Events other than pageviews pass "" and never do. Neither does a pageview made before the
// session began: it arrived after a later one (the npm package sends a landing page the visitor
// had left before the tracker loaded, and a refused pageview comes again). It is where the visit
// began, so the session takes its source.
func (s *session) begins(src string, made time.Time) bool {
	if src != "" && made.UnixMilli() < s.start.UnixMilli() { // an event's time is in whole milliseconds
		s.src = src
		return false
	}
	return src != "" && src != s.src
}

// chain holds the sessions that came before one session in the same visit, oldest first: each
// was still live when a pageview from a new source (a campaign, a login provider, a hosted
// checkout) began the next. It is one person's uninterrupted visit in several sessions.
type chain struct {
	ids []string
	at  time.Time // when the session began
}

// link is where a private visit went when its visitor accepted consent or was
// identified: the ids the browser sends from then on.
type link struct {
	anon, session string
	at            time.Time // the visit's events made up to then went along
}

// NewPrivate returns a Private whose days roll over at midnight in tz.
func NewPrivate(tz *time.Location, now func() time.Time) *Private {
	return &Private{tz: tz, now: now, born: now().Truncate(time.Second), salts: map[string]*[32]byte{}, sess: map[string]*session{}, links: map[string]link{}, before: map[string]chain{}, sites: map[string]*list.List{}, max: maxSessions}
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

// follows remembers that the session next began while prev was live.
func (p *Private) follows(next, prev string, t time.Time) {
	if len(p.before) >= p.max {
		return
	}
	ids := append(append([]string(nil), p.before[prev].ids...), prev)
	if len(ids) > maxChain {
		ids = ids[len(ids)-maxChain:]
	}
	p.before[next] = chain{ids: ids, at: t}
}

// Before returns the sessions of v's visit that came before v's own and are not joined yet,
// newest first. A join takes them along: a visitor who lands from a campaign, signs in at an
// outside login provider and is identified on the return page holds a token of the return
// page's session only, and the landing page is in the one before. It stops at a session that
// was joined before: that one, and what came before it, went to somebody else.
func (p *Private) Before(site string, v visit) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	ids := p.before[v.Session].ids
	for i := len(ids) - 1; i >= 0; i-- {
		if _, ok := p.links[site+"|"+ids[i]]; ok {
			break
		}
		out = append(out, ids[i])
	}
	return out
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
	return p.IdentifyFrom(site, ip, ua, "", time.Time{})
}

// IdentifyFrom is Identify for a pageview that landed from src (a utm_source or
// an outside referrer host; "" for none): a source the live session did not
// begin with starts a new one, unless the pageview was made before that session began.
func (p *Private) IdentifyFrom(site, ip, ua, src string, made time.Time) (anon, sessionID string) {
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
	if live := p.live(cur, t); !live || cur.begins(src, made) {
		id := randomID()
		if live {
			p.follows(id, cur.id, t)
		}
		cur = p.begin(site, anon, id, src, t)
	}
	p.touch(cur, t)
	return anon, cur.id
}

// Yesterdays reports whether anon is the id that yesterday's salt gives this client.
func (p *Private) Yesterdays(anon, site, ip, ua string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.salts[p.now().In(p.tz).AddDate(0, 0, -1).Format(dayLayout)]
	return s != nil && anonID(s, site, ip, ua) == anon
}

// begin starts a session of anon in place of the one it has. When there is no room, the site with the most
// sessions gives up its longest idle one, so a busy site cannot cut the visits on another one in pieces. A
// visitor who loses a session this way keeps its id through the visit token (Resume).
func (p *Private) begin(site, anon, id, src string, start time.Time) *session {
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
	s := &session{anon: anon, site: site, id: id, start: start, src: src}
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
	for k, l := range p.links {
		if t.Sub(l.at) > tokenMaxAge { // no token of that visit opens any more
			delete(p.links, k)
		}
	}
	for k, c := range p.before {
		if t.Sub(c.at) > sessMax+tokenMaxAge { // the session is over, and so is its last token
			delete(p.before, k)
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
