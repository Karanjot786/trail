package install

import (
	"net/url"
	"slices"
	"strings"

	"trail/internal/sites"
)

const cspLabel = "Your security policy allows Trail"

// cspTarget is a source the page must be allowed to load or call: a named
// host, or the page's own origin.
type cspTarget struct {
	host string // empty means the page itself
}

func (t cspTarget) String() string {
	if t.host == "" {
		return "'self'"
	}
	return "https://" + t.host
}

func resolveTarget(raw string) cspTarget {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return cspTarget{host: strings.ToLower(u.Host)}
	}
	return cspTarget{}
}

// cspCheck reads every enforced Content-Security-Policy (all of them apply,
// W3C CSP3). The tracker's script and its events must each be allowed by
// script-src-elem / script-src / default-src and connect-src / default-src.
func cspCheck(policies []string, t trackerTag, site sites.Site, trailHost string) CheckItem {
	var parsed []map[string][]string
	for _, h := range policies {
		for p := range strings.SplitSeq(h, ",") {
			dirs := map[string][]string{}
			for d := range strings.SplitSeq(p, ";") {
				f := strings.Fields(d)
				if len(f) == 0 {
					continue
				}
				name := strings.ToLower(f[0])
				if _, dup := dirs[name]; !dup { // the first occurrence wins
					dirs[name] = f[1:]
				}
			}
			if len(dirs) > 0 {
				parsed = append(parsed, dirs)
			}
		}
	}
	if len(parsed) == 0 {
		return item("csp", cspLabel, "pass", CodeOK, "No Content-Security-Policy header.", "")
	}

	trail := cspTarget{host: strings.ToLower(trailHost)}
	page := cspTarget{}
	if t.Via == "" {
		return cspUnknownInstall(parsed, trail, page, site)
	}
	src := resolveTarget(t.Src)
	connect := page
	switch {
	case t.API != "":
		connect = resolveTarget(t.API)
	case src.host != "" && sameHost(src.host, trailHost):
		connect = trail
	}
	dynamicOK := t.Via != "tag" || t.Nonce != ""

	blocked, fixes := cspBlocks(parsed, src, connect, site, dynamicOK)
	if len(blocked) > 0 {
		return item("csp", cspLabel, "fail", CodeCSPBlocked,
			"Your Content-Security-Policy "+strings.Join(blocked, " and ")+" does not allow Trail ("+strings.Join(fixes, " or ")+").",
			"Add "+strings.Join(fixes, " or ")+" to "+strings.Join(blocked, " and ")+".")
	}
	return item("csp", cspLabel, "pass", CodeOK, "The Content-Security-Policy allows Trail.", "")
}

// cspBlocks lists the directives that stop a tracker loaded from script and
// posting to connect, and the sources to add.
func cspBlocks(policies []map[string][]string, script, connect cspTarget, site sites.Site, dynamicOK bool) (blocked, fixes []string) {
	add := func(name string, tg cspTarget) {
		if !slices.Contains(blocked, name) {
			blocked = append(blocked, name)
		}
		if f := tg.String(); !slices.Contains(fixes, f) {
			fixes = append(fixes, f)
		}
	}
	for _, dirs := range policies {
		if name, srcs, ok := pick(dirs, "script-src-elem", "script-src", "default-src"); ok && !cspAllowsScript(srcs, script, site.Domain, dynamicOK) {
			add(name, script)
		}
		if name, srcs, ok := pick(dirs, "connect-src", "default-src"); ok && !cspAllows(srcs, connect, site.Domain) {
			add(name, connect)
		}
	}
	return blocked, fixes
}

// cspUnknownInstall judges a page whose tracker the scan could not see (a
// component or inject() adds it in the browser). It may load from this Trail
// or from the site's own domain, and script and events go the same way. Only
// a policy that allows both ways is a pass, and only one that allows neither
// is a failure.
func cspUnknownInstall(policies []map[string][]string, trail, page cspTarget, site sites.Site) CheckItem {
	direct, fixes := cspBlocks(policies, trail, trail, site, true)
	first, _ := cspBlocks(policies, page, page, site, true)
	switch {
	case len(direct) == 0 && len(first) == 0:
		return item("csp", cspLabel, "pass", CodeOK, "The Content-Security-Policy allows Trail.", "")
	case len(direct) > 0 && len(first) > 0:
		return item("csp", cspLabel, "fail", CodeCSPBlocked,
			"Your Content-Security-Policy "+strings.Join(direct, " and ")+" does not allow Trail ("+strings.Join(fixes, " or ")+").",
			"Add "+strings.Join(fixes, " or ")+" to "+strings.Join(direct, " and ")+".")
	case len(direct) > 0:
		return item("csp", cspLabel, "warn", CodeCSPBlocked,
			"Could not tell how this page loads Trail. Your Content-Security-Policy allows a script on your own domain (/t/ or /_t/), but "+strings.Join(direct, " and ")+" blocks one that loads from "+trail.String()+".",
			"If the script loads from "+trail.String()+", add it to "+strings.Join(direct, " and ")+". Otherwise nothing is needed: send a test visit to confirm.")
	}
	return item("csp", cspLabel, "warn", CodeCSPBlocked,
		"Could not tell how this page loads Trail. Your Content-Security-Policy allows a script from "+trail.String()+", but "+strings.Join(first, " and ")+" blocks one on your own domain (/t/ or /_t/), which is the components' default.",
		"If the script or its events use your own domain, add 'self' to "+strings.Join(first, " and ")+". Otherwise nothing is needed: send a test visit to confirm.")
}

func pick(dirs map[string][]string, names ...string) (string, []string, bool) {
	for _, n := range names {
		if v, ok := dirs[n]; ok {
			return n, v, true
		}
	}
	return "", nil, false
}

// cspAllowsScript is cspAllows for a script list. With 'strict-dynamic' host
// sources are ignored and a script is allowed only when a trusted script
// injects it (dynamicOK).
func cspAllowsScript(srcs []string, tg cspTarget, siteHost string, dynamicOK bool) bool {
	if slices.ContainsFunc(srcs, func(s string) bool { return strings.EqualFold(s, "'strict-dynamic'") }) {
		return dynamicOK
	}
	return cspAllows(srcs, tg, siteHost)
}

func cspAllows(srcs []string, tg cspTarget, siteHost string) bool {
	th := tg.host
	for _, s := range srcs {
		s = strings.ToLower(strings.Trim(s, `"`))
		switch {
		case s == "*" || s == "https:":
			return true
		case s == "'self'" && (th == "" || sameSite(strings.Split(th, ":")[0], siteHost)):
			return true
		case s == "'none'" || strings.HasPrefix(s, "'"):
			continue
		}
		host := s
		if strings.Contains(s, "://") {
			u, err := url.Parse(s)
			if err != nil || u.Host == "" || u.Scheme != "https" {
				continue
			}
			host = u.Host
		}
		host, _, _ = strings.Cut(host, "/")
		if th == "" {
			if sameSite(strings.Split(host, ":")[0], siteHost) {
				return true
			}
			continue
		}
		if sameHost(host, th) {
			return true
		}
		if suffix, ok := strings.CutPrefix(host, "*."); ok && strings.HasSuffix(strings.Split(th, ":")[0], "."+suffix) {
			return true
		}
	}
	return false
}
