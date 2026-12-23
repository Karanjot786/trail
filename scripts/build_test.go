// Package scripts holds the build scripts; the tests check what builds a release.
package scripts

import (
	"os"
	"regexp"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Releases take their Go version from go.mod and the image from the Dockerfile.
// Both must name the same exact patch release, so that neither ships an old
// standard library (v0.2.0 binaries were built with 1.26.0).
func TestGoVersionIsPinned(t *testing.T) {
	mod := regexp.MustCompile(`(?m)^toolchain go(1\.\d+\.\d+)$`).FindStringSubmatch(read(t, "../go.mod"))
	if mod == nil {
		t.Fatal("go.mod has no toolchain line with an exact patch release")
	}
	img := regexp.MustCompile(`(?m)^FROM .*\bgolang:(\S+)-alpine\b`).FindStringSubmatch(read(t, "../Dockerfile"))
	if img == nil || img[1] != mod[1] {
		t.Errorf("Dockerfile builds with golang %v, go.mod says %s", img, mod[1])
	}
}
