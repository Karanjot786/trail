# Self-hosting Trail

Trail is one Go binary with the dashboard and the tracker inside it, and one SQLite file for the data. There is no database server, queue or cache to run. This guide gets it running on your own machine in one or two commands, then covers HTTPS, updates, backups and every setting.

- [Prerequisites](#prerequisites)
- [Option 1: Docker, one command](#option-1-docker-one-command)
- [Option 2: Docker Compose with automatic HTTPS, two commands](#option-2-docker-compose-with-automatic-https-two-commands)
- [Option 3: Binary and systemd, no Docker](#option-3-binary-and-systemd-no-docker)
- [First login and adding a site](#first-login-and-adding-a-site)
- [Updating](#updating)
- [Backups](#backups)
- [Environment variables](#environment-variables)
- [Reverse proxies and the visitor IP](#reverse-proxies-and-the-visitor-ip)
- [Troubleshooting](#troubleshooting)
- [Other platforms](#other-platforms)

## Prerequisites

- A Linux server (amd64 or arm64). The smallest VPS is plenty to start; a Mac or a Raspberry Pi 4 works too.
- For HTTPS: a domain or subdomain, such as `stats.example.com`, whose DNS `A`/`AAAA` record points at the server, and ports 80 and 443 open.
- Docker with the Compose plugin for options 1 and 2 (`curl -fsSL https://get.docker.com | sh` installs both), or nothing at all for option 3.

You do not need to set a password or a secret. On first start Trail generates a dashboard password, prints it once in the log, and keeps the session-signing key in its database, so logins survive restarts. Set `TRAIL_PASSWORD` if you would rather choose your own.

## Option 1: Docker, one command

```sh
docker run -d --name trail --restart unless-stopped -p 8080:8080 -v trail-data:/data ghcr.io/karanjot786/trail
```

Then read the generated password and open http://localhost:8080 (or `http://<server-ip>:8080`):

```sh
docker logs trail 2>&1 | grep 'Log in'
```

To pick the password yourself, add `-e TRAIL_PASSWORD=...`. Everything Trail stores is in the `trail-data` volume, at `/data/trail.db`.

The image is about 40 MB, runs as a non-root user on a distroless base, and has a built-in health check (`docker ps` shows `healthy`). Tags: `latest` is the newest release, `X.Y.Z` and `X.Y` pin a release, and `edge` follows the `main` branch.

Plain HTTP is fine for trying Trail out. For real sites, put it behind HTTPS: browsers send the session cookie securely, and many sites block scripts loaded over plain HTTP. Option 2 does that for you.

## Option 2: Docker Compose with automatic HTTPS, two commands

[`deploy/compose.yaml`](deploy/compose.yaml) runs Trail behind [Caddy](https://caddyserver.com), which gets and renews a Let's Encrypt certificate on its own.

```sh
curl -fsSLO https://raw.githubusercontent.com/karanjot786/trail/main/deploy/compose.yaml
echo "DOMAIN=stats.example.com" > .env && docker compose up -d
```

Open `https://stats.example.com` and log in with the password from:

```sh
docker compose logs trail | grep 'Log in'
```

To keep the settings for later `docker compose` commands, put them in a `.env` file next to `compose.yaml` instead of on the command line:

```sh
DOMAIN=stats.example.com
TRAIL_PASSWORD=choose-a-long-one     # optional
TRAIL_TZ=Europe/Berlin               # optional, default UTC
TRAIL_SITES=blog=example.com         # optional, you can add sites in the dashboard
```

Every other setting [below](#environment-variables) goes there too, except `TRAIL_DB` and `TRAIL_ADDR`. A `compose.yaml` from v0.2.0 or earlier passes on only the ones above; download it again to use the others.

Trail's port is not published; only Caddy reaches it, over the private Compose network, so the visitor IP that Caddy forwards is trusted with no extra setup.

If ports 80 and 443 are already taken by another proxy on the server, skip Compose: run option 1 with `-p 127.0.0.1:8080:8080` and point your existing proxy at it (see [Reverse proxies](#reverse-proxies-and-the-visitor-ip)).

## Option 3: Binary and systemd, no Docker

```sh
curl -fsSL https://raw.githubusercontent.com/karanjot786/trail/main/install.sh | sh
```

The script:

1. downloads the right archive for your OS and CPU from the latest GitHub release;
2. checks it against the release's `checksums.txt` and stops on a mismatch;
3. installs `trail` to `/usr/local/bin`;
4. on Linux with systemd, creates a `trail` system user, `/var/lib/trail` for the database, `/etc/trail.env` (mode 600) for settings and a hardened `trail.service`, starts it and prints the dashboard password.

Trail then listens on `127.0.0.1:8080`, so add HTTPS with Caddy:

```
# /etc/caddy/Caddyfile
stats.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

```sh
sudo systemctl reload caddy
```

Options for the script, set as environment variables: `TRAIL_VERSION=v0.3.0` pins a release, `TRAIL_ADDR=:8080` listens on every interface, `TRAIL_INSTALL_DIR=/opt/trail` installs elsewhere, and `TRAIL_NO_SERVICE=1` skips systemd. The service cannot run a binary in a home directory, so use one only together with `TRAIL_NO_SERVICE=1`:

```sh
curl -fsSL https://raw.githubusercontent.com/karanjot786/trail/main/install.sh | TRAIL_NO_SERVICE=1 TRAIL_INSTALL_DIR=$HOME/.local/bin sh
```

Prefer to read the script before running it? Download it, look, then run `sh install.sh`. Or skip it: download `trail_linux_amd64.tar.gz` and `checksums.txt` from the [releases page](https://github.com/karanjot786/trail/releases), check with `sha256sum -c --ignore-missing checksums.txt`, and run `TRAIL_DB=/var/lib/trail/trail.db trail serve` however you like.

To build from source instead (Go 1.26+, Node 22+, pnpm): `git clone https://github.com/karanjot786/trail && cd trail && make build`.

## First login and adding a site

1. Open the dashboard and log in with the generated password (or your `TRAIL_PASSWORD`).
2. Go to **Settings → Add site** and enter the domain the site runs on.
3. Copy the snippet from the site's **Install** panel into your site's `<head>`:

   ```html
   <script defer src="https://stats.example.com/_t/t.js" data-site="blog"
     data-api="https://stats.example.com/_t/e"></script>
   ```

4. The panel shows "Waiting for first event" until your first visit lands.

Lost the generated password? Make a new one and restart:

```sh
docker exec trail /trail reset-password && docker restart trail   # Docker
docker compose exec trail /trail reset-password && docker compose restart trail   # Compose
sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail reset-password && sudo systemctl restart trail   # systemd
```

Setting `TRAIL_PASSWORD` always wins over the generated password.

## Updating

Schema changes run at startup, so an update is a new binary or image over the same database. [Back up](#backups) first.

| Install | Update |
|---|---|
| Docker | `docker pull ghcr.io/karanjot786/trail && docker stop -t 30 trail && docker rm trail`, then the same `docker run` as before. Not `docker rm -f`: it kills Trail before it can write the last events |
| Compose | `docker compose pull && docker compose up -d` |
| Binary | run the install script again: it replaces the binary and restarts the service, leaving `/etc/trail.env` and the data alone |
| From source | `git pull && make build`, then `sudo install -m 0755 trail /usr/local/bin/trail && sudo systemctl restart trail` |

From v0.2.0 to v0.3.0: read [Before you upgrade](site/docs/changelog.md) and make a [backup](#backups); `<db>.pre-fold` is from the first start of v0.2.0 and is no backup of this update. To go back, start v0.2.0 on the same database, without `trail unfold`. With Compose, the new `compose.yaml` restarts Caddy once, so connections are refused for about 7 seconds.

What an update from v0.1 changes for people:

- Everyone signed in to the dashboard is signed out once (since v0.2.0 session cookies are bound to the password). Logins from v0.2.0 stay valid.
- IPv6 visitors get a new private-mode id once, and share a rate-limit bucket per /64 network. IPv4 is unchanged.
- `TRAIL_TZ` defaults to `UTC`. Before v0.2.0 it was `Asia/Kolkata`: if you ran v0.1 without setting it, set `TRAIL_TZ=Asia/Kolkata` to keep your day boundaries. Stored events are the same either way.
- Visits to subdomains count as `production`. Those stored before v0.2.0 keep `preview`, so the default view can show a jump on the day of the upgrade.
- The server no longer sets the `_t_id` cookie; the script does. On Safari, script-written storage expires after 7 days without a visit.

Pin a version (`ghcr.io/karanjot786/trail:0.3`, `TRAIL_VERSION=v0.3.0`) if you want to choose when to move. Read the [changelog](site/docs/changelog.md) before a big jump. The tracker is embedded, so your sites get the new `t.js` once the server restarts.

### Upgrading: history fold

The first start of a release that stores engagement on the pageview row (a visit's engaged time and scroll depth are folded into the pageview, instead of one extra row per engage) folds your existing history in the background, in small steps, while Trail keeps collecting. Totals stay the same; single sessions at the edge of a range, or under an hour filter, can show another duration ([why](site/docs/operations/upgrades.md)).

- **Backup.** Before the first step, Trail copies the database to `<db>.pre-fold` (`VACUUM INTO`). It needs about 1.2 times the database size free in that folder; without it the fold waits and the log says how much. `TRAIL_FOLD_NO_BACKUP=1` skips the copy. Trail never deletes the file, and it holds all your data from before the upgrade, so delete it once you are sure that you keep the new version. Only a website that you remove together with its data is removed from it too.
- **Disk.** Deleted rows leave free space inside the file. Files up to 256 MB are compacted automatically once the fold is done. That needs about twice as much free space as the file holds data, on top of the backup; with less, Trail leaves it out and the log says so. For a larger file, or later, run `trail compact` in a quiet hour: `docker exec trail /trail compact`, or `sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail compact`.
- **Roll back to a version older than v0.2.0.** Stop Trail, run `trail unfold` with the newer version (it rewrites the engage rows older ones read), then start the older one. The command is `sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail unfold`, or `docker run --rm --volumes-from trail ghcr.io/karanjot786/trail unfold` with the image tag you are leaving, or `docker compose run --rm trail unfold`. Restoring `<db>.pre-fold` also works but loses events collected since.
- **Export.** The NDJSON export now carries a `dwell_ms` field, and has no engage rows for folded pageviews.

## Backups

Everything (events, sites, goals, tokens, the generated password and session key) is in one SQLite file. Back it up and you have backed up Trail.

The safe way while Trail runs is SQLite's online backup, which writes a consistent copy:

```sh
# Docker (the image has no shell, so use a throwaway container)
docker run --rm --volumes-from trail -v /backups:/backups alpine sh -c \
  'apk add -q sqlite && test -s /data/trail.db && sqlite3 /data/trail.db ".backup /backups/trail-$(date +%F).db"'

# Compose
docker run --rm --volumes-from trail-trail-1 -v /backups:/backups alpine sh -c \
  'apk add -q sqlite && test -s /data/trail.db && sqlite3 /data/trail.db ".backup /backups/trail-$(date +%F).db"'

# Install script (needs the sqlite3 package)
sudo mkdir -p /backups
sudo sh -c 'test -s /var/lib/trail/trail.db && sqlite3 /var/lib/trail/trail.db ".backup /backups/trail-$(date +%F).db"'
```

Check the size of the first one. Run it daily from root's cron (one line, and write `%` as `\%` inside a crontab), and copy `/backups` off the server.

`.backup` also works when Trail is stopped. A plain `cp` of `trail.db` is complete only after a clean stop: while Trail runs, or after a kill or a crash, recent events are still in `trail.db-wal`. If that file is there and not empty, a copy of `trail.db` alone misses them.

To restore, put your backup's name in place of `trail-2026-11-24.db`:

```sh
# Docker (with Compose, write trail-trail-1 instead of trail, three times)
docker stop trail &&
docker run --rm --volumes-from trail -v /backups:/backups alpine sh -c \
  'cp /backups/trail-2026-11-24.db /data/trail.db && rm -f /data/trail.db-wal /data/trail.db-shm && chown 65532:65532 /data/trail.db' &&
docker start trail

# Install script
sudo systemctl stop trail &&
sudo cp /backups/trail-2026-11-24.db /var/lib/trail/trail.db &&
sudo rm -f /var/lib/trail/trail.db-wal /var/lib/trail/trail.db-shm &&
sudo chown trail:trail /var/lib/trail/trail.db &&
sudo systemctl start trail
```

To move servers, install Trail on the new one, start it once, copy the backup there and restore it the same way. More in [Backups](site/docs/operations/backups.md).

## Environment variables

None are required.

| Variable | Default | What it does |
|---|---|---|
| `TRAIL_PASSWORD` | generated | Dashboard password, 12 characters or more (a shorter one works, with a warning in the log). Unset: one is generated on first start, printed once in the log, and only its hash is stored. 5 wrong passwords from one address lock it out for 15 minutes (see [Login lock](site/docs/operations/configuration.md#login-lock)); failures are logged as `auth: failed login from ...` |
| `TRAIL_SECRET` | stored in the database | Signs session cookies, 32+ characters. Unset: a random key is created on first start and kept in the database, so logins survive restarts |
| `TRAIL_DB` | `trail.db` (`/data/trail.db` in Docker, `/var/lib/trail/trail.db` with install.sh) | Path of the SQLite file |
| `TRAIL_ADDR` | `:8080` | Listen address. `127.0.0.1:8080` keeps it private behind a local proxy |
| `TRAIL_SITES` | empty | `id=domain,id2=domain2`, added at startup if missing. Or add sites in **Settings** |
| `TRAIL_TZ` | `UTC` (install.sh writes the server's own zone) | IANA timezone for daily buckets, e.g. `Europe/Berlin`. The dashboard shows days in this zone. A bad name stops the server at start; a bad `tz` on an API call is a `400` |
| `TRAIL_TRUSTED_PROXIES` | `private,cloudflare` | Which proxies may report the visitor IP. See below |
| `TRAIL_GEO_DB` | unset | Path to a City `.mmdb` (DB-IP Lite City, GeoLite2 City) for region and city. Country works without it |
| `TRAIL_API_TOKENS` | unset | `name:token:scope,...` for the read API and MCP. You can also create tokens in **Settings** |
| `TRAIL_INGEST_RPS` | `50` | Event requests per second per visitor IP, burst twice that. `0` turns it off |
| `TRAIL_AGENT_LISTS` | unset | `off` stops fetching the published AI agent IP lists |
| `TRAIL_DEMO` | unset | `1` serves a read-only demo at `/demo` |

The full reference, with allowed origins and environments, is in [Configuration](site/docs/operations/configuration.md).

Commands, run as `trail <command>` (`docker exec trail /trail <command>` in Docker):

| Command | What it does |
|---|---|
| `serve` | Run the server (the default) |
| `health` | Exit 0 if the local server is healthy (`/healthz`), else print the reason. The Docker health check uses it |
| `reset-password` | Replace the generated password and print the new one. Restart Trail afterwards |
| `compact` | Shrink the `TRAIL_DB` file, and clear what deleted rows left in it. Needs free disk space |
| `unfold` | Prepare the database for a version older than v0.2.0, see [Upgrading](#upgrading-history-fold). Stop the server first |
| `version` | Print the version |
| `seed` | Fill `TRAIL_DB` with fake data, for trying the dashboard |
| `crawlers import` | Import AI crawler hits from server logs |

`GET /healthz` returns `200 ok` for uptime monitors, and needs no login. It returns `503` when the database does not answer, or when no event could be written for a minute or more (a full disk, for example). Events wait in memory meanwhile, so fix the cause before you restart Trail. See [Health check](site/docs/operations/configuration.md#health).

## Reverse proxies and the visitor IP

Trail uses the visitor IP for the per-IP rate limit, the country lookup and the private-mode visitor key, and never stores it. It reads `X-Forwarded-For` (and `CF-Connecting-IP` from Cloudflare) only when the connection comes from a proxy it trusts. The default, `private,cloudflare`, trusts loopback and private networks plus Cloudflare's published ranges, which covers a proxy on the same machine, a Docker network and Cloudflare.

**Caddy** sets the headers for you:

```
stats.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

Once HTTPS works and will stay, you can tell browsers never to use plain HTTP for this name: add `header Strict-Transport-Security max-age=31536000` inside the braces (nginx: `add_header Strict-Transport-Security max-age=31536000 always;`). Trail does not send it by itself, because a browser that saw it once refuses the address over plain HTTP for a year.

**nginx:**

```nginx
server {
    listen 443 ssl;
    server_name stats.example.com;
    # ssl_certificate ... (certbot --nginx fills these in)

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

**Cloudflare** in front (orange cloud) works with the default, directly or through a local Caddy or nginx. Use SSL mode "Full (strict)".

**A load balancer with a public IP** (some cloud load balancers): add its address, e.g. `TRAIL_TRUSTED_PROXIES=private,198.51.100.0/24`. A list replaces the default, so keep `private` or `cloudflare` if you need them.

Whatever the proxy, publish Trail's port on `127.0.0.1` only (`-p 127.0.0.1:8080:8080`, or `TRAIL_ADDR=127.0.0.1:8080`) so nobody reaches it around the proxy. The session cookie is marked `Secure` when the proxy sends `X-Forwarded-Proto: https`.

To load the tracker from your own site's domain (it survives more ad blockers), add a `/_t/*` rewrite there: see [Rewrites](site/docs/install/rewrites.md).

## Troubleshooting

- **`unable to open database file` in Docker.** The volume's directory is not writable by the container user (uid 65532). Use a named volume (`-v trail-data:/data`) as above. For a bind mount, `sudo chown 65532:65532 /path/on/host` first.
- **`readonly database` at the start.** The database belongs to another user, usually root after a restore. Give it back: see the last lines of [Backups](#backups).
- **No password in the log.** It is printed only on the very first start of a new database. Run `trail reset-password` (see [above](#first-login-and-adding-a-site)) or set `TRAIL_PASSWORD`.
- **Caddy cannot get a certificate.** Check that the domain's DNS points at this server and that ports 80 and 443 are open in the firewall and the cloud provider's security group: `docker compose logs caddy` says which.
- **Signed out after every restart.** You set `TRAIL_SECRET` to a value that changes on each start. Unset it, or fix it to one value.
- **systemd says "Start request repeated too quickly".** The service failed several times in a few seconds, for example because of a wrong port. Fix `/etc/trail.env`, then `sudo systemctl reset-failed trail; sudo systemctl restart trail`.
- **Every visit has the same country, or is rate limited together.** Your proxy's IP is not trusted, so Trail sees the proxy instead of the visitor. See [Reverse proxies](#reverse-proxies-and-the-visitor-ip).
- **The container is `unhealthy`.** `docker exec trail /trail health` gives the reason and `docker logs trail` the details. `events cannot be written` usually means a full disk: free some space, and Trail stores the waiting events by itself. Do not restart it first.
- **Events do not show up, or the install check says Blocked.** The check separates failures from warnings (bot protection on your site, a robots.txt that blocks AI crawlers). Preview hosts need an allowed-origin pattern such as `*-acme.vercel.app`. Rocket Loader needs `data-cfasync="false"` on the script tag.
- **Events do not show up.** Work through [Troubleshooting](site/docs/operations/troubleshooting.md): it covers the script tag, status codes and allowed origins.

## Other platforms

These run the same image with a volume mounted at `/data`; there are no one-click templates yet.

- **Fly.io:** copy [`fly.toml.example`](fly.toml.example) to `fly.toml`, then `fly launch --no-deploy --copy-config && fly volumes create trail_data --size 1 && fly deploy`. See [Fly.io](site/docs/install/fly.md).
- **Railway, Render, Coolify, Dokploy:** deploy the image `ghcr.io/karanjot786/trail`, attach a persistent volume at `/data`, expose port 8080, and read the generated password from the logs.
