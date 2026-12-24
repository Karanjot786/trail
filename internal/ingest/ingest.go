// Package ingest accepts tracker events (POST /_t/e) and serves the tracker script.
package ingest

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"trail/internal/agents"
	"trail/internal/edgegeo"
	"trail/internal/enrich"
	"trail/internal/netx"
	"trail/internal/sites"
	"trail/internal/store"
)

// Files holds the built tracker files: t.js (full), t.p.js (private only)
// and t.x.js (opt-in extras).
//
//go:embed t.js t.p.js t.x.js
var Files embed.FS

// JS is the full tracker, served at /_t/t.js.
var JS = mustRead("t.js")

// trackerFiles maps each servable file name to its contents. Nothing outside
// this fixed set is ever served.
var trackerFiles = map[string][]byte{
	"t.js":   JS,
	"t.p.js": mustRead("t.p.js"),
	"t.x.js": mustRead("t.x.js"),
}

// trackerHandlers is built once at init, so each file is gzipped once.
var trackerHandlers = func() map[string]http.Handler {
	m := map[string]http.Handler{}
	for name, js := range trackerFiles {
		m[name] = TrackerHandler(js)
	}
	return m
}()

func mustRead(name string) []byte {
	b, err := Files.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}

const (
	maxBody  = 64 << 10
	maxBatch = 50
	maxProps = 20
	maxRetry = 1000
	maxEngMs = 24 * 60 * 60 * 1000
	maxAge   = 7 * 24 * 60 * 60 * 1000 // oldest event the tracker may report (ms)
)

const tooOld = "event too old"

// Limits on what one event may store, in bytes. Free text that is too long is
// shortened, so the visit still counts. What cannot be shortened without
// changing its meaning is refused: a user id (two people could become one), and
// a property key or number.
// An event stores about 17 KB at most.
const (
	maxURL       = 2048 // path, route and referrer, each
	maxHost      = 255
	maxName      = 800 // room for the 200 characters a goal or funnel step can match
	maxUTM       = 256
	maxUID       = 256
	maxLabel     = 64 // environment, and browser and system names from the user agent
	maxPropKey   = 128
	maxPropValue = 1024
	minPropValue = 64      // text up to this long is never shortened to make room for the rest
	maxPropsSize = 8 << 10 // all properties of an event, as stored JSON
)

// clip returns the first n bytes of s, or a little less so as not to cut a
// character. The result is a copy: a slice would keep all of a long value in
// memory for as long as the event is queued.
func clip(s string, n int) string {
	if len(s) > n {
		// At most 3 bytes back: more continuation bytes are not UTF-8 at all.
		for i := 0; i < utf8.UTFMax-1 && n > 0 && !utf8.RuneStart(s[n]); i++ {
			n--
		}
		s = s[:n]
	}
	return strings.Clone(s)
}

var (
	validTypes = map[string]bool{
		"pageview": true, "engage": true, "event": true, "identify": true,
		"error": true, "outbound": true, "form": true, "vital": true,
	}
	// Anon ids are stored and shown in reports, so keep them to a plain charset.
	reToken = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	reID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// An escape, or a % that starts none.
	rePercent = regexp.MustCompile(`%([0-9A-Fa-f]{2})?`)
)

// payload is the wire format sent by the tracker.
type payload struct {
	S   string                     `json:"s"`
	T   string                     `json:"t"`
	A   string                     `json:"a"`
	SS  string                     `json:"ss"`
	UID string                     `json:"uid"`
	U   string                     `json:"u"`
	R   string                     `json:"r"`
	RT  string                     `json:"rt"`
	N   string                     `json:"n"`
	D   map[string]json.RawMessage `json:"d"`
	E   float64                    `json:"e"`
	SC  float64                    `json:"sc"`
	Env string                     `json:"env"`
	W   int                        `json:"w"`
	RC  float64                    `json:"rc"`
	C   float64                    `json:"c"` // age of the event in ms at send time
	I   json.RawMessage            `json:"i"` // random id, the same in every copy of the event; raw, so that no value is an error
	M   string                     `json:"m"` // "f" full (default), "p" private
	K   string                     `json:"k"` // visit token echoed from X-Trail-K (private mode)
}

