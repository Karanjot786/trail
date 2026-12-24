package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"trail/internal/meta"
	"trail/internal/query"
)

// The dashboard API, share links and MCP share one gate, and nothing else waits at it: with
// every turn taken, reports from all three wait, while event intake, the health check and the
// site list are answered at once (#252: a waiting report must not block intake).
func TestReportsShareOneGateAndIntakeDoesNotWait(t *testing.T) {
	gate := query.NewGate(1, time.Minute)
	release, err := gate.Enter(context.Background(), "s", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	old := newReportGate
	newReportGate = func() *query.Gate { return gate }
	defer func() { newReportGate = old }()
	h, st := testRoutesWith(t, nil, nil)
	_, shareTok, err := meta.CreateShare(st.DB(), "s", "test", "", false, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	type call struct {
		name string
		req  func() *http.Request
	}
	mcpBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_stats","arguments":{"site":"s"}}}`
	reports := []call{
		{"api", func() *http.Request {
			r := httptest.NewRequest("GET", "/api/v1/stats?site=s&range=7d", nil)
			r.Header.Set("Authorization", "Bearer "+testRead)
			return r
		}},
		{"share", func() *http.Request { return httptest.NewRequest("GET", "/api/share/"+shareTok+"/stats", nil) }},
		{"mcp", func() *http.Request {
			r := httptest.NewRequest("POST", "/mcp", strings.NewReader(mcpBody))
			r.Header.Set("Authorization", "Bearer "+testRead)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			return r
		}},
	}
	done := map[string]chan *httptest.ResponseRecorder{}
	for _, c := range reports {
		ch := make(chan *httptest.ResponseRecorder, 1)
		done[c.name] = ch
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, c.req())
			ch <- w
		}()
	}
	time.Sleep(200 * time.Millisecond)
	for name, ch := range done {
		select {
		case w := <-ch:
			t.Errorf("%s report ran without a turn: %d %.80s", name, w.Code, w.Body)
		default:
		}
	}

	// Meanwhile: an event is taken in, the health check answers, the site list loads.
	answered := make(chan string, 3)
	go func() {
		r := httptest.NewRequest("POST", "/_t/e", strings.NewReader(`{"s":"s","t":"pageview","a":"a1","u":"https://example.com/"}`))
		r.Header.Set("Origin", "https://example.com")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Errorf("event intake while reports wait: %d %s", w.Code, w.Body)
		}
		answered <- "intake"
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
		if w.Code != http.StatusOK {
			t.Errorf("healthz while reports wait: %d", w.Code)
		}
		answered <- "healthz"
		if w := do(h, "GET", "/api/v1/sites", testRead, ""); w.Code != http.StatusOK {
			t.Errorf("site list while reports wait: %d %s", w.Code, w.Body)
		}
		answered <- "sites"
	}()
	for range 3 {
		select {
		case <-answered:
		case <-time.After(10 * time.Second):
			t.Fatal("intake, health check or site list waited behind the reports")
		}
	}
	if err := st.Flush(); err != nil {
		t.Errorf("the event writer while reports wait: %v", err)
	}

	release()
	for name, ch := range done {
		select {
		case w := <-ch:
			if w.Code != http.StatusOK || name == "mcp" && strings.Contains(w.Body.String(), `"isError":true`) {
				t.Errorf("%s report after its turn came: %d %.200s", name, w.Code, w.Body)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s report never got its turn", name)
		}
	}
	if reportTimeout >= writeTimeout || reportTimeout < 10*time.Second {
		t.Errorf("reportTimeout %v must be well under writeTimeout %v", reportTimeout, writeTimeout)
	}
}

