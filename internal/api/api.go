// Package api serves the dashboard JSON under /api/*. Callers must wrap it in auth.
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"trail/internal/auth"
	"trail/internal/install"
	"trail/internal/meta"
	"trail/internal/netx"
	"trail/internal/query"
	"trail/internal/sites"
	"trail/internal/store"
)

type server struct {
	db    *sql.DB
	sites *sites.Registry
	tz    *time.Location
	now   func() time.Time

	envTokens []auth.Token
	fetcher   install.Fetcher
	checks    checkCache

	startMu sync.Mutex
	starts  map[string]startCache

	agents AgentHooks // never nil: newServer sets the no-op

	timeout  time.Duration              // how long one report may run once its turn has come (WithReportTimeout)
	gate     *query.Gate                // how many reports run at once (WithReportGate)
	clientIP func(*http.Request) string // whose request it is, for the limit of a share link (WithClientIP)
	stall    time.Duration              // how long one piece of an export may take to send (writeStall; tests lower it)
}

type startCache struct {
	ts int64
	at time.Time
}

// Option configures New.
type Option func(*server)

// WithClock pins the server clock (the demo and tests use it).
func WithClock(now func() time.Time) Option { return func(s *server) { s.now = now } }

// DefaultReportTimeout is how long a report may run before it is stopped and answered with 503.
// It must stay below the HTTP server's write timeout (30 s in cmd/trail): a response that starts
// after that is never sent, and the client sees a closed connection with no status at all.
const DefaultReportTimeout = 25 * time.Second

// sendTime is what a report that had to wait gets to send its answer, on top of the longest it
// may wait and run.
const sendTime = 5 * time.Second

// WithReportTimeout sets how long one report may run (DefaultReportTimeout when not given).
func WithReportTimeout(d time.Duration) Option { return func(s *server) { s.timeout = d } }

// WithReportGate sets the gate that bounds how many reports run at once. cmd/trail gives one
// gate to the dashboard API, the share links and MCP, so the bound holds for all of
// them together; without the option the handler has a gate of its own with query.DefaultSlots
// turns (the public demo, whose database runs one report at a time anyway).
func WithReportGate(g *query.Gate) Option { return func(s *server) { s.gate = g } }

// WithClientIP sets how a request's client address is found (netx.Default when not given).
func WithClientIP(ip func(*http.Request) string) Option { return func(s *server) { s.clientIP = ip } }

var (
	// errBadRequest marks client errors that map to 400.
	errBadRequest = errors.New("bad request")
	// errSiteScope marks a token used outside its site (403).
	errSiteScope = errors.New("token is limited to another site")
)

// checkTokenSite refuses a site-bound bearer token on any other site (plan §0.12). Ask it before
// whether the site exists, or the answer tells the token's holder which other sites there are.
func checkTokenSite(r *http.Request, site string) error {
	if t, ok := auth.TokenFrom(r.Context()); ok && t.Site != "" && site != "" && t.Site != site {
		return fmt.Errorf("%w: token is limited to site %s", errSiteScope, t.Site)
	}
	return nil
}

// New returns the /api/* handler. reg holds the sites; tz sets day buckets.
func New(db *sql.DB, reg *sites.Registry, tz *time.Location, opts ...Option) http.Handler {
	return newServer(db, reg, tz, opts...).routes()
}

func newServer(db *sql.DB, reg *sites.Registry, tz *time.Location, opts ...Option) *server {
	s := &server{db: db, sites: reg, tz: tz, now: time.Now, starts: map[string]startCache{},
		fetcher: install.NewSafeFetcher(), checks: checkCache{byID: map[string]*siteChecks{}}, agents: noAgents{},
		timeout: DefaultReportTimeout, stall: writeStall, clientIP: netx.Default().ClientIP}
	for _, o := range opts {
		o(s)
	}
	if s.gate == nil {
		s.gate = query.NewGate(query.DefaultSlots(), query.DefaultWait)
	}
	return s
}

