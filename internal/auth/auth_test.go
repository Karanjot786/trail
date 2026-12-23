package auth

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func newAuth() *Auth { return New("hunter2", []byte("0123456789abcdef0123456789abcdef")) }

func login(a *Auth, body string, tlsOn bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	if tlsOn {
		r.TLS = &tls.ConnectionState{}
	}
	w := httptest.NewRecorder()
	a.Login(w, r)
	return w
}

func TestLoginWrongPassword(t *testing.T) {
	for _, body := range []string{`{"password":"nope"}`, `{"password":""}`, `{`, ``} {
		if w := login(newAuth(), body, false); w.Code != http.StatusUnauthorized && w.Code != http.StatusBadRequest {
			t.Errorf("body %q: status %d", body, w.Code)
		}
		if w := login(newAuth(), body, false); w.Header().Get("Set-Cookie") != "" {
			t.Errorf("body %q: cookie set on failure", body)
		}
	}
	if w := login(newAuth(), `{"password":"nope"}`, false); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: status %d, want 401", w.Code)
	}
}

func TestLoginOK(t *testing.T) {
	w := login(newAuth(), `{"password":"hunter2"}`, true)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v", cookies)
	}
	c := cookies[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Errorf("cookie flags: %+v", c)
	}
	if plain := login(newAuth(), `{"password":"hunter2"}`, false).Result().Cookies()[0]; plain.Secure {
		t.Error("Secure set without TLS")
	}
}

func protected(a *Auth, c *http.Cookie) int {
	h := a.Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	r := httptest.NewRequest(http.MethodGet, "/api/sites", nil)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestRequireRejectsNoCookie(t *testing.T) {
	if code := protected(newAuth(), nil); code != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", code)
	}
}

func TestRequireCookie(t *testing.T) {
	a := newAuth()
	c := login(a, `{"password":"hunter2"}`, false).Result().Cookies()[0]
	if code := protected(a, c); code != http.StatusTeapot {
		t.Fatalf("valid cookie: status %d", code)
	}
	tampered := *c
	tampered.Value = c.Value[:len(c.Value)-1] + "0"
	if tampered.Value == c.Value {
		tampered.Value = c.Value[:len(c.Value)-1] + "1"
	}
	if code := protected(a, &tampered); code != http.StatusUnauthorized {
		t.Errorf("tampered cookie: status %d", code)
	}
	other := New("hunter2", []byte("another-secret-another-secret-xx"))
	if code := protected(other, c); code != http.StatusUnauthorized {
		t.Errorf("cookie from another secret: status %d", code)
	}
	a.now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	if code := protected(a, c); code != http.StatusUnauthorized {
		t.Errorf("expired cookie: status %d", code)
	}
}

func TestCookieDiesWithPasswordChange(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	old := New("hunter2", secret)
	c := login(old, `{"password":"hunter2"}`, false).Result().Cookies()[0]
	if code := protected(New("hunter2", secret), c); code != http.StatusTeapot {
		t.Fatalf("same password, same secret: %d", code) // a restart keeps the login
	}
	if code := protected(New("new-pass", secret), c); code != http.StatusUnauthorized {
		t.Fatalf("cookie survived a password change: %d", code)
	}
}

func loginFrom(a *Auth, body, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	r.RemoteAddr = ip + ":1234"
	w := httptest.NewRecorder()
	a.Login(w, r)
	return w
}

const (
	badPW  = `{"password":"nope"}`
	goodPW = `{"password":"hunter2"}`
)

// limitedAuth has no real sleeping and a clock the test moves.
func limitedAuth() (*Auth, *time.Time, *[]time.Duration) {
	a := newAuth()
	now := time.Unix(1_800_000_000, 0)
	var slept []time.Duration
	a.now = func() time.Time { return now }
	a.sleep = func(d time.Duration) { slept = append(slept, d) }
	return a, &now, &slept
}

func TestLoginLocksAfterFiveFailures(t *testing.T) {
	a, now, _ := limitedAuth()
	for i := range 5 {
		if w := loginFrom(a, badPW, "203.0.113.9"); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i+1, w.Code)
		}
	}
	w := loginFrom(a, goodPW, "203.0.113.9")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("6th: %d", w.Code)
	}
	if ra, _ := strconv.Atoi(w.Header().Get("Retry-After")); ra <= 0 {
		t.Errorf("Retry-After %q", w.Header().Get("Retry-After"))
	}
	*now = now.Add(failWindow + time.Second)
	if w := loginFrom(a, goodPW, "203.0.113.9"); w.Code != http.StatusNoContent {
		t.Fatalf("after the window: %d", w.Code)
	}
}

