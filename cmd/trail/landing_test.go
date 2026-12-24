package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// The landing page states the size of the server binary under "Measured, not promised" (#331).
// It is built here as scripts/build-release.sh builds it, for this machine.
func TestLandingBinarySizeClaim(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the server")
	}
	src, err := os.ReadFile("../../site/src/copy/landing.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`binaryMB: '(\d+) MB'`).FindSubmatch(src)
	if m == nil {
		t.Fatal("landing.ts has no binaryMB fact")
	}
	claim, _ := strconv.ParseFloat(string(m[1]), 64)
	bin := filepath.Join(t.TempDir(), "trail")
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	st, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	// Targets and the embedded dashboard differ by a megabyte or two.
	if got := float64(st.Size()) / 1e6; got < claim*0.85 || got > claim*1.15 {
		t.Errorf("the binary is %.1f MB; the landing page says %.0f MB", got, claim)
	}
}
