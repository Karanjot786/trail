#!/bin/sh
# Install or update Trail from GitHub Releases.
#
#   curl -fsSL https://raw.githubusercontent.com/karanjot786/trail/main/install.sh | sh
#
# It downloads the binary for this OS and CPU, checks it against the release's
# checksums.txt and puts it in /usr/local/bin. On Linux with systemd it also
# creates a `trail` user, /var/lib/trail, /etc/trail.env and a trail.service,
# then starts it. Running it again updates the binary the service runs and
# restarts it; your settings and data are left alone. It ends with an error when
# the service does not stay up.
#
# Settings (environment variables):
#   TRAIL_VERSION      release tag to install, e.g. v0.3.0 (default: latest)
#   TRAIL_ADDR         listen address written to a new /etc/trail.env (default: 127.0.0.1:8080)
#   TRAIL_TZ           IANA time zone written to a new /etc/trail.env (default: this server's zone, else UTC)
#   TRAIL_INSTALL_DIR  where the binary goes (default: where trail.service runs it, else /usr/local/bin);
#                      with the systemd service it cannot be a home directory
#   TRAIL_NO_SERVICE   1 skips the systemd setup
#   TRAIL_DOWNLOAD_URL base URL holding the archives and checksums.txt (default: GitHub Releases)
set -eu

REPO=karanjot786/trail
UNIT=/etc/systemd/system/trail.service
START_WAIT=120 # seconds to wait for the service to answer
SCRIPT_WAIT=15 # seconds a start script has to run when its address is unknown

say() { printf '%s\n' "$*"; }
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

# as_root runs a command as root, through sudo when needed.
as_root() {
	if [ "$(id -u)" -eq 0 ]; then
		"$@"
	elif have sudo; then
		sudo "$@"
	else
		die "need root for: $* (run as root or install sudo)"
	fi
}

fetch() { # fetch URL FILE
	if have curl; then
		curl -fsSL --proto '=https,file' -o "$2" "$1"
	elif have wget; then
		wget -qO "$2" "$1"
	else
		die "need curl or wget"
	fi
}

sha256() {
	if have sha256sum; then
		sha256sum "$1" | cut -d' ' -f1
	elif have shasum; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "need sha256sum or shasum to verify the download"
	fi
}

detect() {
	case "$(uname -s)" in
	Linux) OS=linux ;;
	Darwin) OS=darwin ;;
	FreeBSD) OS=freebsd ;;
	*) die "unsupported OS $(uname -s); build from source, see SELF_HOSTING.md" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) die "unsupported CPU $(uname -m); build from source, see SELF_HOSTING.md" ;;
	esac
}

uses_systemd() {
	[ "${TRAIL_NO_SERVICE:-}" != 1 ] && [ "$OS" = linux ] && [ -d /run/systemd/system ]
}

# unit_text prints an installed trail.service with its drop-in files, which
# `systemctl edit trail` writes. The last ExecStart is the one that counts.
unit_text() {
	[ -f "$UNIT" ] || return 0
	text=$(systemctl cat trail 2>/dev/null) || text=$(as_root systemctl cat trail)
	printf '%s\n' "$text"
}

# unit_cmd prints the command line that an installed trail.service runs.
unit_cmd() {
	unit_text | sed -n 's/^ExecStart=[-@:+!|]*//p' | tail -n 1
}

