---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- ChatGPT agent is recognised again. Its signature also covers the request method and path, and Trail refused every such signature, so the agent was counted as a person. Upgrade the server first, then `trail-analytics` in each site that uses the hook: the new hook sends the method Trail needs for the check.
- A burst of crawler requests is no longer cut to about 300 a minute. Crawler reports have their own limit of 6,000 a minute per token; other API calls keep theirs of 300. The `trail-analytics` hook sends the requests that arrive together in one report, and when Trail answers `429` it waits and sends them again.
- `tail -F access.log | trail crawlers import ... -` stores new lines within about 5 seconds. Before, nothing was stored until thousands of crawler lines had piled up, and stopping the pipe lost them. Ctrl-C and a service stop now store what was read first; an import of a file that is stopped this way still ends with an error.
- `trail crawlers import` ends with an error when it cannot read a single line of the log, and says how many lines it could not read otherwise. Before, a wrong `--format` ended with "kept 0" and success. It also reads `.gz` files and every Caddy `time_format`. Caddy's `unix_milli_float` and `unix_nano` were stored thousands of years ahead, after which `--since auto` skipped every line; such rows no longer count for `--since auto`.
- `trail crawlers import --url ...` works without `--since`, as the dashboard and the docs show it: `--since auto` now asks the remote Trail for its newest record. Both sides need this version; with an older remote, pass `--since`.
- A remote log import tries again when Trail is down or busy, for up to 5 minutes, also when it has just started. If it still stops, run the same command again, with the `--since` that the error names: what was already stored is not counted twice, for 7 days, whether the log is a file or piped in. A local import tries again in the same way while another process keeps the database locked.
- The share of crawler requests from listed addresses counts only requests that were compared with a list, and it now includes Anthropic's crawlers. Before, a site with imported logs was told that 0% came from the operators' addresses, although nothing had been checked. Requests stored by older versions do not say whether they were checked, so the share starts again with the first new requests.
- A crawler or a signed agent is matched by its IP address however the proxy in front of the site wrote it: with a port, as `::ffff:1.2.3.4` or as a long IPv6 address.
- One website's crawl token can no longer push the signed agents of other websites on the same server out of memory: when that memory is full, the website with the most agents in it gives up its oldest.
- Trail no longer trusts a published IP list or key file blindly. It refuses a file with an implausibly wide range such as `0.0.0.0/0`, which would have turned every visitor into an AI agent, waits for a second, equal download when a list suddenly loses most of its entries, and stops using a copy that could not be refreshed for 7 days. The log says when a list cannot be downloaded. Anthropic's list is refreshed about every hour, as the file asks.
- The first visit an AI agent signs with a new key is recognised: Trail fetches the operator's keys and checks the page request again, instead of dropping it. A made-up key id can no longer delay that fetch by 10 minutes.
- The **Agents** tab names the agent lists and signing keys that could not be downloaded. Before, it said "Lists updated just now" when only the crawler lists had loaded.
- An AI agent's signature on a beacon counts for one hour, and only for the first website and IP address that used it. Before, one captured signature could mark visits to every website on the server as a verified agent for up to 24 hours.
- A session of a verified AI agent stays that agent's from its first event to its last. Before, events that arrived before the signed page, after 30 minutes or after a restart counted the same session as a human visitor too. Sessions stored earlier do not change.
- Log import leaves out images, scripts, styles, fonts and media, as the server hook always did, so they no longer fill **Requested pages**. Requests stored earlier stay.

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
