package agents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const prefixDoc = `{"prefixes":[{"ipv4Prefix":"192.0.2.0/24"}]}`

// listServer serves body (or the status from code) and counts requests.
func listServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var n atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func testDir(srv *httptest.Server, urls map[string]string, now func() time.Time) *Directory {
	if now == nil {
		now = time.Now
	}
	return NewDirectory(DirOptions{Client: srv.Client(), Now: now, URLs: urls})
}

func statusOf(d *Directory, name string) ListStatus {
	for _, s := range d.Status() {
		if s.Name == name {
			return s
		}
	}
	return ListStatus{}
}

func wantCrawler(t *testing.T, d *Directory, bot, ip string, verified, checked bool) {
	t.Helper()
	if v, c := d.VerifyCrawler(bot, ip); v != verified || c != checked {
		t.Errorf("VerifyCrawler(%s, %s) = %v, %v, want %v, %v", bot, ip, v, c, verified, checked)
	}
}

func TestDirectoryRefreshKeepsLastGood(t *testing.T) {
	var fail atomic.Bool
	srv, _ := listServer(t, func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(prefixDoc))
	})
	clock := time.UnixMilli(1_795_000_000_000)
	d := testDir(srv, map[string]string{"google-agents": srv.URL + "/g.json"}, func() time.Time { return clock })
	ctx := context.Background()
	if err := d.refresh(ctx, d.byName["google-agents"]); err != nil {
		t.Fatal(err)
	}
	if !d.InList("google-agents", "192.0.2.9") {
		t.Fatal("not in list after a good fetch")
	}
	first := statusOf(d, "google-agents")
	if !first.OK || first.FetchedAt != clock.UnixMilli() || first.Entries != 1 || first.Kind != "ip" {
		t.Fatalf("status %+v", first)
	}
	fail.Store(true)
	clock = clock.Add(time.Hour)
	if err := d.refresh(ctx, d.byName["google-agents"]); err == nil {
		t.Fatal("a 500 refreshed")
	}
	if !d.InList("google-agents", "192.0.2.9") {
		t.Error("lost the last good copy")
	}
	if s := statusOf(d, "google-agents"); !s.OK || s.FetchedAt != first.FetchedAt {
		t.Errorf("status after failure %+v", s)
	}
}

func TestDirectoryStartFetches(t *testing.T) {
	srv, n := listServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(prefixDoc)) })
	d := testDir(srv, map[string]string{"google-agents": srv.URL + "/g.json", "openai-gptbot": srv.URL + "/o.json"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for !(statusOf(d, "google-agents").OK && statusOf(d, "openai-gptbot").OK) {
		if time.Now().After(deadline) {
			t.Fatalf("lists not fetched: %+v", d.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n.Load() != 2 {
		t.Errorf("%d requests, want 2", n.Load())
	}
	wantCrawler(t, d, "GPTBot", "192.0.2.1", true, true)
	wantCrawler(t, d, "GPTBot", "10.0.0.1", false, true)
	wantCrawler(t, d, "ClaudeBot", "192.0.2.1", false, false) // no list of Anthropic's here
	wantCrawler(t, d, "GPTBot", "not an ip", false, false)
	if d.InList("nope", "192.0.2.1") {
		t.Error("bad input matched")
	}
}

func TestDirectoryDisabledNeverFetches(t *testing.T) {
	srv, n := listServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(prefixDoc)) })
	d := NewDirectory(DirOptions{Client: srv.Client(), Disabled: true, URLs: map[string]string{"google-agents": srv.URL, "openai-keys": srv.URL}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Start(ctx)
	d.Key("https://chatgpt.com", "k")
	time.Sleep(50 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatalf("%d requests while disabled", n.Load())
	}
	st := d.Status()
	if len(st) == 0 {
		t.Fatal("no status rows")
	}
	for _, s := range st {
		if s.OK {
			t.Errorf("%s OK while disabled", s.Name)
		}
	}
	// The default directory reports every §0.11 list.
	if got := len(NewDirectory(DirOptions{Disabled: true}).Status()); got != 10 {
		t.Errorf("default lists: %d, want 10", got)
	}
}

func TestClassifyNeverBlocksOnFetch(t *testing.T) {
	release := make(chan struct{})
	srv, _ := listServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	})
	defer close(release)
	d := testDir(srv, map[string]string{"google-agents": srv.URL, "anthropic-sail": srv.URL + "/sail"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d.Start(ctx)
	time.Sleep(20 * time.Millisecond) // the fetches are in flight
	start := time.Now()
	in := d.InList("google-agents", "192.0.2.1")
	r := d.Classify(Input{Site: "s", UA: claudeAgentUA, IP: "192.0.2.1"})
	// The stalled fetch hangs for 30s, so a blocking lookup would take seconds. 500ms leaves room for a busy CI runner
	// (5ms flaked at 5.17ms) while still failing loudly on any real block.
	if el := time.Since(start); in || el > 500*time.Millisecond {
		t.Fatalf("InList = %v after %v", in, el)
	}
	if r != (Result{ID: "claude-agent", Via: ViaUA}) {
		t.Errorf("Classify = %+v", r)
	}
}

func TestDirectoryRejectsBigBody(t *testing.T) {
	big := strings.Repeat(" ", 3<<20) + prefixDoc
	srv, _ := listServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(big)) })
	d := testDir(srv, map[string]string{"google-agents": srv.URL}, nil)
	if err := d.refresh(context.Background(), d.byName["google-agents"]); err == nil {
		t.Fatal("a 3 MiB body was accepted")
	}
	if statusOf(d, "google-agents").OK {
		t.Error("status OK")
	}
}

