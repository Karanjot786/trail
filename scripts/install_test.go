//go:build unix

package scripts

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeTrail stands in for the release binary. `serve` runs until it is killed,
// or dies at once when the settings name a taken port; `health` answers when
// something listens on its address, also when that is another program. With text in
// the file hangs it waits 3 seconds first, for a server that accepts and stays silent.
const fakeTrail = `#!/bin/sh
case ${1:-serve} in
version) [ ! -f "$ROOT/broken" ] || exit 1; echo "trail VERSION" ;;
health) [ ! -s "$ROOT/hangs" ] || sleep 3; [ -f "$ROOT/listening" ] && { [ ! -s "$ROOT/listening" ] || [ "$(cat "$ROOT/listening")" = "$TRAIL_ADDR" ]; } ;;
serve)
	echo "$0 VERSION" >>"$ROOT/started"
	[ -f "$ROOT/password" ] || { echo "Log in with:  pw-$$" | tee "$ROOT/password"; }
	case $TRAIL_ADDR in *:1) echo "listen tcp $TRAIL_ADDR: bind: address already in use"; exit 1 ;; esac
	[ -f "$ROOT/hangs" ] || echo "$TRAIL_ADDR" >"$ROOT/listening"
	exec sleep 1000 ;;
esac
`

// fakeSystemctl runs the unit's ExecStart like systemd does for a simple
// service with Restart=on-failure: start returns at once, a crash is retried
// five times, then the unit has failed. A binary under /home with ProtectHome=true,
// or in a folder named hidden (closed to the trail user), ends with status 203.
// After a crash loop it refuses to start the service again until reset-failed.
// Drop-in files from systemctl edit come after the unit, and the last ExecStart wins.
const fakeSystemctl = `#!/bin/sh
echo "$*" >>"$ROOT/systemctl.log"
unit=$ROOT/etc/systemd/system/trail.service
units() { for f in "$unit" "$unit".d/*.conf; do [ ! -f "$f" ] || { echo "# $f"; cat "$f"; }; done; }
stop() {
	for f in super pid; do # the restart loop first, then the server
		p=$(cat "$ROOT/$f" 2>/dev/null)
		[ "${p:-0}" -le 1 ] || kill "$p" 2>/dev/null
		rm -f "$ROOT/$f"
	done
	[ ! -s "$ROOT/listening" ] || rm -f "$ROOT/listening" # an empty one is another program's
	echo inactive >"$ROOT/state"
}
start() {
	[ ! -f "$ROOT/limited" ] || { echo "Start request repeated too quickly." >&2; exit 1; }
	cmd=$(units | sed -n 's/^ExecStart=//p' | tail -n 1)
	run="exec $cmd"
	case $cmd in
	"$ROOT"/home/*) ! grep -q '^ProtectHome=true' "$unit" || run="echo 'Failed to locate executable'; exit 203" ;;
	*/hidden/*) run="echo 'Permission denied'; exit 203" ;;
	esac
	echo active >"$ROOT/state"
	echo 0 >"$ROOT/status"
	(
		n=0
		while [ $n -lt 5 ]; do
			env - PATH="$PATH" ROOT="$ROOT" sh -c "set -a; . '$ROOT/etc/trail.env'; $run" >>"$ROOT/journal" 2>&1 &
			echo $! >"$ROOT/pid"
			wait $!
			echo $? >"$ROOT/status"
			n=$((n + 1)); sleep 0.1
		done
		: >"$ROOT/limited"; rm -f "$ROOT/pid" "$ROOT/super"; echo failed >"$ROOT/state"
	) >/dev/null 2>&1 &
	echo $! >"$ROOT/super"
}
case $1 in
daemon-reload) ;;
cat) [ -f "$unit" ] || exit 1; units ;;
reset-failed) rm -f "$ROOT/limited" ;;
enable) : >"$ROOT/enabled"; case " $* " in *" --now "*) start ;; esac ;;
restart) stop; start ;;
stop) stop ;;
is-active) [ "$(cat "$ROOT/state")" = active ] ;;
show)
	case $* in
	*ExecMainStatus*) echo "ExecMainStatus=$(cat "$ROOT/status")" ;;
	*) echo "MainPID=$(cat "$ROOT/pid" 2>/dev/null || echo 0)" ;;
	esac ;;
*) echo "unexpected: systemctl $*" >&2; exit 1 ;;
esac
`

