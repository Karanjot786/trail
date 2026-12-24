package install

import (
	"context"
	"fmt"
	"strings"

	"trail/internal/crawlers"
)

const robotsLabel = "AI crawlers may read your site"

// robotsBlocked returns the bots that robots.txt does not let fetch "/".
// RFC 9309: a bot obeys the group naming it (case-insensitive), else the "*"
// group; the longest rule that applies wins, Allow on a tie.
func robotsBlocked(txt string, bots []string) []string {
	type rules struct{ disallow, allow int } // length of the longest rule that applies to "/"
	groups := map[string]rules{}
	var cur []string // the agents of the group being read, and g its rules
	var g rules
	inRules := false
	endGroup := func() { // once per group, so a file with many agents and many rules stays cheap
		for _, a := range cur {
			if inRules {
				old := groups[a]
				groups[a] = rules{max(old.disallow, g.disallow), max(old.allow, g.allow)}
			}
		}
		cur, g, inRules = nil, rules{}, false
	}
	for line := range strings.SplitSeq(txt, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "user-agent":
			if inRules {
				endGroup()
			}
			cur = append(cur, strings.ToLower(v))
		case "disallow":
			inRules = true
			g.disallow = max(g.disallow, rootRule(v))
		case "allow":
			inRules = true
			g.allow = max(g.allow, rootRule(v))
		}
	}
	endGroup()
	var out []string
	for _, b := range bots {
		g, ok := groups[strings.ToLower(b)]
		if !ok {
			g = groups["*"]
		}
		if g.disallow > g.allow {
			out = append(out, b)
		}
	}
	return out
}

// rootRule is the length of a robots.txt rule when it applies to "/", else 0:
// "*" is any text and a final "$" marks the end.
func rootRule(v string) int {
	p := strings.TrimLeft(strings.TrimSuffix(v, "$"), "*")
	if v != "" && (p == "" || strings.Trim(p, "*") == "/") {
		return len(v)
	}
	return 0
}

// robotsCheck warns when robots.txt turns AI crawlers away. It never fails:
// a missing file or a fetcher without path support read as "no rules". A site that does not answer
// says nothing about its rules, so that is not a pass.
func robotsCheck(ctx context.Context, f Fetcher, host string) CheckItem {
	ok := item("robots", robotsLabel, "pass", CodeOK, "No robots.txt rules for AI crawlers found.", "")
	pf, can := f.(PathFetcher)
	if !can {
		return ok
	}
	p, err := pf.FetchPath(ctx, host, "/robots.txt")
	if err != nil {
		return item("robots", robotsLabel, "pending", CodeFetchFailed, "Could not read https://"+host+"/robots.txt.", "")
	}
	if p.Status != 200 {
		return ok
	}
	blocked := robotsBlocked(string(p.Body), crawlers.Names())
	if len(blocked) == 0 {
		return ok
	}
	shown := blocked
	more := ""
	if len(shown) > 3 {
		shown, more = shown[:3], ", …"
	}
	return item("robots", robotsLabel, "warn", CodeRobotsBlocksAI,
		fmt.Sprintf("robots.txt disallows %d AI crawlers (%s%s). Crawler tracking will show little for them.", len(blocked), strings.Join(shown, ", "), more),
		`If you use Cloudflare, check Security → Bots → "Manage your robots.txt" (managed robots.txt adds these rules). Otherwise edit robots.txt.`)
}