# default_dir prints where the service runs its binary from, so that an update
# replaces the one in use.
default_dir() {
	bin=
	if uses_systemd; then
		bin=$(unit_cmd)
		bin=${bin%% *}
	fi
	case $bin in
	/*/trail) printf '%s\n' "${bin%/trail}" ;;
	*) printf '/usr/local/bin\n' ;;
	esac
}

# choose_dir sets dir, an absolute path, and BIN. It stops before anything is
# changed when trail.service would have to run a binary that it cannot see.
choose_dir() {
	dir=${TRAIL_INSTALL_DIR:-$(default_dir)}
	case $dir in
	/) ;;
	/*) dir=${dir%/} ;;
	*) dir=$(pwd)/${dir%/} ;;
	esac
	BIN="$dir/trail"
	uses_systemd || return 0
	if [ -f "$UNIT" ] && ! moves_unit; then
		return 0
	fi
	case $dir/ in
	/home/* | /root/* | /run/user/*)
		die "trail.service cannot run from $dir: systemd hides home directories from it (ProtectHome). Nothing was changed. Choose another directory, such as TRAIL_INSTALL_DIR=/opt/trail, or set TRAIL_NO_SERVICE=1 to install the binary only"
		;;
	esac
}

install_binary() {
	version=${TRAIL_VERSION:-latest}
	if [ -n "${TRAIL_DOWNLOAD_URL:-}" ]; then
		base=${TRAIL_DOWNLOAD_URL%/}
	elif [ "$version" = latest ]; then
		base="https://github.com/$REPO/releases/latest/download"
	else
		base="https://github.com/$REPO/releases/download/$version"
	fi
	name="trail_${OS}_${ARCH}.tar.gz"
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT

	say "Downloading $name ($version)"
	fetch "$base/$name" "$tmp/$name" || die "download failed: $base/$name"
	fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "download failed: $base/checksums.txt"
	want=$(awk -v n="$name" '$2 == n || $2 == "*"n { print $1 }' "$tmp/checksums.txt")
	[ -n "$want" ] || die "$name is not listed in checksums.txt"
	got=$(sha256 "$tmp/$name")
	[ "$got" = "$want" ] || die "checksum mismatch for $name: got $got, want $want"
	say "Checksum OK"

	tar -xzf "$tmp/$name" -C "$tmp" trail
	mkdir -p "$dir" 2>/dev/null || true
	root=
	if ! { [ -d "$dir" ] && [ -w "$dir" ]; }; then
		root=as_root
		as_root mkdir -p "$dir"
	fi
	! $root test -d "$BIN" || die "$BIN is a directory; choose another TRAIL_INSTALL_DIR"
	# Try it next to the old one, which stays until the new one is known to run.
	# Not in $tmp: /tmp can be mounted noexec. With $root, because the calling user
	# may not be allowed to enter $dir.
	new="$dir/.trail.new"
	$root install -m 0755 "$tmp/trail" "$new"
	if ! ver=$($root "$new" version); then
		$root rm -f "$new"
		die "the downloaded trail does not run on this machine; $BIN was not changed"
	fi
	$root mv -f "$new" "$BIN"
	say "Installed $ver to $BIN"
}

# host_tz prints this server's IANA time zone, or UTC when it cannot tell.
host_tz() {
	tz=
	if have timedatectl; then
		tz=$(timedatectl show -p Timezone --value 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && [ -r /etc/timezone ]; then
		tz=$(head -n 1 /etc/timezone 2>/dev/null || true)
	fi
	if [ -z "$tz" ] && [ -L /etc/localtime ]; then
		tz=$(readlink /etc/localtime 2>/dev/null || true)
		tz=${tz#*zoneinfo/}
	fi
	case $tz in
	"" | */../* | ../* | /* | *..*) tz=UTC ;;
	esac
	if [ ! -e "/usr/share/zoneinfo/$tz" ]; then
		tz=UTC
	fi
	printf '%s\n' "$tz"
}

# moves_unit tells whether an existing trail.service has to change to run $BIN:
# only when TRAIL_INSTALL_DIR asks for another place, and only a command that it
# knows, so not a start script, and not one that a drop-in file overrules. It sets
# cmd and old, the path that runs now.
moves_unit() {
	cmd=$(unit_cmd)
	old=${cmd%% *}
	case " $cmd " in
	*" $BIN "*) return 1 ;;
	esac
	case ${TRAIL_INSTALL_DIR:+moved}$old in
	moved/*/trail) [ "$(unit_text | grep -c '^ExecStart=.')" -eq 1 ] ;;
	*) return 1 ;;
	esac
}