type handler struct {
	st    *store.Store
	geo   *enrich.Geo
	sites *sites.Registry
	now   func() time.Time
	priv  *Private
	limit *limiter // nil: no rate limit
	ips   *netx.Resolver
	rv    *edgegeo.Resolver // nil: no edge geo; the client IP comes from ips
	cls   Classifier        // nil: no AI agent classification
	log   *sampler          // rate-limited refusal log
	key   []byte            // seals visit tokens
	sent  *copies           // events that came lately, to leave out their copies
}

// Classifier recognises AI browsing agents (agents.Directory).
type Classifier interface {
	Classify(agents.Input) agents.Result
}

// WithResolver trusts client IP and location from signed first-party proxy
// forwards and from Cloudflare edges (edgegeo). A nil rv.Net uses the
// handler's proxies (WithProxies).
func WithResolver(rv edgegeo.Resolver) Option {
	return func(h *handler) { h.rv = &rv }
}

// WithAgents classifies each beacon request once and marks AI agent events.
func WithAgents(c Classifier) Option {
	return func(h *handler) { h.cls = c }
}

// Option configures the ingest handler.
type Option func(*handler)

// WithPrivate sets the identity source for private-mode events.
func WithPrivate(p *Private) Option {
	return func(h *handler) { h.priv = p }
}

// WithProxies sets which proxies' forwarding headers are believed when
// deriving the client IP. The default is netx.Default().
func WithProxies(r *netx.Resolver) Option {
	return func(h *handler) { h.ips = r }
}

// WithRateLimit limits each client IP to rps requests per second with the
// given burst. Over the limit is 429.
func WithRateLimit(rps float64, burst int) Option {
	return func(h *handler) { h.limit = newLimiter(rps, burst, time.Now) }
}

// New returns the ingest handler for POST /_t/e (and its CORS preflight).
// reg says which site ids exist and which origins may send for each.
//
// Events must come from a browser on an allowed origin: the Origin header, or
// the Referer host when Origin is absent. A request with neither is refused;
// server-side senders will authenticate with a per-site secret key instead.
func New(st *store.Store, geo *enrich.Geo, reg *sites.Registry, opts ...Option) http.Handler {
	h := &handler{st: st, geo: geo, sites: reg, now: time.Now}
	for _, o := range opts {
		o(h)
	}
	h.sent = newCopies(h.now)
	if h.log == nil {
		h.log = newSampler(time.Minute, time.Now, log.Printf)
	}
	if h.priv == nil {
		h.priv = NewPrivate(time.UTC, time.Now)
	}
	st.KnownSitesOnly()
	var err error
	if h.key, err = st.EngageKey(); err != nil {
		// cmd/trail does not start without the key, so this is for other callers.
		h.log.Log("key", "ingest: no visit tokens, private visitors are matched by address only: %v", err)
	}
	if h.ips == nil {
		h.ips = netx.Default()
	}
	if h.rv != nil && h.rv.Net == nil {
		h.rv.Net = h.ips
	}
	return h
}

// refuse answers an error and logs it once a minute per reason, and per site when the site exists: a line names one
// site, and must not hide that another one is refused too. An unknown id is the client's own text, and no key. The
// line has the reason and the site id, never an IP, a user agent or a signature.
func (h *handler) refuse(w http.ResponseWriter, code int, msg, site string) {
	if code == http.StatusForbidden {
		w.WriteHeader(code) // no detail: don't help probe the list
	} else {
		http.Error(w, msg, code)
	}
	switch code {
	case http.StatusBadRequest:
		if site == "" {
			h.log.Log("400:"+msg, "ingest: 400 %s", msg)
		} else {
			h.log.Log(h.logKey("400:"+msg, site), "ingest: 400 %s site=%q", msg, short(site))
		}
	case http.StatusForbidden:
		h.log.Log(h.logKey("403", site), "ingest: 403 origin not allowed for site=%q", short(site))
	case http.StatusTooManyRequests:
		h.log.Log("429", "ingest: 429 rate limited")
	case http.StatusServiceUnavailable:
		h.log.Log("503", "ingest: 503 queue full, events refused")
	}
}