// A report that waited for its turn past the server's write and read timeouts still answers:
// the wait is not taken from its time. So does one that never gets a turn, with the reason.
func TestAQueuedReportOutlivesTheWriteTimeout(t *testing.T) {
	const timeout = 200 * time.Millisecond
	for _, c := range []struct {
		name string
		wait time.Duration
		want int
	}{{"turn comes late", time.Minute, http.StatusOK}, {"no turn", 3 * timeout, http.StatusServiceUnavailable}} {
		t.Run(c.name, func(t *testing.T) {
			gate := query.NewGate(1, c.wait)
			release, err := gate.Enter(context.Background(), "s", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			old := newReportGate
			newReportGate = func() *query.Gate { return gate }
			defer func() { newReportGate = old }()
			h, st := testRoutesWith(t, nil, nil)
			_, shareTok, err := meta.CreateShare(st.DB(), "s", "test", "", false, 24*time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewUnstartedServer(h)
			srv.Config.WriteTimeout, srv.Config.ReadTimeout = timeout, timeout
			srv.Start()
			defer srv.Close()

			mcpBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_stats","arguments":{"site":"s"}}}`
			reqs := map[string]*http.Request{}
			reqs["api"], _ = http.NewRequest("GET", srv.URL+"/api/v1/stats?site=s&range=7d", nil)
			reqs["share"], _ = http.NewRequest("GET", srv.URL+"/api/share/"+shareTok+"/stats", nil)
			reqs["mcp"], _ = http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(mcpBody))
			reqs["mcp"].Header.Set("Content-Type", "application/json")
			for _, n := range []string{"api", "mcp"} {
				reqs[n].Header.Set("Authorization", "Bearer "+testRead)
			}
			type answer struct {
				name string
				code int
				body string
				err  error
			}
			got := make(chan answer, len(reqs))
			for name, r := range reqs {
				go func() {
					res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(r)
					if err != nil {
						got <- answer{name: name, err: err}
						return
					}
					defer res.Body.Close()
					b, err := io.ReadAll(res.Body)
					got <- answer{name, res.StatusCode, string(b), err}
				}()
			}
			if c.want == http.StatusOK {
				time.Sleep(4 * timeout)
				release()
			} else {
				defer release()
			}
			for range reqs {
				var a answer
				select {
				case a = <-got:
				case <-time.After(20 * time.Second):
					t.Fatal("no answer")
				}
				want := c.want
				if a.name == "mcp" {
					want = http.StatusOK // a tool's error is in the body
				}
				busy := strings.Contains(a.body, "busy with other reports")
				if a.err != nil || a.code != want || busy != (c.want != http.StatusOK) {
					t.Errorf("%s: %d %v %.200s", a.name, a.code, a.err, a.body)
				}
			}
		})
	}
}

// While one site's reports take every turn it can have, through any way in, another site's
// report runs at once.
func TestABusySiteDoesNotHoldUpAnother(t *testing.T) {
	gate := query.NewGate(1, time.Minute)
	release, err := gate.Enter(context.Background(), "s", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	old := newReportGate
	newReportGate = func() *query.Gate { return gate }
	defer func() { newReportGate = old }()
	h, _ := testRoutesWith(t, nil, nil)
	if w := do(h, "POST", "/api/v1/sites", testWrite, `{"id":"t","domain":"t.example"}`); w.Code != http.StatusCreated {
		t.Fatalf("second site: %d %s", w.Code, w.Body)
	}
	burst := make(chan int, 10)
	for range 10 {
		go func() { burst <- do(h, "GET", "/api/v1/stats?site=s&range=7d", testRead, "").Code }()
	}
	time.Sleep(100 * time.Millisecond)
	other := make(chan *httptest.ResponseRecorder, 1)
	go func() { other <- do(h, "GET", "/api/v1/stats?site=t&range=7d", testRead, "") }()
	select {
	case w := <-other:
		if w.Code != http.StatusOK {
			t.Errorf("the other site: %d %s", w.Code, w.Body)
		}
	case <-time.After(10 * time.Second):
		t.Error("the other site's report waits behind the burst")
	}
	select {
	case code := <-burst:
		t.Errorf("a report of the busy site ran without a turn: %d", code)
	default:
	}
	release()
	for range 10 {
		if code := <-burst; code != http.StatusOK {
			t.Errorf("a report of the burst: %d", code)
		}
	}
}
