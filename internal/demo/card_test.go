package demo

import (
	"fmt"
	"os"
	"regexp"
	"testing"
)

// The demo card in the dashboard's sidebar says how much history the demo holds (#346). It serves both the
// static demo and TRAIL_DEMO=1, whose zone is the server's, so it names no zone.
func TestSidebarDemoCard(t *testing.T) {
	src, err := os.ReadFile("../../web/src/shell/Sidebar.tsx")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<p>(Fictional sites[^<]*)</p>`).FindSubmatch(src)
	if m == nil {
		t.Fatal("no demo card in Sidebar.tsx")
	}
	want := fmt.Sprintf("Fictional sites, %d days of history. Live is simulated.", days)
	if string(m[1]) != want {
		t.Errorf("the demo card says %q, want %q", m[1], want)
	}
}
