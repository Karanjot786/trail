package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Token is an API token's identity: one from TRAIL_API_TOKENS (FromEnv, every
// site) or one created in the dashboard. Scope is read, notes, write or crawl;
// Site "" means every site.
type Token struct {
	ID, Name, Scope, Site string
	FromEnv               bool
}

type ctxKey struct{}

// WithToken returns ctx carrying t (TokenFrom reads it back).
func WithToken(ctx context.Context, t Token) context.Context {
	return context.WithValue(ctx, ctxKey{}, t)
}

// TokenFrom returns the bearer token that authenticated the request, if any.
func TokenFrom(ctx context.Context) (Token, bool) {
	t, ok := ctx.Value(ctxKey{}).(Token)
	return t, ok
}

const (
	minTokenLen = 24
	rateLimit   = 300 // requests per minute per token
	// Crawl reports have their own bucket: the site hook sends about one small report per crawler request. A report
	// costs 1, and up to crawlMaxCost by size, so full 1 MiB bodies stay at 300 a minute.
	crawlLimit   = 6000
	crawlMaxCost = crawlLimit / rateLimit
	crawlMaxBody = 1 << 20
)

// ParseTokens parses "name:token:scope,..." into token→Token. Errors name the
// entry by position and name, never by token value.
func ParseTokens(s string) (map[string]Token, error) {
	toks := map[string]Token{}
	names := map[string]bool{}
	i := 0
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		i++
		f := strings.Split(part, ":")
		if len(f) != 3 || strings.TrimSpace(f[0]) == "" {
			return nil, fmt.Errorf("TRAIL_API_TOKENS: entry %d: want name:token:scope", i)
		}
		name, tok, scope := strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2])
		switch {
		case len(tok) < minTokenLen:
			return nil, fmt.Errorf("TRAIL_API_TOKENS: token %q: must be at least %d chars", name, minTokenLen)
		case scope != "read" && scope != "write":
			return nil, fmt.Errorf("TRAIL_API_TOKENS: token %q: scope must be read or write", name)
		case names[name]:
			return nil, fmt.Errorf("TRAIL_API_TOKENS: duplicate name %q", name)
		}
		if _, dup := toks[tok]; dup {
			return nil, fmt.Errorf("TRAIL_API_TOKENS: token %q reuses another entry's token", name)
		}
		names[name] = true
		toks[tok] = Token{ID: "env:" + name, Name: name, Scope: scope, FromEnv: true}
	}
	return toks, nil
}

type apiToken struct {
	hash [32]byte
	Token
}

type bucket struct {
	left float64
	at   time.Time
}

// bearer holds the configured API tokens and their rate-limit buckets.
type bearer struct {
	mu      sync.Mutex
	tokens  []apiToken
	buckets map[string]*bucket // by token id
	extra   func(string) (Token, bool)
}

// EnvTokens returns the TRAIL_API_TOKENS identities (never the secrets), sorted by name.
func (a *Auth) EnvTokens() []Token {
	a.bearer.mu.Lock()
	defer a.bearer.mu.Unlock()
	out := make([]Token, 0, len(a.bearer.tokens))
	for _, t := range a.bearer.tokens {
		out = append(out, t.Token)
	}
	slices.SortFunc(out, func(x, y Token) int { return strings.Compare(x.Name, y.Name) })
	return out
}

// SetLookup installs a second token source (the api_tokens table), consulted
// with the plaintext token when no env token matches.
func (a *Auth) SetLookup(fn func(plain string) (Token, bool)) {
	a.bearer.mu.Lock()
	defer a.bearer.mu.Unlock()
	a.bearer.extra = fn
}