// fakeSudo stands in for root: only a command that runs through it can enter
// $ROOT/opt/trail. The service's user may enter too, so after a restart the
// directory stays open until the service has started.
const fakeSudo = `#!/bin/sh
starts() { cat "$ROOT/started" 2>/dev/null | wc -l; }
n=$(starts)
chmod 0755 "$ROOT/opt/trail"
"$@"
code=$?
case "$1 $2" in "systemctl restart")
	i=0
	while [ "$(starts)" -eq "$n" ] && [ $i -lt 40 ]; do sleep 0.05; i=$((i + 1)); done ;;
esac
chmod 0 "$ROOT/opt/trail"
exit $code
`

// installHost is a scratch machine: install.sh runs unchanged except that its
// system paths point into root, and systemctl and friends are stand-ins.
type installHost struct {
	t    *testing.T
	root string
}

func newInstallHost(t *testing.T) *installHost {
	t.Helper()
	h := &installHost{t, t.TempDir()}
	for _, d := range []string{"bin", "etc/systemd/system", "run/systemd/system", "usr/local/bin", "var/lib", "release"} {
		if err := os.MkdirAll(filepath.Join(h.root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"systemctl":  fakeSystemctl,
		"journalctl": "#!/bin/sh\ncat \"$ROOT/journal\" 2>/dev/null\n",
		"uname":      "#!/bin/sh\ncase $1 in -s) echo Linux ;; *) echo x86_64 ;; esac\n",
		"id":         "#!/bin/sh\ncase $1 in -u) echo 0 ;; *) exit 0 ;; esac\n", // root, and the user exists
		"chown":      "#!/bin/sh\n",
	} {
		h.write("bin/"+name, body, 0o755)
	}
	t.Cleanup(func() { _, _ = h.sh("systemctl stop") })
	return h
}

func (h *installHost) write(name, body string, mode os.FileMode) {
	h.t.Helper()
	// No other parallel test may fork while the file is open for writing: its child would keep the file open for a
	// moment, and running the script would fail with "text file busy".
	syscall.ForkLock.RLock()
	err := os.WriteFile(filepath.Join(h.root, name), []byte(body), mode)
	syscall.ForkLock.RUnlock()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *installHost) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(h.root, name))
	return string(b)
}

func (h *installHost) sh(script string, env ...string) (string, error) {
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = h.root
	cmd.Env = append([]string{"ROOT=" + h.root, "PWD=" + h.root, "HOME=" + h.root, "PATH=" + h.root + "/bin:" + os.Getenv("PATH")}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// release publishes the stand-in binary as version.
func (h *installHost) release(version string) {
	h.t.Helper()
	f, err := os.Create(filepath.Join(h.root, "release/trail_linux_amd64.tar.gz"))
	if err != nil {
		h.t.Fatal(err)
	}
	sum := sha256.New()
	z := gzip.NewWriter(f)
	w := tar.NewWriter(z)
	body := strings.ReplaceAll(fakeTrail, "VERSION", version)
	_ = w.WriteHeader(&tar.Header{Name: "trail", Mode: 0o755, Size: int64(len(body))})
	_, _ = w.Write([]byte(body))
	_, _, _ = w.Close(), z.Close(), f.Close()
	b, _ := os.ReadFile(f.Name())
	_, _ = sum.Write(b)
	h.write("release/checksums.txt", fmt.Sprintf("%x  trail_linux_amd64.tar.gz\n", sum.Sum(nil)), 0o644)
}

// install runs install.sh and returns what it printed.
func (h *installHost) install(env ...string) (string, error) {
	h.t.Helper()
	src := read(h.t, "../install.sh")
	for _, p := range []string{"/etc/systemd", "/etc/trail.env", "/var/lib/trail", "/run/systemd", "/usr/local/bin"} {
		src = strings.ReplaceAll(src, p, h.root+p)
	}
	src = strings.ReplaceAll(src, "/home/*", h.root+"/home/*")
	src = strings.Replace(src, "START_WAIT=120", "START_WAIT=10", 1)
	src = strings.Replace(src, "SCRIPT_WAIT=15", "SCRIPT_WAIT=5", 1)
	h.write("install.sh", src, 0o755)
	return h.sh(h.root+"/install.sh", append([]string{"TRAIL_DOWNLOAD_URL=file://" + h.root + "/release"}, env...)...)
}

func (h *installHost) mustInstall(env ...string) string {
	h.t.Helper()
	out, err := h.install(env...)
	if err != nil {
		h.t.Fatalf("install.sh: %v\n%s", err, out)
	}
	return out
}

func (h *installHost) lastStart() string {
	lines := strings.Split(strings.TrimSpace(h.read("started")), "\n")
	return strings.TrimPrefix(lines[len(lines)-1], h.root)
}

// running tells whether the service runs path in that version.
func (h *installHost) running(start string) bool {
	_, err := h.sh(`kill -0 "$(cat "$ROOT/pid")" && [ "$(cat "$ROOT/state")" = active ]`)
	return err == nil && h.lastStart() == start
}

const unitFile = "etc/systemd/system/trail.service"

func needInstallTools(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("runs install.sh, which waits for the service")
	}
	for _, c := range []string{"curl", "awk", "tar", "install"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skipf("needs %s", c)
		}
	}
}