func TestLoginLockIsPerClient(t *testing.T) {
	a, _, _ := limitedAuth()
	for range 5 {
		loginFrom(a, badPW, "203.0.113.9")
	}
	if w := loginFrom(a, goodPW, "198.51.100.7"); w.Code != http.StatusNoContent {
		t.Fatalf("other client: %d", w.Code)
	}
}

func TestLoginIPv6KeyedBy64(t *testing.T) {
	a, _, _ := limitedAuth()
	for i := range 5 {
		loginFrom(a, badPW, "2001:db8::"+strconv.Itoa(i+1))
	}
	if w := loginFrom(a, goodPW, "2001:db8::ff"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("same /64: %d", w.Code)
	}
	if w := loginFrom(a, goodPW, "2001:db8:0:1::1"); w.Code != http.StatusNoContent {
		t.Fatalf("other /64: %d", w.Code)
	}
}

func TestLoginGlobalSlowdownNeverLocks(t *testing.T) {
	a, _, slept := limitedAuth()
	for i := range globalSlowAt {
		loginFrom(a, badPW, "192.0.2."+strconv.Itoa(i+1))
	}
	if n := len(*slept); n != globalSlowAt || (*slept)[n-1] != slowDelay || (*slept)[0] != failDelay {
		t.Fatalf("delays %v", *slept)
	}
	if w := loginFrom(a, goodPW, "198.51.100.200"); w.Code != http.StatusNoContent {
		t.Fatalf("owner locked out: %d", w.Code)
	}
}

func TestLoginLockHoldsUnderParallelBurst(t *testing.T) {
	a := newAuth()
	now := time.Unix(1_800_000_000, 0)
	a.now = func() time.Time { return now }
	a.sleep = func(time.Duration) { time.Sleep(time.Millisecond) } // lets the burst pile up on the check mutex
	var mu sync.Mutex
	counts := map[int]int{}
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := loginFrom(a, badPW, "203.0.113.9").Code
			mu.Lock()
			counts[c]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if counts[http.StatusUnauthorized] > clientFails {
		t.Fatalf("%d password checks got 401, want at most %d (counts %v)", counts[http.StatusUnauthorized], clientFails, counts)
	}
	if counts[http.StatusTooManyRequests] != 50-counts[http.StatusUnauthorized] {
		t.Fatalf("unexpected codes %v", counts)
	}
}

// While strangers' failed logins wait out their delay, the owner's correct
// password must be answered at once: nobody waits on anybody else's delay.
func TestLoginFloodDoesNotBlockOwner(t *testing.T) {
	a := newAuth()
	const strangers = 60
	waiting := make(chan struct{}, strangers)
	release := make(chan struct{})
	a.sleep = func(time.Duration) { waiting <- struct{}{}; <-release }
	var wg sync.WaitGroup
	for i := range strangers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			loginFrom(a, badPW, "192.0.2."+strconv.Itoa(i+1))
		}()
	}
	defer wg.Wait()
	defer close(release)
	<-waiting // at least one failed login is in its delay
	done := make(chan int, 1)
	go func() { done <- loginFrom(a, goodPW, "198.51.100.7").Code }()
	select {
	case code := <-done:
		if code != http.StatusNoContent {
			t.Fatalf("owner: %d, want 204", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the owner's login waits behind strangers' failed logins")
	}
}

// ip6 is host 1 of the given /48, /56 and /64 inside 2001:db8::/32.
func ip6(site, sub56, sub64 int) string {
	return "[2001:db8:" + strconv.FormatInt(int64(site), 16) + ":" + strconv.FormatInt(int64(sub56<<8|sub64), 16) + "::1]"
}

// Providers give a customer a /64, /60, /56, /52 or /48. Whichever it is, one
// customer alone must not lock the others in the next wider network.
func TestLoginIPv6NeighbourCannotLockWiderNetwork(t *testing.T) {
	for _, tt := range []struct {
		name  string
		addr  func(i int) string // the attacker's addresses
		owner string
	}{
		{"/64", func(i int) string { return ip6(1, 0, 1) }, ip6(1, 0, 0)},
		{"/60", func(i int) string { return ip6(1, 0, 0x10+i%16) }, ip6(1, 0, 0)},
		{"/56", func(i int) string { return ip6(1, 1, i%256) }, ip6(1, 0, 0)},
		{"/52", func(i int) string { return ip6(1, 0x10+i%16, i/16%256) }, ip6(1, 0, 0)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, _, _ := limitedAuth()
			for i := range 512 {
				loginFrom(a, badPW, tt.addr(i))
			}
			if w := loginFrom(a, badPW, tt.addr(0)); w.Code != http.StatusTooManyRequests {
				t.Errorf("the attacker is not locked: %d", w.Code)
			}
			if w := loginFrom(a, goodPW, tt.owner); w.Code != http.StatusNoContent {
				t.Errorf("one %s locks its neighbour out: %d", tt.name, w.Code)
			}
		})
	}
}

