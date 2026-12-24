package install

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"trail/internal/sites"
)

var (
	scriptTag = regexp.MustCompile(`(?is)<script\b[^>]*>`)
	attrRe    = regexp.MustCompile(`(?is)([a-z][a-z0-9_:-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	trackerJS = regexp.MustCompile(`(?i)(^|/)(_t|t)/t(\.[a-z]+)?\.js(\?|#|$)`)

	// siteProp finds a "site" prop in Next.js RSC flight data, with or without
	// backslash-escaped quotes. nextTag reads the props object around it.
	siteProp = regexp.MustCompile(`\\?"site\\?":\\?"`)
	// flightRef is the client component reference right before a props object:
	// ["$","$L12",null,{ and flightMod its module row: 12:I[id,[chunks],"Analytics"].
	flightRef = regexp.MustCompile(`\\?"\$L([0-9a-f]+)\\?",(?:null|\\?"[^"\\]*\\?"),$`)
	flightMod = regexp.MustCompile(`(?:^|[^0-9a-f])([0-9a-f]+):I\[[^\]]*\],\\?"Analytics\\?"`)

	// Astro's integration injects an inline loader that sets these properties; one written by hand may use setAttribute.
	jsStr    = `("(?:[^"\\]|\\.)*")`
	astroSrc = regexp.MustCompile(`\bs\.src=` + jsStr)
	astroSit = regexp.MustCompile(`\bs\.(?:dataset\.site=|setAttribute\("data-site",)` + jsStr)
	astroAPI = regexp.MustCompile(`\bs\.(?:dataset\.api=|setAttribute\("data-api",)` + jsStr)
)

// trackerTag is what the page says about the Trail tracker.
type trackerTag struct {
	Src, API, Site, Nonce string
	Via                   string // "tag" | "next" | "astro" | "" (nothing found)
	NoSite                bool   // an inline loader whose site id could not be read
	Truncated             bool   // the page goes on after the part that was searched
}

func attrs(tag string) map[string]string {
	m := map[string]string{}
	for _, a := range attrRe.FindAllStringSubmatch(tag, -1) {
		m[strings.ToLower(a[1])] = a[2] + a[3] + a[4]
	}
	return m
}

func unquote(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		if v, err := strconv.Unquote(m[1]); err == nil {
			return v
		}
	}
	return ""
}

// trailProps are the props of trail-analytics' Analytics component.
var trailProps = map[string]bool{"site": true, "src": true, "api": true, "env": true, "dev": true, "route": true, "vitals": true,
	"rage": true, "forms": true, "errors": true, "hash": true, "query": true, "mode": true, "dnt": true}

// nextTags looks for the component's props in the flight data. The page belongs
// to the tracked site and can be hostile, so the work grows with its length
// only: the text is walked once, and an object with many "site" keys is read once.
func nextTags(html string) (trackerTag, bool) {
	var analytics map[string]bool // ids of the modules exported as Analytics, read when first needed
	isAnalytics := func(before string) bool {
		m := flightRef.FindStringSubmatch(before[max(0, len(before)-200):])
		if m == nil {
			return false
		}
		if analytics == nil {
			analytics = map[string]bool{}
			for _, mod := range flightMod.FindAllStringSubmatch(html, -1) {
				analytics[mod[1]] = true
			}
		}
		return analytics[m[1]]
	}
	seen, prev, next, done := 0, -1, 0, -1 // prev and next are the braces around the key, -1 for none
	for _, m := range siteProp.FindAllStringIndex(html, -1) {
		if i := strings.LastIndexAny(html[seen:m[0]], "{}"); i >= 0 {
			prev = seen + i
		}
		seen = m[0]
		if next < m[1] {
			i := strings.IndexAny(html[m[1]:], "{}")
			if i < 0 {
				break
			}
			next = m[1] + i
		}
		if prev < 0 || prev == done || html[prev] != '{' || html[next] != '}' {
			continue
		}
		done = prev
		if t, ok := nextTag(html[prev:next+1], html[m[0]] == '\\', func() bool { return isAnalytics(html[:prev]) }); ok {
			return t, true
		}
	}
	return trackerTag{}, false
}

// nextTag reads a props object with a site, its keys in any order, and fills
// the defaults the component applies (inject in
// packages/trail-analytics/src/index.ts). escaped is whether the object sits
// inside a JavaScript string.
func nextTag(obj string, escaped bool, isAnalytics func() bool) (trackerTag, bool) {
	if escaped && json.Unmarshal([]byte(`"`+obj+`"`), &obj) != nil {
		return trackerTag{}, false
	}
	var p map[string]any
	if json.Unmarshal([]byte(obj), &p) != nil {
		return trackerTag{}, false
	}
	for k := range p {
		if !trailProps[k] {
			return trackerTag{}, false
		}
	}
	str := func(k string) string {
		s, _ := p[k].(string)
		if s == "$undefined" { // how the payload writes a prop passed as undefined
			return ""
		}
		return s
	}
	t := trackerTag{Site: str("site"), Src: str("src"), API: str("api"), Via: "next"}
	if t.Src == "" {
		// Nothing here names a Trail file: another component could take a site
		// prop too, so ask which component this is.
		if !isAnalytics() {
			return trackerTag{}, false
		}
		t.Src = "/_t/t.js"
		if str("mode") == "private" {
			t.Src = "/_t/t.p.js"
		}
	}
	if t.API == "" {
		t.API = t.Src[:strings.LastIndexByte(t.Src, '/')+1] + "e"
	}
	return t, trackerJS.MatchString(t.Src)
}

// findTracker looks for the tracker the way installs ship it: a plain script
// tag, the Next.js component's props in the RSC payload, or Astro's inline loader.
func findTracker(html string) trackerTag {
	for _, tag := range scriptTag.FindAllString(html, -1) {
		a := attrs(tag)
		if trackerJS.MatchString(a["src"]) {
			return trackerTag{Src: a["src"], API: a["data-api"], Site: a["data-site"], Nonce: a["nonce"], Via: "tag"}
		}
	}
	if t, ok := nextTags(html); ok {
		return t
	}
	if src := unquote(astroSrc, html); trackerJS.MatchString(src) {
		return trackerTag{Src: src, Site: unquote(astroSit, html), API: unquote(astroAPI, html), Via: "astro", NoSite: !astroSit.MatchString(html)}
	}
	return trackerTag{}
}

const scriptLabel = "The Trail script is on the page"

// scriptCheck judges the tracker found on the page. received is whether a
// non-bot event has ever arrived: then a script the page scan cannot see
// (it loads in the browser) is fine.
func scriptCheck(t trackerTag, site sites.Site, trailHost string, received bool) CheckItem {
	snippet := fmt.Sprintf(`<script defer src="https://%s/_t/t.js" data-site="%s" data-api="https://%s/_t/e"></script>`, trailHost, site.ID, trailHost)
	if t.Via == "" {
		if t.Truncated {
			part := fmt.Sprintf("The page is larger than %d KB, and this check reads only that much of it.", fetchMaxBody>>10)
			if received {
				return item("script", scriptLabel, "pass", CodeOK, part+" The script is not in that part, but events arrive, so it loads.", "")
			}
			return item("script", scriptLabel, "warn", CodeScriptMissing, part+" No Trail script is in that part; it can come later in the page.",
				"Send a test visit to confirm. If nothing arrives, add this to the page's <head>: "+snippet)
		}
		if received {
			return item("script", scriptLabel, "pass", CodeOK, "The script is not in the server HTML, but events arrive, so it loads in the browser.", "")
		}
		return item("script", scriptLabel, "warn", CodeScriptMissing,
			"No Trail script in the server HTML. Components for React and some frameworks add it in the browser, where this check cannot look.",
			"Send a test visit to confirm. If nothing arrives, add this to the page's <head>: "+snippet)
	}
	if t.NoSite {
		if received {
			return item("script", scriptLabel, "pass", CodeOK, "A script of your own loads Trail, and events arrive.", "")
		}
		return item("script", scriptLabel, "warn", CodeScriptMissing,
			"A script of your own loads Trail, but this check cannot read which site id it sets.",
			`Send a test visit to confirm. If nothing arrives, check that it sets data-site="`+site.ID+`".`)
	}
	if t.Site != site.ID {
		return item("script", scriptLabel, "fail", CodeWrongSiteID,
			fmt.Sprintf("The script says data-site=%q, but this site's id is %q.", t.Site, site.ID),
			`Set data-site="`+site.ID+`".`)
	}
	u, err := url.Parse(t.Src)
	if err == nil && u.Host != "" {
		if !sameHost(u.Host, trailHost) && !sameSite(strings.ToLower(u.Hostname()), site.Domain) {
			return item("script", scriptLabel, "fail", CodeWrongHost,
				fmt.Sprintf("The script loads from %s, not from this Trail (%s).", u.Host, trailHost), "Use: "+snippet)
		}
		if sameHost(u.Host, trailHost) && t.API == "" && !sameHost(trailHost, site.Domain) {
			return item("script", scriptLabel, "fail", CodeAPIMissing,
				"The script has no data-api, so events go to /_t/e on your own site and get a 404.",
				`Add data-api="https://`+trailHost+`/_t/e" to the script tag.`)
		}
	}
	detail := "Found the Trail script with the right site id."
	switch t.Via {
	case "next":
		detail = "Found the Trail component in the page data (it adds the script in the browser)."
	case "astro":
		detail = "Found an inline loader that adds the Trail script, such as the Astro integration's."
	}
	return item("script", scriptLabel, "pass", CodeOK, detail, "")
}

func sameHost(a, b string) bool {
	strip := func(h string) string {
		if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.HasSuffix(h, "]") {
			h = h[:i]
		}
		return strings.ToLower(h)
	}
	return strip(a) == strip(b)
}