func TestDirectoryHTTPSOnly(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(prefixDoc)) }))
	defer plain.Close()
	d := NewDirectory(DirOptions{URLs: map[string]string{"google-agents": plain.URL}})
	if err := d.refresh(context.Background(), d.byName["google-agents"]); err == nil {
		t.Fatal("http:// fetched")
	}
}

func TestDirectoryRedirects(t *testing.T) {
	var srv *httptest.Server
	srv, _ = listServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/final":
			_, _ = w.Write([]byte(prefixDoc))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "https://example.invalid/x.json", http.StatusFound)
		}
	})
	d := testDir(srv, map[string]string{"google-agents": srv.URL + "/same", "openai-gptbot": srv.URL + "/loop", "openai-adsbot": srv.URL + "/away"}, nil)
	ctx := context.Background()
	if err := d.refresh(ctx, d.byName["google-agents"]); err != nil {
		t.Errorf("same-host redirect: %v", err)
	}
	if err := d.refresh(ctx, d.byName["openai-gptbot"]); err == nil {
		t.Error("redirect loop followed")
	}
	if err := d.refresh(ctx, d.byName["openai-adsbot"]); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("cross-host redirect: %v", err)
	}
}

func TestDirectorySAILList(t *testing.T) {
	doc, err := os.ReadFile("testdata/sail.toml")
	if err != nil {
		t.Fatal(err)
	}
	srv, _ := listServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(doc) })
	d := testDir(srv, map[string]string{"anthropic-sail": srv.URL}, nil)
	if err := d.refresh(context.Background(), d.byName["anthropic-sail"]); err != nil {
		t.Fatal(err)
	}
	if !d.inAgentList(Catalogue[0], "192.0.2.10") || d.inAgentList(Catalogue[0], "203.0.113.1") {
		t.Error("Claude-Agent service set wrong")
	}
	wantCrawler(t, d, "ClaudeBot", "203.0.113.1", true, true)
	wantCrawler(t, d, "ClaudeBot", "192.0.2.10", false, true)     // another service's address
	wantCrawler(t, d, "Claude-User", "203.0.113.1", false, false) // this document does not name it
	wantCrawler(t, d, "GPTBot", "203.0.113.1", false, false)
}

