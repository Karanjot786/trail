package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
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

// A failed post is tried again after shipRetryWait, then twice that and so on, for shipGiveUp. So is a write to a
// locked local database, after localRetryWait. Tests shorten them.
var (
	shipRetryWait  = time.Second
	localRetryWait = time.Second
	shipGiveUp     = 5 * time.Minute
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
	sinceFlag := fs.String("since", "auto", "skip records at or before this time: auto (the newest stored record, here or on --url) or RFC 3339")
	remote := fs.String("url", "", "base URL of a remote Trail (ships the records there instead of writing TRAIL_DB)")
	token := fs.String("token", "", "crawl-scoped API token for --url; better set TRAIL_TOKEN, which stays out of the process list and the shell history")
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
	var sh *shipper
	leftOut, why := 0, "an impossible time or status"
	var emit func([]crawlers.Record) error
	if *remote != "" {
		tok := *token
		if tok == "" {
			tok = os.Getenv("TRAIL_TOKEN")
		}
		if tok == "" {
			return errors.New("--url needs --token (or TRAIL_TOKEN)")
		}
		var err error
		if sh, err = newShipper(*remote, *site, tok, out); err != nil {
			return err
		}
		if *sinceFlag == "auto" {
			var ts *int64
			if err := sh.retry(ctx, func() (err error) { ts, err = sh.newest(ctx); return err }); err != nil {
				return err
			}
			if ts == nil {
				return errors.New("the remote Trail is older and cannot say what it has stored: upgrade it, or pass --since RFC3339")
			}
			since = *ts
			// auto would skip what is missing of the newest stored second.
			sh.again = " with --since " + time.UnixMilli(since).UTC().Format(time.RFC3339Nano)
		}
		emit, batch = func(recs []crawlers.Record) error { return sh.ship(ctx, recs) }, remoteBatchLines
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
			kept, err := ingestLocal(ctx, st, *site, recs, out)
			leftOut += len(recs) - kept
			return err
		}
	}
	st, err := crawlers.Scan(ctx, in, crawlers.ScanOptions{Format: *format, Since: since, Batch: batch, Every: every,
		Unreadable: func(err error) { fmt.Fprintf(out, "trail: %v\n", err) }}, emit)
	if err != nil {
		return err
	}
	if sh != nil {
		leftOut, why = sh.leftOut, why+", or a crawler that the remote Trail does not know"
	}
	fmt.Fprintf(out, "read %d lines, kept %d AI crawler requests for %s\n", st.Lines, st.Kept-leftOut, *site)
	switch leftOut {
	case 0:
	case 1:
		fmt.Fprintf(out, "1 AI crawler request was left out: %s\n", why)
	default:
		fmt.Fprintf(out, "%d AI crawler requests were left out: %s\n", leftOut, why)
	}
	if sh != nil && sh.repeats > 0 {
		fmt.Fprintf(out, "%d of them were already stored and are not counted again\n", sh.repeats)
	}
	switch st.Bad {
	case 0:
	case 1:
		fmt.Fprintf(out, "1 line was not in the %s format\n", *format)
	default:
		fmt.Fprintf(out, "%d lines were not in the %s format\n", st.Bad, *format)
	}
	if st.Kept == 0 && st.Old > 0 {
		// auto on a log from before the last import, such as a rotated one, stores nothing: say so.
		at := time.UnixMilli(since).UTC().Format(time.RFC3339)
		fmt.Fprintf(out, "skipped %d AI crawler requests that are not newer than %s", st.Old, at)
		if *sinceFlag == "auto" {
			fmt.Fprint(out, ", the newest one already stored. To import an older log that is not stored yet, name a start with --since")
		}
		fmt.Fprintln(out)
	}
	if name := fs.Arg(0); st.Stopped && name != "-" {
		return fmt.Errorf("crawlers import: stopped before the end of %s; what was read is stored", name)
	}
	return nil
}

// ingestLocal stores recs in the local database, again and again while another process keeps it locked. A failed try
// stores nothing. The addresses are not checked: that would need a download of the lists. It returns how many were kept.
func ingestLocal(ctx context.Context, st *store.Store, site string, recs []crawlers.Record, out io.Writer) (int, error) {
	giveUp := time.Now().Add(shipGiveUp)
	for wait := localRetryWait; ; wait = min(2*wait, 30*time.Second) {
		kept, err := crawlers.Ingest(st.DB(), site, recs, nil)
		if !store.IsBusy(err) || ctx.Err() != nil || time.Now().Add(wait).After(giveUp) {
			return kept, err
		}
		fmt.Fprintf(out, "trail: %v; trying again in %v\n", err, wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done(): // one last try
		}
	}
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
	dedupes         bool   // the remote is known to spot records it has stored before
	last            int64  // the newest record the remote has confirmed, unix ms
	repeats         int    // records the remote had already stored
	leftOut         int    // records the remote did not keep
	again           string // what to add to the command to go on after a failure
	// Each remoteBatchLines records are a batch. A batch goes out in one request or, when a live flush cuts it or it
	// is large, in several. Its id depends on the log alone and pos says where a request starts, so the remote finds
	// what it has stored when the log is sent again, wherever the requests are cut then.
	batch string
	pos   int
}

// oldRemote is the 400 body an older Trail sends for an unknown field.
const oldRemote = "want {ts, ua, path, status}"

