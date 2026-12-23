package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"trail/internal/sites"
	"trail/internal/store"
)

const accessLog = `1.1.1.1 - - [20/Nov/2026:04:00:00 +0000] "GET /a HTTP/1.1" 200 1 "-" "GPTBot/1.2"
1.1.1.1 - - [20/Nov/2026:04:01:00 +0000] "GET /b HTTP/1.1" 200 1 "-" "Mozilla/5.0 Chrome/131"
1.1.1.1 - - [20/Nov/2026:04:02:00 +0000] "GET /c?x=1 HTTP/1.1" 404 1 "-" "ClaudeBot/1.0"
`

func TestCrawlersImportLocal(t *testing.T) {
	db := filepath.Join(t.TempDir(), "c.db")
	t.Setenv("TRAIL_DB", db)
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := sites.Open(st.DB())
	if _, err := reg.Add(sites.Site{ID: "s", Domain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	logFile := filepath.Join(t.TempDir(), "access.log")
	if err := os.WriteFile(logFile, []byte(accessLog), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"kept 2", "kept 0"} {
		var out bytes.Buffer
		if err := runCrawlers([]string{"import", "--site", "s", logFile}, nil, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("run %d: %s", i, out.String())
		}
	}
	if err := runCrawlers([]string{"import", "--site", "nope", logFile}, nil, &bytes.Buffer{}); err == nil {
		t.Error("unknown site accepted")
	}
}

func TestCrawlersImportRemote(t *testing.T) {
	h := testRoutes(t)
	as := owner(t, h)
	tok := newToken(t, as, "edge", "crawl", "s")
	srv := httptest.NewServer(h)
	defer srv.Close()
	var out bytes.Buffer
	args := []string{"import", "--site", "s", "--since", "2026-11-01T00:00:00Z", "--url", srv.URL, "--token", tok.Token, "-"}
	if err := runCrawlers(args, strings.NewReader(accessLog), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "kept 2") {
		t.Fatalf("out %s", out.String())
	}
	args[len(args)-2] = tok.Token + "x"
	if err := runCrawlers(args, strings.NewReader(accessLog), &out); err == nil || strings.Contains(err.Error(), tok.Token) {
		t.Fatalf("bad token: %v", err)
	}
	if err := runCrawlers([]string{"import", "--site", "s", "--url", srv.URL, "--token", "x", "-"}, strings.NewReader(""), &out); err == nil {
		t.Error("remote with --since auto accepted")
	}
}

func TestCLIFallsBackWithoutIP(t *testing.T) {
	var posts []string
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		posts = append(posts, string(b))
		if strings.Contains(string(b), `"ip"`) { // an older Trail: DisallowUnknownFields
			http.Error(w, "line 1: want {ts, ua, path, status}", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"accepted":2,"kept":2}`))
	}))
	defer old.Close()
	var out bytes.Buffer
	args := []string{"import", "--site", "s", "--since", "2026-11-01T00:00:00Z", "--url", old.URL, "--token", "t", "-"}
	// The rejected batch is resent once without ip, with one warning.
	if err := runCrawlers(args, strings.NewReader(accessLog+accessLog), &out); err != nil {
		t.Fatal(err)
	}
	if len(posts) != 2 || !strings.Contains(posts[0], `"ip":"1.1.1.1"`) || strings.Contains(posts[1], `"ip"`) {
		t.Fatalf("posts %q", posts)
	}
	if c := strings.Count(out.String(), "the remote Trail is older"); c != 1 {
		t.Errorf("warning printed %d times: %s", c, out.String())
	}
	if !strings.Contains(out.String(), "kept 4") {
		t.Errorf("out %s", out.String())
	}
}

// A busy crawl reaches Trail as one small report per request, many at a time: every one is stored.
func TestCrawlBurstIsStored(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	as := owner(t, h)
	tok := newToken(t, as, "edge", "crawl", "s")
	srv := httptest.NewServer(h)
	defer srv.Close()
	const total, workers = 2000, 25
	start := time.Now()
	jobs := make(chan int)
	var wg sync.WaitGroup
	var bad atomic.Int64
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				line := fmt.Sprintf(`{"ts":%d,"ua":"GPTBot/1.2","path":"/p%d","status":0,"ip":"192.0.2.1"}`+"\n", start.UnixMilli(), i%50)
				req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/crawls?site=s", strings.NewReader(line))
				req.Header.Set("Authorization", "Bearer "+tok.Token)
				req.Header.Set("Content-Type", "application/x-ndjson")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					bad.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusAccepted {
					bad.Add(1)
				}
			}
		}()
	}
	for i := range total {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	t.Logf("%d reports in %v", total, time.Since(start))
	if n := storedCrawls(t, st); bad.Load() != 0 || n != total {
		t.Fatalf("%d of %d reports refused, %d stored", bad.Load(), total, n)
	}
}

// storedCrawls is the number of crawler requests in the database.
func storedCrawls(t *testing.T, st *store.Store) int {
	t.Helper()
	var n int
	if err := st.DB().QueryRow(`SELECT coalesce(sum(n), 0) FROM crawl_hits`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// eventually waits up to 5 s for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

// importLive runs `trail crawlers import ... -` on a pipe that stays open, as `tail -F log | trail` does, flushing
// after every.
func importLive(t *testing.T, every time.Duration, args ...string) (logw *io.PipeWriter, done chan error, out *bytes.Buffer) {
	t.Helper()
	old := crawlFlushEvery
	crawlFlushEvery = every
	t.Cleanup(func() { crawlFlushEvery = old })
	r, w := io.Pipe()
	done, out = make(chan error, 1), &bytes.Buffer{}
	go func() { done <- runCrawlers(append(append([]string{"import", "--site", "s"}, args...), "-"), r, out) }()
	t.Cleanup(func() { _ = w.Close() })
	return w, done, out
}

func waitImport(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the import did not stop")
	}
}

// Lines from a live log are stored within seconds, also while no further line comes, and a stop signal keeps what was
// read. Locally and to a remote Trail.
func TestCrawlersImportLiveLog(t *testing.T) {
	setup := func(t *testing.T, remote bool) (*store.Store, []string) {
		db := filepath.Join(t.TempDir(), "live.db")
		h, st := testRoutesAt(t, db)
		args := []string{"--since", "2026-11-01T00:00:00Z"}
		if !remote {
			t.Setenv("TRAIL_DB", db)
			return st, args
		}
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return st, append(args, "--url", srv.URL, "--token", newToken(t, owner(t, h), "edge", "crawl", "s").Token)
	}
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("quiet log, remote=%v", remote), func(t *testing.T) {
			st, args := setup(t, remote)
			w, done, out := importLive(t, 20*time.Millisecond, args...)
			_, _ = io.WriteString(w, accessLog)
			eventually(t, "the lines are stored while the pipe is open", func() bool { return storedCrawls(t, st) == 2 })
			_ = w.Close()
			waitImport(t, done)
			if !strings.Contains(out.String(), "read 3 lines, kept 2") {
				t.Errorf("out %q", out)
			}
		})
		t.Run(fmt.Sprintf("stop signal, remote=%v", remote), func(t *testing.T) {
			st, args := setup(t, remote)
			w, done, out := importLive(t, time.Hour, args...)
			_, _ = io.WriteString(w, accessLog)
			time.Sleep(50 * time.Millisecond)
			if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			waitImport(t, done)
			if n := storedCrawls(t, st); n != 2 || !strings.Contains(out.String(), "kept 2") {
				t.Errorf("%d requests stored after SIGTERM, want 2; out %q", n, out)
			}
		})
	}
}

const caddyLog = `{"ts":1795149300.1,"request":{"client_ip":"1.1.1.1","method":"GET","uri":"/a","headers":{"User-Agent":["GPTBot/1.2"]}},"status":200}
{"ts":1795149301.1,"request":{"client_ip":"1.1.1.1","method":"GET","uri":"/b","headers":{"User-Agent":["ClaudeBot/1.0"]}},"status":200}
`

// importFile writes log to a file and imports it into a new database.
func importFile(t *testing.T, log []byte, args ...string) (string, error) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "f.db")
	testRoutesAt(t, db)
	t.Setenv("TRAIL_DB", db)
	file := filepath.Join(t.TempDir(), "access.log")
	if err := os.WriteFile(file, log, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runCrawlers(append(append([]string{"import", "--site", "s"}, args...), file), nil, &out)
	return out.String(), err
}

// A log Trail cannot read is an error that says what to do, never "kept 0" and success.
func TestCrawlersImportSaysWhatItCannotRead(t *testing.T) {
	common := `1.1.1.1 - - [20/Nov/2026:04:00:00 +0000] "GET /a HTTP/1.1" 200 1` + "\n"
	for name, c := range map[string]struct {
		log, format, want string
	}{
		"Caddy log without --format":  {caddyLog, "combined", "none of the 2 lines is in the combined format"},
		"nginx log as Caddy":          {accessLog, "caddy", "none of the 3 lines is in the caddy format"},
		"Apache common, no useragent": {common, "combined", "none of the 1 lines"},
	} {
		if out, err := importFile(t, []byte(c.log), "--format", c.format); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, out %q", name, err, out)
		}
	}
	if out, err := importFile(t, []byte(common+accessLog)); err != nil || !strings.Contains(out, "read 4 lines, kept 2") || !strings.Contains(out, "1 line was not in the combined format") {
		t.Errorf("one bad line: %q %v", out, err)
	}
	// No crawlers, or no lines at all, is a valid result.
	person := `1.1.1.1 - - [20/Nov/2026:04:01:00 +0000] "GET /b HTTP/1.1" 200 1 "-" "Mozilla/5.0 Chrome/131"` + "\n\n"
	for _, log := range []string{person, ""} {
		if out, err := importFile(t, []byte(log)); err != nil || !strings.Contains(out, "kept 0") || strings.Contains(out, "format") {
			t.Errorf("%q: %q %v", log, out, err)
		}
	}
}

func TestCrawlersImportReadsGzip(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = io.WriteString(zw, accessLog)
	_ = zw.Close()
	if out, err := importFile(t, gz.Bytes()); err != nil || !strings.Contains(out, "read 3 lines, kept 2") {
		t.Errorf("gzip: %q %v", out, err)
	}
	if _, err := importFile(t, gz.Bytes()[:gz.Len()-12]); err == nil {
		t.Error("a cut-off gzip file was read without an error")
	}
}

// A live pipe never ends, so the wrong format is reported while it runs.
func TestCrawlersImportLiveWrongFormat(t *testing.T) {
	db := filepath.Join(t.TempDir(), "w.db")
	testRoutesAt(t, db)
	t.Setenv("TRAIL_DB", db)
	r, w := io.Pipe()
	defer w.Close()
	old := crawlFlushEvery
	crawlFlushEvery = 20 * time.Millisecond
	defer func() { crawlFlushEvery = old }()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- runCrawlers([]string{"import", "--site", "s", "-"}, r, pw); _ = pw.Close() }()
	_, _ = io.WriteString(w, caddyLog)
	line, _ := bufio.NewReader(pr).ReadString('\n')
	if !strings.Contains(line, "--format caddy") {
		t.Errorf("said %q", line)
	}
	_ = w.Close()
	go func() { _, _ = io.Copy(io.Discard, pr) }()
	if err := <-done; err == nil {
		t.Error("ended without an error")
	}
}