// logKey is reason, with the site when there is one with that id.
func (h *handler) logKey(reason, site string) string {
	if s, ok := h.sites.Get(site); ok {
		return reason + " " + s.ID
	}
	return reason
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Echo the origin rather than "*". Refused requests get it too, so the
	// tracker can read the 4xx and drop the events instead of retrying them.
	origin := r.Header.Get("Origin")
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Expose-Headers", "X-Trail-K")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	} else {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	ps, bad, msg := decode(body)
	// Who the client is, decided once. The site id is the one the proxy's
	// HMAC covers; a forward for an unknown site simply fails to verify.
	var claimed string
	if msg == "" {
		claimed = ps[0].S
	}
	res := h.resolve(r, claimed, body)
	// Tell the first-party proxy whether its signature verified; no header
	// from the proxy means no status (the caller reads that as "unknown").
	if res.Proxied {
		w.Header().Set("X-Trail-Proxy-Status", "ok")
	} else if r.Header.Get("X-Trail-Proxy") != "" {
		if edgegeo.NoClientIP(r) {
			w.Header().Set("X-Trail-Proxy-Status", "no-ip")
			h.log.Log(h.logKey("proxy", claimed), "ingest: the site's proxy sent no visitor IP site=%q (set TRAIL_IP_HEADER on the site)", short(claimed))
		} else {
			w.Header().Set("X-Trail-Proxy-Status", "invalid")
			h.log.Log(h.logKey("proxy", claimed), "ingest: proxy signature not verified site=%q (check TRAIL_CRAWL_TOKEN and clock)", short(claimed))
		}
	}
	// Per visitor: behind a verified proxy that is the forwarded IP, or every
	// proxied visitor would share the site server's bucket.
	if h.limit != nil && !h.limit.allow(res.IP) {
		w.Header().Set("Retry-After", "1")
		h.refuse(w, http.StatusTooManyRequests, "too many requests", "")
		return
	}
	if msg != "" {
		h.refuse(w, http.StatusBadRequest, msg, "")
		return
	}
	// Whole-batch failures: mixed sites and unknown site.
	for i := range ps {
		if ps[i].S != ps[0].S {
			h.refuse(w, http.StatusBadRequest, "mixed sites in batch", "")
			return
		}
	}
	site, ok := h.sites.Get(ps[0].S)
	if !ok {
		h.refuse(w, http.StatusBadRequest, "unknown site", ps[0].S)
		return
	}
	if src := sourceHost(r); !h.sites.Allowed(site.ID, src) {
		h.sites.RejectFrom(site.ID, src)
		h.refuse(w, http.StatusForbidden, "", site.ID)
		return
	}
	if r.Header.Get("X-Trail-Proxy") != "" && !res.Proxied {
		h.sites.NoteBadProxy(site.ID) // the install check reads this
	}
	domain := site.Domain
	// Invalid events inside a batch are skipped; the rest are stored.
	evs := make([]store.Event, 0, len(ps))
	valid := make([]payload, 0, len(ps))
	var firstErr string
	for i := range ps {
		p := &ps[i]
		p.UID = strings.TrimSpace(p.UID)
		msg := validate(p, true)
		var props string
		if msg == "" {
			if !realUID(p.UID) {
				p.UID = "" // an old tracker after identify(undefined): keep the event, drop the name
			}
			if p.T == "outbound" {
				trimOutbound(p.D)
			}
			var err error
			if props, err = flatProps(p.D); err != nil {
				msg = err.Error()
			}
		}
		if msg == tooOld && p.RC > 0 {
			continue // the copy that the visitor's last page left for a next one, which came a week later: no error
		}
		if msg != "" {
			if firstErr == "" {
				firstErr = msg
			}
			continue
		}
		valid = append(valid, *p)
		evs = append(evs, h.event(r, p, domain, props, res))
	}
	if len(evs) == 0 {
		if firstErr == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.refuse(w, http.StatusBadRequest, firstErr, site.ID)
		return
	}
	rejected := bad + len(ps) - len(evs)
	ps = valid

	// Private events get a server-side identity. One request has one IP and
	// UA, so Identify runs once; the IP is used only for this hash.
	var tok string
	join := -1 // the event that joins a private visit to its ids, if any
	// One request comes from one page. A full-mode event in it says that this page's visitor
	// has said yes, or was identified, by now: private events beside it are the same person's.
	full, fullVisit := -1, visit{}
	var joined visit // the visit that join joins
	for i := range evs {
		if ps[i].M != "p" && evs[i].SessionID != "" {
			full = i
			fullVisit, _ = h.visit(site.ID, ps[i].K)
			break
		}
	}
	for i := range evs {
		v, hasVisit := h.visit(site.ID, ps[i].K)
		made := time.UnixMilli(evs[i].TS)
		if ps[i].M != "p" {
			// A full-mode event that still carries a visit token comes from a page that began
			// in private mode: the visitor has just said yes, or was identified. Join that
			// visit to the new ids, or the same person is two visitors and the second has no
			// landing page and no source. A visit is joined once (see Private.Link).
			if hasVisit && join < 0 && evs[i].SessionID != "" && h.priv.Joinable(site.ID, v) {
				join, joined = i, v
				evs[i].LinkAnon, evs[i].LinkSession = v.Anon, v.Session
				// With the sessions of the same visit that a new source ended before this one:
				// the landing page of a visitor who signed in at an outside provider is there.
				evs[i].LinkBefore = h.priv.Before(site.ID, v)
			} else if hasVisit && ps[i].T == "engage" {
				// Time on a page whose pageview was private: the pageview is where this visitor's
				// join took the visit, and the engage can name another session. The tracker
				// begins one at the yes and sends nothing then, so after a long read the next
				// event begins, and joins to, a later one; a tab that follows a yes given in
				// another tab can have a session of its own, or none. The writer tries the
				// joined session when the engage's own holds no pageview for it. Only for the
				// visitor who was joined: someone else behind the address has no page there.
				if l, ok := h.priv.Linked(site.ID, v); ok && l.anon == evs[i].AnonID {
					evs[i].FoldSession = l.session
				} else if join >= 0 && v.Session == joined.Session && evs[i].AnonID == evs[join].AnonID {
					evs[i].FoldSession = evs[join].SessionID // joined by this batch: Link runs once it is stored
				}
			}
			continue
		}
		timed := hasVisit && ps[i].T == "engage" // belongs to the pageview of its token, below
		if full >= 0 && !timed && (!hasVisit || v.Session == fullVisit.Session) {
			// A track() call from just before the yes, or from before the first pageview.
			evs[i].AnonID, evs[i].SessionID, evs[i].UserID = evs[full].AnonID, evs[full].SessionID, ""
			continue
		}
		if hasVisit {
			// Made before the visit was joined, sent after: it goes where the visit went. The
			// same page proves it (full); without that the times decide. Both are arrival minus
			// age, so a request slower than the joining one dates its events too late. No
			// allowance for a pageview: that can be somebody else behind the same address.
			if l, ok := h.priv.Linked(site.ID, v); ok {
				before := !made.After(l.at)
				if full >= 0 {
					before = before || evs[full].AnonID == l.anon
				} else if ps[i].T != "pageview" {
					before = !made.After(l.at.Add(joinSlack))
				}
				if before {
					evs[i].AnonID, evs[i].SessionID, evs[i].UserID = l.anon, l.session, ""
					continue
				}
				if timed && !v.Issued.After(l.at) {
					// Time on a page that was open during the join, perhaps somebody else's
					// behind the same address: its pageview has moved. The writer folds the
					// time into it there when the visit itself no longer holds the pageview.
					// Not for a page opened after the join: nothing of it is the joiner's.
					evs[i].FoldSession = l.session
				}
			}
		}
		// The landing source of a pageview: utm_source, else an outside referrer (event has
		// dropped the site's own hosts).
		var src string
		if ps[i].T == "pageview" {
			if src = evs[i].UTMSource; src == "" {
				src = evs[i].RefHost
			}
		}
		var a, ss string
		// A token for an id of yesterday's salt, whenever it was issued, is not resumed: that would
		// keep one private id across the boundary for a tab that stays open. Identify issues
		// today's id instead (and keeps a still-live yesterday visit by its own rule).
		if hasVisit && !v.Old && !v.Issued.Before(startOfDay(h.priv.now().In(h.priv.tz))) {
			a, ss = h.priv.ResumeFrom(site.ID, v, src, made)
		} else {
			a, ss = h.priv.IdentifyFrom(ps[i].S, res.IP, r.UserAgent(), src, made)
		}
		if ps[i].T == "pageview" {
			// Only a pageview hands out a token (the last one of a batch: the page the browser is
			// on). The answer to anything else would name the session that is live now, which after
			// a long read or with two tabs open is not the one this page belongs to.
			tok, _ = sealVisit(h.key, site.ID, visit{Anon: a, Session: ss, Issued: h.priv.now(),
				Old: h.priv.Yesterdays(a, site.ID, res.IP, r.UserAgent())})
		} else if hasVisit && (ps[i].T == "engage" || made.Sub(v.Issued) <= sessIdle) {
			// Time on page belongs to the pageview that handed out this token, however late
			// it arrives: after 30 idle minutes, or after midnight. Stored anywhere else it
			// cannot fold into that pageview and shows up as a visit of its own. Other events
			// wait for the leave batch too: one made within the session's 30 minutes stays in it.
			a, ss = v.Anon, v.Session
		}
		evs[i].AnonID, evs[i].SessionID, evs[i].UserID = a, ss, ""
	}
	if tok != "" {
		w.Header().Set("X-Trail-K", tok)
	}
	for i := range evs {
		if evs[i].SessionID == "" {
			// A sender of its own, not the tracker: without a session id everybody it reports
			// would be in one session. "|" keeps the key apart from the ids of private visitors.
			_, evs[i].SessionID = h.priv.Resume(site.ID, visit{Anon: site.ID + "|" + evs[i].AnonID})
		}
	}

	if ag := h.classify(r, site.ID, res); ag.ID != "" {
		for i := range evs {
			evs[i].Agent, evs[i].AgentVia, evs[i].IsBot = ag.ID, string(ag.Via), true
		}
	}
	// Only here: the answer and the ids of the other events are the same with a copy in the batch as without.
	fresh := make([]store.Event, 0, len(evs))
	var keys []string
	for i := range evs {
		if k := copyKey(&ps[i]); k != "" {
			if !h.sent.add(k) {
				continue
			}
			keys = append(keys, k)
			evs[i].First = h.sent.covers(evs[i].TS)
		}
		fresh = append(fresh, evs[i])
	}
	if len(fresh) > 0 && !h.st.EnqueueBatch(fresh) {
		for _, k := range keys {
			h.sent.forget(k)
		}
		w.Header().Set("Retry-After", "5")
		h.refuse(w, http.StatusServiceUnavailable, "busy", "")
		return
	}
	if join >= 0 {
		// Only now: a refused batch comes again, and must still join the visit then.
		e := evs[join]
		h.priv.Link(site.ID, visit{Session: e.LinkSession}, e.AnonID, e.SessionID, time.UnixMilli(e.TS))
		for _, id := range e.LinkBefore {
			h.priv.Link(site.ID, visit{Session: id}, e.AnonID, id, time.UnixMilli(e.TS)) // it keeps its session id
		}
	}
	w.Header().Set("X-Trail-Accepted", strconv.Itoa(len(evs)))
	w.Header().Set("X-Trail-Rejected", strconv.Itoa(rejected))
	w.WriteHeader(http.StatusNoContent)
}

