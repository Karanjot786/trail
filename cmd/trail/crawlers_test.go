package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"trail/internal/agents"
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
		// The second run finds nothing new. Without a reason it looks as if the log had no crawlers in it.
		if said := strings.Contains(out.String(), "skipped 2 AI crawler requests that are not newer than 2026-11-20T04:02:00Z"); said != (i == 1) {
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
	// --since auto, the default, asks the remote what it has.
	for i, want := range []string{"kept 0", "kept 1"} {
		out.Reset()
		log := accessLog
		if i == 1 {
			log += `1.1.1.1 - - [20/Nov/2026:04:03:00 +0000] "GET /new HTTP/1.1" 200 1 "-" "GPTBot/1.2"` + "\n"
		}
		if err := runCrawlers([]string{"import", "--site", "s", "--url", srv.URL, "--token", tok.Token, "-"}, strings.NewReader(log), &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("auto import %d: %s", i+1, out.String())
		}
	}
}

// The commands the dashboard and the docs give people run as they are written.
func TestDocumentedImportCommandsWork(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	tok := newToken(t, owner(t, h), "edge", "crawl", "s")
	srv := httptest.NewServer(h)
	defer srv.Close()
	dir := t.TempDir()
	n := 0
	for _, src := range []string{"../../web/src/screens/crawlers/Setup.tsx", "../../site/docs/add/ai-crawlers.md"} {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		cmds := regexp.MustCompile(`trail crawlers import (--site [^`+"`"+`\n]+)`).FindAllStringSubmatch(string(b), -1)
		if len(cmds) < 2 {
			t.Fatalf("%s: %d import commands", src, len(cmds))
		}
		for _, c := range cmds {
			if !strings.Contains(c[1], "--url") || strings.Contains(c[1], "...") {
				continue
			}
			n++
			ts := time.Now().Add(time.Duration(n-100) * time.Second)
			log := fmt.Sprintf(`1.1.1.1 - - [%s] "GET /c%d HTTP/1.1" 200 1 "-" "GPTBot"`+"\n", ts.Format("02/Jan/2006:15:04:05 -0700"), n)
			if strings.Contains(c[1], "caddy") {
				log = fmt.Sprintf(`{"ts":%d,"request":{"method":"GET","uri":"/c%d","headers":{"User-Agent":["GPTBot"]}},"status":200}`+"\n", ts.Unix(), n)
			}
			file := filepath.Join(dir, "access.log")
			if err := os.WriteFile(file, []byte(log), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := strings.NewReplacer("${site}", "s", "mysite", "s", "${origin}", srv.URL, "https://trail.example.com", srv.URL,
				"TOKEN", tok.Token, "<token>", tok.Token, "access.log", file).Replace(c[1])
			if err := runCrawlers(append([]string{"import"}, strings.Fields(cmd)...), strings.NewReader(log), io.Discard); err != nil {
				t.Errorf("%s: %q: %v", src, c[1], err)
			}
			if got := storedCrawls(t, st); got != n {
				t.Errorf("%s: %q: %d requests stored, want %d", src, c[1], got, n)
			}
		}
	}
	if n < 3 {
		t.Errorf("%d remote commands found, want the dashboard's two and the docs' one", n)
	}
}

// bigLog has n GPTBot lines, one a second.
func bigLog(n int) string {
	var b strings.Builder
	start := time.Date(2026, 11, 20, 4, 0, 0, 0, time.UTC)
	for i := range n {
		fmt.Fprintf(&b, `1.1.1.1 - - [%s] "GET /p%d HTTP/1.1" 200 1 "-" "GPTBot"`+"\n", start.Add(time.Duration(i)*time.Second).Format("02/Jan/2006:15:04:05 -0700"), i%10)
	}
	return b.String()
}

func fastRetries(t *testing.T) {
	w, g := shipRetryWait, shipGiveUp
	shipRetryWait, shipGiveUp = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { shipRetryWait, shipGiveUp = w, g })
}

