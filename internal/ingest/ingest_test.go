package ingest

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trail/internal/enrich"
	"trail/internal/sites"
	"trail/internal/store"
)

const iphoneUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Mobile/15E148 Safari/604.1"

func setup(t *testing.T) (*store.Store, http.Handler) {
	t.Helper()
	return newHandler(t, map[string]string{"s1": "example.com"})
}

func newHandler(t *testing.T, ids map[string]string, opts ...Option) (*store.Store, http.Handler) {
	t.Helper()
	st, reg := newRegistry(t, ids)
	geo, err := enrich.OpenGeo("")
	if err != nil {
		t.Fatal(err)
	}
	return st, New(st, geo, reg, opts...)
}

// newRegistry opens a store and registers ids (id -> domain) in it.
func newRegistry(t *testing.T, ids map[string]string) (*store.Store, *sites.Registry) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg, err := sites.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	for id, d := range ids {
		if _, err := reg.Add(sites.Site{ID: id, Domain: d}); err != nil {
			t.Fatal(err)
		}
	}
	return st, reg
}

// post sends body from a page on https://example.com, as a browser would.
func post(h http.Handler, body string) *httptest.ResponseRecorder {
	return postFrom(h, body, map[string]string{"Origin": "https://example.com"})
}

func postFrom(h http.Handler, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/_t/e", strings.NewReader(body))
	r.Header.Set("Content-Type", "text/plain")
	r.Header.Set("User-Agent", iphoneUA)
	// As if behind a reverse proxy on the same box: the TCP peer is loopback
	// and the proxy appended the visitor's address. A "RemoteAddr" key in hdr
	// sets the TCP peer instead.
	r.RemoteAddr = "127.0.0.1:41000"
	r.Header.Set("X-Forwarded-For", "203.0.113.77, 10.0.0.1")
	for k, v := range hdr {
		if k == "RemoteAddr" {
			r.RemoteAddr = v
			continue
		}
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func rows(t *testing.T, st *store.Store) int {
	t.Helper()
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB().QueryRow("SELECT count(*) FROM events").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const pageview = `{"s":"s1","t":"pageview","a":"anon-1","ss":"sess-1","u":"https://example.com/blog/123?utm_source=x&utm_medium=y","r":"https://www.google.com/search"}`

func TestValidPageview(t *testing.T) {
	st, h := setup(t)
	w := post(h, pageview)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-Trail-Accepted"); got != "1" {
		t.Errorf("X-Trail-Accepted = %q, want 1", got)
	}
	if c := w.Header().Get("Set-Cookie"); c != "" {
		t.Errorf("Set-Cookie = %q, want none", c)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("ACAO = %q, want the request origin", got)
	}
	if got := w.Header().Get("Vary"); got != "Origin" {
		t.Errorf("Vary = %q", got)
	}
	if n := rows(t, st); n != 1 {
		t.Fatalf("rows = %d", n)
	}
	var host, path, route, src, med, ref, country, device, env string
	err := st.DB().QueryRow(`SELECT host, path, route, utm_source, utm_medium, referrer_host, country, device, env FROM events`).
		Scan(&host, &path, &route, &src, &med, &ref, &country, &device, &env)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{host, path, route, src, med, ref, country, device, env}
	want := []string{"example.com", "/blog/123", "/blog/:id", "x", "y", "google.com", "", "mobile", "production"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("row = %v, want %v", got, want)
	}
}

func TestRejects(t *testing.T) {
	big := `{"s":"s1","t":"pageview","a":"a","u":"https://example.com/","n":"` + strings.Repeat("x", 65<<10) + `"}`
	var props []string
	for i := range 21 {
		props = append(props, fmt.Sprintf(`"k%d":"v"`, i))
	}
	tests := []struct {
		name, body string
		code       int
	}{
		{"unknown site", strings.Replace(pageview, `"s1"`, `"nope"`, 1), http.StatusBadRequest},
		{"oversize body", big, http.StatusRequestEntityTooLarge},
		{"malformed json", `{"s":"s1",`, http.StatusBadRequest},
		{"too many props", `{"s":"s1","t":"event","a":"a","n":"x","d":{` + strings.Join(props, ",") + `}}`, http.StatusBadRequest},
		{"nested props", `{"s":"s1","t":"event","a":"a","n":"x","d":{"k":{"x":1}}}`, http.StatusBadRequest},
		{"unknown type", strings.Replace(pageview, `"pageview"`, `"click"`, 1), http.StatusBadRequest},
		{"missing anon", strings.Replace(pageview, `"anon-1"`, `""`, 1), http.StatusBadRequest},
		{"bad anon chars", strings.Replace(pageview, `"anon-1"`, `"a; Path=/x"`, 1), http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, h := setup(t)
			w := post(h, tt.body)
			if w.Code != tt.code {
				t.Errorf("status %d, want %d", w.Code, tt.code)
			}
			if n := rows(t, st); n != 0 {
				t.Errorf("rows = %d, want 0", n)
			}
		})
	}
}

func TestBotFlag(t *testing.T) {
	st, h := setup(t)
	if w := post(h, strings.Replace(pageview, `{`, `{"w":1,`, 1)); w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	rows(t, st)
	var bot int
	if err := st.DB().QueryRow("SELECT is_bot FROM events").Scan(&bot); err != nil {
		t.Fatal(err)
	}
	if bot != 1 {
		t.Errorf("is_bot = %d", bot)
	}
}

func TestNoIPStored(t *testing.T) {
	st, h := setup(t)
	post(h, `{"s":"s1","t":"event","a":"anon-1","ss":"x","u":"https://example.com/","n":"Signup","d":{"plan":"pro","n":3,"ok":true}}`)
	rows(t, st)
	r, err := st.DB().Query("SELECT * FROM events")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cols, _ := r.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for r.Next() {
		if err := r.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, v := range vals {
			if strings.Contains(fmt.Sprint(v), "203.0.113.77") {
				t.Errorf("column %s contains the client IP", cols[i])
			}
		}
	}
}

func TestOptions(t *testing.T) {
	_, h := setup(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodOptions, "/_t/e", nil)
	r.Header.Set("Origin", "https://example.com")
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "https://example.com" ||
		w.Header().Get("Access-Control-Allow-Methods") != "POST, OPTIONS" {
		t.Errorf("OPTIONS: %d %v", w.Code, w.Header())
	}
}

func TestTrackerHandler(t *testing.T) {
	w := httptest.NewRecorder()
	TrackerHandler([]byte("x()")).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/_t/t.js", nil))
	if w.Code != 200 || w.Body.String() != "x()" || w.Header().Get("Cache-Control") != "public, max-age=3600" ||
		!strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Errorf("got %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}

func batch(n int, each func(i int) string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = each(i)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestBatchAccepted(t *testing.T) {
	st, h := setup(t)
	w := post(h, " \n"+batch(3, func(int) string { return pageview }))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-Trail-Accepted"); got != "3" {
		t.Errorf("X-Trail-Accepted = %q, want 3", got)
	}
	if n := rows(t, st); n != 3 {
		t.Fatalf("rows = %d, want 3", n)
	}
}

func TestBatchRejected(t *testing.T) {
	other := strings.Replace(pageview, `"s1"`, `"s2"`, 1)
	tests := []struct {
		name, body string
	}{
		{"too many", batch(51, func(int) string { return pageview })},
		{"thousand", batch(1000, func(int) string { return `{}` })},
		{"empty", `[]`},
		{"mixed sites", batch(3, func(i int) string {
			if i == 2 {
				return other
			}
			return pageview
		})},
		{"not objects", `[1,2]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, h := newHandler(t, map[string]string{"s1": "example.com", "s2": "other.com"})
			w := post(h, tt.body)
			if w.Code != http.StatusBadRequest {
				t.Errorf("status %d, want 400", w.Code)
			}
			if n := rows(t, st); n != 0 {
				t.Errorf("rows = %d, want 0", n)
			}
		})
	}
}

func TestBatchOneInvalid(t *testing.T) {
	bad := []string{
		strings.Replace(pageview, `"pageview"`, `"click"`, 1),
		`{"s":"s1","t":"event","a":"a","n":"x","d":{"k":[1]}}`,
	}
	for _, b := range bad {
		st, h := setup(t)
		w := post(h, batch(3, func(i int) string {
			if i == 1 {
				return b
			}
			return pageview
		}))
		if w.Code != http.StatusNoContent {
			t.Fatalf("status %d, want 204", w.Code)
		}
		if got := w.Header().Get("X-Trail-Accepted"); got != "2" {
			t.Errorf("X-Trail-Accepted = %q, want 2", got)
		}
		if got := w.Header().Get("X-Trail-Rejected"); got != "1" {
			t.Errorf("X-Trail-Rejected = %q, want 1", got)
		}
		if n := rows(t, st); n != 2 {
			t.Errorf("rows = %d, want 2", n)
		}
	}
}

func TestBatchAllInvalid400(t *testing.T) {
	st, h := setup(t)
	bad := strings.Replace(pageview, `"pageview"`, `"click"`, 1)
	if w := post(h, batch(2, func(int) string { return bad })); w.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", w.Code)
	}
	if n := rows(t, st); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
}

func TestBatchBodyLimit(t *testing.T) {
	st, h := setup(t)
	ev := strings.Replace(pageview, `"r":`, `"n":"`+strings.Repeat("x", 2000)+`","r":`, 1)
	w := post(h, batch(50, func(int) string { return ev }))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", w.Code)
	}
	if n := rows(t, st); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
}

func TestRetryStored(t *testing.T) {
	for _, tt := range []struct {
		rc   string
		want int
	}{{"2", 2}, {"-3", 0}, {"0", 0}} {
		t.Run(tt.rc, func(t *testing.T) {
			st, h := setup(t)
			if w := post(h, strings.Replace(pageview, `{`, `{"rc":`+tt.rc+`,`, 1)); w.Code != http.StatusNoContent {
				t.Fatalf("status %d", w.Code)
			}
			rows(t, st)
			var got int
			if err := st.DB().QueryRow("SELECT retry FROM events").Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("retry = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTrackerFiles(t *testing.T) {
	h := TrackerFiles()
	for _, p := range []string{"/_t/t.js", "/_t/t.p.js", "/_t/t.x.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != 200 || w.Body.Len() == 0 || !strings.Contains(w.Header().Get("Content-Type"), "javascript") ||
			w.Header().Get("Cache-Control") != "public, max-age=3600" || w.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s: %d %v", p, w.Code, w.Header())
		}
	}
	for _, p := range []string{"/_t/x.js", "/_t/", "/_t/../ingest.go", "/_t/ingest.go"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/_t/t.js", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", w.Code)
	}
}

func TestTrackerFilesEncoding(t *testing.T) {
	h := TrackerFiles()
	raw := mustRead("t.js")
	get := func(method string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/_t/t.js", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	base := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Header().Get("Cache-Control") != "public, max-age=3600" || w.Header().Get("Access-Control-Allow-Origin") != "*" ||
			!strings.Contains(w.Header().Get("Content-Type"), "javascript") || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("headers: %v", w.Header())
		}
		if e := w.Header().Get("ETag"); len(e) < 3 || e[0] != '"' || e[len(e)-1] != '"' {
			t.Errorf("ETag = %q, want a quoted hash", e)
		}
	}

	t.Run("gzip", func(t *testing.T) {
		w := get(http.MethodGet, map[string]string{"Accept-Encoding": "br, gzip, deflate"})
		base(t, w)
		if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("got %d %v", w.Code, w.Header())
		}
		if cl := w.Header().Get("Content-Length"); cl != fmt.Sprint(w.Body.Len()) || w.Body.Len() >= len(raw) {
			t.Errorf("Content-Length %s, body %d, raw %d", cl, w.Body.Len(), len(raw))
		}
		zr, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(zr); err != nil || !bytes.Equal(got, raw) {
			t.Errorf("decoded body differs from t.js (err %v)", err)
		}
	})
	t.Run("raw", func(t *testing.T) {
		for _, ae := range []string{"", "br", "gzip;q=0"} {
			w := get(http.MethodGet, map[string]string{"Accept-Encoding": ae})
			base(t, w)
			if w.Code != 200 || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), raw) ||
				w.Header().Get("Content-Length") != fmt.Sprint(len(raw)) {
				t.Errorf("Accept-Encoding %q: %d %v", ae, w.Code, w.Header())
			}
		}
	})
	t.Run("304", func(t *testing.T) {
		etag := get(http.MethodGet, nil).Header().Get("ETag")
		for _, ae := range []string{"", "gzip"} {
			w := get(http.MethodGet, map[string]string{"If-None-Match": etag, "Accept-Encoding": ae})
			if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
				t.Errorf("If-None-Match %s (ae %q): %d, body %d bytes, %v", etag, ae, w.Code, w.Body.Len(), w.Header())
			}
		}
		if w := get(http.MethodGet, map[string]string{"If-None-Match": `"stale"`}); w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("stale ETag: %d", w.Code)
		}
	})
	t.Run("HEAD", func(t *testing.T) {
		w := get(http.MethodHead, map[string]string{"Accept-Encoding": "gzip"})
		base(t, w)
		if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Content-Length") == "" {
			t.Errorf("HEAD: %d, body %d, %v", w.Code, w.Body.Len(), w.Header())
		}
	})
	t.Run("unknown", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/_t/nope.js", nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("unknown file: %d, want 404", w.Code)
		}
	})
}

const privatePV = `{"s":"s1","t":"pageview","m":"p","a":"","u":"https://example.com/"}`

func TestPrivateEventGetsServerIdentity(t *testing.T) {
	st, h := setup(t)
	w := post(h, batch(2, func(int) string { return privatePV }))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	if c := w.Header().Get("Set-Cookie"); c != "" {
		t.Errorf("private mode set a cookie: %q", c)
	}
	if n := rows(t, st); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	var anons, sessions int
	var anon, sess string
	err := st.DB().QueryRow(`SELECT count(DISTINCT anon_id), count(DISTINCT session_id), max(anon_id), max(session_id) FROM events`).
		Scan(&anons, &sessions, &anon, &sess)
	if err != nil {
		t.Fatal(err)
	}
	if anons != 1 || sessions != 1 || !strings.HasPrefix(anon, "p_") || sess == "" {
		t.Errorf("anons=%d sessions=%d anon=%q session=%q", anons, sessions, anon, sess)
	}
}

func TestPrivateIgnoresClientIDs(t *testing.T) {
	st, h := setup(t)
	if w := post(h, `{"s":"s1","t":"pageview","m":"p","a":"client-a","ss":"client-s","uid":"u1","u":"https://example.com/"}`); w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	rows(t, st)
	var anon, sess, uid string
	if err := st.DB().QueryRow(`SELECT anon_id, session_id, user_id FROM events`).Scan(&anon, &sess, &uid); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(anon, "p_") || sess == "client-s" || uid != "" {
		t.Errorf("anon=%q session=%q uid=%q", anon, sess, uid)
	}
}

func TestPrivateUsesGivenPrivate(t *testing.T) {
	p := NewPrivate(time.UTC, time.Now)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, WithPrivate(p))
	post(h, privatePV)
	rows(t, st)
	want, _ := p.Identify("s1", "203.0.113.77", iphoneUA)
	var anon string
	if err := st.DB().QueryRow(`SELECT anon_id FROM events`).Scan(&anon); err != nil {
		t.Fatal(err)
	}
	if anon != want {
		t.Errorf("anon = %q, want %q", anon, want)
	}
}

func TestFullModeUnchanged(t *testing.T) {
	st, h := setup(t)
	full := strings.Replace(pageview, `{`, `{"m":"f",`, 1)
	w := post(h, full)
	if w.Code != http.StatusNoContent || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("full: %d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if w := post(h, strings.Replace(full, `"anon-1"`, `""`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("full mode without anon: %d, want 400", w.Code)
	}
	if n := rows(t, st); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestModeRejects(t *testing.T) {
	for name, body := range map[string]string{
		"private identify": `{"s":"s1","t":"identify","m":"p","a":"","uid":"u1"}`,
		"unknown mode":     strings.Replace(pageview, `{`, `{"m":"x",`, 1),
		"private identify in batch": batch(2, func(int) string {
			return `{"s":"s1","t":"identify","m":"p","uid":"u1"}`
		}),
	} {
		t.Run(name, func(t *testing.T) {
			st, h := setup(t)
			if w := post(h, body); w.Code != http.StatusBadRequest {
				t.Errorf("status %d, want 400", w.Code)
			}
			if n := rows(t, st); n != 0 {
				t.Errorf("rows = %d, want 0", n)
			}
		})
	}
}

func TestMixedModeBatchSetsNoCookie(t *testing.T) {
	_, h := setup(t)
	w := post(h, "["+privatePV+","+pageview+"]")
	if w.Code != http.StatusNoContent || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("%d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
}

// Private (and consent-denied) events keep the country but never region or city.
func TestPrivateKeepsCountryOnly(t *testing.T) {
	st, reg := newRegistry(t, map[string]string{"s1": "example.com"})
	geo, err := enrich.OpenGeo("../enrich/testdata/city-test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = geo.Close() })
	h := New(st, geo, reg)
	hdr := map[string]string{"Origin": "https://example.com", "X-Forwarded-For": "49.36.0.1"}
	postFrom(h, privatePV, hdr)
	postFrom(h, pageview, hdr)
	rows(t, st)
	got := map[string][3]string{}
	r, err := st.DB().Query(`SELECT substr(anon_id, 1, 2), country, region, city FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for r.Next() {
		var k string
		var v [3]string
		if err := r.Scan(&k, &v[0], &v[1], &v[2]); err != nil {
			t.Fatal(err)
		}
		got[k] = v
	}
	if want := [3]string{"IN", "", ""}; got["p_"] != want {
		t.Errorf("private = %q, want %q", got["p_"], want)
	}
	if want := [3]string{"IN", "Maharashtra", "Mumbai"}; got["an"] != want {
		t.Errorf("full = %q, want %q", got["an"], want)
	}
}

// Geo comes from the real client: a forged X-Forwarded-For from a public peer
// is ignored, while the same header from a local proxy is used.
func TestGeoIgnoresSpoofedXFF(t *testing.T) {
	st, reg := newRegistry(t, map[string]string{"s1": "example.com"})
	geo, err := enrich.OpenGeo("../enrich/testdata/city-test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = geo.Close() })
	h := New(st, geo, reg)
	postFrom(h, pageview, map[string]string{"Origin": "https://example.com", "RemoteAddr": "198.51.100.7:5000", "X-Forwarded-For": "49.36.0.1"})
	postFrom(h, pageview, map[string]string{"Origin": "https://example.com", "X-Forwarded-For": "49.36.0.1"})
	rows(t, st)
	r, err := st.DB().Query(`SELECT country FROM events ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var got []string
	for r.Next() {
		var c string
		if err := r.Scan(&c); err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	if len(got) != 2 || got[0] != "" || got[1] != "IN" {
		t.Errorf("countries = %q, want [\"\" \"IN\"] (spoofed, then via proxy)", got)
	}
}

func TestQueueFull503(t *testing.T) {
	st, h := setup(t)
	for range 10000 {
		st.Enqueue(store.Event{SiteID: "s1", Type: "pageview", AnonID: "a", SessionID: "s", Path: "/"})
	}
	w := post(h, pageview)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Error("missing Retry-After")
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("ACAO %q, want the request origin", got)
	}
	if n := rows(t, st); n != 10000 {
		t.Fatalf("rows=%d, want 10000", n)
	}
}

func TestBatchWrongTypeElement(t *testing.T) {
	st, h := setup(t)
	bad := `{"s":"s1","t":"pageview","a":"a","uid":123,"u":"https://example.com/"}`
	w := post(h, "["+pageview+","+bad+","+pageview+"]")
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204", w.Code)
	}
	if got := w.Header().Get("X-Trail-Accepted"); got != "2" {
		t.Errorf("accepted %q, want 2", got)
	}
	if got := w.Header().Get("X-Trail-Rejected"); got != "1" {
		t.Errorf("rejected %q, want 1", got)
	}
	if n := rows(t, st); n != 2 {
		t.Fatalf("rows=%d, want 2", n)
	}
}

func TestBatchAllWrongType400(t *testing.T) {
	_, h := setup(t)
	bad := `{"s":"s1","t":"pageview","a":"a","e":"x","u":"https://example.com/"}`
	if w := post(h, "["+bad+","+bad+"]"); w.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", w.Code)
	}
}

// An in-flight response must not restore an id after reset() or consent(false).
func TestNoCookieAfterReset(t *testing.T) {
	_, h := setup(t)
	w := post(h, strings.Replace(pageview, `"anon-1"`, `"anon-old"`, 1))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	if c := w.Header().Get("Set-Cookie"); c != "" {
		t.Errorf("Set-Cookie = %q, want none", c)
	}
}

func withNow(f func() time.Time) Option { return func(h *handler) { h.now = f } }

func TestEventAgeBackdates(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	const week = 604800000
	cases := []struct {
		name, c  string
		wantCode int
		wantTS   int64
	}{
		{"absent", ``, 204, now.UnixMilli()},
		{"age", `,"c":5000`, 204, now.UnixMilli() - 5000},
		{"negative", `,"c":-50`, 204, now.UnixMilli()},
		{"null", `,"c":null`, 204, now.UnixMilli()},
		{"string", `,"c":"x"`, 400, 0},
		{"seven days", `,"c":604800000`, 204, now.UnixMilli() - week},
		{"too old", `,"c":604800001`, 400, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, h := newHandler(t, map[string]string{"s1": "example.com"}, withNow(func() time.Time { return now }))
			body := `{"s":"s1","t":"pageview","a":"anon-1","ss":"sess-1","u":"https://example.com/"` + tc.c + `}`
			if w := post(h, body); w.Code != tc.wantCode {
				t.Fatalf("code %d, want %d", w.Code, tc.wantCode)
			}
			if tc.wantCode != 204 {
				return
			}
			if err := st.Flush(); err != nil {
				t.Fatal(err)
			}
			var ts int64
			if err := st.DB().QueryRow("SELECT ts FROM events").Scan(&ts); err != nil {
				t.Fatal(err)
			}
			if ts != tc.wantTS {
				t.Errorf("ts %d, want %d", ts, tc.wantTS)
			}
		})
	}
}

// The tracker sends a failed event again, and it cannot tell a refused event from one whose answer got lost. An event
// that was stored counts once, however often it comes; two equal ones of one request are two (U7).
func TestResentEventCountsOnce(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, withNow(func() time.Time { return now }))
	send := func(rc, age int) {
		t.Helper()
		var evs []string
		for _, e := range []string{`"t":"pageview"`, `"t":"event","n":"Purchase","d":{"amount":19}`, `"t":"event","n":"Add"`, `"t":"event","n":"Add"`} {
			evs = append(evs, fmt.Sprintf(`{"s":"s1","a":"anon-1","ss":"sess-1","u":"https://example.com/shop",%s,"rc":%d,"c":%d}`, e, rc, age))
		}
		if w := post(h, "["+strings.Join(evs, ",")+"]"); w.Code != http.StatusNoContent {
			t.Fatalf("status %d", w.Code)
		}
	}
	stored := func(want string) {
		t.Helper()
		if err := st.Flush(); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := st.DB().QueryRow(`SELECT group_concat(n, ' ') FROM (SELECT type||name||':'||count(*) AS n FROM events GROUP BY type, name ORDER BY type DESC, name)`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("stored %q, want %q", got, want)
		}
	}
	send(1, 500) // stored, but the answer does not reach the page
	stored("pageview:1 eventAdd:2 eventPurchase:1")
	now = now.Add(3 * time.Second)
	send(2, 2700) // again, 800 ms faster, and the answer is lost once more
	send(3, 3500) // written together with the second
	now = now.Add(time.Second)
	for range 3 { // a busy visit
		busy := strings.Repeat(`{"s":"s1","a":"anon-1","ss":"sess-1","u":"https://example.com/shop","t":"event","n":"Busy","c":28500},`, maxBatch)
		post(h, "["+strings.TrimSuffix(busy, ",")+"]")
	}
	now = now.Add(29 * time.Second)
	send(1, 500) // the first send took half a minute less than this one
	stored("pageview:1 eventAdd:2 eventBusy:150 eventPurchase:1")
	now = now.Add(2 * time.Minute)
	send(1, 1000) // two minutes later the visitor does the same again
	stored("pageview:2 eventAdd:4 eventBusy:150 eventPurchase:2")
}

// Every event has an id of its own, the same in all its copies, which come in any order (U7): Chromium sends a POST
// again by itself when the connection breaks, and the batch of a page that was left can arrive after the copy that the
// next page sends. Two events that only look the same are two.
func TestCopyCountsOnce(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	st, h := newHandler(t, map[string]string{"s1": "example.com"}, withNow(func() time.Time { return now }))
	send := func(what, i string, rc, age int) {
		t.Helper()
		if w := post(h, fmt.Sprintf(`[{"s":"s1","a":"anon-1","ss":"sess-1","u":"https://example.com/shop",%s,"i":%q,"rc":%d,"c":%d}]`, what, i, rc, age)); w.Code != http.StatusNoContent {
			t.Fatalf("status %d", w.Code)
		}
	}
	const view, buy = `"t":"pageview"`, `"t":"event","n":"Purchase","d":{"amount":19}`
	now = now.Add(5 * time.Minute)
	send(view, "19b4f0c2a10-1234567891", 0, 0)
	send(view, "19b4f0c2a10-1234567891", 0, 0) // Chromium's copy
	send(view, "19b4f0c2a10-1234567892", 0, 0) // loaded again
	send(buy, "19b4f0c2a10-2234567891", 1, 900)
	now = now.Add(7 * time.Second)
	send(buy, "19b4f0c2a10-2234567891", 0, 100) // the first send, held up on its way
	send(buy, "19b4f0c2a10-2234567892", 1, 900) // the visitor buys the same again, and only the second try arrives
	now = now.Add(8 * 24 * time.Hour)
	send(buy, "19b4f0c2a10-2234567892", 1, maxAge+1) // the copy in the browser of a visitor who is back after a week: no error
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var views, buys int
	if err := st.DB().QueryRow(`SELECT sum(type='pageview'), sum(name='Purchase') FROM events`).Scan(&views, &buys); err != nil {
		t.Fatal(err)
	}
	if views != 2 || buys != 2 {
		t.Errorf("%d pageviews and %d purchases, want 2 and 2", views, buys)
	}
}

// #431: a client sends the route as its router has it, percent-encoded; the path beside it is decoded.
func TestIngestDecodesRoute(t *testing.T) {
	st, h := setup(t)
	const ev = `[{"s":"s1","t":"pageview","a":"a","ss":"x","u":"https://example.com/caf%%C3%%A9/x","rt":%q}]`
	for _, rt := range []string{"/caf%C3%A9/[slug]", "/100%/[slug]"} {
		if rec := post(h, fmt.Sprintf(ev, rt)); rec.Code != 204 {
			t.Fatalf("%s: %d", rt, rec.Code)
		}
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	var path, routes string
	if err := st.DB().QueryRow(`SELECT max(path), group_concat(route, ' ') FROM (SELECT path, route FROM events ORDER BY id)`).Scan(&path, &routes); err != nil {
		t.Fatal(err)
	}
	if path != "/café/x" || routes != "/café/[slug] /100%/[slug]" {
		t.Errorf("path %q, routes %q", path, routes)
	}
}
