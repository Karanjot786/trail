package crawlers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Record is one request from an access log or a server hook (the crawl
// NDJSON line, v2). TS is unix ms; Status 0 means unknown. IP, Host and the
// Web Bot Auth fields (SA, SI, Sig) are optional; IP is used to verify the
// crawler or relay a signed agent and is never stored.
type Record struct {
	TS     int64  `json:"ts"`
	UA     string `json:"ua"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	IP     string `json:"ip,omitempty"`
	Host   string `json:"host,omitempty"`
	SA     string `json:"sa,omitempty"`  // Signature-Agent, raw
	SI     string `json:"si,omitempty"`  // Signature-Input, raw
	Sig    string `json:"sig,omitempty"` // Signature, raw
	// Method is sent when the signature covers it.
	Method string `json:"method,omitempty"`
}

// clientIP keeps s only when it is an IP address.
func clientIP(s string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return a.Unmap().String()
}

const combinedTime = "02/Jan/2006:15:04:05 -0700"

// ParseCombined parses one nginx/Apache "combined" log line:
//
//	ip - user [10/Oct/2026:13:55:36 +0000] "GET /path HTTP/1.1" 200 123 "referer" "user agent"
//
// Quotes inside quoted fields may be backslash-escaped (nginx writes \x22 or \").
func ParseCombined(line string) (Record, bool) {
	var rec Record
	open := strings.IndexByte(line, '[')
	if open < 0 {
		return rec, false
	}
	closeIdx := strings.IndexByte(line[open:], ']')
	if closeIdx < 0 {
		return rec, false
	}
	ts, err := time.Parse(combinedTime, line[open+1:open+closeIdx])
	if err != nil {
		return rec, false
	}
	rest := line[open+closeIdx+1:]
	request, rest, ok := quoted(rest)
	if !ok {
		return rec, false
	}
	statusTok, rest := nextField(rest)
	_, after := nextField(rest) // response size
	status, err := strconv.Atoi(statusTok)
	if err != nil {
		return rec, false
	}
	if _, after, ok = quoted(after); !ok { // referer
		return rec, false
	}
	ua, _, ok := quoted(after)
	if !ok {
		return rec, false
	}
	parts := strings.Fields(request)
	if len(parts) < 2 {
		return rec, false
	}
	ip, _ := nextField(line)
	return Record{TS: ts.UnixMilli(), UA: ua, Path: parts[1], Status: status, IP: clientIP(ip)}, true
}

// nextField splits the next space-separated token off s.
func nextField(s string) (field, rest string) {
	s = strings.TrimLeft(s, " \t")
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// quoted reads the next "…" field from s (leading spaces allowed), unescaping \" and \\.
func quoted(s string) (field, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(s, `"`) {
		return "", s, false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			if i+3 < len(s) && s[i+1] == 'x' {
				if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
					b.WriteByte(byte(n))
					i += 3
					continue
				}
			}
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(c)
		}
	}
	return "", s, false
}

// caddyLine is the part of a Caddy JSON access log entry we read.
type caddyLine struct {
	TS      json.RawMessage `json:"ts"`
	Status  int             `json:"status"`
	Request struct {
		URI      string              `json:"uri"`
		RemoteIP string              `json:"remote_ip"`
		ClientIP string              `json:"client_ip"`
		Headers  map[string][]string `json:"headers"`
	} `json:"request"`
}

// ParseCaddyJSON parses one Caddy JSON access log entry. ts may be unix
// seconds (Caddy's default) or an RFC 3339 string.
func ParseCaddyJSON(line []byte) (Record, bool) {
	var l caddyLine
	if err := json.Unmarshal(line, &l); err != nil || l.Request.URI == "" || l.Status == 0 {
		return Record{}, false
	}
	var ts int64
	var secs float64
	var str string
	switch {
	case json.Unmarshal(l.TS, &secs) == nil && secs > 0 && !math.IsInf(secs, 0):
		ts = int64(secs * 1000)
	case json.Unmarshal(l.TS, &str) == nil:
		t, err := time.Parse(time.RFC3339Nano, str)
		if err != nil {
			return Record{}, false
		}
		ts = t.UnixMilli()
	default:
		return Record{}, false
	}
	var ua string
	for k, v := range l.Request.Headers {
		if strings.EqualFold(k, "User-Agent") && len(v) > 0 {
			ua = v[0]
		}
	}
	ip := clientIP(l.Request.ClientIP)
	if ip == "" {
		ip = clientIP(l.Request.RemoteIP)
	}
	return Record{TS: ts, UA: ua, Path: l.Request.URI, Status: l.Status, IP: ip}, true
}

