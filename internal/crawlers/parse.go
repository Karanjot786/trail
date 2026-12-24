package crawlers

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path"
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

// CleanIP is the address in s in its one canonical form, without a port, a zone or an IPv4-in-IPv6 prefix; "" when s
// is not an IP address.
func CleanIP(s string) string {
	s = strings.TrimSpace(s)
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone("").String()
	}
	a, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"))
	if err != nil {
		return ""
	}
	return a.Unmap().WithZone("").String()
}

const combinedTime = "02/Jan/2006:15:04:05 -0700"

// ParseCombined parses one nginx/Apache "combined" log line:
//
//	ip - user [10/Oct/2026:13:55:36 +0000] "GET /path HTTP/1.1" 200 123 "referer" "user agent"
//
// Quotes inside quoted fields may be backslash-escaped (nginx writes \x22 or \").
func ParseCombined(line string) (Record, bool) {
	var rec Record
	// The time is the first [...] that holds one: the user before it may have brackets of its own.
	var ts time.Time
	rest := line
	for ts.IsZero() {
		_, after, ok := strings.Cut(rest, "[")
		if !ok {
			return rec, false
		}
		at, end, _ := strings.Cut(after, "]")
		if t, err := time.Parse(combinedTime, at); err == nil {
			ts, after = t, end
		}
		rest = after
	}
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
	return Record{TS: ts.UnixMilli(), UA: ua, Path: parts[1], Status: status, IP: CleanIP(ip), Method: parts[0]}, true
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
		Method   string              `json:"method"`
		URI      string              `json:"uri"`
		RemoteIP string              `json:"remote_ip"`
		ClientIP string              `json:"client_ip"`
		Headers  map[string][]string `json:"headers"`
	} `json:"request"`
}

// caddyLayouts are Caddy's time_format values that write text: rfc3339 and rfc3339_nano, iso8601, wall (Caddy
// writes it in UTC) and common_log. time.Parse accepts fractional seconds after each of them.
var caddyLayouts = []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006/01/02 15:04:05", combinedTime}

// maxUnixMs is the year 10000.
const maxUnixMs = 253_402_300_800_000

// caddyTime reads a Caddy "ts" as unix ms: seconds (the default), milliseconds or nanoseconds, told apart by size,
// or text.
func caddyTime(raw json.RawMessage) (int64, bool) {
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		switch {
		case n < 1e11:
			n *= 1e3
		case n >= 1e17:
			n /= 1e6
		case n >= 1e14: // microseconds
			n /= 1e3
		}
		return int64(n), n > 0 && n < maxUnixMs
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return 0, false
	}
	for _, layout := range caddyLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli(), true
		}
	}
	return 0, false
}

// ParseCaddyJSON parses one Caddy JSON access log entry with any of Caddy's time formats.
func ParseCaddyJSON(line []byte) (Record, bool) {
	var l caddyLine
	if err := json.Unmarshal(line, &l); err != nil || l.Request.URI == "" || l.Status == 0 {
		return Record{}, false
	}
	ts, ok := caddyTime(l.TS)
	if !ok {
		return Record{}, false
	}
	var ua string
	for k, v := range l.Request.Headers {
		if strings.EqualFold(k, "User-Agent") && len(v) > 0 {
			ua = v[0]
		}
	}
	ip := CleanIP(l.Request.ClientIP)
	if ip == "" {
		ip = CleanIP(l.Request.RemoteIP)
	}
	return Record{TS: ts, UA: ua, Path: l.Request.URI, Status: l.Status, IP: ip, Method: l.Request.Method}, true
}

// maxLine caps one log line; longer lines are skipped.
const maxLine = 64 << 10

// The static files the server hook leaves out (packages/trail-analytics/src/crawl/filter.ts), except .pdf and .zip:
// a document in a log is a page the crawler read.
var (
	assetDirs = []string{"/_next/static/", "/_next/image", "/_astro/", "/_t/"}
	assetExts = map[string]bool{"js": true, "mjs": true, "css": true, "map": true, "png": true, "jpg": true, "jpeg": true,
		"gif": true, "webp": true, "avif": true, "svg": true, "ico": true, "woff": true, "woff2": true, "ttf": true,
		"otf": true, "mp4": true, "webm": true, "mp3": true, "wav": true}
)