// One IPv6 customer holds 256 /64s (a /56) or 65,536 (a /48), so a limit per
// /64 alone would allow that many times five guesses.
func TestLoginIPv6WideNetworksAreLimited(t *testing.T) {
	guesses := func(a *Auth, addr func(i int) string, n int) (checked int) {
		for i := range n {
			if loginFrom(a, badPW, addr(i)).Code == http.StatusUnauthorized {
				checked++
			}
		}
		return checked
	}
	const fails56, fails48 = 20, 80 // see wideLimits
	a, now, _ := limitedAuth()
	if n := guesses(a, func(i int) string { return ip6(1, 0, i) }, 256); n != fails56 {
		t.Errorf("one /56 got %d guesses, want %d", n, fails56)
	}
	if w := loginFrom(a, goodPW, ip6(1, 0, 255)); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("full /56: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if w := loginFrom(a, goodPW, ip6(1, 1, 0)); w.Code != http.StatusNoContent {
		t.Errorf("a neighbouring /56 is locked: %d", w.Code)
	}
	if n := guesses(a, func(i int) string { return ip6(2, i%256, i/256) }, 1024); n != fails48 {
		t.Errorf("one /48 got %d guesses, want %d", n, fails48)
	}
	if w := loginFrom(a, goodPW, ip6(3, 0, 0)); w.Code != http.StatusNoContent {
		t.Errorf("another /48 is locked: %d", w.Code)
	}
	*now = now.Add(failWindow + time.Second)
	if w := loginFrom(a, goodPW, ip6(1, 0, 255)); w.Code != http.StatusNoContent {
		t.Errorf("after the window: %d", w.Code)
	}
}

// A page the owner visits can make the owner's browser post here, but only
// without a JSON content type. Those must not count against the owner.
func TestLoginFromAnotherSiteIsNotCounted(t *testing.T) {
	for name, hdr := range map[string]map[string]string{
		"no-cors fetch":            {"Origin": "https://evil.example", "Content-Type": "text/plain;charset=UTF-8", "Sec-Fetch-Site": "cross-site"},
		"form":                     {"Origin": "https://evil.example", "Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "cross-site"},
		"no type":                  {"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"},
		"no referrer":              {"Origin": "null", "Content-Type": "text/plain", "Sec-Fetch-Site": "cross-site"},
		"plain HTTP, no Sec-Fetch": {"Origin": "http://evil.example", "Content-Type": "text/plain"},
		"sibling subdomain":        {"Origin": "https://blog.example.com", "Content-Type": "text/plain", "Sec-Fetch-Site": "same-site"},
		"CORS opened by a proxy":   {"Origin": "https://evil.example", "Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := limitedAuth()
			send := func(body string, hdr map[string]string) int {
				r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
				r.RemoteAddr = "203.0.113.9:1234"
				for k, v := range hdr {
					r.Header.Set(k, v)
				}
				w := httptest.NewRecorder()
				a.Login(w, r)
				return w.Code
			}
			for range clientFails + 1 {
				if c := send(badPW, hdr); c != http.StatusForbidden {
					t.Fatalf("cross-site login: %d, want 403", c)
				}
			}
			// The dashboard, on HTTPS and on plain HTTP (no Sec-Fetch-Site there).
			for _, site := range []string{"same-origin", ""} {
				own := map[string]string{"Origin": "https://stats.example.com", "Content-Type": "application/json"}
				if site != "" {
					own["Sec-Fetch-Site"] = site
				}
				if c := send(goodPW, own); c != http.StatusNoContent {
					t.Fatalf("owner after it (Sec-Fetch-Site %q): %d, want 204", site, c)
				}
			}
		})
	}
	// A script that logs in with `curl -d` keeps working.
	a, _, _ := limitedAuth()
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(goodPW))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	if a.Login(w, r); w.Code != http.StatusNoContent {
		t.Fatalf("curl -d: %d, want 204", w.Code)
	}
}