func (s *server) routes() http.Handler {

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sites", s.listSites)
	mux.HandleFunc("POST /api/sites", s.allSitesToken(s.createSite))
	mux.HandleFunc("PATCH /api/sites/{id}", s.allSitesToken(s.updateSite))
	mux.HandleFunc("DELETE /api/sites/{id}", s.allSitesToken(s.deleteSite))
	mux.HandleFunc("GET /api/sites/{id}/status", s.siteStatus)
	s.reportRoutes(mux)
	s.metaRoutes(mux)
	s.tokenRoutes(mux)
	s.shareRoutes(mux)
	s.installRoutes(mux)
	mux.HandleFunc("POST /api/crawls", s.postCrawls)
	mux.HandleFunc("GET /api/goals", s.listGoals)
	mux.HandleFunc("POST /api/goals", s.createGoal)
	mux.HandleFunc("DELETE /api/goals/{id}", s.deleteGoal)
	return mux
}

// maxJSONBody caps a JSON body. The largest valid one is a funnel of 8 steps of 200 and 60
// characters, 26 KB when the client writes them as \u escapes.
const maxJSONBody = 32 << 10

// jsonOnly refuses format=csv on a list that has no export, instead of answering JSON.
func jsonOnly(w http.ResponseWriter, r *http.Request) bool {
	format, err := exportFormat(r)
	if err == nil && format == "csv" {
		err = fmt.Errorf("%w: format=csv works on reports only: this route answers JSON", errBadRequest)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
	}
	return err == nil
}

func (s *server) listGoals(w http.ResponseWriter, r *http.Request) {
	if !jsonOnly(w, r) {
		return
	}
	site := r.URL.Query().Get("site")
	if !s.siteOK(w, r, site) {
		return
	}
	goals, err := query.ListGoals(s.db, site)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, goals)
}

func (s *server) createGoal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Site, Name, Kind, Match string
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !s.siteOK(w, r, in.Site) {
		return
	}
	g, err := query.CreateGoal(s.db, in.Site, query.Goal{Name: in.Name, Kind: in.Kind, Match: in.Match})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeCreated(w, g)
}

func (s *server) deleteGoal(w http.ResponseWriter, r *http.Request) {
	site := r.URL.Query().Get("site")
	id, err := pathID(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !s.siteOK(w, r, site) {
		return
	}
	if err := query.DeleteGoal(s.db, site, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readJSON decodes a small JSON body into v, or writes the error and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// A non-JSON type (e.g. text/plain) is what a cross-site form can send.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, err = dec.Token(); errors.Is(err, io.EOF) { // nothing but white space is left
			return true
		}
		if tooBig := new(http.MaxBytesError); !errors.As(err, &tooBig) {
			err = errTrailing
		}
	}
	code, reason := badBody(err)
	http.Error(w, reason, code)
	return false
}

var errTrailing = errors.New("trailing data")

// badBody is the answer to a JSON body that could not be read: which field is wrong, when the
// decoder knows it.
func badBody(err error) (int, string) {
	var tooBig *http.MaxBytesError
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooBig):
		return http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is too large: at most %d bytes", tooBig.Limit)
	case errors.Is(err, errTrailing):
		return http.StatusBadRequest, "bad body: there is more text after the JSON object"
	case errors.As(err, &wrongType) && wrongType.Field != "":
		return http.StatusBadRequest, fmt.Sprintf("bad body: %q cannot be a %s", wrongType.Field, wrongType.Value)
	case errors.As(err, &wrongType):
		return http.StatusBadRequest, "bad body: want a JSON object"
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return http.StatusBadRequest, "bad body: unknown field " + field
	}
	return http.StatusBadRequest, "bad body: not valid JSON"
}

func (s *server) known(id string) bool {
	_, ok := s.sites.Get(id)
	return ok
}

// q is the database for one report request: every statement stops when r's context ends, so a
// report does not go on working for a client that has gone away.
func (s *server) q(r *http.Request) query.DB { return query.Bound(r.Context(), s.db) }

