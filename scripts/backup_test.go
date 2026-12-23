package scripts

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trail/internal/store"
)

// fakeDocker runs the script of `docker run ... alpine sh -c SCRIPT` on this
// machine, with /data and /backups mapped below $ROOT. Like Docker, it creates
// a named volume that does not exist, and refuses an unknown container.
const fakeDocker = `#!/bin/sh
set -eu
[ "$1" = run ] || { [ -d "$ROOT/$2" ]; exit; } # stop, start
shift
data=
while [ "$1" != alpine ]; do
	case "$1" in
	--volumes-from) data=$ROOT/$2; [ -d "$data" ] || { echo "No such container: $2" >&2; exit 125; }; shift ;;
	-v) case "$2" in /*) ;; *:/data) data=$ROOT/volume-${2%%:*}; mkdir -p "$data" ;; esac; shift ;;
	esac
	shift
done
sh -c "$(printf %s "$4" | sed -e "s#/data/#$data/#g" -e "s#/backups/#$ROOT/backups/#g" -e 's#apk add -q sqlite#true#' -e 's#chown 65532:65532#test -s#')"
`

// docBlock returns the nth code block with the given tab label.
func docBlock(t *testing.T, doc, label string, n int) string {
	t.Helper()
	parts := strings.Split(doc, "```sh ["+label+"]\n")
	if len(parts) <= n {
		t.Fatalf("no block %d for %s", n, label)
	}
	block, _, _ := strings.Cut(parts[n], "```")
	return block
}

// The documented backup and restore commands, run as they are written: a backup
// taken while Trail runs holds its events, a backup of nothing is an error, and
// a restore brings the events back.
func TestDocumentedBackupAndRestore(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("no sqlite3 command")
	}
	page, guide := read(t, "../site/docs/operations/backups.md"), read(t, "../SELF_HOSTING.md")
	const named = "trail-2026-11-24.db" // the example name in the restore commands
	for label, home := range map[string]string{"Docker": "trail", "Compose": "trail-trail-1", "Install script": "host"} {
		t.Run(label, func(t *testing.T) {
			backup, restore := docBlock(t, page, label, 1), docBlock(t, page, label, 2)
			if !strings.Contains(guide, backup) || label != "Compose" && !strings.Contains(guide, restore) {
				t.Error("SELF_HOSTING.md has other commands than the Backups page")
			}
			root := t.TempDir()
			bin, backups := filepath.Join(root, "bin"), filepath.Join(root, "backups")
			for _, d := range []string{bin, backups} {
				if err := os.Mkdir(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for name, body := range map[string]string{"docker": fakeDocker, "sudo": "#!/bin/sh\nexec \"$@\"\n", "systemctl": "#!/bin/sh\n", "chown": "#!/bin/sh\ntest -s \"$2\"\n"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			run := func(script string) (string, error) {
				if home == "host" {
					script = strings.NewReplacer("/var/lib/trail/", root+"/host/", "/backups", backups).Replace(script)
				}
				cmd := exec.Command("sh", "-c", script)
				cmd.Env = append(os.Environ(), "ROOT="+root, "PATH="+bin+":"+os.Getenv("PATH"))
				out, err := cmd.CombinedOutput()
				t.Logf("%s%v", out, err)
				return string(out), err
			}
			files := func() []string {
				m, _ := filepath.Glob(filepath.Join(backups, "*.db"))
				return m
			}

			// Trail is not installed this way: an error, and no file that looks like a backup.
			if _, err := run(backup); err == nil || len(files()) != 0 {
				t.Fatalf("backup of nothing: err %v, files %v", err, files())
			}

			db := filepath.Join(root, home, "trail.db")
			if err := os.Mkdir(filepath.Dir(db), 0o755); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(db)
			if err != nil {
				t.Fatal(err)
			}
			visit := func() {
				st.Enqueue(store.Event{SiteID: "s", Type: "pageview", AnonID: "a", Path: "/", TS: time.Now().UnixMilli()})
				if err := st.Flush(); err != nil {
					t.Fatal(err)
				}
			}
			visit()
			if _, err := run(backup); err != nil { // Trail still runs; the event is in the -wal file
				t.Fatal(err)
			}
			got := files()
			if len(got) != 1 || count(t, got[0]) != 1 {
				t.Fatalf("backup files %v", got)
			}
			visit() // after the backup, so the restore must lose it
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(got[0], filepath.Join(backups, named)); err != nil {
				t.Fatal(err)
			}
			check := docBlock(t, page, "In a container", 1)
			if home == "host" {
				check = docBlock(t, page, "On the server", 1)
				if !strings.HasPrefix(check, "sudo ") {
					t.Error("the check runs without sudo: SQLite cannot write next to root's backup")
				}
			}
			if out, err := run(check); err != nil || strings.TrimSpace(out) != "1" {
				t.Errorf("the documented check prints %q (%v), want 1", out, err)
			}
			if err := os.WriteFile(db+"-wal", []byte("left over from the old database"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := run(restore); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(db + "-wal"); err == nil {
				t.Error("the old -wal file is still there")
			}
			if n := count(t, db); n != 1 {
				t.Errorf("%d events after the restore, want 1", n)
			}
		})
	}
}

// The README and the landing page show a command without the Backups page around
// it, so theirs must be the tested one and say what it needs. A bare
// `sqlite3 trail.db ".backup backup.db"` makes an empty backup and exits 0.
func TestBackupCommandOutsideTheDocs(t *testing.T) {
	page := read(t, "../site/docs/operations/backups.md")
	landing := read(t, "../site/src/copy/landing.ts")
	_, cmd, _ := strings.Cut(landing, "\n    backup: `")
	cmd, _, _ = strings.Cut(cmd, "`")
	if want := strings.TrimSpace(docBlock(t, page, "Install script", 1)); cmd != want {
		t.Errorf("the landing page copies %q, want the install script's command:\n%s", cmd, want)
	}
	if !strings.Contains(landing, `href="/docs/operations/backups"`) {
		t.Error("the landing page does not link to the commands for the other installs")
	}

	_, readme, _ := strings.Cut(read(t, "../README.md"), "\n## Backups\n")
	readme, _, _ = strings.Cut(readme, "\n## ")
	_, cron, _ := strings.Cut(page, "```sh\n0 3 * * * ")
	cron, _, _ = strings.Cut(cron, "```")
	if cron == "" || !strings.Contains(readme, "0 3 * * * "+cron) {
		t.Error("the README has another nightly command than the Backups page")
	}
	if !strings.Contains(readme, "sudo mkdir -p /backups") {
		t.Error("the README does not say to create /backups, so its nightly command fails")
	}
}

func count(t *testing.T, path string) (n int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT count(*) FROM events").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