# point_unit makes an existing trail.service run $BIN. It changes the path and
# nothing else, and keeps the old unit in $tmp/unit.old.
point_unit() {
	if ! moves_unit; then
		case " $cmd " in
		*" $BIN "*) ;;
		*) say "Note: trail.service runs '$cmd'. If that does not start $BIN, change its ExecStart; 'systemctl cat trail' shows which file sets it." ;;
		esac
		return 0
	fi
	as_root cat "$UNIT" >"$tmp/unit.old"
	OLD=$old NEW=$BIN awk '
		/^ExecStart=/ && (i = index($0, ENVIRON["OLD"])) {
			$0 = substr($0, 1, i - 1) ENVIRON["NEW"] substr($0, i + length(ENVIRON["OLD"]))
		}
		{ print }' "$tmp/unit.old" >"$tmp/unit"
	[ -s "$tmp/unit" ] || die "cannot read $UNIT"
	as_root cp "$tmp/unit" "$UNIT"
	say "trail.service now runs $BIN instead of $old"
}

# service_addr prints the address the running service got from its settings.
service_addr() {
	a=$(as_root cat "/proc/$1/environ" 2>/dev/null | tr '\0' '\n' | sed -n 's/^TRAIL_ADDR=//p')
	[ -n "$a" ] || a=$(as_root sed -n 's/^TRAIL_ADDR=//p' /etc/trail.env 2>/dev/null | tail -n 1)
	printf '%s\n' "${a:-:8080}"
}

# wait_running returns 0 once the service has been one process for 3 seconds and
# answers its health check. Both count: systemctl calls a service started before
# it has opened its port, and on a taken port another program answers the check.
# A start script can set an address that is not visible here, so for a command that
# is not $BIN itself it is enough to stay up.
# It returns 1 when the service keeps dying and 2 when it never answers.
wait_running() {
	cmd=$(unit_cmd)
	steady=0
	deaths=0
	last=
	i=0
	while [ $i -lt $START_WAIT ]; do
		sleep 1
		i=$((i + 1))
		pid=$(systemctl show -p MainPID trail | sed 's/^MainPID=//')
		if [ "${pid:-0}" != 0 ] && [ "$pid" = "$last" ] && systemctl is-active --quiet trail; then
			steady=$((steady + 1))
		else
			steady=0
			[ $i -eq 1 ] || deaths=$((deaths + 1))
		fi
		last=$pid
		[ $deaths -lt 3 ] || return 1
		if [ $steady -ge 3 ]; then
			addr=$(service_addr "$pid")
			# As root, which can enter the directory of $BIN when the caller cannot. Not
			# with env, which takes a path with "=" in it for a variable.
			t=$(date +%s)
			# shellcheck disable=SC2016 # the inner sh expands them
			if as_root sh -c 'TRAIL_ADDR=$1 exec "$2" health' sh "$addr" "$BIN" >/dev/null 2>&1; then
				return 0
			fi
			# The check waits up to 3 seconds for an answer. A larger difference means
			# that the clock was set, which says nothing about the time that passed.
			t=$(($(date +%s) - t))
			case $t in [1-4]) i=$((i + t)) ;; esac
			if [ "${cmd%% *}" != "$BIN" ] && [ $steady -ge $SCRIPT_WAIT ]; then
				say "Note: trail.service has been running for $steady seconds, but this script could not check that Trail answers. '$cmd' may use an address that is not known here."
				return 0
			fi
		fi
	done
	return 2
}

# restart_service sets up to 0 when the service runs, else to the result of wait_running.
restart_service() {
	as_root systemctl daemon-reload
	as_root systemctl enable trail
	as_root systemctl reset-failed trail 2>/dev/null || true # or a crash loop just before blocks this start
	up=0
	if as_root systemctl restart trail; then
		wait_running || up=$?
	else
		up=1
	fi
}

