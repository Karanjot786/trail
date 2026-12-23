package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"trail/internal/crawlers"
	"trail/internal/sites"
	"trail/internal/store"
)

// Remote batches stay under the endpoint's 1 MiB and 10,000-line limits.
const (
	remoteBatchBytes = 900 << 10
	remoteBatchLines = 5000
)

// crawlFlushEvery is how long a crawler line from a pipe may wait before it is stored or shipped. Tests shorten it.
var crawlFlushEvery = 5 * time.Second

// runCrawlers runs `trail crawlers import`: it reads an access log, keeps the
// AI crawler requests and stores them in TRAIL_DB, or ships them to a remote
// Trail with --url and --token.
func runCrawlers(args []string, stdin io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] != "import" {
		return errors.New("usage: trail crawlers import --site ID [--format combined|caddy] [--since auto|RFC3339] [--url URL --token T] FILE|-")
	}
	fs := flag.NewFlagSet("crawlers import", flag.ContinueOnError)
	site := fs.String("site", "", "site id")
	format := fs.String("format", "combined", "log format: combined (nginx/Apache) or caddy (JSON)")
	sinceFlag := fs.String("since", "auto", "skip records at or before this time: auto (newest stored record) or RFC 3339")
	remote := fs.String("url", "", "base URL of a remote Trail (ships over HTTPS instead of writing TRAIL_DB)")
	token := fs.String("token", "", "crawl-scoped API token for --url (or TRAIL_TOKEN)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *site == "" || fs.NArg() != 1 {
		return errors.New("crawlers import: need --site and one FILE (or - for stdin)")
	}
	in := stdin
	every := crawlFlushEvery
	if name := fs.Arg(0); name != "-" {
		every = 0
		f, err := os.Open(name)
		if err != nil {
			return fmt.Errorf("crawlers import: %w", err)
		}
		defer f.Close()
		in = f
	}

	var since int64
	if *sinceFlag != "auto" {
		t, err := time.Parse(time.RFC3339, *sinceFlag)
		if err != nil {
			return fmt.Errorf("--since: want auto or RFC 3339: %w", err)
		}
		since = t.UnixMilli()
	}

	// Ctrl-C and a service stop end the import after what was read is stored. A second signal ends it at once.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)

	batch := 1000
	var emit func([]crawlers.Record) error
	if *remote != "" {
		if *sinceFlag == "auto" {
			return errors.New("--since auto reads the local database; with --url pass --since RFC3339")
		}
		tok := *token
		if tok == "" {
			tok = os.Getenv("TRAIL_TOKEN")
		}
		if tok == "" {
			return errors.New("--url needs --token (or TRAIL_TOKEN)")
		}
		sh, err := newShipper(*remote, *site, tok, out)
		if err != nil {
			return err
		}
		emit, batch = sh.ship, remoteBatchLines
	} else {
		st, err := store.Open(env("TRAIL_DB", "trail.db"))
		if err != nil {
			return err
		}
		defer st.Close()
		reg, err := sites.Open(st.DB())
		if err != nil {
			return err
		}
		if _, ok := reg.Get(*site); !ok {
			return fmt.Errorf("unknown site %q", *site)
		}
		if *sinceFlag == "auto" {
			if since, err = crawlers.LastTS(st.DB(), *site); err != nil {
				return err
			}
		}
		emit = func(recs []crawlers.Record) error {
			_, err := crawlers.Ingest(st.DB(), *site, recs, nil) // local import: no list fetch, unverified
			return err
		}
	}
	st, err := crawlers.Scan(ctx, in, crawlers.ScanOptions{Format: *format, Since: since, Batch: batch, Every: every,
		Unreadable: func(err error) { fmt.Fprintf(out, "trail: %v\n", err) }}, emit)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "read %d lines, kept %d AI crawler requests for %s\n", st.Lines, st.Kept, *site)
	switch st.Bad {
	case 0:
	case 1:
		fmt.Fprintf(out, "1 line was not in the %s format\n", *format)
	default:
		fmt.Fprintf(out, "%d lines were not in the %s format\n", st.Bad, *format)
	}
	return nil
}

// shipper posts records to a remote /api/v1/crawls as NDJSON batches. It
// sends each crawler's IP so the remote can verify it; an older remote that
// rejects the field gets the batch again without IPs, and so does every
// later batch.
type shipper struct {
	endpoint, token string
	client          *http.Client
	out             io.Writer
	noIP            bool
}

// oldRemote is the 400 body an older Trail sends for an unknown field.
const oldRemote = "want {ts, ua, path, status}"

func newShipper(base, site, token string, out io.Writer) (*shipper, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("--url: want https://host")
	}
	q := url.Values{"site": {site}}
	return &shipper{
		endpoint: u.String() + "/api/v1/crawls?" + q.Encode(),
		token:    token,
		out:      out,
		client:   &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// ship posts recs, split so that no request is over remoteBatchBytes.
func (s *shipper) ship(recs []crawlers.Record) error {
	for len(recs) > 0 {
		n, err := s.shipSome(recs)
		if errors.Is(err, errOldRemote) && !s.noIP {
			s.noIP = true
			fmt.Fprintln(s.out, "trail: the remote Trail is older and ignores crawler IPs; upgrade it to verify crawlers")
			continue
		}
		if err != nil {
			return err
		}
		recs = recs[n:]
	}
	return nil
}

// shipSome posts as many of recs as fit in one request and returns how many.
func (s *shipper) shipSome(recs []crawlers.Record) (int, error) {
	var buf bytes.Buffer
	n := 0
	for _, r := range recs {
		if s.noIP {
			r.IP = ""
		}
		b, err := json.Marshal(r)
		if err != nil {
			return 0, err
		}
		if n > 0 && buf.Len()+len(b)+1 > remoteBatchBytes {
			break
		}
		buf.Write(b)
		buf.WriteByte('\n')
		n++
	}
	return n, s.post(buf.Bytes())
}

var errOldRemote = errors.New("remote rejects crawler IPs")

func (s *shipper) post(body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("Authorization", "Bearer "+s.token)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("ship crawls: %w", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode == http.StatusBadRequest && strings.Contains(string(msg), oldRemote) {
		return fmt.Errorf("ship crawls: %w: %s", errOldRemote, strings.TrimSpace(string(msg)))
	}
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("ship crawls: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}
