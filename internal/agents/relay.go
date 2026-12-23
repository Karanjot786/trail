package agents

import (
	lru "container/list"
	"crypto/sha256"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	relayTTL     = 30 * time.Minute
	relayMax     = 10_000
	relaySiteMax = 1000 // entries of one site
)

// relayCache remembers, for 30 minutes, that a verified signed request for
// site+IP+UA came through the server hook. It keeps only sha256(site|ip|ua)
// and the agent id, never the IP. A site's own oldest entry makes room for its
// newest, and when the whole cache is full the site with the most entries
// gives one up, so no site can push out another's.
type relayCache struct {
	now   func() time.Time
	max   int
	mu    sync.Mutex
	n     int
	sites map[string]*siteRelays
}

type siteRelays struct {
	items map[[32]byte]*lru.Element
	order *lru.List // front = oldest
}

type relayEntry struct {
	key [32]byte
	id  string
	exp time.Time
}

func newRelayCache(now func() time.Time) *relayCache {
	return &relayCache{now: now, max: relayMax, sites: map[string]*siteRelays{}}
}

func relayKey(site, ip, ua string) [32]byte {
	return sha256.Sum256([]byte(site + "|" + ip + "|" + ua))
}

func (c *relayCache) put(site string, k [32]byte, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.sites[site]; s != nil {
		if el, ok := s.items[k]; ok {
			c.remove(site, el)
		} else if s.order.Len() >= relaySiteMax {
			c.remove(site, s.order.Front())
		}
	}
	for c.n >= c.max {
		big := ""
		for name, s := range c.sites {
			if b := c.sites[big]; b == nil || s.order.Len() > b.order.Len() {
				big = name
			}
		}
		c.remove(big, c.sites[big].order.Front())
	}
	s := c.sites[site]
	if s == nil {
		s = &siteRelays{items: map[[32]byte]*lru.Element{}, order: lru.New()}
		c.sites[site] = s
	}
	s.items[k] = s.order.PushBack(&relayEntry{key: k, id: id, exp: c.now().Add(relayTTL)})
	c.n++
}

// remove drops one entry, and its site when that was the last.
func (c *relayCache) remove(site string, el *lru.Element) {
	s := c.sites[site]
	delete(s.items, el.Value.(*relayEntry).key)
	s.order.Remove(el)
	if s.order.Len() == 0 {
		delete(c.sites, site)
	}
	c.n--
}

func (c *relayCache) get(site string, k [32]byte) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sites[site]
	if s == nil {
		return "", false
	}
	el, ok := s.items[k]
	if !ok {
		return "", false
	}
	e := el.Value.(*relayEntry)
	if !c.now().Before(e.exp) {
		c.remove(site, el)
		return "", false
	}
	return e.id, true
}

func (c *relayCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// RelaySigned verifies a signed request that the server hook saw (a crawl
// line with signature fields). s.Authority must be one of the site's hosts
// (hostOK). On success it remembers sha256(site|ip|ua) → agent for 30
// minutes, so the beacons that browser sends next are classified "relay".
// A request signed with a key Trail does not have yet waits for the next
// fetch of the operator's keys.
func (d *Directory) RelaySigned(site, ip, ua string, s Signed, hostOK func(string) bool) Result {
	if hostOK == nil || site == "" || ip == "" || ua == "" || !hostOK(hostOnly(s.Authority)) {
		return Result{}
	}
	p := waitingPage{site: site, key: relayKey(site, ip, ua), signed: s, until: d.o.Now().Add(waitingTTL)}
	a, err := Verify(s, s.Authority, d, d.o.Now())
	if errors.Is(err, ErrUnknownKey) {
		d.wait(p)
	}
	if err != nil {
		return Result{}
	}
	d.relay.put(site, p.key, a.ID)
	return Result{ID: a.ID, Via: ViaSig}
}

const (
	waitingTTL     = 2 * time.Minute // longer than keyKickEvery and a fetch
	maxWaiting     = 1000
	maxSiteWaiting = 20
	maxWaitingSize = 8 << 10
)

// waitingPage is a signed page request whose key is unknown. Like the relay it holds no IP.
type waitingPage struct {
	site   string
	key    [32]byte
	signed Signed
	until  time.Time
}

// wait keeps p until the keys have been fetched. A site with too many waiting pages gives up its oldest.
func (d *Directory) wait(p waitingPage) {
	s := p.signed
	if d.o.Disabled || len(s.Authority)+len(s.SignatureAgent)+len(s.SignatureInput)+len(s.Signature)+len(s.Method)+len(s.Path) > maxWaitingSize {
		return
	}
	d.waitMu.Lock()
	defer d.waitMu.Unlock()
	oldest, n := 0, 0
	for i, w := range d.waiting {
		if w.site == p.site {
			if n == 0 {
				oldest = i
			}
			n++
		}
	}
	if n >= maxSiteWaiting {
		d.waiting = slices.Delete(d.waiting, oldest, oldest+1)
	}
	if len(d.waiting) < maxWaiting {
		d.waiting = append(d.waiting, p)
	}
}

// checkWaiting verifies the waiting pages again, after a fetch of keys. Those whose key is still unknown wait on.
func (d *Directory) checkWaiting() {
	d.waitMu.Lock()
	pages := d.waiting
	d.waiting = nil
	d.waitMu.Unlock()
	now := d.o.Now()
	var still []waitingPage
	for _, p := range pages {
		if now.After(p.until) {
			continue
		}
		a, err := Verify(p.signed, p.signed.Authority, d, now)
		if err == nil {
			d.relay.put(p.site, p.key, a.ID)
		} else if errors.Is(err, ErrUnknownKey) {
			still = append(still, p)
		}
	}
	d.waitMu.Lock()
	d.waiting = append(still, d.waiting...)
	d.waitMu.Unlock()
}