// bodyServer serves whatever body holds ("" = 503) as the named lists, and counts requests.
func bodyServer(t *testing.T, now func() time.Time, names ...string) (d *Directory, body *atomic.Value, hits *atomic.Int64) {
	t.Helper()
	body = &atomic.Value{}
	body.Store("")
	srv, n := listServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if b := body.Load().(string); b != "" {
			_, _ = w.Write([]byte(b))
			return
		}
		http.Error(w, "down", http.StatusServiceUnavailable)
	})
	urls := map[string]string{}
	for _, name := range names {
		urls[name] = srv.URL
	}
	return testDir(srv, urls, now), body, n
}

const threePrefixes = `{"prefixes":[{"ipv4Prefix":"192.0.2.0/25"},{"ipv4Prefix":"192.0.2.128/25"},{"ipv6Prefix":"2001:db8::/32"}]}`

// A published file with a range as wide as a whole continent is a mistake: it must not turn visitors into agents.
func TestDirectoryRefusesWidePrefixes(t *testing.T) {
	d, body, _ := bodyServer(t, nil, "google-agents", "anthropic-sail")
	google, sail := d.byName["google-agents"], d.byName["anthropic-sail"]
	ctx := context.Background()
	body.Store(threePrefixes)
	if err := d.refresh(ctx, google); err != nil {
		t.Fatal(err)
	}
	for _, wide := range []string{"0.0.0.0/0", "0.0.0.0/1", "8.0.0.0/8", "8.0.0.0/11", "::/0", "2000::/3", "2600::/24"} {
		key := "ipv4Prefix"
		if strings.Contains(wide, ":") {
			key = "ipv6Prefix"
		}
		body.Store(`{"prefixes":[{"ipv4Prefix":"192.0.2.0/24"},{"ipv4Prefix":"192.0.3.0/24"},{"` + key + `":"` + wide + `"}]}`)
		if err := d.refresh(ctx, google); err == nil || !strings.Contains(err.Error(), wide) {
			t.Errorf("%s accepted: %v", wide, err)
		}
		body.Store("[[prefix_sets]]\nname = \"b\"\nipv4_prefixes = [\"192.0.2.10\", \"" + wide + "\"]\n[[services]]\nname = \"Claude-Agent\"\nprefix_sets = [\"b\"]\n")
		if err := d.refresh(ctx, sail); err == nil {
			t.Errorf("SAIL: %s accepted", wide)
		}
	}
	for ip, want := range map[string]Result{"8.8.8.8": {}, "2600::1": {}, "192.0.2.200": {"google-agent", ViaIP}} {
		if r := d.Classify(Input{Site: "s", UA: chromeUA, IP: ip}); r != want {
			t.Errorf("%s: %+v, want %+v (the last good copy stays)", ip, r, want)
		}
	}
	body.Store(`{"prefixes":[{"ipv4Prefix":"8.0.0.0/12"},{"ipv6Prefix":"2600:1f00::/28"}]}`)
	if err := d.refresh(ctx, google); err != nil {
		t.Errorf("a large but plausible range: %v", err)
	}
}

// A list that loses most of its entries is taken only when the next download says the same.
func TestDirectoryShrinkNeedsASecondLook(t *testing.T) {
	d, body, _ := bodyServer(t, nil, "google-agents")
	l := d.byName["google-agents"]
	ctx := context.Background()
	const one = `{"prefixes":[{"ipv4Prefix":"198.51.100.0/24"}]}`
	const other = `{"prefixes":[{"ipv4Prefix":"203.0.113.0/24"}]}`
	steps := []struct {
		body    string
		ok      bool
		entries int
	}{
		{threePrefixes, true, 3}, {one, false, 3}, {threePrefixes, true, 3}, {one, false, 3}, {one, true, 1}, {threePrefixes, true, 3},
		{one, false, 3}, {other, false, 3}, {one, false, 3}, {one, true, 1}, // as short, but not the same
	}
	for i, s := range steps {
		body.Store(s.body)
		if err := d.refresh(ctx, l); (err == nil) != s.ok {
			t.Errorf("step %d: %v", i, err)
		}
		if n := statusOf(d, "google-agents").Entries; n != s.entries {
			t.Errorf("step %d: %d entries, want %d", i, n, s.entries)
		}
	}
}