// API guards the bearer surfaces (/api/v1/* and /mcp) with the scope matrix of
// plan §0.12: read → GET /api/v1/* and /mcp; notes → read plus POST/DELETE
// /api/v1/notes; write → everything; crawl → POST /api/v1/crawls only. The
// token is put in the request context (TokenFrom); site scope is checked by
// the handlers, which know the site.
func (a *Auth) API(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		if !Allowed(t.Scope, r.Method, r.URL.Path) {
			http.Error(w, "forbidden: token scope "+t.Scope+" does not allow this request", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r.WithContext(WithToken(r.Context(), t)))
	})
}

const crawlsPath = "/api/v1/crawls"

// crawlCost is what one crawl report of n bytes (-1: unknown) takes from the crawl bucket.
func crawlCost(n int64) float64 {
	if n < 0 || n > crawlMaxBody {
		n = crawlMaxBody
	}
	return float64(1 + n*(crawlMaxCost-1)/crawlMaxBody)
}

// Allowed applies the scope matrix to one request.
func Allowed(scope, method, path string) bool {
	read := method == http.MethodGet || method == http.MethodHead
	mcp := path == "/mcp" || strings.HasPrefix(path, "/mcp/")
	crawls := path == crawlsPath
	notes := path == "/api/v1/notes" || strings.HasPrefix(path, "/api/v1/notes/")
	switch scope {
	case "write":
		return true
	case "read":
		return mcp || (read && !crawls)
	case "notes":
		return mcp || (read && !crawls) || (notes && (method == http.MethodPost || method == http.MethodDelete))
	case "crawl":
		return crawls && method == http.MethodPost
	}
	return false
}

// authenticate finds the request's token and takes one request from its rate
// bucket, or writes 401/429 and returns false.
func (a *Auth) authenticate(w http.ResponseWriter, r *http.Request) (Token, bool) {
	t, ok := a.lookup(r.Header.Get("Authorization"))
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="trail"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return t, false
	}
	name, limit, cost := t.ID, float64(rateLimit), 1.0
	if r.URL.Path == crawlsPath && Allowed(t.Scope, r.Method, r.URL.Path) {
		name, limit, cost = "crawls:"+t.ID, crawlLimit, crawlCost(r.ContentLength)
	}
	if !a.allow(name, limit, cost) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return t, false
	}
	return t, true
}

// SetTokens installs the API tokens accepted by Bearer.
func (a *Auth) SetTokens(toks map[string]Token) {
	a.bearer.mu.Lock()
	defer a.bearer.mu.Unlock()
	a.bearer.tokens = a.bearer.tokens[:0]
	for tok, t := range toks {
		a.bearer.tokens = append(a.bearer.tokens, apiToken{hash: sha256.Sum256([]byte(tok)), Token: t})
	}
	a.bearer.buckets = map[string]*bucket{}
}

// lookup finds the token in header. Every configured token is compared by
// SHA-256 in constant time, so timing reveals neither which nor how much matched.
func (a *Auth) lookup(header string) (Token, bool) {
	scheme, tok, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || tok == "" {
		return Token{}, false
	}
	h := sha256.Sum256([]byte(tok))
	a.bearer.mu.Lock()
	var found Token
	match := 0
	for _, t := range a.bearer.tokens {
		if subtle.ConstantTimeCompare(h[:], t.hash[:]) == 1 {
			found, match = t.Token, 1
		}
	}
	extra := a.bearer.extra
	a.bearer.mu.Unlock()
	if match == 1 {
		return found, true
	}
	if extra != nil {
		return extra(tok)
	}
	return Token{}, false
}

// allow takes cost from the named bucket, which holds limit and refills it once a minute.
func (a *Auth) allow(name string, limit, cost float64) bool {
	now := a.now()
	a.bearer.mu.Lock()
	defer a.bearer.mu.Unlock()
	b := a.bearer.buckets[name]
	if b == nil {
		b = &bucket{left: limit, at: now}
		a.bearer.buckets[name] = b
	}
	b.left = min(limit, b.left+now.Sub(b.at).Seconds()*limit/60)
	b.at = now
	if b.left < cost {
		return false
	}
	b.left -= cost
	return true
}