func TestInstallAndUpdate(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	out := h.mustInstall("TRAIL_TZ=Europe/Berlin")
	for _, want := range []string{"Trail is running", "listening on 127.0.0.1:8080", "Dashboard password: pw-"} {
		if !strings.Contains(out, want) {
			t.Errorf("install did not print %q:\n%s", want, out)
		}
	}
	if h.read("enabled") != "" || h.lastStart() != "/usr/local/bin/trail 1.0" {
		t.Errorf("started %q", h.lastStart())
	}
	if _, err := os.Stat(h.root + "/enabled"); err != nil {
		t.Error("the service is not enabled at boot")
	}

	// An update keeps the operator's own edits.
	unit := h.read("etc/systemd/system/trail.service") + "# my note\n"
	h.write("etc/systemd/system/trail.service", unit, 0o644)
	settings := h.read("etc/trail.env")
	h.release("1.1")
	out = h.mustInstall("TRAIL_TZ=Asia/Kolkata")
	if h.lastStart() != "/usr/local/bin/trail 1.1" {
		t.Errorf("after the update %q runs", h.lastStart())
	}
	if h.read("etc/systemd/system/trail.service") != unit || h.read("etc/trail.env") != settings {
		t.Error("the update changed the unit or the settings")
	}
	if !strings.Contains(out, "Restarted trail.service") {
		t.Errorf("update printed:\n%s", out)
	}
}

// A service that dies right after its start must not be reported as running,
// also when another program answers the health check on the same port (#296).
func TestInstallReportsAFailedStart(t *testing.T) {
	needInstallTools(t)
	t.Parallel()
	for _, update := range []bool{false, true} {
		t.Run(fmt.Sprintf("update=%v", update), func(t *testing.T) {
			t.Parallel()
			h := newInstallHost(t)
			h.release("1.0")
			if update {
				h.mustInstall()
				h.write("etc/trail.env", strings.Replace(h.read("etc/trail.env"), ":8080", ":1", 1), 0o644)
			}
			h.write("listening", "", 0o644) // the other program
			out, err := h.install("TRAIL_ADDR=127.0.0.1:1")
			if err == nil {
				t.Error("exit status 0")
			}
			if strings.Contains(out, "is running") || strings.Contains(out, "Restarted trail.service") {
				t.Error("said that Trail runs")
			}
			for _, want := range []string{"address already in use", "/etc/trail.env"} {
				if !strings.Contains(out, want) {
					t.Errorf("did not print %q", want)
				}
			}
			if t.Failed() {
				t.Log(out)
			}
		})
	}
}

// A service that runs but never answers is not reported as running either.
func TestInstallReportsAServiceThatNeverAnswers(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.write("hangs", "", 0o644)
	out, err := h.install()
	if err == nil || strings.Contains(out, "is running") || !strings.Contains(out, "did not answer") {
		t.Errorf("err=%v\n%s", err, out)
	}

	// Each check of a server that accepts connections and stays silent takes 3
	// seconds. They count too: the limit here is 10 seconds, not 10 checks.
	h.write("hangs", "slow", 0o644)
	start := time.Now()
	out, err = h.install()
	if took := time.Since(start); err == nil || !strings.Contains(out, "did not answer") || took > 22*time.Second {
		t.Errorf("err=%v after %s\n%s", err, took, out)
	}
}