// fail maps err to 400, 403, 404, 409, 410, 500 or 503. A report stopped because it ran out of
// time answers 503 with the reason, and the log says which route. One stopped because its client
// went away is not logged: nothing is wrong, and nobody reads the answer.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errSiteScope):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, errBadRequest) || errors.Is(err, query.ErrBadRequest) || errors.Is(err, query.ErrNeedSite) || errors.Is(err, query.ErrBadDim) || errors.Is(err, query.ErrBadMetric) || errors.Is(err, query.ErrBadSort) ||
		errors.Is(err, query.ErrBadGoal) || errors.Is(err, query.ErrBadFunnel) || errors.Is(err, sites.ErrInvalid) ||
		errors.Is(err, meta.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, query.ErrGoalNotFound) || errors.Is(err, query.ErrNotFound) || errors.Is(err, sites.ErrNotFound) ||
		errors.Is(err, meta.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, meta.ErrGone):
		http.Error(w, err.Error(), http.StatusGone)
	case errors.Is(err, sites.ErrPurging):
		// The one conflict that ends by itself. The header is how the dashboard tells it from a taken id.
		w.Header().Set("Retry-After", "60")
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, sites.ErrExists) || errors.Is(err, meta.ErrExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, query.ErrNotImplemented):
		http.Error(w, "not implemented yet", http.StatusNotImplemented)
	case errors.Is(err, store.ErrBackup):
		log.Printf("api %s: %v", r.URL.Path, err)
		http.Error(w, "The website was not removed: its data in the upgrade backup, <database>.pre-fold, could not be deleted. Delete that file or make it writable, then try again.",
			http.StatusInternalServerError)
	case query.Stopped(err) && errors.Is(r.Context().Err(), context.DeadlineExceeded):
		log.Printf("api %s: stopped after %v", r.URL.Path, s.timeout)
		http.Error(w, s.slowMsg(), http.StatusServiceUnavailable)
	case query.Stopped(err) && r.Context().Err() != nil:
		http.Error(w, "the request was cancelled", http.StatusServiceUnavailable)
	case store.IsBusy(err):
		// Another write held the database for longer than the busy timeout. Nothing was stored, so a sender may
		// try again: the crawler hook and the log importer do on a 503.
		log.Printf("api %s: %v", r.URL.Path, err)
		w.Header().Set("Retry-After", "2")
		http.Error(w, "the database is busy, try again in a moment", http.StatusServiceUnavailable)
	default:
		log.Printf("api %s: %v", r.URL.Path, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// turn waits until r's report may run and returns the function that gives its turn back. The
// time in the queue is not the report's: the server's write timeout counts from the moment the
// request arrived, so a report that has to wait gets a later deadline for its answer.
func (s *server) turn(w http.ResponseWriter, r *http.Request, site string) (leave func(), err error) {
	return s.gate.Enter(r.Context(), site, caller(r.Context()), func() {
		// A writer without a deadline (a test recorder) keeps the server's own limit.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.gate.Wait() + s.timeout + sendTime))
	})
}

// caller says who asks for a report, so that one of them cannot take every turn its site gets:
// a share link, an API token, or "" for the dashboard.
func caller(ctx context.Context) string {
	if id, ok := ctx.Value(shareCtxKey{}).(string); ok {
		return "share " + id
	}
	if t, ok := auth.TokenFrom(ctx); ok {
		return "token " + t.ID
	}
	return ""
}

// noTurn answers a report that left the queue without a turn: 503 with the reason when it had
// waited long enough, and nothing worth reading when its client went away.
func (s *server) noTurn(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, query.ErrBusy) {
		http.Error(w, "the request was cancelled", http.StatusServiceUnavailable)
		return
	}
	log.Printf("api %s: no turn after %v, the server is busy with other reports", r.URL.Path, s.gate.Wait())
	http.Error(w, fmt.Sprintf("The server is busy with other reports, and this one did not get its turn within %s. Try again in a moment.", seconds(s.gate.Wait())),
		http.StatusServiceUnavailable)
}

// slowMsg is the body of the 503 a report gets when it is stopped for taking too long.
func (s *server) slowMsg() string {
	return fmt.Sprintf("This report took longer than %s and was stopped. Try a shorter range or fewer filters, or try again when the server is less busy.",
		seconds(s.timeout))
}

