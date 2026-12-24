package main

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"trail/internal/ingest"
)

// gzipMin is the size from which a JSON answer is compressed. A smaller one fits in a packet or two either way.
const gzipMin = 1400

var gzipPool = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed) // a valid level is no error
	return zw
}}

// gzipJSON compresses the JSON answers of h for clients that accept it. Reports are lists with the same keys over and
// over: they shrink to about a tenth, and not every install has a proxy that compresses. Files (exports) pass as they are.
func gzipJSON(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !ingest.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			h.ServeHTTP(w, r)
			return
		}
		g := &gzipWriter{ResponseWriter: w}
		h.ServeHTTP(g, r)
		g.end()
	})
}

// gzipWriter holds back the start of an answer until it is known whether to compress it.
type gzipWriter struct {
	http.ResponseWriter
	code    int
	start   []byte
	decided bool
	zw      *gzip.Writer // nil: not compressed
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.decided || code < http.StatusOK {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	if g.code == 0 {
		g.code = code
	}
	if ct, _, _ := strings.Cut(g.Header().Get("Content-Type"), ";"); ct != "application/json" && ct != "" {
		g.decide(false)
	}
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if !g.decided {
		h := g.Header()
		ct, _, _ := strings.Cut(h.Get("Content-Type"), ";")
		if ct != "application/json" || h.Get("Content-Encoding") != "" || h.Get("Content-Disposition") != "" {
			if err := g.decide(false); err != nil {
				return 0, err
			}
		} else if g.start = append(g.start, p...); len(g.start) < gzipMin {
			return len(p), nil
		} else {
			return len(p), g.decide(true)
		}
	}
	if g.zw != nil {
		return g.zw.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// decide sends the status and what was held back.
func (g *gzipWriter) decide(compress bool) error {
	g.decided = true
	if compress {
		h := g.Header()
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		h.Del("Content-Length")
		g.zw = gzipPool.Get().(*gzip.Writer)
		g.zw.Reset(g.ResponseWriter)
	}
	if g.code != 0 {
		g.ResponseWriter.WriteHeader(g.code)
	}
	var err error
	switch {
	case g.zw != nil:
		_, err = g.zw.Write(g.start)
	case len(g.start) > 0:
		_, err = g.ResponseWriter.Write(g.start)
	}
	g.start = nil
	return err
}

func (g *gzipWriter) end() {
	if !g.decided {
		_ = g.decide(false)
	}
	if g.zw != nil {
		_ = g.zw.Close()
		gzipPool.Put(g.zw)
	}
}

// Unwrap lets http.ResponseController reach the connection's deadlines.
func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// assetHandler serves the dashboard's built files. Their names carry a hash of their content, so a browser may keep them
// for good. Each text file is compressed once, when it is first asked for, and the copy kept: about 1 MB for all of them.
func assetHandler(fsys fs.FS, plain http.Handler) http.Handler {
	var mu sync.Mutex
	packed := map[string][]byte{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		ext := path.Ext(name)
		switch ext {
		case ".js", ".css", ".svg", ".json":
		default: // fonts and pictures are compressed already
			plain.ServeHTTP(w, r)
			return
		}
		h.Set("Vary", "Accept-Encoding")
		if !ingest.AcceptsGzip(r.Header.Get("Accept-Encoding")) || r.Header.Get("Range") != "" {
			plain.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		gz, ok := packed[name]
		if !ok {
			b, err := fs.ReadFile(fsys, name)
			if err != nil {
				mu.Unlock()
				plain.ServeHTTP(w, r)
				return
			}
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			_, _ = zw.Write(b) // a bytes.Buffer takes every write
			_ = zw.Close()
			gz = buf.Bytes()
			packed[name] = gz
		}
		mu.Unlock()
		h.Set("Content-Type", mime.TypeByExtension(ext))
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(gz)))
		_, _ = w.Write(gz) // the server drops the body of a HEAD
	})
}
