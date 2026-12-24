// Package auth guards the dashboard with a single password and a signed session cookie.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	cookieName = "trail_session"
	ttl        = 30 * 24 * time.Hour
	failDelay  = 300 * time.Millisecond // slows password guessing
)

// Auth checks the owner password and issues/verifies HMAC-signed cookies.
type Auth struct {
	pwHash [32]byte
	secret []byte
	now    func() time.Time
	bearer bearer

	lim      loginLimiter
	clientIP func(*http.Request) string // the visitor's address, not the proxy's
	sleep    func(time.Duration)
}

// New returns an Auth for password. secret signs cookies; a random per-boot
// secret means a restart logs the owner out.
func New(password string, secret []byte) *Auth {
	return NewHashed(sha256.Sum256([]byte(password)), secret)
}

// NewHashed is New for a password known only by its SHA-256, such as the one
// Trail generates on first start when TRAIL_PASSWORD is unset.
func NewHashed(pwHash [32]byte, secret []byte) *Auth {
	return &Auth{pwHash: pwHash, secret: secret, now: time.Now, sleep: time.Sleep, clientIP: remoteHost}
}

func remoteHost(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

// SetClientIP sets how Login finds the client address that failed logins are
// counted against; behind a proxy it should return the forwarded visitor.
func (a *Auth) SetClientIP(f func(*http.Request) string) { a.clientIP = f }

// Login handles POST /api/login {"password": "..."}: 204 plus cookie, or 401,
// or 429 when the client is locked, or 403 when another website sent it.
func (a *Auth) Login(w http.ResponseWriter, r *http.Request) {
	// Before anything is counted: a page the owner visits must not be able to
	// spend the owner's attempts.
	if fromOtherSite(r) {
		http.Error(w, "log in from Trail's own page, with Content-Type application/json", http.StatusForbidden)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	got := sha256.Sum256([]byte(body.Password))
	right := body.Password != "" && subtle.ConstantTimeCompare(got[:], a.pwHash[:]) == 1
	ls := limits(a.clientIP(r))
	now := a.now()
	ok, retry, full := a.lim.attempt(ls, right, now)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		http.Error(w, "too many failed logins", http.StatusTooManyRequests)
		return
	}
	if !right {
		log.Printf("auth: failed login from %s", ls[0].key)
		if full != "" {
			log.Printf("auth: login locked for %s for %s", full, failWindow)
		}
		// Only this request waits. No lock is held, so no other login does.
		a.sleep(a.lim.delay(now))
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	exp := a.now().Add(ttl)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    a.sign(exp.Unix()),
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(ttl / time.Second),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// fromOtherSite reports whether a browser sent r for a page that is not
// Trail's own. A page can post text/plain or a form anywhere without asking,
// but application/json needs a CORS preflight, which Trail never approves.
// Clients that are not browsers send neither header and are not affected.
func fromOtherSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return true
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return r.Header.Get("Origin") != "" && mt != "application/json"
}

// Logout handles POST /api/logout behind Require: it takes the session cookie off this browser. Behind
// Require because the cookie is SameSite=Strict, so another website cannot sign the owner out. A copy of
// the cookie kept elsewhere stays valid until it expires or the password changes.
func (a *Auth) Logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// Require rejects requests without a valid, unexpired session cookie with 401.
func (a *Auth) Require(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !a.valid(c.Value) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// sign returns "<expiry>.<hex hmac-sha256("ok|<expiry>|<hex pwHash>")>", so a
// new password invalidates every older cookie.
func (a *Auth) sign(exp int64) string {
	e := strconv.FormatInt(exp, 10)
	return e + "." + hex.EncodeToString(a.mac(e))
}

func (a *Auth) mac(exp string) []byte {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte("ok|" + exp + "|" + hex.EncodeToString(a.pwHash[:])))
	return m.Sum(nil)
}

func (a *Auth) valid(v string) bool {
	e, sig, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil || !hmac.Equal(got, a.mac(e)) {
		return false
	}
	exp, err := strconv.ParseInt(e, 10, 64)
	return err == nil && a.now().Unix() < exp
}
