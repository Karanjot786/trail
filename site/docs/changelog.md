---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- Public site: the docker command at the end of the landing page now names the published image, `ghcr.io/karanjot786/trail`. It named an image that does not exist.
- Public site: an unknown address outside `/docs` (`/nope`, `/changelog`) showed a page that reloaded itself without end. It now shows the 404 page once. A `//host` address on that page no longer sends the visitor to that host.
- Docs for AI assistants: links in `llms-full.txt` and the `.md` pages missed the `/docs` prefix and images pointed into the repository. Both are full addresses now, and the tracker cost page's markdown has the size table.
- Public demo: most visitors and sessions in the tables failed to open with "Could not load this". The demo now records a journey for every person it lists.
- Public site: the landing page said the server binary is 14 MB. The released one is 25 MB.
- Public site: the landing page said the MCP endpoint has 7 tools. It has 25; the seven named are a selection.
- Docs: the tokens page now says that token management, share links and the raw export are dashboard only. A `write` token gets `403` there.
- Docs and README: hand-typed tracker sizes were out of date. The cost page now shows only the sizes measured at build time, and a test keeps the README's table equal to the built files.
- Docs: 'Was this helpful?' thanked readers and recorded nothing where the tracker is not installed. The row now shows only when a vote can be sent.
- Public demo: a missing script or data file answered `200` with the demo page, and the answer for a script was cached for a year. It is a `404` now.
- Public site: the data for search engines said Trail runs on Windows. Releases are built for Linux, macOS and FreeBSD.
- Demo: the sidebar said it holds 180 days in India time. It holds 60 days, in the zone of whoever recorded or runs it.
- Public demo: an address with `env=all`, `preview` or `development` showed every report as not recorded. It now shows the production data and says so.
- `TRAIL_DEMO=1`: the Install, API tokens, Sharing and Config settings tabs of `/demo` showed errors. They now show the same read-only notes as the public demo.
- Settings → Install said it updates by itself once the snippet is live, and did not. It now checks again every 30 seconds until events arrive. The README's description of the panel matches it.
- Demo and `VITE_MOCK=1` development: the dashboard could open with "Couldn't reach the Trail server" when a cancelled request shared a file with the next one. CONTRIBUTING now names the docs folder and how to record the mock data.
- Docs: the Fly.io page said the example config sets `TRAIL_TZ` to `Asia/Kolkata`. It sets `UTC`.
- Public site: shared demo links have a title and a preview, the docs home is titled 'Trail docs' once, the changelog has entries for v0.1.0 and v0.1.1, and the quickstart no longer says the server log ends with the listening line.
- `trail-analytics` (next release): a `hash` option for `inject`, the React and Next.js components and the Astro integration, so apps with a hash router count every route.
- Docs: the Self-hosting page is now at `/docs/install` with no trailing slash. 'Copy page' works on it, its ChatGPT and Claude links point at a file that exists, and the sitemap, sidebar and README links no longer go through a redirect.
- Changelog feed: every item linked to a heading that does not exist. Because the links changed, feed readers may show the items as new once.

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

## v0.1.1 {#v0-1-1}

<time datetime="2026-11-22">2026-11-22</time>

Install fixes: the install check follows a site's own `www` or apex redirect and names the host it refused, and the Compose steps save `DOMAIN` to `.env` so later commands work. The public demo moved to `/demo` on this site.

## v0.1.0 {#v0-1-0}

<time datetime="2026-11-22">2026-11-22</time>

The first tagged release. It holds everything in the entries below.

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