// seconds writes d as "25 seconds".
func seconds(d time.Duration) string {
	if d == time.Second {
		return "1 second"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + " seconds"
}

// handle parses common params for a per-site report, runs fn, and maps errors to 400 or 500.
func (s *server) handle(fn func(query.Params, *http.Request) (any, error)) http.HandlerFunc {
	return s.handleSites(allNever, true, fn)
}

// handleLookup is handle for a read so small that it need not wait for a turn.
func (s *server) handleLookup(fn func(query.Params, *http.Request) (any, error)) http.HandlerFunc {
	return s.handleSites(allNever, false, fn)
}

// handleAll is handle for reports that also accept site=all (sites/summary).
func (s *server) handleAll(fn func(query.Params, *http.Request) (any, error)) http.HandlerFunc {
	return s.handleSites(allAlways, true, fn)
}

// handleWindow is handle for the reports the dashboard also calls with site=all to read the
// window: the cookie dashboard may; an API token gets 400 instead of zeros.
func (s *server) handleWindow(fn func(query.Params, *http.Request) (any, error)) http.HandlerFunc {
	return s.handleSites(allCookie, true, fn)
}

// paramFail answers a parameter error: 403 for a token bound to another site, else 400.
func (s *server) paramFail(w http.ResponseWriter, _ *http.Request, err error) {
	if errors.Is(err, errSiteScope) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	http.Error(w, err.Error(), http.StatusBadRequest)
}

// allMode says who may send site=all to a report.
type allMode int

const (
	allNever allMode = iota
	allCookie
	allAlways
)

func (s *server) handleSites(mode allMode, queued bool, fn func(query.Params, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := s.paramsFor(r, mode)
		if err != nil {
			s.paramFail(w, r, err)
			return
		}
		format, err := exportFormat(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if format != "" { // an export carries every row, not the page on screen
			p.Limit, p.Offset = query.ExportRows, 0
		}
		leave := func() {}
		if queued { // reports run a few at a time
			if leave, err = s.turn(w, r, p.Site); err != nil {
				s.noTurn(w, r, err)
				return
			}
		}
		defer leave() // if fn panics
		// The report gets a limited time. Without one, an answer that takes longer than the
		// server's write timeout is computed in full and then thrown away.
		ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
		defer cancel()
		r = r.WithContext(ctx)
		v, err := fn(p, r)
		leave() // before the answer is written: a client that reads slowly must not hold a turn
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if l, ok := v.(list); ok {
			w.Header().Set("X-Total-Count", strconv.Itoa(l.total))
			v = l.rows
		}
		if format != "" {
			// The report may have used most of the server's write timeout already; the file
			// gets its own time, piece by piece.
			out := s.steady(w)
			err := writeExport(out, format, strings.TrimPrefix(r.URL.Path, "/api/"), p, v)
			out.extend() // for what the server still has to flush
			if err != nil {
				if errors.Is(err, errNoRows) {
					w.Header().Del("Content-Disposition")
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				log.Printf("export %s: %v", r.URL.Path, err)
			}
			return
		}
		writeJSON(w, v)
	}
}

// params parses the common report parameters (plan §0.3) for a per-site report.
func (s *server) params(r *http.Request) (query.Params, error) { return s.paramsFor(r, allNever) }

// sortRe allowlists the shape of a sort key; each endpoint maps it to a column itself.
var sortRe = regexp.MustCompile(`^-?[a-zA-Z_]{1,32}$`)

// paramsFor parses the report parameters. mode says who may send site=all.
func (s *server) paramsFor(r *http.Request, mode allMode) (query.Params, error) {
	q := r.URL.Query()
	p := query.Params{Site: q.Get("site"), Env: q.Get("env"), TZ: s.tz, Filters: map[string]string{}, Now: s.now(), Shared: inShare(r.Context())}
	switch {
	case p.Site == "all":
		if mode == allNever {
			return p, query.ErrNeedSite
		}
		if _, ok := auth.TokenFrom(r.Context()); ok && mode == allCookie {
			return p, fmt.Errorf("%w: site=all works only on /api/v1/sites/summary", query.ErrNeedSite)
		}
	case checkTokenSite(r, p.Site) == nil && !s.known(p.Site):
		return p, errors.New("unknown site")
	}
	// site=all is every site the token may see (visibleSiteIDs), also for a token of one site.
	if err := checkTokenSite(r, p.Site); err != nil && (p.Site != "all" || mode != allAlways) {
		return p, err
	}
	switch p.Env {
	case "":
		p.Env = "production"
	case "production", "preview", "development", "all":
	default:
		return p, errors.New("bad env")
	}
	switch a := q.Get("actor"); a {
	case "", query.ActorHuman, query.ActorAll:
		p.Actor = a
	default:
		return p, errors.New("bad actor")
	}
	if tz := q.Get("tz"); tz != "" {
		loc, err := query.LoadZone(tz)
		if err != nil {
			return p, err
		}
		p.TZ = loc
	}
	if err := s.window(&p, q); err != nil {
		return p, err
	}
	// The dashboard and share links show p.Win with a notice; an API client gets the reason.
	if _, ok := auth.TokenFrom(r.Context()); ok {
		if err := p.Win.Refused(); err != nil {
			return p, err
		}
	}
	for _, f := range q["f"] {
		dim, val, ok := strings.Cut(f, ":")
		if !ok || dim == "" {
			return p, errors.New("bad filter, want f=dim:value")
		}
		if !filterDims[dim] {
			return p, query.ErrBadDim
		}
		if _, dup := p.Filters[dim]; dup {
			return p, errors.New("bad filter: one value per dimension")
		}
		p.Filters[dim] = val
	}
	if v := q.Get("conv"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return p, errors.New("bad conv")
		}
		p.Conv = n
	}
	limit, err := count(q, "limit", 1, defaultLimit)
	if err != nil {
		return p, err
	}
	p.Limit = min(limit, maxLimit)
	if p.Offset, err = count(q, "offset", 0, 0); err != nil {
		return p, err
	}
	p.Search = strings.TrimSpace(q.Get("search"))
	if v := q.Get("searchCountry"); v != "" {
		p.SearchCountry = strings.Split(v, ",")
	}
	if v := q.Get("sort"); v != "" {
		if !sortRe.MatchString(v) {
			return p, errors.New("bad sort")
		}
		p.Sort = v
	}
	return p, nil
}

// count reads a whole number of at least lowest from key; def when the parameter is absent or empty.
func count(q url.Values, key string, lowest, def int) (int, error) {
	v := q.Get(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if errors.Is(err, strconv.ErrRange) && n > 0 { // more than an int holds: as large as it gets
		return math.MaxInt32, nil
	}
	if err != nil || n < lowest {
		return 0, fmt.Errorf("%w: %s must be a whole number of at least %d", errBadRequest, key, lowest)
	}
	return n, nil
}

const (
	defaultLimit = 100
	maxLimit     = 1000
)

// filterDims is the Dim allowlist of web/src/api/types.ts.
var filterDims = map[string]bool{}

func init() {
	for _, d := range strings.Fields(`path route host entry exit referrer source channel ai_source
		utm_source utm_medium utm_campaign utm_term utm_content country region city device browser os
		event goal dow hour`) {
		filterDims[d] = true
	}
}

// window resolves range/cmp (or exact from/to) into p.Win, p.From and p.To. An empty range is the
// same as none.
func (s *server) window(p *query.Params, q url.Values) error {
	rangeKey, cmp := q.Get("range"), q.Get("cmp")
	if cmp == "" {
		cmp = "prev"
	}
	exactFrom, exactTo := p.Now.UnixMilli()-24*60*60*1000, p.Now.UnixMilli()
	exact := rangeKey == "24h"
	if rangeKey == "" && (q.Has("from") || q.Has("to")) {
		exact = true
		for key, dst := range map[string]*int64{"from": &exactFrom, "to": &exactTo} {
			if v := q.Get(key); v != "" {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					return errors.New("bad " + key)
				}
				*dst = n
			}
		}
		if err := query.CheckExact(exactFrom, exactTo, p.Now); err != nil {
			return err
		}
	}
	if rangeKey == "" {
		rangeKey = "30d"
	}
	var win query.Window
	if exact {
		win = query.ExactWindow(exactFrom, exactTo, cmp, p.Now, p.TZ, s.dataStart(p.Site))
	} else {
		var err error
		if win, err = query.ResolveWindow(rangeKey, cmp, p.Now, p.TZ, s.dataStart(p.Site)); err != nil {
			return fmt.Errorf("%w: %w", errBadRequest, err)
		}
	}
	p.Win, p.From, p.To = win, win.From, win.To
	return nil
}

// dataStart is the site's first event (unix ms), cached for a minute; 0 when unknown.
func (s *server) dataStart(site string) int64 {
	if site == "all" { // the oldest site's
		var first int64
		for _, x := range s.sites.List() {
			if ts := s.dataStart(x.ID); ts > 0 && (first == 0 || ts < first) {
				first = ts
			}
		}
		return first
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if c, ok := s.starts[site]; ok && s.now().Sub(c.at) < time.Minute {
		return c.ts
	}
	ts, err := query.DataStart(s.db, site)
	if err != nil {
		return 0
	}
	s.starts[site] = startCache{ts: ts, at: s.now()}
	return ts
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api: encode: %v", err)
	}
}