// isAsset reports whether r fetched a static file.
func isAsset(r Record) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	p := cleanPath(r.Path)
	for _, dir := range assetDirs {
		if strings.HasPrefix(p, dir) {
			return true
		}
	}
	return assetExts[strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))]
}

// ScanOptions says how Scan reads an access log.
type ScanOptions struct {
	Format string        // "combined" (or "") or "caddy"
	Since  int64         // unix ms: records at or before it are skipped
	Batch  int           // records per emit; after an emit cut short, the next one ends where it would have ended
	Every  time.Duration // for a live log: emit what has arrived this often; 0 = only full batches
	// Unreadable, if set, is called once while a live log runs and none of its lines could be read.
	Unreadable func(error)
}

// ScanStats counts lines read, lines that are not in the format, records emitted, and records of crawlers left out
// because they are not newer than ScanOptions.Since.
type ScanStats struct {
	Lines, Bad, Kept, Old int
	Stopped               bool // ctx ended before the log did
}

// FormatError says that no line of a log was in the format.
type FormatError struct {
	Lines  int
	Format string
}

func (e FormatError) Error() string {
	hint := "for a Caddy JSON log pass --format caddy; an nginx or Apache log must be in the combined format, which has the user agent"
	if e.Format == "caddy" {
		hint = "for an nginx or Apache log pass --format combined"
	}
	return fmt.Sprintf("none of the %d lines is in the %s format: %s", e.Lines, e.Format, hint)
}

// Scan reads an access log, plain or gzip, and calls emit with batches of records that match the catalogue and are
// newer than o.Since. When ctx ends, it emits what it has and returns without an error. A log with lines of which
// none could be read is a FormatError.
func Scan(ctx context.Context, r io.Reader, o ScanOptions, emit func([]Record) error) (ScanStats, error) {
	var parse func(string) (Record, bool)
	if o.Format == "" {
		o.Format = "combined"
	}
	switch o.Format {
	case "combined":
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
	var lines, bad, good, old atomic.Int64
	var readErr error // set before recs is closed
	go func() {
		defer close(recs)
		readErr = readLines(r, func(line string, tooLong bool) bool {
			lines.Add(1)
			if line == "" && !tooLong {
				return true
			}
			rec, ok := parse(line)
			if !ok {
				bad.Add(1)
				return true
			}
			good.Add(1)
			if _, _, _, known := Lookup(rec.UA); !known || isAsset(rec) {
				return true
			}
			if rec.TS <= o.Since {
				old.Add(1)
				return true
			}
			rec.Method = "" // only signed lines carry it, and older servers refuse it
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
	unreadable := func() error {
		if n := bad.Load(); n > 0 && good.Load() == 0 {
			return FormatError{Lines: int(n), Format: o.Format}
		}
		return nil
	}
	buf := make([]Record, 0, o.Batch)
	flush := func() error {
		st.Lines, st.Bad, st.Old = int(lines.Load()), int(bad.Load()), int(old.Load())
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
				if err == nil {
					err = unreadable()
				}
				return st, err
			}
			if buf = append(buf, rec); (st.Kept+len(buf))%o.Batch != 0 {
				continue
			}
		case <-tick:
			if err := unreadable(); err != nil && o.Unreadable != nil {
				o.Unreadable(err)
				o.Unreadable = nil
			}
		case <-ctx.Done():
			st.Stopped = true
			for len(recs) > 0 {
				if rec, ok := <-recs; ok {
					buf = append(buf, rec)
				}
			}
			if err := flush(); err != nil {
				return st, err
			}
			return st, unreadable()
		}
		if err := flush(); err != nil {
			return st, err
		}
	}
}

// readLines calls line for each line of r until it returns false. Lines over maxLine come as "" and tooLong.
func readLines(r io.Reader, line func(s string, tooLong bool) bool) error {
	br := bufio.NewReaderSize(r, maxLine)
	if magic, _ := br.Peek(2); string(magic) == "\x1f\x8b" {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return fmt.Errorf("read log: %w", err)
		}
		br = bufio.NewReaderSize(zr, maxLine)
	}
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
