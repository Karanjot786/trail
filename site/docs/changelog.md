---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- A `Purchase` event sent without properties, for example `trail.track('Purchase')` or a button with `data-trail="Purchase"`, no longer makes the site list, Overview, Sessions, Acquisition and Campaigns answer `500`. Rows already stored are handled too; nothing needs repair. Such an event has no amount, so it is not counted as a purchase on any screen. It still shows under Events.
- Reports no longer hang in time zones where daylight saving starts at midnight (`America/Santiago`, `America/Havana`, `Atlantic/Azores`, `Asia/Beirut` and others). A request whose range, or comparison range, held the day without a midnight never finished and kept a CPU core busy, from the dashboard with such a `TRAIL_TZ`, the API's `tz` parameter, MCP or a share link; with exact `from` and `to` it also used up memory. Such a day now starts at 01:00. The public demo (`TRAIL_DEMO=1`) rebuilt its sample data without a pause for the last hour before such a day; it now does so once, at 01:05.
- A `Purchase` with an absurd amount can no longer make reports fail. One purchase counts for at most 100,000,000,000 in either direction, and an amount that is not a number counts as 0.
- A report that takes longer than 25 seconds is stopped and answers `503` with the reason (an MCP tool returns an error that says so). It used to run on past the server's 30 second limit and end as a closed connection with no status, which a browser silently asks for again. The server log names the route: `api /api/breakdown: stopped after 25s`.
- Reports run a few at a time: for one site one for each CPU the server may use, and at least two. The others wait their turn. One page of the dashboard asks for about twenty reports at once, and each used to run at the same moment with its own database connection, so memory grew with the number of requests. On two CPUs, a 30 day Overview of a site with 200,000 events took about 240 MB and now takes about 95 MB; three at once took 550 to 650 MB and now take about 105 MB, and finish sooner. Sites take turns by the time their reports need, and so do the dashboard, the API tokens and the share links of one site, so a busy site or link does not hold up the others. The dashboard, the API, share links and MCP share the limit. The public demo is not part of it: it has its own small database and runs one report at a time. Event collection, the health check, the site list, chart notes, settings and the raw event export do not wait. A report that gets no turn within 30 seconds answers `503` and says the server is busy; the log has `api /api/…: no turn after 30s`. That can still happen when several people open a long range of a large site at once.
- Exports finish on a slow connection. The raw event export in Settings, and a panel or table saved as CSV or JSON, were cut off 30 seconds after the request, whatever had been sent by then: the answer was `200` and the file was broken (a gzip file that ends early). A large site hit the limit on a fast connection too. Now an export takes as long as it needs while the download keeps moving, and stops only when the client takes nothing for 30 seconds.
- A report stops when nobody is waiting for it. Closing the tab, switching the range or the site, or giving up on an API, MCP or share-link request used to leave the query running to the end, so abandoned requests piled up and kept a CPU core and memory busy.
- Failed logins from many addresses can no longer keep you out of the dashboard. A correct password is answered at once, whatever strangers are doing. The lock after 5 wrong passwords in 15 minutes stays, and IPv6 networks around an address now also have a limit, from 10 per /60 to 80 per /48. See [Login lock](/operations/configuration#login-lock).
- Another website open in your browser can no longer use up your login attempts. `POST /api/login` from a browser must come from Trail's own page and carry `Content-Type: application/json`, or it gets `403`. Scripts such as `curl` are not affected.
- On Fly.io, Trail now sees each visitor's address instead of the app's own. Before, everyone shared one login lock and one rate limit, countries were wrong, and private-mode visitors with the same browser were merged. Past visits are not corrected. If you listed the app's address in `TRAIL_TRUSTED_PROXIES` as a workaround, you can remove it.
- Event fields have [size limits](/operations/configuration#size-limits), so one client can no longer store huge names or properties. Long paths, referrers, names, UTM tags and text properties are shortened. If the properties of an event take more than 8 KB together, their longest texts are shortened further, and amounts and other short values stay whole. User ids over 256 bytes are not stored. Stored data is not changed.
- Release binaries and the Docker image are built with Go 1.27.5. The v0.2.0 binaries were built with Go 1.26.0, which has known security fixes missing. On a Mac, the binary now needs macOS 13 or newer.
- **Check your backups if you use Docker Compose.** The command on the Backups page named the wrong volume for Compose and saved an empty file without an error. The command on the landing page did the same when it was run outside the data folder. The [new commands](/operations/backups) work for each kind of install and fail loudly. The restore steps now also give the file back to Trail's own user.
- **A restart no longer loses events that Trail had accepted.** After a write outage, a clean stop stored only 10,000 of the waiting events and dropped the rest without a word. And one slow connection could hold up the stop for 10 seconds, long enough for Fly.io or Docker to kill Trail before it wrote the last second of events. Trail now keeps writing while it stops, gives open requests 3 seconds instead of 10, and logs how many events are lost if the database cannot be written. On Fly.io, add `kill_timeout = 30` to your `fly.toml`; with Docker Compose, add `stop_grace_period: 30s` to the `trail` service. When you upgrade a plain Docker container, use `docker stop -t 30 trail && docker rm trail`: the `docker rm -f` that the guide gave kills Trail before it can write the last events.
- The health check now sees a full disk. `/healthz` and `trail health` answer `503` when no event could be written for a minute or more, and the log repeats the problem every 5 minutes. A short lock does not turn them red. See [Health check](/operations/configuration#health).
- **The install script checks that Trail really runs.** It used to say "Trail is running" after a port conflict or a mistyped time zone, and "Restarted" after an update that did not start. It now waits for the service, and otherwise shows the log and ends with an error. Running it again also updates a binary that you put in another directory with `TRAIL_INSTALL_DIR`; before, the old version kept running. A home directory is refused unless you set `TRAIL_NO_SERVICE=1`, because the service cannot run a binary there. A download that does not run on your machine no longer replaces the working binary.
- The upgrade steps for a source build now install the new binary; before, they restarted the old one. The version pins in the guides name releases that exist.
- The Docker image builds all three tracker files from source. It took `t.p.js` and `t.x.js` from the repository.

## v0.2.0: bug-fix pass {#v0-2-0}

<time datetime="2026-11-24">2026-11-24</time>

Bug-fix pass. Worth knowing before you upgrade:

- Everyone signed in to the dashboard is signed out once, and IPv6 visitors get a new private-mode id once (they are now keyed by /64).
- The server no longer sets the `_t_id` cookie. On Safari, script-written storage expires after 7 days without a visit.
- The tracker sends each event's age (`c`), so delayed and retried events keep their real time. Events older than 7 days are rejected.
- New tag attributes: `data-hash` for hash routers, and `data-cfasync="false"` for Cloudflare Rocket Loader.
- Subdomains of a site's domain are `production` unless a label looks like staging. Preview hosts can be allowed with patterns such as `*-acme.vercel.app` and `*--mysite.netlify.app`.
- `TRAIL_TZ` defaults to `UTC`; a bad name stops the server and a bad `tz` on the API is a `400`.
- The install check separates warnings from Blocked, understands bot protection and reads robots.txt. Login locks a client after 5 failed attempts in 15 minutes.
- `trail-analytics` 0.3.0: `init` works for Next.js 15 and 16 and Astro, writes `TRAIL_URL`, `TRAIL_SITE` and `TRAIL_CRAWL_TOKEN`, and `npx trail-analytics verify` checks a live site.
- The first start folds your history into the pageview rows in the background and copies the database to `<db>.pre-fold` first (about 1.2 times the database size free; `TRAIL_FOLD_NO_BACKUP=1` skips it). Files over 256 MB: run `trail compact` afterwards. To roll back, stop Trail and run `trail unfold` before starting the older binary. See [Upgrades](/operations/upgrades).
- The first start also builds new indexes before accepting events, so it takes longer once on a large database.
- `trail-analytics` 0.3 proxies answer `503` when `TRAIL_SITE` or `TRAIL_CRAWL_TOKEN` is missing.

## AI visibility {#ai-visibility}

<time datetime="2026-11-21">2026-11-21</time>

An AI visibility screen with a funnel, Crawlers and Agents tabs. AI browsing agents are recognised from the script's own requests, marked Verified or Claimed, and left out of visitor numbers unless you count them. `npx trail-analytics init` adds crawler capture and a first-party `/t/*` proxy with signed edge location to Next.js and Astro. Location labels its accuracy, Cloudflare location headers are trusted from Cloudflare only, and `TRAIL_AGENT_LISTS=off` turns off the list downloads.

## Dashboard v3 {#dashboard-v3}

<time datetime="2026-11-21">2026-11-21</time>

A new dashboard with a sidebar: Overview with what changed, Live with a globe, Acquisition, Activity (visitors, sessions, events, paths), Conversions (goals and funnels), Revenue from `Purchase` events, and Settings with API tokens, share links and AI assistants. The whole state lives in the URL, old links redirect, and the MCP endpoint grows to 25 tools. The `trail-analytics` npm package is 0.2.0.

## Trail v2 {#v2}

<time datetime="2026-11-20">2026-11-20</time>

Per-need tracker builds (t.js, t.p.js, t.x.js), batched delivery with retry, privacy modes with consent, named clicks, goals, a token read API and MCP endpoint, a public demo, and this site.

## Trail v1 {#v1}

<time datetime="2026-11-19">2026-11-19</time>

First release: one Go binary with SQLite, an embedded dashboard, visitor journeys and a tracker under 2 KB gzipped.
