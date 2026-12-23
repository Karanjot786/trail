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
