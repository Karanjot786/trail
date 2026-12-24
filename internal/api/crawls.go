package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"

	"trail/internal/agents"
	"trail/internal/auth"
	"trail/internal/crawlers"
)

const (
	maxCrawlBody  = 1 << 20 // 1 MiB of NDJSON per request
	maxCrawlLines = 10_000
	maxCrawlField = 4 << 10 // ip, host, sa, si, sig and method, each
	// maxRelaysPerRequest bounds the signatures one request may have checked.
	// The relay cache itself is shared fairly between sites.
	maxRelaysPerRequest = 100
)

// postCrawls takes NDJSON request records from a crawl-scoped token bound to
// a site, and answers 202 {accepted, kept}. A line is {ts, ua, path, status}
// plus the optional fields ip, host, sa, si, sig and method (status 0 = unknown).
// A line with signature fields is a signed agent navigation seen by the server
// hook: it goes to the agent relay (never to crawl_hits). Crawler IPs are
// checked against the operators' published lists. The owner (cookie) or an
// all-sites write token names the site with ?site=.
//
// A sender that may have to repeat lines gives them a batch id in the X-Trail-Batch header, and in X-Trail-Batch-From
// the number of lines of that batch it sent in earlier requests. Lines the site has already sent in that batch are
// not stored again, and the answer says how many those were: {…, repeats: 12}. With ?newest=1 the answer carries
// newest, the time of the newest stored crawler request (0 = none), so an importer can go on from there.
func (s *server) postCrawls(w http.ResponseWriter, r *http.Request) {
	site := r.URL.Query().Get("site")
	if t, ok := auth.TokenFrom(r.Context()); ok && t.Site != "" {
		if site != "" && site != t.Site {
			http.Error(w, "token is limited to site "+t.Site, http.StatusForbidden)
			return
		}
		site = t.Site
		if !s.known(site) {
			http.Error(w, "the token's site no longer exists", http.StatusForbidden)
			return
		}
	} else if !s.known(site) {
		http.Error(w, "unknown site", http.StatusBadRequest)
		return
	}
	// Only JSON types: a cross-site form cannot send them without a preflight.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil ||
		(mt != "application/x-ndjson" && mt != "application/json") {
		http.Error(w, "Content-Type must be application/x-ndjson", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCrawlBody))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		http.Error(w, "body over 1 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	recs, err := parseNDJSON(body)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errTooManyLines) {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, err.Error(), status)
		return
	}
	batch := crawlers.Batch{ID: r.Header.Get("X-Trail-Batch")}
	if batch.ID != "" && !reBatch.MatchString(batch.ID) {
		http.Error(w, "X-Trail-Batch must be 16 to 64 letters or digits", http.StatusBadRequest)
		return
	}
	if from := r.Header.Get("X-Trail-Batch-From"); from != "" {
		n, err := strconv.ParseUint(from, 10, 31)
		if err != nil {
			http.Error(w, "X-Trail-Batch-From must be a number of lines", http.StatusBadRequest)
			return
		}
		batch.From = int(n)
	}
	hostOK := func(h string) bool { return s.sites.Allowed(site, hostOnly(h)) }
	relays := 0
	for i := range recs {
		rec := &recs[i]
		rec.IP = crawlers.CleanIP(rec.IP)
		_, _, _, crawler := crawlers.Lookup(rec.UA)
		if rec.SA != "" && !crawler && relays < maxRelaysPerRequest {
			relays++
			sig := agents.Signed{Authority: rec.Host, SignatureAgent: rec.SA, SignatureInput: rec.SI, Signature: rec.Sig,
				Method: rec.Method, Path: rec.Path}
			s.agents.RelaySigned(site, rec.IP, rec.UA, sig, hostOK) // no crawler, so IngestBatch leaves the line out
		}
	}
	res := struct {
		Accepted int    `json:"accepted"`
		Kept     int    `json:"kept"`
		Repeats  int    `json:"repeats,omitempty"`
		Newest   *int64 `json:"newest,omitempty"`
	}{Accepted: len(recs)}
	if res.Kept, res.Repeats, err = crawlers.IngestBatch(s.db, site, batch, recs, s.agents.VerifyCrawler); err != nil {
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("newest") == "1" {
		ts, err := crawlers.LastTS(s.db, site)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		res.Newest = &ts
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, res)
}

// hostOnly drops a port from host ("example.com:443" → "example.com").
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

var reBatch = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)

var errTooManyLines = fmt.Errorf("at most %d lines per request", maxCrawlLines)

func parseNDJSON(body []byte) ([]crawlers.Record, error) {
	recs := []crawlers.Record{}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), maxCrawlBody)
	n := 0
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if n++; n > maxCrawlLines {
			return nil, errTooManyLines
		}
		var rec crawlers.Record
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rec); err != nil {
			return nil, fmt.Errorf("line %d: bad JSON or unknown field; want ts, ua, path, status and optional ip, host, sa, si, sig, method", n)
		}
		for _, f := range []string{rec.IP, rec.Host, rec.SA, rec.SI, rec.Sig, rec.Method} {
			if len(f) > maxCrawlField {
				return nil, fmt.Errorf("line %d: field too long", n)
			}
		}
		recs = append(recs, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("bad body: %w", err)
	}
	return recs, nil
}
