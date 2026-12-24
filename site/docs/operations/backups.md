---
title: Backups
description: Back up and restore the single SQLite file that holds all Trail data.
---

# Backups

Everything Trail records, plus your sites and goals, is in one SQLite file (`TRAIL_DB`). Back up that file and you have backed up Trail.

The file holds your visitors' data, and unless you set `TRAIL_SECRET` and `TRAIL_PASSWORD` also the key that signs logins and the hash of the password. Trail creates it readable only by the user it runs as. A database made by v0.2.0 or older keeps its mode: if other people have accounts on the server and the folder is open to them, close it once with `chmod 600 trail.db*`. Keep your copies closed too.

## Online snapshot

`sqlite3 .backup` takes a consistent copy while Trail keeps running. Use the command for the way you installed Trail:

::: code-group

```sh [Docker]
docker run --rm --volumes-from trail -v /backups:/backups alpine sh -c \
  'apk add -q sqlite && test -s /data/trail.db && sqlite3 /data/trail.db ".backup /backups/trail-$(date +%F).db"'
```

```sh [Compose]
docker run --rm --volumes-from trail-trail-1 -v /backups:/backups alpine sh -c \
  'apk add -q sqlite && test -s /data/trail.db && sqlite3 /data/trail.db ".backup /backups/trail-$(date +%F).db"'
```

```sh [Install script]
sudo mkdir -p /backups
sudo sh -c 'test -s /var/lib/trail/trail.db && sqlite3 /var/lib/trail/trail.db ".backup /backups/trail-$(date +%F).db"'
```

:::

The Docker image has no shell and no `sqlite3`, so the first two run them in a throwaway container that borrows the volume of the Trail container (`docker ps` shows its name). They do not name the volume on purpose: Docker creates a volume that does not exist, and the result would be an empty backup that looks fine. The install script's command needs the `sqlite3` package on the server.

Look at the result once: the file should be about the size of `trail.db`, and this prints how many events it holds:

::: code-group

```sh [In a container]
docker run --rm -v /backups:/backups alpine sh -c \
  'apk add -q sqlite && sqlite3 /backups/trail-2026-11-24.db "SELECT count(*) FROM events"'
```

```sh [On the server]
sudo sqlite3 /backups/trail-2026-11-24.db "SELECT count(*) FROM events"
```

:::

Without `sudo` the check fails with `attempt to write a readonly database`, even though the backup is fine: the file belongs to root, and SQLite needs to write next to it.

To back up every night, put the command in root's crontab (`sudo crontab -e`) on one line. Inside a crontab `%` must be written as `\%`:

```sh
0 3 * * * test -s /var/lib/trail/trail.db && sqlite3 /var/lib/trail/trail.db ".backup /backups/trail-$(date +\%F).db"
```

Then copy `/backups` to another machine.

On Fly.io, use volume snapshots; see [Fly.io](/install/fly#backups).

## Cold copy

`.backup` above works in every case, also when Trail is stopped. A plain `cp` of the `.db` file is a complete backup only after a clean stop (`systemctl stop`, `docker stop`), which writes everything into that one file. While Trail runs, or after a crash or a kill, recent events are still in the `-wal` file next to it. If that file exists and is not empty, a copy of the `.db` file alone misses them, and on a new server even the tables.

## Restore

These commands stop Trail, replace the database with the backup and start Trail again. They delete the old `-wal` and `-shm` files, which belong to the old database, and give the file back to the user that Trail runs as. Without that, Trail cannot write to it and does not start; the error names the file. Put your backup's name in place of `trail-2026-11-24.db`:

::: code-group

```sh [Docker]
docker stop trail &&
docker run --rm --volumes-from trail -v /backups:/backups alpine sh -c \
  'cp /backups/trail-2026-11-24.db /data/trail.db && rm -f /data/trail.db-wal /data/trail.db-shm && chown 65532:65532 /data/trail.db' &&
docker start trail
```

```sh [Compose]
docker stop trail-trail-1 &&
docker run --rm --volumes-from trail-trail-1 -v /backups:/backups alpine sh -c \
  'cp /backups/trail-2026-11-24.db /data/trail.db && rm -f /data/trail.db-wal /data/trail.db-shm && chown 65532:65532 /data/trail.db' &&
docker start trail-trail-1
```

```sh [Install script]
sudo systemctl stop trail &&
sudo cp /backups/trail-2026-11-24.db /var/lib/trail/trail.db &&
sudo rm -f /var/lib/trail/trail.db-wal /var/lib/trail/trail.db-shm &&
sudo chown trail:trail /var/lib/trail/trail.db &&
sudo systemctl start trail
```

:::

Everything recorded after the backup is lost, so keep a copy of the current file if you may need it.

To move to a new server, install Trail there and start it once, copy the backup into `/backups`, and run the same commands.

## What a backup does not hold

The private-mode daily key and the sessions of private visitors live only in memory. After a restart or a restore, a private visitor who comes back the same day is counted as new.

## Next

- Keep the file safe across versions: [Upgrades](/operations/upgrades).
- Everything else is set in [Configuration](/operations/configuration).
