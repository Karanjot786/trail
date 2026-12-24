package mcp

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"testing"
)

// The landing page and the README say how many tools /mcp has (#340).
func TestPublishedToolCount(t *testing.T) {
	h, _ := setup(t)
	_, out := rpc(t, h, "tools/list", map[string]any{})
	var res struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal(out.Result, &res); err != nil || len(res.Tools) == 0 {
		t.Fatalf("tools/list: %v %s", err, out.Result)
	}
	for file, pattern := range map[string]string{
		"../../site/src/copy/landing.ts": `mcpTools: (\d+)`,
		"../../README.md":                `with (\d+) tools`,
	} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s: no tool count", file)
		}
		if n, _ := strconv.Atoi(string(m[1])); n != len(res.Tools) {
			t.Errorf("%s says %d tools, /mcp has %d", file, n, len(res.Tools))
		}
	}
}
