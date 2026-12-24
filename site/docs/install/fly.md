---
title: Fly.io
description: Deploy Trail to one Fly.io machine with a volume for the database.
---

# Fly.io

The repository includes `fly.toml.example`. It builds from the `Dockerfile`, mounts a volume at `/data`, forces HTTPS and keeps one machine running.

```sh
git clone https://github.com/karanjot786/trail && cd trail
cp fly.toml.example fly.toml          # then set `app` to your app name
fly launch --no-deploy --copy-config
fly volumes create trail_data --size 1
fly secrets set TRAIL_PASSWORD=choose-a-long-one   # optional, 12 characters or more: without it, the first start logs a generated password
fly deploy
```

Open `https://<app>.fly.dev` and sign in with `TRAIL_PASSWORD`, or with the generated password from `fly logs | grep 'Log in'`. The session key is kept in the database on the volume, so logins survive deploys without `TRAIL_SECRET`. If you skipped `TRAIL_SITES`, add your site under **Settings → Add site**.

## What the example config sets

| Key | Value | Why |
|---|---|---|
| `[env] TRAIL_DB` | `/data/trail.db` | The file lives on the volume |
| `[env] TRAIL_TZ` | `UTC` | Change it to your timezone for daily buckets |
| `kill_timeout` | `30` (seconds) | Time to write the last events on a restart. Fly's default is 5 |
| `[mounts]` | `trail_data` → `/data` | One volume, one machine |
| `auto_stop_machines` | `off` | Ingest must answer at any time |
| `min_machines_running` | `1` | |
| `[[vm]] memory` | `256mb` | |

Run exactly one machine. SQLite is a local file, so a second machine would have its own separate database.

## Backups

Fly takes a snapshot of the volume every day and keeps it for 5 days by default. Take one yourself before an upgrade, with the volume id from `fly volumes list`:

```sh
fly volumes snapshots create <volume-id>
fly volumes snapshots list <volume-id>
```

To go back, create a new volume from a snapshot with `fly volumes create trail_data --snapshot-id <snapshot-id> -s 1` and run the machine on it. The commands in [Backups](/operations/backups) do not work here: the image has no shell and no `sqlite3`.

## Next

- Serve the tracker from your own domain: [Rewrites](/install/rewrites).
- Then [add the script tag](/add/script-tag) to your site.
