//go:build unix

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runBlock returns the shell script of a workflow step, found by a line of the
// step (its name or id).
func runBlock(t *testing.T, file, step string) string {
	t.Helper()
	_, rest, ok := strings.Cut(read(t, "../.github/workflows/"+file), step+"\n")
	if !ok {
		t.Fatalf("%s has no step %q", file, step)
	}
	const inline, block = "        run: ", "        run: |\n"
	i := strings.Index(rest, inline)
	if i < 0 {
		t.Fatalf("%s: step %q runs nothing", file, step)
	}
	if !strings.HasPrefix(rest[i:], block) {
		line, _, _ := strings.Cut(rest[i+len(inline):], "\n")
		return line
	}
	var out strings.Builder
	for l := range strings.SplitSeq(rest[i+len(block):], "\n") {
		if l != "" && !strings.HasPrefix(l, "          ") {
			break
		}
		out.WriteString(strings.TrimPrefix(l, "          ") + "\n")
	}
	return out.String()
}

// runStep runs a step's script in dir like GitHub does for a step without `shell`.
func runStep(t *testing.T, dir, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", "-e", "-c", script)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + dir + ":" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The release must not be published when the built server prints its password
// and then dies, or never answers (#298).
func TestReleaseSmokeTestNeedsAHealthyServer(t *testing.T) {
	block := strings.ReplaceAll(runBlock(t, "release.yml", "- name: Smoke test the linux/amd64 archive"), "seq 1 20", "seq 1 2")
	for _, healthy := range []bool{true, false} {
		dir := t.TempDir()
		health := "exit 1"
		if healthy {
			health = "exit 0"
		}
		script(t, dir+"/dist/release/trail", "case $1 in health) "+health+" ;; *) echo 'Log in with:  pw' ;; esac\n")
		if out, err := exec.Command("tar", "-C", dir+"/dist/release", "-czf", dir+"/dist/release/trail_linux_amd64.tar.gz", "trail").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		// The first health check can come before serve has written its log.
		out, err := runStep(t, dir, strings.ReplaceAll(strings.ReplaceAll(block, "/tmp/smoke", dir+"/smoke"), "for i in", "sleep 0.5; for i in"))
		if (err == nil) != healthy {
			t.Errorf("healthy=%v: %v\n%s", healthy, err, out)
		}
	}
}

// A failed download or a rejected file fails the geo workflow (#300).
func TestGeoWorkflowFailsWithTheScript(t *testing.T) {
	block := runBlock(t, "update-geo.yml", "- id: geo")
	dir := t.TempDir()
	out := filepath.Join(dir, "output")
	script(t, dir+"/scripts/update-geo.sh", "echo 'no DB-IP file' >&2; exit 1\n")
	if msg, err := runStep(t, dir, block, "GITHUB_OUTPUT="+out); err == nil {
		t.Errorf("a failed update passed: %s", msg)
	}
	script(t, dir+"/scripts/update-geo.sh", "echo 'a line'; echo 2026-12\n")
	if msg, err := runStep(t, dir, block, "GITHUB_OUTPUT="+out); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
	if got := read(t, out); got != "build=2026-12\n" {
		t.Errorf("output %q", got)
	}
}

// When the geo workflow fails it opens an issue, with a link to open the pull
// request by hand if the new file was pushed already (#299).
func TestGeoWorkflowReportsAFailure(t *testing.T) {
	block := runBlock(t, "update-geo.yml", "- name: Open an issue when this failed")
	for _, c := range []struct {
		name, build, git, want, not string
	}{
		{"no download", "", "exit 0", "/o/r/actions/runs/7", "compare/"},
		{"not pushed", "2026-12", "exit 2", "/o/r/actions/runs/7", "compare/"},
		{"no pull request", "2026-12", "exit 0", "/o/r/compare/main...geo/dbip-country-2026-12?expand=1", "command not found"},
	} {
		dir := t.TempDir()
		script(t, dir+"/git", c.git+"\n")
		script(t, dir+"/gh", "printf '%s\\n' \"$@\"\n")
		out, err := runStep(t, dir, block, "BUILD="+c.build, "GITHUB_SERVER_URL=https://github.com", "GITHUB_REPOSITORY=o/r", "GITHUB_RUN_ID=7")
		if err != nil || !strings.Contains(out, "issue\ncreate\n") || !strings.Contains(out, c.want) || strings.Contains(out, c.not) {
			t.Errorf("%s: %v\n%s", c.name, err, out)
		}
	}
}

// Files that a release build writes must not mark the binaries as built from
// modified source (#318).
func TestReleaseOutputIsIgnored(t *testing.T) {
	m := strings.SplitN(read(t, "../.github/workflows/release.yml"), `build-release.sh "$GITHUB_REF_NAME" `, 2)
	if len(m) != 2 {
		t.Fatal("release.yml does not call build-release.sh")
	}
	dir, _, _ := strings.Cut(m[1], "\n")
	cmd := exec.Command("git", "check-ignore", "-q", dir+"/trail_linux_amd64.tar.gz")
	cmd.Dir = ".."
	if err := cmd.Run(); err != nil {
		if _, gitErr := os.Stat("../.git"); gitErr != nil {
			t.Skip("not a git checkout")
		}
		t.Errorf("git does not ignore %s: %v", dir, err)
	}
}