# start_service (re)starts the service and stops with an error unless it stays up.
# It sets addr, and pw when this start generated the dashboard password.
start_service() {
	since=$(date '+%Y-%m-%d %H:%M:%S')
	restart_service
	pw=$(as_root journalctl -u trail --since "$since" --no-pager -o cat 2>/dev/null | sed -n 's/.*Log in with:  //p' | tail -n 1)
	[ $up -ne 0 ] || return 0
	say ""
	say "The last lines of its log:"
	as_root journalctl -u trail --since "$since" --no-pager -o cat -n 20 2>/dev/null || true
	say ""
	if [ -n "$pw" ]; then
		say "The dashboard password was generated: $pw"
	fi
	if [ $up -eq 2 ]; then
		die "trail.service runs, but did not answer for $START_WAIT seconds. The first start of a new version can take longer on a large database. Follow it with: journalctl -u trail -f"
	fi
	# Status 203: systemd could not execute the file, so the new version never ran
	# and going back to the old one is safe for the database.
	cmd=$(unit_cmd)
	if [ "${cmd%% *}" = "$BIN" ] && [ "$(systemctl show -p ExecMainStatus trail)" = ExecMainStatus=203 ]; then
		why="systemd cannot run $BIN. The service's user may not enter that directory, or it is a home directory, which ProtectHome hides."
		if [ ! -f "$tmp/unit.old" ]; then
			die "$why Run this script again with a directory that the service can reach, such as TRAIL_INSTALL_DIR=/usr/local/bin"
		fi
		as_root cp "$tmp/unit.old" "$UNIT"
		BIN=$old
		restart_service
		[ $up -eq 0 ] || die "$why trail.service has its old command back, but does not run with it either. See: journalctl -u trail"
		die "$why trail.service runs $old again. Choose another directory with TRAIL_INSTALL_DIR"
	fi
	die "trail.service does not stay up; its log above says why. The settings are in /etc/trail.env, and running this script again does not change them. Edit that file, then: systemctl reset-failed trail; systemctl restart trail"
}

setup_service() {
	if [ -f "$UNIT" ]; then
		point_unit
		start_service
		say "Restarted trail.service. Settings in /etc/trail.env are unchanged."
		if [ -n "$pw" ]; then
			say "Dashboard password: $pw"
		fi
		return
	fi
	if ! id trail >/dev/null 2>&1; then
		as_root useradd --system --home-dir /var/lib/trail --create-home --shell /usr/sbin/nologin trail
	fi
	as_root mkdir -p /var/lib/trail
	as_root chown trail:trail /var/lib/trail
	as_root chmod 0750 /var/lib/trail
	if [ ! -f /etc/trail.env ]; then
		as_root sh -c "umask 077; cat >/etc/trail.env" <<EOF
# Trail settings, read by trail.service. See SELF_HOSTING.md for every option.
TRAIL_DB=/var/lib/trail/trail.db
TRAIL_ADDR=${TRAIL_ADDR:-127.0.0.1:8080}
TRAIL_TZ=${TRAIL_TZ:-$(host_tz)}
# Leave TRAIL_PASSWORD unset to use the password printed in the log on first start.
#TRAIL_PASSWORD=
#TRAIL_SITES=blog=example.com
EOF
	fi
	as_root sh -c "cat >$UNIT" <<EOF
[Unit]
Description=Trail web analytics
After=network-online.target
Wants=network-online.target

[Service]
User=trail
Group=trail
EnvironmentFile=/etc/trail.env
ExecStart=$BIN serve
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/trail
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
	start_service
	say ""
	say "Trail is running (systemctl status trail) and listening on $addr."
	if [ -n "$pw" ]; then
		say "Dashboard password: $pw"
		say "It is shown only once. Set TRAIL_PASSWORD in /etc/trail.env to choose your own."
	else
		say "Find the dashboard password with: journalctl -u trail | grep 'Log in'"
	fi
	say ""
	say "Next: serve it over HTTPS. With Caddy installed, put this in /etc/caddy/Caddyfile:"
	say "  stats.example.com {"
	say "  	reverse_proxy $addr"
	say "  }"
	say "then: sudo systemctl reload caddy. Full guide: https://github.com/$REPO/blob/main/SELF_HOSTING.md"
}

main() {
	detect
	choose_dir
	install_binary
	if ! uses_systemd; then
		say ""
		say "Run it with:"
		say "  TRAIL_DB=\$HOME/trail.db $BIN serve"
		say "The first start prints the dashboard password. Open http://localhost:8080."
		say "Full guide: https://github.com/$REPO/blob/main/SELF_HOSTING.md"
		return
	fi
	setup_service
}

main "$@"