// A remote import that is interrupted counts every request once, whether Trail answers again a moment later or the
// same command is run again. It counts none twice when the batch was stored and only the answer was lost.
func TestRemoteImportCountsOnce(t *testing.T) {
	fastRetries(t)
	const total = 12_000 // three batches
	log := bigLog(total)
	for name, c := range map[string]struct {
		since     []string
		storeIt   bool // the failing batch is stored before the error
		failPosts int  // how many posts fail, from the second batch on
		reruns    int
	}{
		"a short failure":                 {[]string{"--since", "2026-11-01T00:00:00Z"}, false, 2, 0},
		"an answer lost":                  {[]string{"--since", "2026-11-01T00:00:00Z"}, true, 1, 0},
		"run again, --since given":        {[]string{"--since", "2026-11-01T00:00:00Z"}, false, 1 << 30, 1},
		"run again, answer lost":          {[]string{"--since", "2026-11-01T00:00:00Z"}, true, 1 << 30, 1},
		"run again, --since auto":         {nil, false, 1 << 30, 1},
		"run again after it had finished": {[]string{"--since", "2026-11-01T00:00:00Z"}, false, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			h, st := testRoutesWith(t, nil, nil)
			tok := newToken(t, owner(t, h), "edge", "crawl", "s")
			shipGiveUp = 30 * time.Second // on a slow machine one post takes longer than fastRetries allows for all
			if c.failPosts > 100 {
				shipGiveUp = 200 * time.Millisecond
			}
			posts, failed := 0, 0
			failing := true
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ContentLength > 0 {
					posts++
					if failing && posts > 1 && failed < c.failPosts {
						failed++
						if c.storeIt {
							h.ServeHTTP(httptest.NewRecorder(), r)
						}
						http.Error(w, "bad gateway", http.StatusBadGateway)
						return
					}
				}
				h.ServeHTTP(w, r)
			}))
			defer srv.Close()
			args := append(append([]string{"import", "--site", "s", "--url", srv.URL, "--token", tok.Token}, c.since...), "-")
			var out bytes.Buffer
			err := runCrawlers(args, strings.NewReader(log), &out)
			if gaveUp := c.failPosts > 100; (err != nil) != gaveUp {
				t.Fatalf("first run: %v; %s", err, out.String())
			}
			if err != nil && !strings.Contains(err.Error(), "run the same command again") {
				t.Errorf("the error does not say how to go on: %v", err)
			}
			failing = false
			for range c.reruns {
				if err := runCrawlers(args, strings.NewReader(log), &out); err != nil {
					t.Fatal(err)
				}
			}
			if n := storedCrawls(t, st); n != total {
				t.Errorf("%d requests stored, want %d; %s", n, total, out.String())
			}
			if name == "run again after it had finished" && !strings.Contains(out.String(), "12000 of them were already stored") {
				t.Errorf("out %s", out.String())
			}
		})
	}
}

