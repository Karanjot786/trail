// Package enrich derives device, geo, route, env and URL fields for ingested events.
package enrich

import (
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mileusna/useragent"
)

// ParseUA maps a User-Agent to device (desktop|mobile|tablet), browser, os and a bot flag.
func ParseUA(ua string) (device, browser, os string, bot bool) {
	p := useragent.Parse(ua)
	lower := strings.ToLower(ua)
	bot = p.Bot || p.Name == useragent.HeadlessChrome ||
		strings.Contains(lower, "headless") || strings.Contains(lower, "webdriver")

	device = "desktop"
	switch {
	case p.Tablet:
		device = "tablet"
	case p.Mobile:
		device = "mobile"
	}

	os = p.OS
	switch os {
	case useragent.MacOS:
		os = "Mac"
	case useragent.Linux:
		os = "GNU/Linux"
	}
	browser = p.Name
	// For a user agent it knows nothing about, the parser returns all of it. An app can put a
	// name or an id there, so only what looks like a product name is kept.
	if browser != "" && (browser == ua || strings.Contains(browser, "@")) {
		browser = "Other"
	}
	return device, browser, os, bot
}

var (
	// Not after an "@": "/@jane@mastodon.social" is a profile page.
	reEmail   = regexp.MustCompile(`(^|[/;:=,?&#])[^/;:=,?&#@\s]+?(?:@|%40)([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,})`)
	reFile    = regexp.MustCompile(`^[vV]?\d+\.\d+[.-]|^\d+(?:\.\d+)?x\.(?i:png|jpe?g|webp|avif|gif)$`) // jquery@3.6.0.min.js and logo@2x.png are files, jane@163.com a person
	reJWT     = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)?`)
	reJavaSID = regexp.MustCompile(`(?i);jsessionid=[^/;?#]*`)
)

// Mask replaces what identifies a person in the path of an address by its form alone: email
// addresses and signed tokens (JWT), and it drops Java session ids.
func Mask(path string) string {
	path = reJavaSID.ReplaceAllString(path, "")
	path = reJWT.ReplaceAllString(path, "[token]")
	return reEmail.ReplaceAllStringFunc(path, func(m string) string {
		g := reEmail.FindStringSubmatch(m)
		if reFile.MatchString(g[2]) {
			return m
		}
		return g[1] + "[email]"
	})
}

var (
	reNum  = regexp.MustCompile(`^\d+$`)
	reUUID = regexp.MustCompile(`^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reHex  = regexp.MustCompile(`^(?i)[0-9a-f]{16,}$`)
)

// DeriveRoute collapses numeric, UUID and long-hex path segments to ":id".
func DeriveRoute(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if reNum.MatchString(s) || reUUID.MatchString(s) || reHex.MatchString(s) {
			segs[i] = ":id"
		}
	}
	return strings.Join(segs, "/")
}

// DeriveEnv returns given if set; otherwise production for the configured
// domain, development for local hosts, and preview for anything else.
func DeriveEnv(host, configuredDomain, given string) string {
	if given != "" {
		return given
	}
	h := bareHost(host)
	switch {
	case h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local"):
		return "development"
	case isLoopbackOrPrivate(h):
		return "development"
	}
	d := bareHost(configuredDomain)
	switch {
	case d == "":
		return "preview"
	case h == d:
		return "production"
	case strings.HasSuffix(h, "."+d):
		for _, l := range strings.Split(strings.TrimSuffix(h, "."+d), ".") {
			if stagingLabel(l) {
				return "preview"
			}
		}
		return "production"
	}
	return "preview"
}

func stagingLabel(l string) bool {
	switch l {
	case "staging", "stage", "preview", "dev", "test", "qa", "uat", "sandbox":
		return true
	}
	return strings.HasPrefix(l, "pr-") || strings.HasPrefix(l, "preview-") || strings.HasPrefix(l, "staging-")
}

func isLoopbackOrPrivate(h string) bool {
	addr, err := netip.ParseAddr(h)
	return err == nil && (addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified())
}

// bareHost lowercases, strips a port and a leading "www.".
func bareHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimPrefix(h, "www.")
}

// ParseURL splits a page URL into host (with port, lowercased), query-free
// path and utm_{source,medium,campaign,term,content}.
func ParseURL(u string) (host, path string, utm [5]string) {
	p, err := url.Parse(u)
	if err != nil {
		return "", "", utm
	}
	host = strings.ToLower(p.Host)
	path = p.Path
	if path == "" {
		path = "/"
	}
	// Hash-router pages (#/x, #!/x) keep their route; plain anchors are ignored.
	if strings.HasPrefix(p.Fragment, "/") || strings.HasPrefix(p.Fragment, "!/") {
		path += "#" + strings.SplitN(p.Fragment, "?", 2)[0]
	}
	q := p.Query()
	for i, k := range [5]string{"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content"} {
		utm[i] = q.Get(k)
	}
	return host, path, utm
}

// DecodePath writes a path from a server log the way ParseURL gives a page's: without percent-encoding,
// so /@ann and /%40ann are one page. What is not valid encoding stays as it is.
func DecodePath(p string) string {
	if !strings.Contains(p, "%") {
		return p
	}
	if d, err := url.PathUnescape(p); err == nil && utf8.ValidString(d) {
		return d
	}
	return p
}

// RefHost returns the referrer's host without "www.", or "" when empty,
// unparseable, or a self-referral.
func RefHost(ref, selfHost string) string {
	if ref == "" {
		return ""
	}
	p, err := url.Parse(ref)
	if err != nil || p.Hostname() == "" {
		return ""
	}
	h := bareHost(p.Hostname())
	if h == bareHost(selfHost) {
		return ""
	}
	return h
}