// The command can come from a drop-in file, which systemctl edit writes. An update
// goes to the binary that really runs, and a move that the drop-in overrules is not
// reported as done.
func TestInstallFollowsADropIn(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	h.mustInstall("TRAIL_INSTALL_DIR="+h.root+"/opt/own", "TRAIL_NO_SERVICE=1")
	unit := h.read(unitFile)
	if err := os.Mkdir(h.root+"/"+unitFile+".d", 0o755); err != nil {
		t.Fatal(err)
	}
	h.write(unitFile+".d/override.conf", "[Service]\nExecStart=\nExecStart="+h.root+"/opt/own/trail serve\n", 0o644)
	h.release("1.1")
	out := h.mustInstall()
	if !h.running("/opt/own/trail 1.1") || h.read(unitFile) != unit {
		t.Errorf("last start %q\n%s", h.lastStart(), out)
	}

	out = h.mustInstall("TRAIL_INSTALL_DIR=" + h.root + "/opt/new")
	if strings.Contains(out, "trail.service now runs") || !strings.Contains(out, "Note: trail.service runs") {
		t.Errorf("last start %q\n%s", h.lastStart(), out)
	}
	if !h.running("/opt/own/trail 1.1") || h.read(unitFile) != unit {
		t.Errorf("last start %q, unit:\n%s", h.lastStart(), h.read(unitFile))
	}
}

// A binary that cannot run stops the update before the old process is touched.
func TestInstallKeepsTheServiceWhenTheBinaryIsBroken(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	h.write("broken", "", 0o644)
	h.release("1.1")
	out, err := h.install()
	if err == nil || h.lastStart() != "/usr/local/bin/trail 1.0" {
		t.Errorf("err=%v, last start %q\n%s", err, h.lastStart(), out)
	}
	if b := h.read("usr/local/bin/trail"); !strings.Contains(b, "trail 1.0") {
		t.Error("the working binary was replaced; the next start would fail")
	}
	if files, _ := os.ReadDir(h.root + "/usr/local/bin"); len(files) != 1 {
		t.Errorf("left files behind: %v", files)
	}
}

// The unit decides which binary runs, so an update goes there, and a new
// directory is written into the unit (#308).
func TestInstallFollowsTheUnit(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall("TRAIL_INSTALL_DIR=" + h.root + "/opt/a")
	h.release("1.1")
	h.mustInstall() // as the upgrade page says, without the variable
	if got := h.lastStart(); got != "/opt/a/trail 1.1" {
		t.Errorf("after a plain update %q runs", got)
	}
	unit := h.read("etc/systemd/system/trail.service") + "# my note\n"
	h.write("etc/systemd/system/trail.service", unit, 0o644)
	h.release("1.2")
	h.mustInstall("TRAIL_INSTALL_DIR=" + h.root + "/opt/b")
	if got := h.lastStart(); got != "/opt/b/trail 1.2" {
		t.Errorf("after moving to /opt/b %q runs", got)
	}
	if got, want := h.read("etc/systemd/system/trail.service"), strings.Replace(unit, "/opt/a/trail", "/opt/b/trail", 1); got != want {
		t.Errorf("unit:\n%s\nwant\n%s", got, want)
	}

	// The unit runs a script that starts the default binary: left alone and
	// restarted as before, with a note, because install.sh cannot tell.
	h.write("opt/run-trail", "#!/bin/sh\nexec "+h.root+"/usr/local/bin/trail serve\n", 0o755)
	unit = "[Service]\nExecStart=" + h.root + "/opt/run-trail serve\n"
	h.write("etc/systemd/system/trail.service", unit, 0o644)
	h.release("1.3")
	out := h.mustInstall()
	if got := h.lastStart(); got != "/usr/local/bin/trail 1.3" || h.read("etc/systemd/system/trail.service") != unit {
		t.Errorf("with a start script %q runs", got)
	}
	if !strings.Contains(out, "Note: trail.service runs") {
		t.Errorf("no note about the unknown command:\n%s", out)
	}
	// A wrapper around the installed binary keeps working.
	h.write("etc/systemd/system/trail.service", "[Service]\nExecStart=/usr/bin/env "+h.root+"/usr/local/bin/trail serve\n", 0o644)
	h.release("1.4")
	h.mustInstall()
	if got := h.lastStart(); got != "/usr/local/bin/trail 1.4" {
		t.Errorf("with a wrapper %q runs", got)
	}
}