// A log piped in counts every request once too, although a live flush can cut it anywhere, at another place in each
// run, and although the log may have grown before the command is run again.
func TestRemotePipeImportCountsOnce(t *testing.T) {
	fastRetries(t)
	const total = 12_000
	log := bigLog(total)
	line := len(log) / total
	for name, c := range map[string]struct {
		first, again []int // the lines after which the pipe pauses, so that a flush cuts there
		storeIt      bool  // the failing request is stored before the error
		grown        int   // lines added before the second run
	}{
		"cut in the first run":       {first: []int{1000, 5010, 7000}},
		"cut in the second run":      {again: []int{1000, 5010, 7000}},
		"cut at different places":    {first: []int{1000, 5010, 7000}, again: []int{4, 2000, 5004, 9000}},
		"answer lost, cut elsewhere": {first: []int{1000, 5010, 7000}, again: []int{900, 6000}, storeIt: true},
		"answer lost, longer log":    {first: []int{11_000}, storeIt: true, grown: 500},
	} {
		t.Run(name, func(t *testing.T) {
			h, st := testRoutesWith(t, nil, nil)
			tok := newToken(t, owner(t, h), "edge", "crawl", "s")
			var failing atomic.Bool
			var stored atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ContentLength > 0 && failing.Load() {
					if c.storeIt {
						h.ServeHTTP(httptest.NewRecorder(), r)
					}
					http.Error(w, "bad gateway", http.StatusBadGateway)
					return
				}
				h.ServeHTTP(w, r)
				if r.ContentLength > 0 {
					stored.Add(1)
				}
			}))
			defer srv.Close()
			run := func(log string, cuts []int, failAtEnd bool) error {
				failing.Store(false)
				w, done, _ := importLive(t, 10*time.Millisecond, "--since", "2026-11-01T00:00:00Z", "--url", srv.URL, "--token", tok.Token)
				at := 0
				for _, cut := range cuts {
					before := stored.Load()
					_, _ = io.WriteString(w, log[at:cut*line])
					at = cut * line
					eventually(t, "the lines before the pause are sent", func() bool { return stored.Load() > before })
					time.Sleep(30 * time.Millisecond) // the reader is idle
				}
				failing.Store(failAtEnd)
				go func() { // an import that has failed reads no more
					_, _ = io.WriteString(w, log[at:])
					_ = w.Close()
				}()
				select {
				case err := <-done:
					return err
				case <-time.After(20 * time.Second):
					t.Fatal("the import did not end")
					return nil
				}
			}
			if err := run(log, c.first, true); err == nil {
				t.Fatal("the first run did not fail")
			}
			if err := run(bigLog(total+c.grown), c.again, false); err != nil {
				t.Fatal(err)
			}
			if n := storedCrawls(t, st); n != total+c.grown {
				t.Errorf("%d requests stored, want %d", n, total+c.grown)
			}
		})
	}
}