// maxLine caps one log line; longer lines are skipped.
const maxLine = 64 << 10

// ScanOptions says how Scan reads an access log.
type ScanOptions struct {
	Format string        // "combined" (or "") or "caddy"
	Since  int64         // unix ms: records at or before it are skipped
	Batch  int           // most records per emit
	Every  time.Duration // for a live log: emit what has arrived this often; 0 = only full batches
}

// ScanStats counts lines read and records emitted.
type ScanStats struct{ Lines, Kept int }

// Scan reads an access log and calls emit with batches of records that match the catalogue and are newer than
// o.Since. When ctx ends, it emits what it has and returns without an error.
func Scan(ctx context.Context, r io.Reader, o ScanOptions, emit func([]Record) error) (ScanStats, error) {
	var parse func(string) (Record, bool)
	switch o.Format {
	case "", "combined":
		parse = ParseCombined
	case "caddy":
		parse = func(s string) (Record, bool) { return ParseCaddyJSON([]byte(s)) }
	default:
		return ScanStats{}, fmt.Errorf("unknown format %q: want combined or caddy", o.Format)
	}
	// The read of a live log blocks while the log is quiet, so it has its own goroutine.
	recs := make(chan Record, 64)
	done := make(chan struct{})
	defer close(done)
	var lines atomic.Int64
	var readErr error // set before recs is closed
	go func() {
		defer close(recs)
		readErr = readLines(r, func(line string, tooLong bool) bool {
			lines.Add(1)
			if tooLong {
				return true
			}
			rec, ok := parse(line)
			if !ok || rec.TS <= o.Since {
				return true
			}
			if _, _, _, known := Lookup(rec.UA); !known {
				return true
			}
			select {
			case recs <- rec:
				return true
			case <-done:
				return false
			}
		})
	}()
	var tick <-chan time.Time
	if o.Every > 0 {
		t := time.NewTicker(o.Every)
		defer t.Stop()
		tick = t.C
	}
	var st ScanStats
	buf := make([]Record, 0, o.Batch)
	flush := func() error {
		st.Lines = int(lines.Load())
		if len(buf) == 0 {
			return nil
		}
		if err := emit(buf); err != nil {
			return err
		}
		st.Kept += len(buf)
		buf = buf[:0]
		return nil
	}
	for {
		select {
		case rec, ok := <-recs:
			if !ok {
				err := flush()
				if err == nil {
					err = readErr
				}
				return st, err
			}
			if buf = append(buf, rec); len(buf) < o.Batch {
				continue
			}
		case <-tick:
		case <-ctx.Done():
			for len(recs) > 0 {
				if rec, ok := <-recs; ok {
					buf = append(buf, rec)
				}
			}
			return st, flush()
		}
		if err := flush(); err != nil {
			return st, err
		}
	}
}

// readLines calls line for each line of r until it returns false. Lines over maxLine come as "" and tooLong.
func readLines(r io.Reader, line func(s string, tooLong bool) bool) error {
	br := bufio.NewReaderSize(r, maxLine)
	for {
		chunk, err := br.ReadSlice('\n')
		tooLong := false
		text := ""
		if !errors.Is(err, bufio.ErrBufferFull) {
			text = strings.TrimRight(string(chunk), "\r\n")
		}
		for errors.Is(err, bufio.ErrBufferFull) {
			tooLong = true
			_, err = br.ReadSlice('\n') // discard the rest of the line
		}
		if err != nil && err != io.EOF {
			return fmt.Errorf("read log: %w", err)
		}
		if len(chunk) == 0 && !tooLong && err == io.EOF {
			return nil
		}
		if !line(text, tooLong) || err == io.EOF {
			return nil
		}
	}
}
