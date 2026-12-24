// Package scripts holds the build scripts; the tests check what builds a release.
package scripts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

// A workflow that publishes must first pass the whole CI workflow on the same
// commit: its publishing job needs a job that calls ci.yml. The image must also
// start before it is pushed.
func TestPublishingWaitsForCI(t *testing.T) {
	publishes := regexp.MustCompile(`gh release create|push: true|npm publish`)
	job := regexp.MustCompile(`(?m)^  ([\w-]+):$`)
	files, err := filepath.Glob("../.github/workflows/*.yml")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	found := 0
	for _, f := range files {
		_, jobs, _ := strings.Cut(read(t, f), "\njobs:\n")
		if !publishes.MatchString(jobs) {
			continue
		}
		ci := ""
		starts := job.FindAllStringSubmatchIndex(jobs, -1)
		for i, m := range starts {
			end := len(jobs)
			if i+1 < len(starts) {
				end = starts[i+1][0]
			}
			name, body := jobs[m[2]:m[3]], jobs[m[0]:end]
			if strings.Contains(body, "uses: ./.github/workflows/ci.yml") {
				ci = name
			}
			if publishes.MatchString(body) {
				found++
				if ci == "" || !strings.Contains(body, "\n    needs: "+ci+"\n") {
					t.Errorf("%s: job %s publishes without waiting for CI", filepath.Base(f), name)
				}
			}
		}
	}
	if found != 2 {
		t.Errorf("found %d publishing jobs, want the release and the image", found)
	}
	ci := read(t, "../.github/workflows/ci.yml")
	if !strings.Contains(ci, "\n  workflow_call:") {
		t.Error("ci.yml cannot be called by the release workflows")
	}
	// A skipped job counts as passed, so on a tag every job must run. A bare !cancelled() skips none:
	// the job then also runs when a job it needs has failed.
	for _, m := range regexp.MustCompile(`(?m)^    if: (.*)$`).FindAllStringSubmatch(ci, -1) {
		if m[1] != "${{ !cancelled() }}" && !strings.Contains(m[1], "github.ref_type == 'tag' ||") {
			t.Errorf("a job of ci.yml can be skipped on a tag: if: %s", m[1])
		}
	}
	image := read(t, "../.github/workflows/docker.yml")
	if smoke := strings.Index(image, "name: Smoke test"); smoke < 0 || smoke > strings.Index(image, "push: true") {
		t.Error("docker.yml pushes the image before its smoke test")
	}
}

// The guides name an exact version where you can pin one. It must be the newest
// release in the changelog: a version that was never released fails to download.
func TestDocsPinTheNewestRelease(t *testing.T) {
	m := regexp.MustCompile(`(?m)^## v(\d+\.\d+)(\.\d+)`).FindStringSubmatch(read(t, "../site/docs/changelog.md"))
	if m == nil {
		t.Fatal("no release in the changelog")
	}
	line, exact := m[1], m[1]+m[2]
	pin := regexp.MustCompile("TRAIL_VERSION=v([\\d.]+\\d)|e\\.g\\. v([\\d.]+\\d)|/trail:(\\d[\\d.]*)|\\(or `:([\\d.]+)`\\)|^\\| `(\\d+\\.\\d+)`, `([\\d.]+)` \\|")
	files := []string{"../install.sh", "../SELF_HOSTING.md", "../README.md", "../deploy/compose.yaml"}
	pages, _ := filepath.Glob("../site/docs/*/*.md")
	found := 0
	for _, f := range append(files, pages...) {
		for i, l := range strings.Split(read(t, f), "\n") {
			for _, m := range pin.FindAllStringSubmatch(l, -1) {
				for _, v := range m[1:] {
					if v == "" {
						continue
					}
					found++
					if v != line && v != exact {
						t.Errorf("%s:%d names version %s, the newest release is %s", f, i+1, v, exact)
					}
				}
			}
		}
	}
	if found < 8 {
		t.Errorf("found %d pinned versions, the pattern no longer matches the guides", found)
	}
}
