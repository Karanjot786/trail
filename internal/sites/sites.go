// Package sites is the registry of tracked sites: which ids ingest accepts and
// which browser origins may send events for each.
package sites

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// MaxOrigins caps a site's extra allowed origins.
const MaxOrigins = 20

var (
	ErrInvalid  = errors.New("invalid site")
	ErrExists   = errors.New("site already exists")
	ErrNotFound = errors.New("site not found")
	// ErrNotNew is the ErrInvalid of a site that older versions accepted and that cannot be added today.
	ErrNotNew = fmt.Errorf("%w", ErrInvalid)
	// ErrPurging refuses a new site under the id of one whose data is still being deleted.
	ErrPurging = errors.New("the data of the deleted site with this id is still being removed, try again in a few minutes")

	reID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	reHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// Site is one tracked site. Origins are hosts (or *.suffix patterns) allowed
// besides Domain and its subdomains (*.suffix or *-suffix patterns). Created is unix ms.
type Site struct {
	ID      string   `json:"id"`
	Domain  string   `json:"domain"`
	Origins []string `json:"origins"`
	Created int64    `json:"created"`
}

// Registry caches the sites table. Reads take a read lock; every write goes
// to the database first and then reloads the cache.
type Registry struct {
	db  *sql.DB
	now func() time.Time

	// wmu is held over a write to the sites table and the reload that follows it. Without it, two
	// writes at once can reload in the wrong order, and the older list stays in memory.
	wmu    sync.Mutex
	loaded time.Time // the last reload; guarded by wmu

	mu    sync.RWMutex
	sites map[string]Site

	bg     context.Context // ends at Close: the purges stop between two steps
	stop   context.CancelFunc
	purges sync.WaitGroup

	rmu     sync.Mutex
	rej     map[string]*[24]bucket // site -> hourly rejected-origin counts, ring by hour
	lastRej map[string]string      // site -> host of the most recent refused event, for the install check
	badSig  map[string]*[24]bucket // site -> hourly counts of proxy forwards whose signature failed
}

type bucket struct {
	hour int64
	n    int
}

// Open loads the registry from db, which must have the store schema applied.
func Open(db *sql.DB) (*Registry, error) {
	r := &Registry{db: db, now: time.Now, rej: map[string]*[24]bucket{}, lastRej: map[string]string{}, badSig: map[string]*[24]bucket{}}
	r.bg, r.stop = context.WithCancel(context.Background())
	return r, r.load()
}

// Close stops the deletion of removed sites' data after its current step. ResumePurges goes on with it.
func (r *Registry) Close() {
	r.stop()
	r.purges.Wait()
}

// load reads the table into the cache. The caller holds wmu (Open has no need to).
func (r *Registry) load() error {
	r.loaded = time.Now()
	rows, err := r.db.Query(`SELECT id, domain, origins, created FROM sites`)
	if err != nil {
		return fmt.Errorf("load sites: %w", err)
	}
	defer rows.Close()
	m := map[string]Site{}
	for rows.Next() {
		var s Site
		var origins string
		if err := rows.Scan(&s.ID, &s.Domain, &origins, &s.Created); err != nil {
			return fmt.Errorf("scan site: %w", err)
		}
		s.Origins = splitOrigins(origins)
		m[s.ID] = s
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load sites: %w", err)
	}
	r.mu.Lock()
	r.sites = m
	r.mu.Unlock()
	return nil
}

func splitOrigins(s string) []string {
	out := []string{}
	for o := range strings.SplitSeq(s, ",") {
		if o != "" {
			out = append(out, o)
		}
	}
	return out
}

// missEvery is the shortest time between two reloads for ids that are not in the cache. A variable for the tests.
var missEvery = 10 * time.Second

// Get returns the site with id. For an unknown id it looks in the database again, now and then: another process on
// the same database may have added the site.
func (r *Registry) Get(id string) (Site, bool) {
	s, ok := r.cached(id)
	if ok || !reID.MatchString(id) || !r.wmu.TryLock() {
		return s, ok
	}
	defer r.wmu.Unlock()
	if time.Since(r.loaded) < missEvery {
		return r.cached(id)
	}
	if err := r.load(); err != nil {
		log.Printf("sites: %v", err)
	}
	return r.cached(id)
}

func (r *Registry) cached(id string) (Site, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sites[id]
	return s, ok
}

// List returns every site, sorted by id.
func (r *Registry) List() []Site {
	r.mu.RLock()
	out := make([]Site, 0, len(r.sites))
	for _, s := range r.sites {
		out = append(out, s)
	}
	r.mu.RUnlock()
	slices.SortFunc(out, func(a, b Site) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// allSites is the id under which the dashboard and the API mean every site.
const allSites = "all"

// checkDomain refuses a new domain without a dot: its subdomains may send events too, and those
// of "com" are half the web. A site may keep one it has.
func checkDomain(domain string) error {
	if domain == "localhost" || strings.Contains(domain, ".") {
		return nil
	}
	return fmt.Errorf("%w: domain needs a dot, like example.com. A host of one word can be one of the origins", ErrNotNew)
}

// Add validates and inserts s, setting Created. A taken id is ErrExists, also when s could not be
// added today: TRAIL_SITES names sites that older versions accepted.
func (r *Registry) Add(s Site) (Site, error) {
	s, err := normalize(s)
	if err != nil {
		return s, err
	}
	r.wmu.Lock()
	defer r.wmu.Unlock()
	if err := r.load(); err != nil {
		return s, err
	}
	if _, taken := r.cached(s.ID); taken {
		return s, ErrExists
	}
	if s.ID == allSites {
		return s, fmt.Errorf("%w: the id %q means every site, choose another", ErrNotNew, allSites)
	}
	if err := checkDomain(s.Domain); err != nil {
		return s, err
	}
	var purging bool
	if err := r.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)`, purgeKey+s.ID).Scan(&purging); err != nil {
		return s, fmt.Errorf("add site: %w", err)
	}
	if purging {
		return s, ErrPurging
	}
	s.Created = r.now().UnixMilli()
	res, err := r.db.Exec(`INSERT OR IGNORE INTO sites(id, domain, origins, created) VALUES(?,?,?,?)`,
		s.ID, s.Domain, strings.Join(s.Origins, ","), s.Created)
	if err != nil {
		return s, fmt.Errorf("add site: %w", err)
	}
	if err := r.load(); err != nil {
		return s, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s, ErrExists
	}
	return s, nil
}

// Update replaces the domain, the origins or both of the site with id. A nil one is left as it is, also when
// somebody else changes it at the same moment.
func (r *Registry) Update(id string, domain *string, origins *[]string) (Site, error) {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	if err := r.load(); err != nil {
		return Site{}, err
	}
	s, ok := r.cached(id)
	if !ok {
		return s, ErrNotFound
	}
	old := s.Domain
	if domain != nil {
		s.Domain = *domain
	}
	if origins != nil {
		s.Origins = *origins
	}
	s, err := normalize(s)
	if err != nil {
		return s, err
	}
	if s.Domain != old {
		if err := checkDomain(s.Domain); err != nil {
			return s, err
		}
	}
	var newDomain, newOrigins any // NULL keeps the column
	if domain != nil {
		newDomain = s.Domain
	}
	if origins != nil {
		newOrigins = strings.Join(s.Origins, ",")
	}
	res, err := r.db.Exec(`UPDATE sites SET domain=coalesce(?, domain), origins=coalesce(?, origins) WHERE id=?`, newDomain, newOrigins, id)
	if err != nil {
		return s, fmt.Errorf("update site: %w", err)
	}
	if err := r.load(); err != nil {
		return s, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s, ErrNotFound
	}
	s, _ = r.cached(id)
	return s, nil
}

// Own reports whether host is one of site id's own: its domain, a subdomain of it or an origin
// written out in full. A wildcard origin says who may send events, not whose site it is:
// *.vercel.app covers other people's sites too. Nor is a subdomain that is a website of its own here.
func (r *Registry) Own(id, host string) bool {
	s, ok := r.Get(id)
	host = cleanHost(host)
	if !ok || !s.owns(host) {
		return false
	}
	if host == s.Domain || slices.Contains(s.Origins, host) {
		return true
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, o := range r.sites {
		if d := strings.TrimPrefix(o.Domain, "www."); strings.HasSuffix(d, "."+s.Domain) && (host == d || strings.HasSuffix(host, "."+d)) {
			return false
		}
	}
	return true
}

func (s Site) owns(host string) bool {
	return host != "" && (host == s.Domain || strings.HasSuffix(host, "."+s.Domain) || slices.Contains(s.Origins, host))
}

func cleanHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

// Allowed reports whether a browser on host may send events for site id:
// the site's domain or any subdomain, an entry in its origins, or a local
// dev host. host is a bare hostname (no scheme or port).
func (r *Registry) Allowed(id, host string) bool {
	s, ok := r.Get(id)
	if !ok {
		return false
	}
	host = cleanHost(host)
	switch host {
	case "":
		return false
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if s.owns(host) {
		return true
	}
	for _, o := range s.Origins {
		if suffix, ok := strings.CutPrefix(o, "*"); ok && strings.HasSuffix(host, suffix) { // suffix keeps its leading "."
			return true
		}
	}
	return false
}

// Reject counts one event refused for coming from an origin not allowed for
// site id. Unknown ids are not counted, so memory stays bounded by real sites.
func (r *Registry) Reject(id string) { r.bump(r.rej, id) }

// NoteBadProxy counts one request that carried an X-Trail-Proxy signature this
// server could not verify. Unknown ids are not counted.
func (r *Registry) NoteBadProxy(id string) { r.bump(r.badSig, id) }

func (r *Registry) bump(rings map[string]*[24]bucket, id string) {
	if _, ok := r.Get(id); !ok {
		return
	}
	h := r.now().Unix() / 3600
	r.rmu.Lock()
	defer r.rmu.Unlock()
	ring := rings[id]
	if ring == nil {
		ring = new([24]bucket)
		rings[id] = ring
	}
	b := &ring[h%24]
	if b.hour != h {
		*b = bucket{hour: h}
	}
	b.n++
}

// RejectFrom is Reject that also remembers the refused host, so the install check can name it.
func (r *Registry) RejectFrom(id, host string) {
	if _, ok := r.Get(id); !ok {
		return
	}
	r.Reject(id)
	if len(host) > 253 {
		host = host[:253]
	}
	r.rmu.Lock()
	r.lastRej[id] = host
	r.rmu.Unlock()
}

// LastRejectedHost is the host of the most recent refused event for id ("" when none or no origin was sent).
func (r *Registry) LastRejectedHost(id string) string {
	r.rmu.Lock()
	defer r.rmu.Unlock()
	return r.lastRej[id]
}

// Rejected24h is how many events Reject counted for id in about the last day
// (this hour and the 23 before it). It resets on restart.
func (r *Registry) Rejected24h(id string) int { return r.sum(r.rej, id) }

// BadProxy24h is how many unverifiable proxy signatures NoteBadProxy counted
// for id in about the last day. It resets on restart.
func (r *Registry) BadProxy24h(id string) int { return r.sum(r.badSig, id) }

func (r *Registry) sum(rings map[string]*[24]bucket, id string) int {
	h := r.now().Unix() / 3600
	r.rmu.Lock()
	defer r.rmu.Unlock()
	n := 0
	if ring := rings[id]; ring != nil {
		for _, b := range ring {
			if h-b.hour < 24 {
				n += b.n
			}
		}
	}
	return n
}

func normalize(s Site) (Site, error) {
	s.ID = strings.TrimSpace(s.ID)
	s.Domain = strings.ToLower(strings.TrimSpace(s.Domain))
	if !reID.MatchString(s.ID) {
		return s, fmt.Errorf("%w: id must be 1-40 chars of a-z, 0-9 and -, starting with a letter or digit", ErrInvalid)
	}
	if !isHost(s.Domain) {
		return s, fmt.Errorf("%w: domain must be a bare hostname like example.com (no scheme, path or port)", ErrInvalid)
	}
	origins := []string{}
	for _, o := range s.Origins {
		o = strings.ToLower(strings.TrimSpace(o))
		if o == "" || slices.Contains(origins, o) {
			continue
		}
		if !validOrigin(o) {
			return s, fmt.Errorf("%w: origin %q must be a hostname, *.example.com or *-team.vercel.app", ErrInvalid, o)
		}
		origins = append(origins, o)
	}
	if len(origins) > MaxOrigins {
		return s, fmt.Errorf("%w: at most %d origins", ErrInvalid, MaxOrigins)
	}
	s.Origins = origins
	return s, nil
}

// validOrigin accepts a bare host, *.host (host has a dot), or *-suffix where
// suffix (leading hyphens trimmed) is a host of at least 3 labels, so a
// pattern can never cover a whole registrable domain.
func validOrigin(o string) bool {
	if rest, ok := strings.CutPrefix(o, "*-"); ok {
		rest = strings.TrimLeft(rest, "-")
		return isHost(rest) && strings.Count(rest, ".") >= 2
	}
	host, wild := strings.CutPrefix(o, "*.")
	return isHost(host) && (!wild || strings.Contains(host, "."))
}

func isHost(h string) bool { return len(h) <= 253 && reHost.MatchString(h) }