func newShipper(base, site, token string, out io.Writer) (*shipper, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("--url: want https://host")
	}
	if ip, _ := netip.ParseAddr(u.Hostname()); u.Scheme == "http" && u.Hostname() != "localhost" && !ip.IsLoopback() {
		fmt.Fprintf(out, "trail: %s has no encryption, so anybody on the way can read the token and the addresses; use https unless the network is private\n", u.Redacted())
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
func (s *shipper) ship(ctx context.Context, recs []crawlers.Record) error {
	for len(recs) > 0 {
		if s.pos == 0 {
			if err := s.newBatch(recs[0]); err != nil {
				return err
			}
		}
		body, n, err := s.encode(recs[:min(len(recs), remoteBatchLines-s.pos)])
		if err != nil {
			return err
		}
		ans, err := s.postAgain(ctx, body)
		if errors.Is(err, errOldRemote) && !s.noIP {
			s.noIP = true
			fmt.Fprintln(s.out, "trail: the remote Trail is older and ignores crawler IPs; upgrade it to verify crawlers")
			continue
		}
		if err != nil {
			return err
		}
		for _, r := range recs[:n] {
			s.last = max(s.last, r.TS)
		}
		s.repeats += ans.Repeats
		s.leftOut += ans.Accepted - ans.Kept - ans.Repeats
		s.pos = (s.pos + n) % remoteBatchLines
		recs = recs[n:]
	}
	return nil
}

// newBatch names the batch that starts with r after the batch before it. So two logs of a site that start with the
// same record share their batches. The remote compares the records to tell them apart, but it cannot always: see
// progress in internal/crawlers.
func (s *shipper) newBatch(r crawlers.Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(append([]byte(s.batch), b...))
	s.batch = hex.EncodeToString(sum[:16])
	return nil
}

// encode writes as many of recs as fit in one request, and says how many.
func (s *shipper) encode(recs []crawlers.Record) (body []byte, n int, err error) {
	for _, r := range recs {
		if s.noIP {
			r.IP = ""
		}
		b, err := json.Marshal(r)
		if err != nil {
			return nil, 0, err
		}
		if n > 0 && len(body)+len(b)+1 > remoteBatchBytes {
			break
		}
		body = append(append(body, b...), '\n')
		n++
	}
	return body, n, nil
}

// retry runs try, again and again while it fails because the remote is down or busy.
func (s *shipper) retry(ctx context.Context, try func() error) error {
	giveUp := time.Now().Add(shipGiveUp)
	for wait := shipRetryWait; ; wait = min(2*wait, 30*time.Second) {
		err := try()
		if !errors.As(err, new(temporaryError)) || ctx.Err() != nil || time.Now().Add(wait).After(giveUp) {
			return err
		}
		fmt.Fprintf(s.out, "trail: %v; trying again in %v\n", err, wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done(): // one last try
		}
	}
}

// postAgain posts body, again and again while the remote is down or busy. After a failure that may have come once
// the batch was stored, it first makes sure that the remote spots repeats.
func (s *shipper) postAgain(ctx context.Context, body []byte) (ans crawlAnswer, err error) {
	unsure := false
	var tmp temporaryError
	err = s.retry(ctx, func() error {
		if unsure && !s.dedupes {
			newest, err := s.newest(ctx)
			if err != nil {
				return err
			}
			if newest == nil {
				upTo := "nothing is stored for sure"
				if s.last > 0 {
					upTo = "stored for sure up to " + time.UnixMilli(s.last).UTC().Format(time.RFC3339) + ", go on from there with --since"
				}
				return fmt.Errorf("ship crawls: a request failed, and the remote Trail is too old to say whether it was stored: %s", upTo)
			}
		}
		var err error
		ans, err = s.post(ctx, s.endpoint, body)
		if errors.As(err, &tmp) {
			unsure = unsure || tmp.unsure
		}
		return err
	})
	if errors.As(err, &tmp) {
		err = fmt.Errorf("%w; run the same command again%s to go on, what is stored is not counted twice", err, s.again)
	}
	return ans, err
}

// newest asks the remote for the time of its newest crawler request (0 = none). It is nil when the remote is too
// old to say; a remote that answers also spots repeated records.
func (s *shipper) newest(ctx context.Context) (*int64, error) {
	ans, err := s.post(ctx, s.endpoint+"&newest=1", nil)
	s.dedupes = ans.Newest != nil
	return ans.Newest, err
}

var errOldRemote = errors.New("remote rejects crawler IPs")

// temporaryError is a failed post worth trying again. unsure: the remote may have stored the batch all the same.
type temporaryError struct {
	msg    string
	unsure bool
}

func (e temporaryError) Error() string { return "ship crawls: " + e.msg }

// crawlAnswer is what the shipper reads of the endpoint's 202; an older remote sends no repeats and no newest.
type crawlAnswer struct {
	Accepted int    `json:"accepted"`
	Kept     int    `json:"kept"`
	Repeats  int    `json:"repeats"`
	Newest   *int64 `json:"newest"`
}

// post sends one batch and returns the answer. It also runs after ctx has ended, to store what was read.
func (s *shipper) post(ctx context.Context, endpoint string, body []byte) (ans crawlAnswer, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ans, err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("Authorization", "Bearer "+s.token)
	if len(body) > 0 {
		req.Header.Set("X-Trail-Batch", s.batch)
		req.Header.Set("X-Trail-Batch-From", strconv.Itoa(s.pos))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return ans, temporaryError{msg: err.Error(), unsure: true}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(b))
	switch code := resp.StatusCode; {
	case code == http.StatusAccepted:
		_ = json.Unmarshal(b, &ans)
		return ans, nil
	case code == http.StatusBadRequest && strings.Contains(msg, oldRemote):
		return ans, fmt.Errorf("ship crawls: %w: %s", errOldRemote, msg)
	case code == http.StatusTooManyRequests || code >= 500:
		return ans, temporaryError{msg: resp.Status + ": " + msg, unsure: code != http.StatusTooManyRequests && code != http.StatusServiceUnavailable}
	}
	return ans, fmt.Errorf("ship crawls: %s: %s", resp.Status, msg)
}
