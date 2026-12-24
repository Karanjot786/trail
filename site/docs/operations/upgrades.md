---
title: Upgrades
description: Upgrade Trail to a new version over the same SQLite file, with no migrations to run by hand.
---

# Upgrades

An upgrade is a new binary or image over the same SQLite file. Schema changes run at startup: missing tables are created and missing columns added, so there are no migrations to run by hand.

1. [Back up](/operations/backups) the database.
2. Get the new version and restart:

   | Install | Update |
   |---|---|
   | Docker | `docker pull ghcr.io/karanjot786/trail`, then `docker stop -t 30 trail && docker rm trail` and the same `docker run` as before. Not `docker rm -f`: it kills Trail before it can write the last events |
   | Compose | `docker compose pull && docker compose up -d` |
   | Install script | Run the [install command](/install/binary) again. It replaces the binary and restarts `trail.service`, leaving `/etc/trail.env` and the data alone |
   | From source, built on the server | `git pull && make build`, then `sudo install -m 0755 trail /usr/local/bin/trail && sudo systemctl restart trail` (or `docker build` and recreate the container) |
   | From source, built elsewhere | `git pull`, repeat the [build and copy](/install/binary#build-from-source), then `sudo systemctl restart trail` |
   | Fly.io | `git pull && fly deploy` |

   Pin a version to choose when you move: `ghcr.io/karanjot786/trail:0.3` (or `:0.3.0`), or `TRAIL_VERSION=v0.3.0` for the install script. `:edge` follows the `main` branch.

The tracker files are embedded in the binary, so sites that load `/_t/t.js` get the new tracker as soon as the server restarts. They are served with `Cache-Control: public, max-age=3600`, so browsers pick them up within an hour.

Read the [changelog](/changelog) before upgrading. For v0.3.0, start with [Before you upgrade](/changelog#before-v0-3-0): it lists what to do, which numbers change and what is refused now.

Every upgrade restarts the server, and a restart gives all private visitors (those counted without a cookie) a new id. People who are in the middle of a visit, or who come back later the same day, are counted a second time, so Visitors for the day of an upgrade is a little too high and What changed can show that day as growth. Upgrade in a quiet hour to keep it small. See [what private counting cannot do](/tracking/privacy#limits).

## From v0.2.0 to v0.3.0 {#v0-3-0}

- **Start with [Before you upgrade](/changelog#before-v0-3-0).** Nobody is signed out.
- **The backup is the one you make in step 1.** `<db>.pre-fold` is no backup of this upgrade: it holds your data from before the history was folded, on the first start of v0.2.0.
- **The first start builds one small index** and sets the version of the database to 5. This took a tenth of a second on 200 MB.
- **Compose: Caddy restarts once** when you download the new [`compose.yaml`](/install/docker#compose). For about 7 seconds connections are refused, instead of about half a second as in other updates. A page that is still open sends its events again; what a visitor's last page could not send can be lost.
- **To go back to v0.2.0, start the old version on the same database.** It opens the new version of the file. Do not run `trail unfold` for this: it is only for versions older than v0.2.0, takes a while, makes the file much larger, and the next upgrade has to fold everything again. Browsers keep the newer `t.js` for up to an hour. Until then, in full mode, v0.2.0 can count a purchase or another event twice, because it does not know the ids that tell a copy from a second event.

## From v0.1 to v0.2.0 or later

- **Everyone signed in to the dashboard is signed out once.** Since v0.2.0 session cookies are bound to the password, so sign in again. Logins from v0.2.0 stay valid in later versions.
- **IPv6 visitors get a new private id once.** Rate limits and private-mode ids now use the /64 network of an IPv6 address. IPv4 visitors and full-mode visitors keep theirs.
- **`TRAIL_TZ` defaults to `UTC`.** Before v0.2.0 the default was `Asia/Kolkata`. If you ran v0.1 without setting it, your days now begin 5.5 hours later and past daily numbers change; set `TRAIL_TZ=Asia/Kolkata` to keep them. Stored events are the same either way, and Compose and install script users were already on another zone. Set it if you rely on another zone for day boundaries; the install script writes the host's zone on a new install. A name Trail does not know stops the server at start.
- **Subdomain visits count as `production` from v0.2.0 on.** Visits to a subdomain of your site's domain, such as `blog.example.com`, were stored as `preview` before. They keep that label, because Trail cannot tell it from one you set with `data-env`. So the default view of a site with busy subdomains shows a jump on the day of the upgrade that is not growth. Choose all environments to compare across that day.
- **Regions stored as codes get their names.** Before v0.2.0, visits through a proxy with edge location stored `MH` where Trail now stores `Maharashtra`, so one region had two rows. Trail renames the old ones in the background, once, in small steps.
- **The server no longer sets `_t_id`.** See [the cookie](/tracking/privacy#the-t-id-cookie).
- **The first start folds your history.** A release that stores a visit's engaged time and scroll depth on the pageview row folds your existing engage rows into their pageviews in the background, in small steps, while Trail keeps collecting. Totals stay the same during and after. Time on page now belongs to the page view, so a visit that crosses the end of a range brings its whole duration, and with an hour filter the time counts for the hour the page was opened. Single sessions at those edges can show another duration or last-seen time than before.
  - **Backup.** Before the first step Trail copies the database to `<db>.pre-fold` (`VACUUM INTO`), off the collection path. It needs about 1.2 times the database size free in that folder; without it the fold waits and the log says how much. `TRAIL_FOLD_NO_BACKUP=1` skips the copy. Trail never deletes the file, and it holds all your data from before the upgrade, so delete it once you are sure that you keep the new version. Only a website that you remove together with its data is removed from it too. If you roll back and upgrade again later, a new copy replaces it.
  - **Disk.** Deleted rows leave free space inside the file. Files up to 256 MB are compacted automatically once the fold is done. That takes about twice as much free space as the file holds data, on top of the backup, when the temp directory (`TMPDIR`, else `/var/tmp`) is on the same disk; with less, Trail leaves it out and the log says so. For a larger file, or after you have made room, run `trail compact` in a quiet hour. It checks the space first, and Trail can keep running: `docker exec trail /trail compact`, or `sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail compact` with the install script.
  - **Roll back to a version older than v0.2.0.** Stop Trail first, then run `trail unfold` with the **newer** version (it rewrites the engage rows older versions read, and older versions do not have the command), then start the older version. The command refuses to run while a server uses the database.

    ```sh
    # Install script
    sudo systemctl stop trail
    sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail unfold

    # Docker, with the image tag you are leaving
    docker stop -t 30 trail
    docker run --rm --volumes-from trail ghcr.io/karanjot786/trail unfold

    # Compose, before you change the image
    docker compose stop trail
    docker compose run --rm trail unfold
    ```

    [Restoring](/operations/backups#restore) `<db>.pre-fold` also works but loses events collected since.
- **The first start builds new indexes.** This happens at startup, before Trail accepts events, so on a large database the start takes longer once.
- **`trail-analytics` 0.3 proxies answer `503` when `TRAIL_SITE` or `TRAIL_CRAWL_TOKEN` is missing.** Run `npx trail-analytics init` again, or set both variables, then redeploy.

## Compact the database {#compact}

`trail compact` writes the database file again. It gives free space back to the disk, and it clears what deleted rows left in the file, so run it after you [remove a website with its data](/dashboard/settings#websites) because somebody asked for the data to be erased. Trail can keep running, but run it in a quiet hour: events that arrive meanwhile wait in memory. It needs about twice as much free space as the file holds data, and checks that first. It waits up to 30 seconds for reports that are still running. If it then says that it could not empty the write-ahead log, run it again.

```sh
# Install script
sudo -u trail env TRAIL_DB=/var/lib/trail/trail.db trail compact

# Docker
docker exec trail /trail compact

# Compose
docker compose exec trail /trail compact
```

## Next

- Check the [changelog](/changelog) for what changed.
- If events stop after the upgrade, see [Troubleshooting](/operations/troubleshooting).