// A start script that sets the address and stays the main process hides that
// address from install.sh. The service runs, so the update is not an error.
func TestInstallAcceptsAStartScriptItCannotCheck(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	h.write("opt-run-trail", "#!/bin/sh\nTRAIL_ADDR=:9 "+h.root+"/usr/local/bin/trail serve &\ntrap \"kill $!\" TERM\nwait\n", 0o755)
	h.write(unitFile, "[Service]\nExecStart="+h.root+"/opt-run-trail\n", 0o644)
	h.release("1.1")
	out := h.mustInstall()
	if !h.running("/usr/local/bin/trail 1.1") || !strings.Contains(out, "could not check") {
		t.Errorf("last start %q\n%s", h.lastStart(), out)
	}
	// One that keeps dying is still an error.
	h.write("opt-run-trail", "#!/bin/sh\nexit 1\n", 0o755)
	if out, err := h.install(); err == nil {
		t.Errorf("a dead start script passed:\n%s", out)
	}
}

// The first run stopped after it wrote the unit: the next run finishes it.
func TestInstallFinishesAnInterruptedInstall(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	_, _ = h.sh("systemctl stop")
	for _, f := range []string{"enabled", "started", "journal", "password", "listening", "pid", "state"} {
		_ = os.Remove(filepath.Join(h.root, f))
	}
	out := h.mustInstall()
	if _, err := os.Stat(h.root + "/enabled"); err != nil {
		t.Error("the service is still not enabled at boot")
	}
	if !strings.Contains(out, "Dashboard password: pw-") {
		t.Errorf("no password:\n%s", out)
	}
}

// The unit has ProtectHome=true, so systemd cannot run a binary under /home. The
// script says so before it changes anything, and the service stays up (#308).
func TestInstallRefusesAHomeDirectoryForTheService(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	home := "TRAIL_INSTALL_DIR=" + h.root + "/home/me/.local/bin"
	refused := func() {
		t.Helper()
		out, err := h.install(home)
		if err == nil || !strings.Contains(out, "TRAIL_INSTALL_DIR=/opt/trail") || !strings.Contains(out, "TRAIL_NO_SERVICE=1") {
			t.Errorf("err=%v\n%s", err, out)
		}
		if _, err := os.Stat(h.root + "/home/me"); err == nil {
			t.Error("installed something first")
		}
	}
	refused()
	if h.read(unitFile) != "" || h.read("etc/trail.env") != "" {
		t.Error("a refused first install left files behind")
	}

	h.mustInstall()
	unit := h.read(unitFile)
	h.release("1.1")
	refused()
	if h.read(unitFile) != unit || !h.running("/usr/local/bin/trail 1.0") {
		t.Errorf("unit:\n%s\nlast start %q", h.read(unitFile), h.lastStart())
	}
	h.mustInstall(home, "TRAIL_NO_SERVICE=1") // the documented use of a home directory
	if h.read(unitFile) != unit || !h.running("/usr/local/bin/trail 1.0") {
		t.Error("TRAIL_NO_SERVICE=1 touched the service")
	}

	// An own unit that may run it from there is updated in place.
	h.write(unitFile, strings.NewReplacer("/usr/local/bin/", "/home/me/.local/bin/", "ProtectHome=true\n", "").Replace(unit), 0o644)
	for i, env := range []string{home, home + "/", "TRAIL_TZ="} {
		v := fmt.Sprintf("2.%d", i)
		h.release(v)
		h.mustInstall(env)
		if !h.running("/home/me/.local/bin/trail " + v) {
			t.Errorf("%s: last start %q", env, h.lastStart())
		}
	}

	// v0.2.0 wrote a unit that cannot start. A rerun names the way out, which works.
	h.write(unitFile, strings.Replace(unit, "/usr/local/bin/", "/home/me/.local/bin/", 1), 0o644)
	fix := "TRAIL_INSTALL_DIR=" + h.root + "/usr/local/bin"
	if out, err := h.install(); err == nil || !strings.Contains(out, fix) || strings.Contains(out, "The settings are in") {
		t.Errorf("err=%v\n%s", err, out)
	}
	h.mustInstall(fix)
	if h.read(unitFile) != unit || !h.running("/usr/local/bin/trail 2.2") {
		t.Errorf("not repaired: %q\n%s", h.lastStart(), h.read(unitFile))
	}
}

