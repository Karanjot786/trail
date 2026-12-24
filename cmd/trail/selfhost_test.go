package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"trail/internal/auth"
	"trail/internal/store"
)

func loginCode(a *auth.Auth, pw string) (int, *http.Cookie) {
	w := httptest.NewRecorder()
	a.Login(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, pw))))
	if cs := w.Result().Cookies(); len(cs) > 0 {
		return w.Code, cs[0]
	}
	return w.Code, nil
}

func cookieOK(a *auth.Auth, c *http.Cookie) bool {
	r := httptest.NewRequest("GET", "/api/x", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	a.Require(http.NotFoundHandler()).ServeHTTP(w, r)
	return w.Code == http.StatusNotFound
}

// With neither TRAIL_PASSWORD nor TRAIL_SECRET, the first start prints a
// password once; a restart over the same database accepts it and keeps the
// session cookie valid.
func TestServerAuthGeneratesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	start := func() (*auth.Auth, string) {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var logs bytes.Buffer
		a, err := serverAuth(st.DB(), "", "", func(f string, v ...any) { fmt.Fprintf(&logs, f+"\n", v...) })
		if err != nil {
			t.Fatal(err)
		}
		return a, logs.String()
	}
	a1, logs1 := start()
	m := regexp.MustCompile(`Log in with:  (\S+)`).FindStringSubmatch(logs1)
	if m == nil {
		t.Fatalf("no password in first-start log:\n%s", logs1)
	}
	pw := m[1]
	code, c := loginCode(a1, pw)
	if code != http.StatusNoContent || c == nil {
		t.Fatalf("login with generated password: %d", code)
	}
	a2, logs2 := start()
	if strings.Contains(logs2, pw) {
		t.Fatal("password printed again on restart")
	}
	if !cookieOK(a2, c) {
		t.Fatal("restart without TRAIL_SECRET signed the owner out")
	}
	if code, _ := loginCode(a2, pw); code != http.StatusNoContent {
		t.Fatalf("generated password rejected after restart: %d", code)
	}
	if code, _ := loginCode(a2, "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", code)
	}
}

func TestServerAuthEnvWins(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var logs bytes.Buffer
	logf := func(f string, v ...any) { fmt.Fprintf(&logs, f+"\n", v...) }
	a, err := serverAuth(st.DB(), "mine", strings.Repeat("s", 32), logf)
	if err != nil {
		t.Fatal(err)
	}
	// A short password works, or an upgrade would lock out who has one, but the log says so (#73).
	if l := logs.String(); !strings.Contains(l, "TRAIL_PASSWORD has only 4 characters") || strings.Contains(l, "mine") {
		t.Fatalf("log: %q", l)
	}
	logs.Reset()
	if _, err := serverAuth(st.DB(), "twelve chars", strings.Repeat("s", 32), logf); err != nil || logs.Len() != 0 {
		t.Fatalf("a long password: %v, log %q", err, logs.String())
	}
	_, c := loginCode(a, "mine")
	// The env secret signs cookies, not the stored one.
	if !cookieOK(auth.New("mine", []byte(strings.Repeat("s", 32))), c) {
		t.Fatal("cookie not signed with TRAIL_SECRET")
	}
	if _, err := serverAuth(st.DB(), "mine", "short", logf); err == nil {
		t.Fatal("short TRAIL_SECRET: want error")
	}
	var n int
	_ = st.DB().QueryRow(`SELECT count(*) FROM settings WHERE key='password_sha256'`).Scan(&n)
	if n != 0 {
		t.Fatal("a password was generated although TRAIL_PASSWORD is set")
	}
}

func TestResetPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	if err := runResetPassword(path, false, &bytes.Buffer{}); err == nil {
		t.Fatal("missing database: want error")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = serverAuth(st.DB(), "", "", func(string, ...any) {})
	_ = st.Close()
	var out bytes.Buffer
	if err := runResetPassword(path, true, &out); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`password: (\S+)`).FindStringSubmatch(out.String())
	if m == nil || !strings.Contains(out.String(), "TRAIL_PASSWORD is set") {
		t.Fatalf("output: %s", out.String())
	}
	st, _ = store.Open(path)
	defer st.Close()
	a, _ := serverAuth(st.DB(), "", "", func(string, ...any) {})
	if code, _ := loginCode(a, m[1]); code != http.StatusNoContent {
		t.Fatalf("reset password rejected: %d", code)
	}
}

func TestHealthz(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 || w.Body.String() != "ok\n" {
		t.Fatalf("healthz: %d %q", w.Code, w.Body)
	}
	_ = st.Close()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("healthz with closed db: %d", w.Code)
	}
}

// While no event can be written, /healthz turns red, but only when that lasts:
// a restart drops the events that wait, and most locks are gone in seconds.
func TestHealthzWriteFailure(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	health := func() (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
		return w.Code, w.Body.String()
	}
	// A full disk: the database file may not grow.
	db := st.DB()
	db.SetMaxOpenConns(1)
	var pages int
	if err := db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA max_page_count=%d", pages)); err != nil {
		t.Fatal(err)
	}
	for range 300 {
		st.Enqueue(store.Event{SiteID: "s", Type: "pageview", Props: strings.Repeat("x", 1024)})
	}
	fail := func() {
		t.Helper()
		if st.Flush() == nil {
			t.Fatal("the write should fail")
		}
	}
	fail()
	time.Sleep(20 * time.Millisecond)
	fail()
	if code, body := health(); code != 200 {
		t.Fatalf("a short failure: %d %q, want 200", code, body)
	}
	defer func(d time.Duration) { writeFailLimit = d }(writeFailLimit)
	writeFailLimit = 20 * time.Millisecond
	if code, body := health(); code != http.StatusServiceUnavailable || !strings.Contains(body, "events cannot be written") {
		t.Fatalf("a lasting failure: %d %q, want 503", code, body)
	}
	if _, err := db.Exec("PRAGMA max_page_count=1000000"); err != nil {
		t.Fatal(err)
	}
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	if code, body := health(); code != 200 {
		t.Fatalf("after the writes work again: %d %q, want 200", code, body)
	}
}

func TestRunHealth(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(404)
		}
	}))
	defer ok.Close()
	_, port, _ := net.SplitHostPort(ok.Listener.Addr().String())
	for _, addr := range []string{":" + port, "0.0.0.0:" + port, "127.0.0.1:" + port} {
		if err := runHealth(addr, time.Second); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the reason", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	if err := runHealth(bad.Listener.Addr().String(), time.Second); err == nil || !strings.Contains(err.Error(), "the reason") {
		t.Errorf("503: %v, want an error with the reason", err)
	}
	if err := runHealth("nonsense", time.Second); err == nil {
		t.Error("bad addr: want error")
	}
}

// A setting reaches Trail through Compose only if deploy/compose.yaml passes it on.
func TestComposePassesEverySetting(t *testing.T) {
	docs, err := os.ReadFile("../../site/docs/operations/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile("../../deploy/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	vars := regexp.MustCompile("(?m)^\\| `(TRAIL_[A-Z_]+)` \\|").FindAllStringSubmatch(string(docs), -1)
	if len(vars) < 10 {
		t.Fatalf("found only %d settings in the docs", len(vars))
	}
	for _, m := range vars {
		if v := m[1]; v != "TRAIL_DB" && v != "TRAIL_ADDR" && !strings.Contains(string(compose), v+": ${"+v+":-") {
			t.Errorf("compose.yaml does not pass %s", v)
		}
	}
}
