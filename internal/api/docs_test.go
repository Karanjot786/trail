package api_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The read API page names every report route, and the metrics and dimensions it takes (#274).
func TestReadAPIPageNamesEveryRoute(t *testing.T) {
	b, err := os.ReadFile("../../site/docs/api/read-api.md")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	src, err := os.ReadFile("reports.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`"GET /api/([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 20 {
		t.Fatalf("found %d routes in reports.go", len(routes))
	}
	for _, r := range routes {
		if !strings.Contains(page, "| `GET /api/v1/"+r[1]+"` |") {
			t.Errorf("GET /api/v1/%s is not on the page", r[1])
		}
	}
	for _, word := range strings.Fields(`range from to cmp env tz f actor conv limit offset sort format
		visitors pageviews sessions duration bounce conversion revenue
		path route host entry exit referrer source channel ai_source utm_source utm_medium utm_campaign utm_term utm_content
		country region city device browser os event goal dow hour`) {
		if !strings.Contains(page, "`"+word+"`") {
			t.Errorf("%s is not on the page", word)
		}
	}
	for _, wrong := range []string{"newest first, each with `{sessionId", "| the last 24 hours |"} {
		if strings.Contains(page, wrong) {
			t.Errorf("the page still says %q", wrong)
		}
	}
}