// When systemd cannot run the binary in its new place, the service goes back to
// the old one instead of staying down.
func TestInstallGoesBackWhenTheNewPlaceCannotRun(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	unit := h.read(unitFile)
	h.release("1.1")
	out, err := h.install("TRAIL_INSTALL_DIR=" + h.root + "/opt/hidden")
	if err == nil || !strings.Contains(out, "runs "+h.root+"/usr/local/bin/trail again") {
		t.Errorf("err=%v\n%s", err, out)
	}
	if h.read(unitFile) != unit || !h.running("/usr/local/bin/trail 1.0") {
		t.Errorf("last start %q\n%s", h.lastStart(), h.read(unitFile))
	}
}

// systemd needs an absolute path in ExecStart.
func TestInstallMakesTheDirectoryAbsolute(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	h.mustInstall()
	h.mustInstall("TRAIL_INSTALL_DIR=bin2")
	root, _ := filepath.EvalSymlinks(h.root)
	unit := h.read(unitFile)
	if !strings.Contains(unit, "ExecStart="+h.root+"/bin2/trail serve\n") && !strings.Contains(unit, "ExecStart="+root+"/bin2/trail serve\n") {
		t.Errorf("last start %q, unit:\n%s", h.lastStart(), unit)
	}
}

// The usual hardened setup: only root and the trail group may enter the binary's
// directory, and a sudo user runs the script.
func TestInstallIntoADirectoryTheUserCannotEnter(t *testing.T) {
	needInstallTools(t)
	if os.Getuid() == 0 {
		t.Skip("root can enter every directory")
	}
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	dir := h.root + "/opt/trail"
	h.release("1.0")
	h.mustInstall("TRAIL_INSTALL_DIR=" + dir)
	h.write("bin/sudo", fakeSudo, 0o755)
	h.write("bin/id", "#!/bin/sh\ncase $1 in -u) echo 1000 ;; *) exit 0 ;; esac\n", 0o755)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) }) // or the scratch folder cannot be removed

	h.release("1.1")
	h.mustInstall()
	if !h.running("/opt/trail/trail 1.1") {
		t.Errorf("after the update %q runs", h.lastStart())
	}

	// The new place is open to the user but not to the service: the way back leads
	// to the closed directory.
	h.release("1.2")
	out, err := h.install("TRAIL_INSTALL_DIR=" + h.root + "/opt/hidden")
	if err == nil || !strings.Contains(out, "runs "+dir+"/trail again") || !h.running("/opt/trail/trail 1.1") {
		t.Errorf("err=%v, last start %q\n%s", err, h.lastStart(), out)
	}

	// A folder with the binary's name is seen there too.
	if _, err := h.sh(`sudo sh -c 'rm "$ROOT/opt/trail/trail" && mkdir "$ROOT/opt/trail/trail"'`); err != nil {
		t.Fatal(err)
	}
	if out, err := h.install(); err == nil || !strings.Contains(out, "is a directory; choose another") {
		t.Errorf("err=%v\n%s", err, out)
	}
}

// systemd refuses to start a service again right after a crash loop, also when
// its settings are fixed by then.
func TestInstallAgainAfterACrashLoop(t *testing.T) {
	needInstallTools(t)
	t.Parallel() // the script mostly sleeps
	h := newInstallHost(t)
	h.release("1.0")
	if out, err := h.install("TRAIL_ADDR=127.0.0.1:1"); err == nil {
		t.Fatalf("a taken port passed:\n%s", out)
	}
	if out, err := h.sh(`i=0; until [ -f limited ]; do sleep 0.1; i=$((i + 1)); [ $i -lt 100 ] || exit 1; done`); err != nil {
		t.Fatalf("no crash loop: %v\n%s", err, out)
	}
	h.write("etc/trail.env", strings.Replace(h.read("etc/trail.env"), ":1\n", ":8080\n", 1), 0o644)
	h.mustInstall()
	if !h.running("/usr/local/bin/trail 1.0") {
		t.Errorf("last start %q", h.lastStart())
	}
}
