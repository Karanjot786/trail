package main

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func gzGet(h http.Handler, method, path string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Accept-Encoding", "gzip, br")
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func gunzip(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatalf("%d %v: %v", w.Code, w.Header(), err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A built file has a hash in its name: the browser keeps it, and gets it compressed.
func TestAssetsAreCachedAndCompressed(t *testing.T) {
	js := strings.Repeat("export const a = 1;\n", 500)
	h := spaHandler(fstest.MapFS{
		"index.html":           {Data: []byte("<html>app</html>")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"assets/app-1a2b.js":   {Data: []byte(js)},
		"assets/f-1a2b.woff2":  {Data: []byte("wOF2")},
		"assets/app-1a2b.css":  {Data: []byte("a{}")},
		"assets/odd name-1.js": {Data: []byte("odd")},
	})
	const forever = "public, max-age=31536000, immutable"
	for range 2 { // compressed now, kept from before
		w := gzGet(h, "GET", "/assets/app-1a2b.js")
		if w.Header().Get("Cache-Control") != forever || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || w.Body.Len() > len(js)/10 {
			t.Fatalf("%d %v, %d bytes", w.Code, w.Header(), w.Body.Len())
		}
		if gunzip(t, w) != js {
			t.Fatal("the unpacked file differs")
		}
	}
	for _, c := range []struct{ path, ae, rng, body string }{
		{"/assets/app-1a2b.js", "identity", "", js},
		{"/assets/app-1a2b.js", "gzip;q=0", "", js},
		{"/assets/app-1a2b.js", "gzip", "bytes=0-5", "export"},
		{"/assets/f-1a2b.woff2", "gzip", "", "wOF2"},
	} {
		w := gzGet(h, "GET", c.path, "Accept-Encoding", c.ae, "Range", c.rng)
		if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Cache-Control") != forever || w.Body.String() != c.body {
			t.Errorf("%+v: %d %v %.40q", c, w.Code, w.Header(), w.Body)
		}
	}
	if w := gzGet(h, "GET", "/assets/odd%20name-1.js"); gunzip(t, w) != "odd" {
		t.Error("a name that needs escaping")
	}
	// What keeps its name over a release must not be kept: the page itself, and above all the 404 for a file
	// that the next version may have.
	for path, want := range map[string]int{"/": 200, "/visitors": 200, "/favicon.svg": 200, "/assets/app-old.js": 404} {
		if w := gzGet(h, "GET", path); w.Code != want || strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
}

func TestJSONAnswersAreCompressed(t *testing.T) {
	list := `[` + strings.Repeat(`{"key":"/a","n":1},`, 500) + `{}]`
	mux := http.NewServeMux()
	mux.HandleFunc("/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		for i := 0; i < len(list); i += 700 { // in pieces, as an encoder may
			_, _ = io.WriteString(w, list[i:min(i+700, len(list))])
		}
	})
	mux.HandleFunc("/small", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/none", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, strings.Repeat("x", 5000), 503) })
	mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="a.json"`)
		_, _ = io.WriteString(w, list)
	})
	h := gzipJSON(mux)
	w := gzGet(h, "GET", "/json")
	if w.Code != http.StatusCreated || w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() > len(list)/10 {
		t.Fatalf("%d %v, %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	if gunzip(t, w) != list {
		t.Error("the unpacked answer differs")
	}
	if w := gzGet(h, "GET", "/json", "Accept-Encoding", ""); w.Code != http.StatusCreated || w.Header().Get("Content-Encoding") != "" || w.Body.String() != list {
		t.Errorf("a client without gzip: %d %v", w.Code, w.Header())
	}
	for path, want := range map[string]struct {
		code int
		size int
	}{"/small": {200, 11}, "/none": {204, 0}, "/error": {503, 5001}, "/file": {200, len(list)}} {
		if w := gzGet(h, "GET", path); w.Code != want.code || w.Body.Len() != want.size || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: %d %v, %d bytes", path, w.Code, w.Header(), w.Body.Len())
		}
	}
}

// Over a real connection, where the Go client asks for gzip and unpacks it, reports read as before.
func TestAPIAnswersThroughGzip(t *testing.T) {
	h := testRoutes(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	for _, path := range []string{"/api/v1/stats?site=s&range=30d", "/api/v1/series?site=s&range=30d&metric=visitors"} {
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+testWrite)
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if want := do(h, "GET", path, testWrite, "").Body.String(); err != nil || res.StatusCode != 200 || len(b) != len(want) {
			t.Errorf("%s: %d, %v, %d bytes, want %d", path, res.StatusCode, err, len(b), len(want))
		}
	}
}
