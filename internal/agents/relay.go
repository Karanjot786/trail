package agents

import (
	lru "container/list"
	"crypto/sha256"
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
func (d *Directory) RelaySigned(site, ip, ua string, s Signed, hostOK func(string) bool) Result {
	if hostOK == nil || site == "" || ip == "" || ua == "" || !hostOK(hostOnly(s.Authority)) {
		return Result{}
	}
	a, err := Verify(s, s.Authority, d, d.o.Now())
	if err != nil {
		return Result{}
	}
	d.relay.put(site, relayKey(site, ip, ua), a.ID)
	return Result{ID: a.ID, Via: ViaSig}
}
