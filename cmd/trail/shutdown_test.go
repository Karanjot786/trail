//go:build unix

package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"trail/internal/store"
)

// TestServeProcess is not a test: the shutdown test runs this binary again with
// TRAIL_TEST_SERVE=1 to have a real server process that it can signal.
func TestServeProcess(t *testing.T) {
	if os.Getenv("TRAIL_TEST_SERVE") != "1" {
		t.Skip("helper process for TestShutdownKeepsTheLastEvents")
	}
	if err := runServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// Some hosts kill a process 5 s after the stop signal. An open connection that
// sends nothing must not use that time up: the events accepted just before the
// signal are stored and the server exits cleanly. They are stored while it still
// waits for that connection, so a kill during the wait loses nothing either.
func TestShutdownKeepsTheLastEvents(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	_ = free.Close()
	db := filepath.Join(t.TempDir(), "s.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestServeProcess$")
	cmd.Env = append(os.Environ(), "TRAIL_TEST_SERVE=1", "TRAIL_DB="+db, "TRAIL_ADDR="+addr,
		"TRAIL_SITES=s=example.com", "TRAIL_PASSWORD=pw", "TRAIL_AGENT_LISTS=off", "FLY_APP_NAME=")
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() { _ = cmd.Process.Kill() }()
	for end := time.Now().Add(20 * time.Second); runHealth(addr, time.Second) != nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the server did not start")
		}
	}

	slow, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	fmt.Fprintf(slow, "POST /_t/e HTTP/1.1\r\nHost: %s\r\nContent-Length: 500\r\n\r\n{", addr)
	time.Sleep(50 * time.Millisecond) // the server has read the headers

	req, _ := http.NewRequest("POST", "http://"+addr+"/_t/e", strings.NewReader(`{"s":"s","t":"pageview","a":"a1","u":"https://example.com/last"}`))
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("event: %s", resp.Status)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	stopped := time.Now()
	other, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	stored := 0
	for {
		n := 0
		err = other.QueryRow(`SELECT count(*) FROM events WHERE path='/last'`).Scan(&n)
		if time.Since(stopped) >= shutdownWait { // from here on Close can have written it
			break
		}
		if stored = n; stored > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if stored != 1 {
		t.Errorf("stored %d of 1 accepted event while the server waited for the open connection (last error: %v)", stored, err)
	}
	_ = other.Close()
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("exit: %v\n%s", err, logs.String())
		}
	case <-time.After(time.Until(stopped.Add(5 * time.Second))):
		t.Error("still running 5 s after SIGTERM")
		_ = cmd.Process.Kill()
		<-exited
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM events WHERE path='/last'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("stored %d of 1 accepted event", n)
	}
}
