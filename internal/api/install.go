package api

import (
	"compress/gzip"
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"trail/internal/install"
	"trail/internal/query"
	"trail/internal/sites"
)

// checkTTL is how long an install check result is reused per site.
const checkTTL = 30 * time.Second

// WithFetcher replaces the install check's home-page fetcher (tests).
func WithFetcher(f install.Fetcher) Option { return func(s *server) { s.fetcher = f } }

type checkCache struct {
	mu   sync.Mutex
	byID map[string]*siteChecks
}

// siteChecks is the last check of one site. Its lock is held during a check, so callers that
// come at the same time wait for one visit to the website and share it.
type siteChecks struct {
	mu   sync.Mutex
	live install.Live
	at   time.Time // of live; zero: never
	res  install.InstallCheck
	host string // the Host header res was made for: its texts name this server
}

func (c *checkCache) site(id string) *siteChecks {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.byID[id]
	if e == nil {
		e = &siteChecks{}
		c.byID[id] = e
	}
	return e
}

func (s *server) installRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sites/{id}/check", s.siteCheck)
	mux.HandleFunc("GET /api/sites/{id}/export", s.cookieOnly(s.siteExport))
}

// siteCheck runs the debug-my-install checklist, cached for 30 s per site.
func (s *server) siteCheck(w http.ResponseWriter, r *http.Request) {
	if err := checkTokenSite(r, r.PathValue("id")); err != nil {
		s.fail(w, r, err)
		return
	}
	site, ok := s.sites.Get(r.PathValue("id"))
	if !ok {
		s.fail(w, r, sites.ErrNotFound)
		return
	}
	res, err := s.check(r.Context(), site, r.Host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, res)
}

// check answers for the name host that the caller knows this server by.
func (s *server) check(ctx context.Context, site sites.Site, host string) (install.InstallCheck, error) {
	c := s.checks.site(site.ID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || s.now().Sub(c.at) >= checkTTL {
		// Not on the request's context: the answer is for the others too when this caller gives up.
		// The fetcher has its own time limit.
		c.live = install.Load(context.WithoutCancel(ctx), site.Domain, s.fetcher)
		c.at, c.host = s.now(), ""
	}
	if c.host != host || host == "" {
		res, err := install.Judge(s.db, s.sites, site, host, c.live)
		if err != nil {
			return res, err
		}
		c.res, c.host = res, host
	}
	return c.res, nil
}

// siteExport streams every raw event of the site as gzipped NDJSON (cookie only).
func (s *server) siteExport(w http.ResponseWriter, r *http.Request) {
	site, ok := s.sites.Get(r.PathValue("id"))
	if !ok {
		s.fail(w, r, sites.ErrNotFound)
		return
	}
	day := s.now().In(s.tz).Format(time.DateOnly)
	// The file is the gzip data itself. With Content-Encoding a browser unpacks it while saving, and the .gz file
	// holds plain text.
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="trail-`+site.ID+`-events-`+day+`.ndjson.gz"`)
	// A whole site does not fit in the server's write timeout on a slow connection, or at any
	// speed once the site is large: each piece of the file gets its own time instead.
	out := s.steady(w)
	gz := gzip.NewWriter(out)
	if err := query.ExportEvents(r.Context(), s.db, site.ID, gz); err != nil {
		log.Printf("export %s: %v", site.ID, err) // headers are sent; the client sees a truncated file
	}
	if err := gz.Close(); err != nil {
		log.Printf("export %s: %v", site.ID, err)
	}
	out.extend() // for what the server still has to flush
}