// --since auto cannot tell which requests of the newest stored second are missing, so the error names the start
// with which nothing is lost.
func TestRemoteAutoImportNamesWhereToGoOn(t *testing.T) {
	fastRetries(t)
	h, st := testRoutesWith(t, nil, nil)
	tok := newToken(t, owner(t, h), "edge", "crawl", "s")
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > 0 {
			if posts++; posts > 1 {
				http.Error(w, "bad gateway", http.StatusBadGateway)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var log strings.Builder
	const total = 6000
	for i := range total { // 7 a second, so the first 5,000 end in the middle of one
		ts := time.Date(2026, 11, 20, 4, 0, i/7, 0, time.UTC)
		fmt.Fprintf(&log, `1.1.1.1 - - [%s] "GET /p HTTP/1.1" 200 1 "-" "GPTBot"`+"\n", ts.Format("02/Jan/2006:15:04:05 -0700"))
	}
	args := []string{"import", "--site", "s", "--url", srv.URL, "--token", tok.Token, "-"}
	err := runCrawlers(args, strings.NewReader(log.String()), io.Discard)
	if err == nil {
		t.Fatal("no error")
	}
	m := regexp.MustCompile(`with (--since) (\S+) to go on`).FindStringSubmatch(err.Error())
	if m == nil {
		t.Fatalf("no start to go on from: %v", err)
	}
	posts = -100
	if err := runCrawlers(append([]string{"import", m[1], m[2]}, args[1:]...), strings.NewReader(log.String()), io.Discard); err != nil {
		t.Fatal(err)
	}
	if n := storedCrawls(t, st); n != total {
		t.Errorf("%d requests stored, want %d", n, total)
	}
}

// An import that starts while Trail is down or busy waits for it, also with --since auto, which first asks the remote
// for its newest record. A refusal ends it at once.
func TestRemoteAutoImportWaitsForTrail(t *testing.T) {
	fastRetries(t)
	h, st := testRoutesWith(t, nil, nil)
	tok := newToken(t, owner(t, h), "edge", "crawl", "s")
	var asked, failFirst int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("newest") == "1" {
			if asked++; asked <= failFirst {
				http.Error(w, "starting", http.StatusBadGateway)
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	run := func(token string) (string, error) {
		asked = 0
		var out bytes.Buffer
		err := runCrawlers([]string{"import", "--site", "s", "--url", srv.URL, "--token", token, "-"}, strings.NewReader(accessLog), &out)
		return out.String(), err
	}
	failFirst = 1 << 30
	if _, err := run(tok.Token); err == nil || !strings.Contains(err.Error(), "502") || asked < 2 {
		t.Errorf("Trail stays down: %v after %d questions", err, asked)
	}
	shipGiveUp = 30 * time.Second
	failFirst = 0
	if _, err := run("wrong"); err == nil || asked != 1 {
		t.Errorf("a wrong token: %v after %d questions", err, asked)
	}
	failFirst = 2
	out, err := run(tok.Token)
	if err != nil || asked != 3 || !strings.Contains(out, "trying again") {
		t.Errorf("Trail comes back: %v after %d questions; %s", err, asked, out)
	}
	if n := storedCrawls(t, st); n != 2 {
		t.Errorf("%d requests stored, want 2", n)
	}
}

// A database another process holds for longer than the busy timeout does not end a local import.
func TestLocalImportWaitsForTheDatabase(t *testing.T) {
	oldWait := localRetryWait
	localRetryWait = time.Millisecond
	t.Cleanup(func() { localRetryWait = oldWait })
	db := filepath.Join(t.TempDir(), "b.db")
	_, st := testRoutesAt(t, db)
	t.Setenv("TRAIL_DB", db)
	w, done, out := importLive(t, 20*time.Millisecond, "--since", "2026-11-01T00:00:00Z")
	_, _ = io.WriteString(w, accessLog)
	eventually(t, "the first lines are stored", func() bool { return storedCrawls(t, st) == 2 })
	c, err := st.DB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.ExecContext(t.Context(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, accessLog)
	time.Sleep(6 * time.Second) // the busy timeout is 5 s
	if _, err := c.ExecContext(t.Context(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the lines are stored after the lock", func() bool { return storedCrawls(t, st) == 4 })
	_ = w.Close()
	waitImport(t, done)
	if !strings.Contains(out.String(), "trying again") {
		t.Errorf("out %q", out)
	}
}

// An import of a file that a signal ends before the end of the file is not a success: a script may delete the log.
func TestInterruptedFileImportFails(t *testing.T) {
	db := filepath.Join(t.TempDir(), "i.db")
	_, st := testRoutesAt(t, db)
	t.Setenv("TRAIL_DB", db)
	fifo := filepath.Join(t.TempDir(), "access.log") // a named file whose end never comes
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- runCrawlers([]string{"import", "--site", "s", fifo}, nil, &out) }()
	w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// After the log, more ordinary visits than a pipe holds: the write returns only once the import reads, so the
	// interrupt cannot come before the import has opened its database, which takes longer than any fixed wait
	// on a busy machine (the test then found 0 requests stored).
	visit := strings.Split(accessLog, "\n")[1] + "\n"
	_, _ = io.WriteString(w, accessLog+strings.Repeat(visit, 4000))
	time.Sleep(100 * time.Millisecond)
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "before the end of") {
			t.Errorf("err %v; out %q", err, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the import did not stop")
	}
	if n := storedCrawls(t, st); n != 2 || !strings.Contains(out.String(), "kept 2") {
		t.Errorf("%d requests stored, want 2; out %q", n, out.String())
	}
}

// Trail 0.2.0 cannot say what it has stored, nor spot a batch it was sent twice.
func TestRemoteImportToAnOlderTrail(t *testing.T) {
	fastRetries(t)
	posts := 0
	answer := func(int) int { return http.StatusAccepted }
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			posts++
			w.WriteHeader(answer(posts))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"accepted":0,"kept":0}`)
	}))
	defer old.Close()
	run := func(args ...string) error {
		posts = 0
		return runCrawlers(append(append([]string{"import", "--site", "s", "--url", old.URL, "--token", "t"}, args...), "-"), strings.NewReader(accessLog), io.Discard)
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "--since") || posts != 0 {
		t.Errorf("--since auto: %v after %d posts", err, posts)
	}
	day := []string{"--since", "2026-11-01T00:00:00Z"}
	if err := run(day...); err != nil || posts != 1 {
		t.Errorf("plain: %v, %d posts", err, posts)
	}
	// A 429 was not stored, so it is sent again. After a 502 nobody knows.
	answer = func(n int) int {
		return map[bool]int{true: http.StatusTooManyRequests, false: http.StatusAccepted}[n < 3]
	}
	if err := run(day...); err != nil || posts != 3 {
		t.Errorf("429: %v, %d posts", err, posts)
	}
	answer = func(int) int { return http.StatusBadGateway }
	if err := run(day...); err == nil || posts != 1 {
		t.Errorf("502: %v, %d posts", err, posts)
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

// A request with an impossible time is left out, and the last line does not count it as kept (#r2-25).
func TestImportDoesNotCountWhatIsLeftOut(t *testing.T) {
	log := accessLog + `1.1.1.1 - - [20/Nov/2090:04:00:00 +0000] "GET /d HTTP/1.1" 200 1 "-" "GPTBot/1.2"` + "\n"
	h := testRoutes(t)
	tok := newToken(t, owner(t, h), "edge", "crawl", "s")
	srv := httptest.NewServer(h)
	defer srv.Close()
	for name, args := range map[string][]string{"local": nil, "remote": {"--url", srv.URL, "--token", tok.Token}} {
		out, err := importFile(t, []byte(log), args...)
		if err != nil || !strings.Contains(out, "read 4 lines, kept 2 ") || !strings.Contains(out, "1 AI crawler request was left out") {
			t.Errorf("%s: %q %v", name, out, err)
		}
	}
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

// A local import compares no address with the operators' lists, so the dashboard gets no share, not 0%.
func TestLocalImportHasNoVerifiedShare(t *testing.T) {
	db := filepath.Join(t.TempDir(), "v.db")
	h, _ := testRoutesAt(t, db)
	t.Setenv("TRAIL_DB", db)
	log := fmt.Sprintf(`192.0.2.1 - - [%s] "GET /a HTTP/1.1" 200 1 "-" "GPTBot"`+"\n", time.Now().Add(-time.Minute).Format("02/Jan/2006:15:04:05 -0700"))
	if err := runCrawlers([]string{"import", "--site", "s", "-"}, strings.NewReader(log), io.Discard); err != nil {
		t.Fatal(err)
	}
	body := owner(t, h)("GET", "/api/ai-visibility?site=s&range=7d", "").Body.String()
	if !strings.Contains(body, `"verifiedShare":null`) || !strings.Contains(body, `"value":1`) {
		t.Errorf("%s", body)
	}
}

// flakyAgent recognises the agent on every request but the first and the last, as the relay does when a beacon
// comes before the signed page and another after the entry has run out.
type flakyAgent struct {
	noDirectory
	n atomic.Int64
}

func (f *flakyAgent) Classify(agents.Input) agents.Result {
	if n := f.n.Add(1); n == 1 || n == 4 {
		return agents.Result{}
	}
	return agents.Result{ID: "chatgpt-agent", Via: agents.ViaRelay}
}

type noDirectory struct{}

func (noDirectory) Status() []agents.ListStatus                      { return nil }
func (noDirectory) VerifyCrawler(string, string) (verified, ok bool) { return false, false }
func (noDirectory) RelaySigned(string, string, string, agents.Signed, func(string) bool) agents.Result {
	return agents.Result{}
}

// A session is counted as an agent or as a visitor, not as both.
func TestAgentSessionIsNoVisitor(t *testing.T) {
	h, st := testRoutesWith(t, nil, &flakyAgent{})
	as := owner(t, h)
	visitors := func() string {
		t.Helper()
		var res struct {
			Visitors      int `json:"visitors"`
			AgentSessions int `json:"agentSessions"`
		}
		w := as("GET", "/api/stats?site=s&range=7d&env=all", "")
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%d visitors, %d agent sessions", res.Visitors, res.AgentSessions)
	}
	before := visitors() // the fixture's one visitor
	for i := range 4 {
		r := httptest.NewRequest(http.MethodPost, "/_t/e", strings.NewReader(
			fmt.Sprintf(`{"s":"s","t":"pageview","a":"agent1","ss":"sess1","u":"https://example.com/p%d"}`, i)))
		r.Header.Set("Origin", "https://example.com")
		r.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if err := st.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if after := visitors(); before != "1 visitors, 0 agent sessions" || after != "1 visitors, 1 agent sessions" {
		t.Errorf("before: %s; after: %s", before, after)
	}
}