// visit opens a wire token; a bad or oversized one is ignored, never an error.
func (h *handler) visit(site, k string) (visit, bool) {
	if k == "" || len(k) > maxTokenLen || !reToken.MatchString(k) {
		return visit{}, false
	}
	return openVisit(h.key, site, k, h.priv.now())
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// sourceHost is the host of the page that sent r: the Origin header, else the
// Referer. Browsers send Origin on every cross-origin POST and on same-origin
// ones too, which covers a /_t/* rewrite on the site's own domain.
func sourceHost(r *http.Request) string {
	src := r.Header.Get("Origin")
	if src == "" {
		src = r.Header.Get("Referer")
	}
	u, err := url.Parse(src)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// decode parses a single event object or an array of 1 to 50 of them. Array
// elements decode one by one: bad counts the ones that did not, so a wrong-typed
// field rejects its own event and not the batch. msg is set when nothing decoded.
func decode(body []byte) (ps []payload, bad int, msg string) {
	if t := bytes.TrimSpace(body); len(t) > 0 && t[0] == '[' {
		var raws []json.RawMessage
		if err := json.Unmarshal(t, &raws); err != nil {
			return nil, 0, "malformed json"
		}
		switch {
		case len(raws) == 0:
			return nil, 0, "empty batch"
		case len(raws) > maxBatch:
			return nil, 0, "batch too large"
		}
		ps = make([]payload, 0, len(raws))
		for _, raw := range raws {
			var p payload
			if err := json.Unmarshal(raw, &p); err != nil {
				bad++
				continue
			}
			ps = append(ps, p)
		}
		if len(ps) == 0 {
			return nil, bad, "malformed json"
		}
		return ps, bad, ""
	}
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, 1, "malformed json"
	}
	return []payload{p}, 0, ""
}

func validate(p *payload, knownSite bool) string {
	switch {
	case !knownSite:
		return "unknown site"
	case !validTypes[p.T]:
		return "unknown type"
	case p.C > maxAge:
		return tooOld
	case p.M == "p":
		// Private mode: the server derives a and ss, so the client's are ignored.
		if p.T == "identify" {
			return "identify not allowed in private mode"
		}
		return ""
	case p.M != "" && p.M != "f":
		return "unknown mode"
	case !reID.MatchString(p.A):
		return "bad anon id"
	case p.SS != "" && !reID.MatchString(p.SS):
		return "bad session id"
	case p.T == "identify" && !realUID(p.UID):
		return "identify needs uid"
	case p.T == "identify" && len(p.UID) > maxUID:
		return "uid too long"
	case p.T == "identify" && strings.ContainsFunc(p.UID, unicode.IsControl):
		return "uid has control characters"
	}
	return ""
}

// realUID is false for a blank user id and for the text JavaScript makes of a missing one:
// identify(user?.id) before the user has loaded sends "undefined", identify(loggedIn && user.id)
// for a signed-out visitor sends "false", and every such visitor would become one person of
// that name.
func realUID(uid string) bool {
	switch strings.TrimSpace(uid) {
	case "", "undefined", "null", "NaN", "[object Object]", "false", "true":
		return false
	}
	return true
}

// cleanURL keeps scheme, host and path of an absolute URL and drops the rest: a query string
// or a fragment can hold a reset token, an OAuth code or an email address, and no report
// reads them. The path is masked as a page's own. A % that starts no escape is written as %25: browsers leave it as it is in the
// addresses they send, and url.Parse refuses it. Anything that still does not parse as such a URL
// is not stored at all.
func cleanURL(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	u, err := url.Parse(rePercent.ReplaceAllStringFunc(raw, func(m string) string {
		if len(m) == 3 {
			return m
		}
		return "%25"
	}))
	if err != nil || u.Host == "" {
		return ""
	}
	return enrich.Mask((&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String())
}

// trimOutbound reduces the url prop of an outbound click to cleanURL. The tracker sends the
// link's whole href; payment, booking and unsubscribe links carry tokens there.
func trimOutbound(d map[string]json.RawMessage) {
	var href string
	if json.Unmarshal(d["url"], &href) != nil {
		return // not a string: flatProps judges it
	}
	if b, err := json.Marshal(cleanURL(href)); err == nil {
		d["url"] = b
	}
}

// flatProps re-encodes d with long strings shortened. It rejects more than 20
// keys, non-scalar values, and what is over the limits and cannot be shortened.
func flatProps(d map[string]json.RawMessage) (string, error) {
	if len(d) == 0 {
		return "", nil
	}
	if len(d) > maxProps {
		return "", errors.New("too many props")
	}
	for k, v := range d {
		v = bytes.TrimSpace(v)
		if len(v) > 0 && (v[0] == '{' || v[0] == '[') {
			return "", errors.New("props must be flat")
		}
		if len(k) > maxPropKey {
			return "", errors.New("prop key too long")
		}
		if len(v) <= maxPropValue {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) != nil {
			return "", errors.New("prop value too long") // a number
		}
		if len(s) > maxPropValue {
			cut, err := json.Marshal(clip(s, maxPropValue))
			if err != nil {
				return "", errors.New("bad props")
			}
			d[k] = cut
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return "", errors.New("bad props")
	}
	if len(b) > maxPropsSize {
		return fitProps(d)
	}
	return string(b), nil
}

// fitProps encodes d in at most maxPropsSize bytes. It writes text as plainly
// as JSON allows, then shortens the longest texts to one common length, the
// largest that fits. Numbers and texts up to minPropValue stay whole, so a
// purchase keeps its amount and currency.
func fitProps(d map[string]json.RawMessage) (string, error) {
	texts := map[string]string{}
	out := make(map[string]any, len(d))
	for k, v := range d {
		out[k] = v
		var s *string // nil after null
		if json.Unmarshal(v, &s) == nil && s != nil {
			texts[k] = *s
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // or '<', '>' and '&' take six bytes each
	fits := func(n int) bool {
		for k, s := range texts {
			out[k] = clip(s, n)
		}
		buf.Reset()
		return enc.Encode(out) == nil && buf.Len()-1 <= maxPropsSize // less the newline
	}
	cut := sort.Search(maxPropValue-minPropValue, func(i int) bool { return fits(maxPropValue - i) })
	// Encode once more: the search need not end on its answer.
	if !fits(maxPropValue - cut) {
		return "", errors.New("props too large")
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// resolve returns the client IP and any trusted edge location for r. With no
// resolver it is netx's client IP alone.
func (h *handler) resolve(r *http.Request, site string, body []byte) edgegeo.Result {
	if h.rv == nil {
		return edgegeo.Result{IP: h.ips.ClientIP(r)}
	}
	return h.rv.Resolve(r, site, body)
}

// proxyPath is where the trail-analytics proxy takes beacons on the site's own host, so it is the path a browser
// signed for a forwarded one.
const proxyPath = "/t/e"

// classify runs the agent classifier once for the request. The signature's
// @authority is tried as the verified proxy's X-Trail-Host first, then as the
// request's own Host.
func (h *handler) classify(r *http.Request, site string, res edgegeo.Result) agents.Result {
	if h.cls == nil {
		return agents.Result{}
	}
	sig := agents.Signed{
		SignatureAgent: r.Header.Get("Signature-Agent"),
		SignatureInput: r.Header.Get("Signature-Input"),
		Signature:      r.Header.Get("Signature"),
		Method:         r.Method,
	}
	// A signature is good only for one of the site's hosts (through the
	// proxy) or for the host this beacon was sent to (straight to Trail). The
	// sender chooses that host, unless the proxy in front of Trail passes on
	// only Trail's own; Classify limits what a captured signature can do.
	own := r.Host
	if hn, _, err := net.SplitHostPort(own); err == nil {
		own = hn
	}
	in := agents.Input{Site: site, UA: r.UserAgent(), IP: res.IP, Signed: sig,
		HostOK: func(host string) bool {
			return (own != "" && strings.EqualFold(host, own)) || h.sites.Allowed(site, host)
		}}
	in.Signed.Authority, in.Signed.Path = r.Host, r.URL.EscapedPath()
	if res.Host != "" {
		in.Signed.Authority, in.Signed.Path = res.Host, proxyPath
	}
	out := h.cls.Classify(in)
	signed := sig.SignatureAgent != "" || sig.SignatureInput != "" || sig.Signature != ""
	if out.Via != agents.ViaSig && signed && res.Host != "" && res.Host != r.Host {
		in.Signed.Authority, in.Signed.Path = r.Host, r.URL.EscapedPath()
		if again := h.cls.Classify(in); again.Via == agents.ViaSig || out.ID == "" {
			out = again
		}
	}
	return out
}

// geoFor answers each location field from the trusted edge when it has one,
// else from the database for the client IP. Database region and city are
// used only when the database agrees on the country.
func (h *handler) geoFor(res edgegeo.Result) (country, region, city, src string) {
	if res.Country == "" {
		// The client IP is used only for this lookup and never stored.
		country, region, city = h.geo.Lookup(res.IP)
		return country, region, city, ""
	}
	country, region, city, src = res.Country, res.Region, res.City, res.Source
	if name, ok := enrich.RegionName(country, region); ok {
		region = name
	}
	if region == "" || city == "" {
		if dc, dr, dci := h.geo.Lookup(res.IP); dc == country {
			if region == "" {
				region = dr
			}
			if city == "" {
				city = dci
			}
		}
	}
	return country, region, city, src
}

func (h *handler) event(r *http.Request, p *payload, domain, props string, res edgegeo.Result) store.Event {
	// Campaign tags and the referrer's host are read from the whole URLs;
	// only what is stored is cut.
	host, path, utm := enrich.ParseURL(p.U)
	ref := cleanURL(p.R)
	refHost := enrich.RefHost(ref, host)
	if h.sites.Own(p.S, refHost) || h.sites.Own(p.S, "www."+refHost) {
		refHost = "" // another host of the same site (RefHost cuts a leading "www.")
	}
	path = clip(enrich.Mask(path), maxURL)
	uid := p.UID
	if len(uid) > maxUID || strings.ContainsFunc(uid, unicode.IsControl) {
		uid = "" // count the visit, but as nobody known
	}
	device, browser, os, bot := enrich.ParseUA(r.UserAgent())
	country, region, city, geoSrc := h.geoFor(res)
	if p.M == "p" {
		// Private and consent-denied visitors: country only.
		region, city = "", ""
	}
	route := enrich.Mask(enrich.DecodePath(p.RT)) // the router's, encoded as in the address bar
	if route == "" && path != "" {
		route = enrich.DeriveRoute(path)
	}
	return store.Event{
		SiteID: p.S, Type: p.T, AnonID: p.A, SessionID: p.SS, UserID: uid,
		Host: clip(host, maxHost), Path: path, Route: clip(route, maxURL),
		UTMSource: clip(utm[0], maxUTM), UTMMedium: clip(utm[1], maxUTM), UTMCampaign: clip(utm[2], maxUTM),
		UTMTerm: clip(utm[3], maxUTM), UTMContent: clip(utm[4], maxUTM),
		RefHost: clip(refHost, maxHost), RefURL: clip(ref, maxURL),
		Name: clip(p.N, maxName), Props: props,
		Country: country, Region: region, City: city, GeoSrc: geoSrc,
		Device: device, Browser: clip(browser, maxLabel), OS: clip(os, maxLabel),
		Env:       clip(enrich.DeriveEnv(host, domain, p.Env), maxLabel),
		TS:        h.now().UnixMilli() - int64(clamp(p.C, maxAge)),
		EngagedMs: clamp(p.E, maxEngMs),
		ScrollPct: clamp(p.SC, 100),
		IsBot:     bot || p.W == 1,
		Retry:     clamp(p.RC, maxRetry),
	}
}

func clamp(v float64, hi int) int {
	switch {
	case v < 0 || v != v: // negative or NaN
		return 0
	case v > float64(hi):
		return hi
	}
	return int(v)
}

// TrackerHandler serves the tracker script with a one-hour public cache. The
// gzip copy (BestCompression) and the ETag are computed once, here, so a
// request costs no compression; gzip goes to clients that accept it.
func TrackerHandler(js []byte) http.Handler {
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	_, _ = zw.Write(js)
	_ = zw.Close()
	sum := sha256.Sum256(js)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "application/javascript; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=3600")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Vary", "Accept-Encoding")
		h.Set("ETag", etag) // ponytail: one ETag for both encodings, as the raw bytes decide it
		if inm := r.Header.Get("If-None-Match"); inm == "*" || strings.Contains(inm, etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		body := js
		if AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			h.Set("Content-Encoding", "gzip")
			body = gz.Bytes()
		}
		h.Set("Content-Length", strconv.Itoa(len(body)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}

// AcceptsGzip reports whether an Accept-Encoding header lists gzip without q=0.
func AcceptsGzip(ae string) bool {
	for _, part := range strings.Split(ae, ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") {
			q, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(params), "q="), 64)
			return err != nil || q > 0 // no (or a malformed) q means q=1
		}
	}
	return false
}

// TrackerFiles serves GET /_t/{t.js,t.p.js,t.x.js} with a one-hour public
// cache, and 404 for any other path.
func TrackerFiles() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := trackerHandlers[strings.TrimPrefix(r.URL.Path, "/_t/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}
