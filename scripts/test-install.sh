#!/usr/bin/env bash
# Run install.sh for real: install, update, move, and a start that fails. It
# creates the trail user, service and files on this machine, so it only runs in CI.
set -euo pipefail

[ "${CI:-}" = true ] || {
	echo "test-install: this installs a service on the machine; it is meant for a throwaway CI runner" >&2
	exit 1
}
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"; kill $(jobs -p) 2>/dev/null || true' EXIT

die() {
	echo "test-install: $*" >&2
	sudo journalctl -u trail --no-pager -n 40 >&2 || true
	exit 1
}

# pack makes $tmp/trail the binary that install.sh downloads.
pack() {
	mkdir -p "$tmp/release"
	tar -C "$tmp" -czf "$tmp/release/trail_linux_$(go env GOARCH).tar.gz" trail
	(cd "$tmp/release" && sha256sum trail_*.tar.gz >checksums.txt)
}

# release VERSION packs a build of that version.
release() {
	rm -f "$tmp/trail"
	CGO_ENABLED=0 go build -ldflags="-X main.version=$1" -o "$tmp/trail" ./cmd/trail
	pack
}

install() { env TRAIL_DOWNLOAD_URL="file://$tmp/release" "$@" sh install.sh 2>&1 | tee "$tmp/out"; }

# runs PATH VERSION checks which binary the service runs. The kernel adds
# " (deleted)" to the path when the process still runs a file that was replaced.
runs() {
	local pid exe
	pid=$(systemctl show -p MainPID --value trail)
	exe=$(sudo readlink "/proc/$pid/exe")
	[ "$exe" = "$1" ] || die "the service runs $exe, want $1"
	[ "$("$1" version)" = "trail $2" ] || die "$1 is $("$1" version), want $2"
	curl -fsS http://127.0.0.1:8080/healthz
}

echo "== first install"
release 0.0.1
install TRAIL_TZ=Europe/Berlin
grep -q '^Dashboard password: .' "$tmp/out" || die "no password"
runs /usr/local/bin/trail 0.0.1
systemctl is-enabled trail
sudo grep -qx 'TRAIL_TZ=Europe/Berlin' /etc/trail.env

echo "== update"
release 0.0.2
install TRAIL_TZ=Asia/Kolkata
runs /usr/local/bin/trail 0.0.2
sudo grep -qx 'TRAIL_TZ=Europe/Berlin' /etc/trail.env || die "the update changed the settings"

echo "== move, then update without saying where"
install TRAIL_INSTALL_DIR=/opt/trail
runs /opt/trail/trail 0.0.2
release 0.0.3
install
runs /opt/trail/trail 0.0.3

echo "== only root and the service may enter the directory of the binary"
sudo chown root:trail /opt/trail # everyone may write in /opt on GitHub's runners, so this user made it
if command -v setfacl >/dev/null; then sudo setfacl -b /opt/trail; fi # an ACL inherited from /opt would still let this user in
sudo chmod 0750 /opt/trail
if ls /opt/trail >/dev/null 2>&1; then
	id >&2
	ls -ld /opt /opt/trail >&2
	getfacl /opt /opt/trail >&2 || true
	die "this user can still enter /opt/trail"
fi
release 0.0.4
install
sudo chmod 0755 /opt/trail
runs /opt/trail/trail 0.0.4
release 0.0.3
install
runs /opt/trail/trail 0.0.3

echo "== places the service cannot run from: it stays where it is"
sudo cp /etc/systemd/system/trail.service "$tmp/unit"
if install TRAIL_INSTALL_DIR="$HOME/.local/bin"; then die "moved the service into a home directory"; fi
runs /opt/trail/trail 0.0.3
sudo mkdir /opt/closed # this user may run it, the trail user may not
sudo chown "$(id -un)" /opt/closed
chmod 0700 /opt/closed
if install TRAIL_INSTALL_DIR=/opt/closed; then die "reported a service that cannot start as running"; fi
grep -q 'runs /opt/trail/trail again' "$tmp/out" || die "did not go back"
runs /opt/trail/trail 0.0.3
sudo cmp /etc/systemd/system/trail.service "$tmp/unit" || die "the unit was changed"

echo "== a binary that does not run: the old one stays"
printf '#!/bin/sh\nexit 1\n' >"$tmp/trail"
pack
if install; then die "installed a broken binary"; fi
runs /opt/trail/trail 0.0.3
release 0.0.3

echo "== a taken port, where another program answers the health check"
mkdir "$tmp/www" && echo ok >"$tmp/www/healthz"
python3 -m http.server 8099 --bind 127.0.0.1 --directory "$tmp/www" >/dev/null 2>&1 &
sudo sed -i 's/^TRAIL_ADDR=.*/TRAIL_ADDR=127.0.0.1:8099/' /etc/trail.env
if install; then die "reported a service that cannot start as running"; fi
grep -q 'address already in use' "$tmp/out" || die "did not show the reason"

echo "== the setting is fixed"
sudo sed -i 's/^TRAIL_ADDR=.*/TRAIL_ADDR=127.0.0.1:8080/' /etc/trail.env
install
runs /opt/trail/trail 0.0.3
echo "test-install: ok"