// A copy that could not be refreshed for a week proves nothing any more: addresses and keys change hands.
func TestDirectoryDropsOldCopies(t *testing.T) {
	now := testNow
	d := classifyDir(t, &now)
	d.client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("moved") })}
	person := Input{Site: "s", UA: chromeUA, IP: "192.0.2.77"}
	for _, c := range []struct {
		after time.Duration
		good  bool
	}{{6 * 24 * time.Hour, true}, {8 * 24 * time.Hour, false}} {
		now = testNow.Add(c.after)
		for _, l := range d.lists {
			if err := d.refresh(context.Background(), l); err == nil {
				t.Fatal("refreshed from nowhere")
			}
			if s := statusOf(d, l.spec.name); s.OK != c.good || s.FetchedAt != testNow.UnixMilli() {
				t.Errorf("%v: status %+v", c.after, s)
			}
		}
		if r := d.Classify(person); (r.Via == ViaIP) != c.good {
			t.Errorf("%v: %+v", c.after, r)
		}
		if _, ok := d.Key("https://chatgpt.com", testKeyID); ok != c.good {
			t.Errorf("%v: key trusted=%v", c.after, ok)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDirectoryRefreshInterval(t *testing.T) {
	doc, err := os.ReadFile("testdata/sail.toml")
	if err != nil {
		t.Fatal(err)
	}
	d, body, _ := bodyServer(t, nil, "anthropic-sail", "google-agents", "openai-keys")
	sail := d.byName["anthropic-sail"]
	for expires, want := range map[string]time.Duration{"3600": time.Hour, "60": time.Hour, "7200": 2 * time.Hour, "999999999999": 24 * time.Hour, "0": 24 * time.Hour} {
		body.Store(strings.Replace(string(doc), "3600", expires, 1))
		if err := d.refresh(context.Background(), sail); err != nil {
			t.Fatal(err)
		}
		if got := d.interval(sail); got != want {
			t.Errorf("expires_after = %s: refresh every %v, want %v", expires, got, want)
		}
	}
	if got := d.interval(d.byName["google-agents"]); got != 24*time.Hour {
		t.Errorf("IP list every %v", got)
	}
	if got := d.interval(d.byName["openai-keys"]); got != 6*time.Hour {
		t.Errorf("keys every %v", got)
	}
}

// A list that cannot be downloaded is one line in the log, not one per try, and one more when it works again.
func TestDirectoryLogsFailureOnce(t *testing.T) {
	d, body, _ := bodyServer(t, nil, "google-agents")
	var lines []string
	d.logf = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	l := d.byName["google-agents"]
	ctx := context.Background()
	for range 3 {
		d.refreshLogged(ctx, l)
	}
	body.Store(prefixDoc)
	d.refreshLogged(ctx, l)
	d.refreshLogged(ctx, l)
	if len(lines) != 2 || !strings.Contains(lines[0], "google-agents") || !strings.Contains(lines[0], "503") || !strings.Contains(lines[1], "again") {
		t.Errorf("log %q", lines)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	d.refreshLogged(stopped, l)
	if len(lines) != 2 {
		t.Errorf("a server stop was logged as a failure: %q", lines[2:])
	}
}

// The dashboard names the lists that recognise agents (Agents.tsx). A new one must be named there too.
func TestDashboardKnowsTheAgentLists(t *testing.T) {
	b, err := os.ReadFile("../../web/src/screens/crawlers/Agents.tsx")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range defaultLists {
		agentList := s.origin != ""
		for _, a := range Catalogue {
			agentList = agentList || a.IPList == s.name
		}
		if has := strings.Contains(string(b), "['"+s.name+"', "); has != agentList {
			t.Errorf("%s: named in Agents.tsx: %v, recognises agents: %v", s.name, has, agentList)
		}
	}
}
