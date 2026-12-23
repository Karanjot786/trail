package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The raw event export finishes on a slow connection (#255, #267). The server's write timeout
// covers a whole response, so a download that took longer was cut and left a broken gzip file
// after a 200. Here the timeout is 300 ms and the client does not read for a second: the file
// must still arrive whole, through the same routes and middleware the server runs.
func TestRawExportFinishesOnASlowConnection(t *testing.T) {
	h, st := testRoutesWith(t, nil, nil)
	// About 7 MB once compressed: more than the socket buffers hold, so the server is still
	// writing when the timeout passes.
	const events = 5000
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	x, now := uint64(88172645463325252), time.Now().UnixMilli()
	var sb strings.Builder
	for i := range events {
		sb.Reset()
		sb.WriteString(`{"k":"`)
		for sb.Len() < 3000 {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			fmt.Fprintf(&sb, "%016x", x)
		}
		sb.WriteString(`"}`)
		if _, err := tx.Exec(`INSERT INTO events(site_id, ts, type, anon_id, session_id, path, name, props, env) VALUES('s', ?, 'event', 'A', 'x', '/', 'Signup', ?, 'production')`,
			now-int64(events-i)*1000, sb.String()); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewUnstartedServer(h)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	// A small receive buffer, and no transparent decompression: the body is the file as saved.
	tr := &http.Transport{DisableCompression: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetReadBuffer(16 << 10)
		}
		return c, err
	}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 2 * time.Minute}
	res, err := c.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"password":"pw"}`))
	if err != nil || len(res.Cookies()) == 0 {
		t.Fatalf("login: %v %v", err, res)
	}
	cookie := res.Cookies()[0]
	res.Body.Close()

	req, _ := http.NewRequest("GET", srv.URL+"/api/sites/s/export", nil)
	req.AddCookie(cookie)
	res, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("export: %d", res.StatusCode)
	}
	time.Sleep(time.Second) // the slow client: nothing is read until well past the write timeout
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatalf("the export is not a gzip file: %v", err)
	}
	lines, sc := 0, bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines++
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("the export was cut after %d of %d events: %v", lines, events+1, err)
	}
	if lines != events+1 { // and the one page view of the fixture
		t.Fatalf("the export has %d events, want %d", lines, events+1)
	}
}
