<p align="center">
  <img src="docs/banner.png" alt="Trail — self-hosted web analytics that follows the whole journey" width="100%">
</p>

<p align="center">
  <a href="https://github.com/karanjot786/trail/actions/workflows/ci.yml"><img src="https://github.com/karanjot786/trail/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/tracker-2%20KB%20gzipped-0a72ef" alt="Tracker 2 KB gzipped">
</p>

# Trail

Self-hosted web analytics for your own sites: the smallest tracker that still shows the whole visitor journey, private by default until your visitor says yes, on one self-hosted binary. It also shows how AI crawlers, assistants and browsing agents reach your site. Go, SQLite, an embedded React dashboard, and tracker files under 2 KB gzipped.

**[Docs](https://trail.karanjot.co.in/docs/quickstart)** · [Quickstart](https://trail.karanjot.co.in/docs/quickstart) · [Live demo](https://trail.karanjot.co.in/demo)

![Trail dashboard](docs/overview.png)

Follow any visitor across visits and devices — where they came from, every page in order, time on page, and the moment they signed up:

![Visitor journey](docs/journey.png)

See which AI systems crawl your pages, fetch them to answer someone, and send people who convert:

![AI visibility](docs/ai-visibility.png)

## Features

- Overview with "what changed", Live (globe and event stream), Acquisition (sources, AI referrals, campaigns, landing pages), Activity (visitors, sessions, events, paths), Conversions (goals and funnels) and Revenue
- Pageviews (including SPA `pushState`, `replaceState` and back/forward), referrers, UTM, country, device, browser, OS
- Custom events, named clicks (`data-trail="Signup"`), `identify` / `reset`, outbound clicks, `Purchase` revenue
- Opt-in web vitals, rage clicks, form submits and JS errors (`t.x.js`, loaded only when asked for)
- Per-visitor journey: source, pages in order, time on page, scroll depth, return visits, signup point
- AI visibility: crawler requests, answer fetches, AI referrals and conversions, plus AI browsing agents marked Verified or Claimed
- `npx trail-analytics init` sets up Next.js or Astro: first-party `/t/*` proxy, edge location and AI crawler capture
- Country location out of the box (embedded DB-IP Lite), city with your own `.mmdb`
- Three privacy modes; private until consent by default; Do Not Track and GPC honoured
- A read API with scoped bearer tokens, share links, and an MCP endpoint with 25 tools for AI assistants
- Honest bounce rate, previous-period comparison, the whole dashboard state in the URL
- Multiple sites, one password, no raw IPs stored, trusted-proxy aware client IPs

## Self-host in one or two commands

**Docker**, one command:

```sh
docker run -d --name trail --restart unless-stopped -p 8080:8080 -v trail-data:/data ghcr.io/karanjot786/trail
```

**Docker Compose with automatic HTTPS** (Caddy and Let's Encrypt), two commands:

```sh
curl -fsSLO https://raw.githubusercontent.com/karanjot786/trail/main/deploy/compose.yaml
echo "DOMAIN=stats.example.com" > .env && docker compose up -d
```

**No Docker**: a checksum-verified binary plus a systemd service:

```sh
curl -fsSL https://raw.githubusercontent.com/karanjot786/trail/main/install.sh | sh
```

No password or secret to set up: the first start prints a generated dashboard password in the log (`docker logs trail 2>&1 | grep 'Log in'`), and the session key is kept in the database. Set `TRAIL_PASSWORD` to choose your own.

**[SELF_HOSTING.md](SELF_HOSTING.md)** is the full guide: HTTPS, reverse proxies, updates, backups, every setting and troubleshooting. Fly.io works too, with `fly.toml.example`.

## Configuration

| Variable | Default | Notes |
|---|---|---|
| `TRAIL_PASSWORD` | generated | Dashboard login password, 12 characters or more. Unset: generated on first start and printed once in the log; `trail reset-password` makes a new one |
| `TRAIL_DB` | `trail.db` (`/data/trail.db` in Docker) | SQLite file path |
| `TRAIL_ADDR` | `:8080` | Listen address |
| `TRAIL_SITES` | empty | Optional `id=domain,id2=domain2`, added at startup if missing. Sites edited in the dashboard keep their edits. You can also add sites in **Settings** |
| `TRAIL_INGEST_RPS` | `50` | Events requests per second per client IP on `/_t/e`, burst twice that. Over the limit is `429`. `0` turns it off |
| `TRAIL_TRUSTED_PROXIES` | `private,cloudflare` | Which TCP peers may report the visitor IP in `X-Forwarded-For` (or `CF-Connecting-IP` from Cloudflare). Comma list of IPs, CIDRs, `private` (loopback and private ranges) and `cloudflare`. `none` trusts no header. Headers from any other peer are ignored, so they cannot dodge the rate limit or fake geo |
| `TRAIL_TZ` | `UTC` | Timezone for daily buckets. The dashboard shows days in this zone. An unknown name stops the server at start; a bad `tz` on an API call is a `400` |
| `TRAIL_GEO_DB` | unset | Path to your own City `.mmdb` (for example DB-IP Lite City) for region and city. Without it, the built-in database gives country only |
| `TRAIL_SECRET` | stored in the database | Signs session cookies (32+ chars). Unset: a random key is created once and kept in the database, so logins survive restarts |
| `TRAIL_API_TOKENS` | unset | `name:token:scope,...` for the read API and MCP. Scope `read` or `write`; tokens of 24+ chars |
| `TRAIL_AGENT_LISTS` | unset | `off` stops downloading the published AI agent IP lists and signature keys; agents are then recognised by user agent only |
| `TRAIL_DEMO` | unset | `1` serves a read-only demo with generated data at `/demo` |

## Add a site

Open **Settings → Websites** in the dashboard and click **Add website**. Paste the domain the site runs on; the site id is suggested from it (it goes in `data-site` and can't be changed later). **Settings → Install** then has copy-ready code for HTML, Next.js, React / Vite, Astro, Vue / Nuxt, SvelteKit, WordPress and Hugo / Jekyll, filled in with the site id and your Trail host (the Next.js and React code uses the npm package; for a proxy rewrite see below). It shows "Waiting for first event" and checks again by itself until the first event lands, and **Send a test visit** opens your site and watches for it. If it shows **Blocked**, the checks under it say why; bot protection that challenges the check shows a warning rather than a failure, and a robots.txt that disallows AI crawlers is a warning only.

Deleting a site stops ingest at once and keeps its data, so adding the same id again brings it back. Tick "also delete data" to remove its events, goals and identities in one go. The same routes are on the API: `GET/POST /api/v1/sites`, `PATCH/DELETE /api/v1/sites/{id}` (`?purge=1` deletes data) and `GET /api/v1/sites/{id}/status`; changes need a `write` token.

## Allowed origins

`/_t/e` accepts events for a site only from a browser page on an allowed host. Trail reads the `Origin` header, or the `Referer` host when there is no `Origin`, and allows:

- the site's domain and any subdomain of it (`example.com`, `www.example.com`; not `evil-example.com`);
- each entry in the site's allowed origins: an exact host like `staging.example.org`, or `*.vercel.app` for every subdomain of `vercel.app`, or a preview pattern such as `*-acme.vercel.app` (Vercel) or `*--mysite.netlify.app` (Netlify). Up to 20;
- `localhost`, `127.0.0.1` and `[::1]`, so local development works.

Anything else gets an empty `403`, and the dashboard warns that events were rejected (counted in memory per site, for about the last 24 hours). A request with neither header is refused too; server-side sending will use a per-site secret key in a later release. A `/_t/*` rewrite on your own domain still works: the browser sends your domain as the `Origin`. Edit a site's list in **Settings → ⋯ → Allowed origins**.

## Adding Trail to a site

Proxy the tracker through your own domain so it is first-party and not blocked.

Vercel (`vercel.json`):

```json
{"rewrites":[{"source":"/_t/:p*","destination":"https://<trail-host>/_t/:p*"}]}
```

Next.js (`next.config.js`):

```js
module.exports = {
  async rewrites() {
    return [{ source: '/_t/:p*', destination: 'https://<trail-host>/_t/:p*' }];
  },
};
```

Then add the script:

```html
<script defer src="/_t/t.js" data-site="mysite"></script>
```

`data-site` must match a site id from **Settings** (or `TRAIL_SITES`). The tracker does nothing on `localhost` unless `data-dev` is set.

### With npm

```sh
npm i trail-analytics
```

```tsx
// app/layout.tsx (Next.js App Router)
import { Analytics } from 'trail-analytics/next';
// ...
<Analytics site="mysite" />
```

It injects the script, computes route patterns like `/blog/[slug]`, and exports typed `track`, `identify`, `reset`, `pageview`. See [packages/trail-analytics](packages/trail-analytics). The `/_t/*` rewrite above is still required.

### Next.js and Astro in one command

```sh
npx trail-analytics@latest init --url https://<trail-host> --site mysite --token <crawl-token>
```

It shows a diff and asks before writing. It adds a `proxy.ts` / `middleware.ts` (Next.js) or the `trail()` integration (Astro) that serves the script and beacons first-party at `/t/*` with your host's edge location, reports AI crawler requests, and puts `<Analytics />` in your root layout. Get the crawl token from **AI visibility → Unlock AI crawlers**. Details: [packages/trail-analytics](packages/trail-analytics#track-ai-crawlers).

### Tracker API

```js
trail.track('signup_clicked', { plan: 'pro' }); // custom event, flat props (max 20 keys)
trail.identify(user.id);                         // call on login
trail.reset();                                   // call on logout
trail.pageview({ route: '/blog/[slug]' });       // manual pageview, optional route template
trail.consent(true);                             // visitor said yes: upgrade to full mode
trail.consent(false);                            // visitor said no: wipe ids, stop sending
```

Calls made before the script loads are queued if you define `window.trail` as a function that pushes its arguments, as one array per call, to `window.trailq`: `window.trail = window.trail || function (...args) { (window.trailq = window.trailq || []).push(args); };`. Before the script has loaded, call it as `trail('track', 'signup_clicked')`.

For visitors who send Do Not Track or Global Privacy Control, and on `localhost` without `data-dev`, `window.trail` exists and its methods do nothing. `identify()` with `null`, `undefined` or `''` does nothing either.

`identify` with a different user on the same device rotates the anonymous id first, so two users of one browser are not merged. Every open tab follows the id the browser holds now.

Script attributes:

| Attribute | Purpose |
|---|---|
| `data-site` | Site id (required) |
| `data-api` | Ingest endpoint, default `/_t/e` |
| `data-env` | Tag events, e.g. `production` or `preview`; the dashboard can filter on it. Unset: derived from the page host, where subdomains of the site's domain count as `production` unless a label looks like staging (`staging`, `dev`, `qa`, `pr-*` and similar) |
| `data-dev` | Also track on `localhost` |
| `data-route` | Default route template for pageviews |
| `data-mode` | `full` stores an id from the first page; `private` never stores anything. Absent: private until consent |
| `data-dnt` | `off` tracks visitors who send Do Not Track or Global Privacy Control (they are skipped by default) |
| `data-vitals` | Opt in to web vitals |
| `data-rage` | Opt in to rage-click detection |
| `data-forms` | Opt in to form-submit events; records the form id or name, never field values. Loaded via `t.x.js` |
| `data-errors` | Opt in to JS error events, at most 5 per page. Loaded via `t.x.js` |
| `data-hash` | Count hash-router navigation (`#/x`, `#!/x`) as pageviews. Loaded via `t.x.js` |
| `data-query` | Count a `history.replaceState` that changes only the query string as a pageview (off by default: search boxes and filters do this per keystroke). Loaded via `t.x.js` |
| `data-cfasync` | Set to `false` on Cloudflare so Rocket Loader leaves the tag alone (it can delay or interfere with the tracker) |

Any element with `data-trail="Name"` records a named click event (full mode). `/_t/t.p.js` is a smaller private-only build.

## What is tracked

- **Pageviews**, with referrer, UTM and country/device/browser/OS derived server-side from the request. A `history.pushState` that changes the path or the query string, a `history.replaceState` that changes the path, back and forward navigation and a page restored from the back/forward cache count; a `replaceState` that changes only the query string does not, unless the tag has `data-query`
- **Engagement**: visible time on page and scroll depth
- **Events**: custom events, named clicks, identify, outbound link clicks; form submits and JS errors (max 5 per page) when opted in
- Bots are stored with a flag and excluded from every dashboard number.

Definitions:

- **Session**: ends after 30 minutes of inactivity, 24-hour hard cap. A pageview from a new external referrer or with a new `utm_source` starts a new session, in every privacy mode. Sessions do not split at midnight. A report counts the part of a session that is in its range, so one that runs past midnight is in the report of both days, each with its own pages.
- **Visitors**: distinct people with at least one non-bot pageview in the range. Someone whose only activity in the range is an event, for example from a tab opened before it began, is not a visitor of that range. A person is the user id from `identify` if there is one, otherwise the anonymous id. In full mode, after consent and after `identify` a person is counted once however many days they come. A private visitor (no cookie: private mode, and the default mode before consent) is a new visitor each day, so over a range of several days that part of Visitors adds up the daily visitors. The Overview says how many of the visitors that is. See [what private counting cannot do](https://trail.karanjot.co.in/docs/tracking/privacy#limits).
- **Engaged session**: 10 s or more of visible time, or 2+ pageviews, or any custom event or identify.
- **Bounce rate**: `1 - engaged sessions / sessions`.
- **Online**: distinct people (counted as above) with any event in the last 5 minutes.

## Geo

Countries work out of the box. The binary embeds the DB-IP Lite Country database (about 8.5 MB), so there is nothing to download or configure. The lookup happens in memory; the IP is never stored or sent anywhere.

For region and city, download `dbip-city-lite-YYYY-MM.mmdb` from <https://db-ip.com/db/lite.php>, put it on the server (for example in `/data`) and set `TRAIL_GEO_DB` to its path. It replaces the built-in database. Private visitors, which includes everyone in the default mode before consent, keep country only, whichever database is in use.

Settings → Config shows which database is in use and its month. The built-in file is refreshed monthly with `make geo` (`scripts/update-geo.sh`); a scheduled workflow opens a PR with each new edition.

[IP geolocation by DB-IP](https://db-ip.com). The DB-IP Lite data is licensed [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); see [NOTICE](NOTICE). The dashboard carries the same credit.

## Backups

The database is a single SQLite file. With the install script it is `/var/lib/trail/trail.db`. Install the `sqlite3` package, create the folder once with `sudo mkdir -p /backups`, and take a consistent snapshot every night from root's crontab (`%` must be escaped as `\%` there):

```sh
0 3 * * * test -s /var/lib/trail/trail.db && sqlite3 /var/lib/trail/trail.db ".backup /backups/trail-$(date +\%F).db"
```

With Docker or Compose the file is in a volume, so the command is different. That one, and how to restore, are in [SELF_HOSTING.md](SELF_HOSTING.md#backups). On Fly, use volume snapshots.

## Privacy modes

| Mode | Set with | Browser storage | Journeys |
|---|---|---|---|
| Private until consent (default) | no `data-mode` | none until `trail.consent(true)` or `identify()` | within one day; as Full from the visit in which consent is given |
| Private | `data-mode="private"` or `/_t/t.p.js` | none, ever | within one day |
| Full | `data-mode="full"` | first-party `_t_id` cookie and localStorage | across visits and devices |

- Private visitors are counted on the server as `HMAC-SHA256(daily key, site|IP|UA)`. The key is random, held only in memory and replaced at midnight in `TRAIL_TZ`.
- That is a deliberate limit, and the numbers follow from it. A private visitor is one person on one day: someone who comes on three days counts as three visitors in a range that holds them, and rates that divide by visitors (goal rate, a source's conversion rate) are lower by the same factor. Revenue, goals and funnels cannot link a private visitor to an earlier day: a purchase is credited to the first source of the same day (often Direct), every converter looks like a first-visit converter, and funnel steps taken on different days are not joined, whatever the funnel's window. People who share an address and a browser version (an office, a school, a mobile carrier) are one visitor. A private id also changes when the visitor's address or browser changes during a visit, and for everyone when the server restarts (an update is a restart), so those people are counted again. The dashboard says how many visitors, purchases, converters and funnel starters this applies to; the API and MCP carry the same counts (`privateVisitors`, `privatePurchases`, `privateConverters`, `privateStarted`).
- The server never sets `_t_id`; the script writes it. Safari clears script-written storage after 7 days without a visit, so a Safari visitor who returns after more than a week can count as new, including on same-site installs.
- IPv6 visitors are keyed by their /64 network in the private-mode hash and the rate limit.
- `trail.consent(false)` deletes `_t_id`, `_t_s`, `_t_u` and the queue, stops sending, and remembers the choice in `localStorage._t_c`. Other open tabs and pages restored by the Back button stop too. With `data-mode="private"` or `t.p.js` nothing is stored, so the refusal lasts for the current page only and the site has to repeat it on each page.
- `trail.consent(true)` moves the pages of the current visit, with its landing page and source, to the new id, so the visitor counts once. People behind one address with the same browser version share a private visit, so pages the others opened in it move too.
- Referrers and outbound link URLs are stored without their query string and `#fragment`.
- Do Not Track and Global Privacy Control mean nothing is sent, unless the tag has `data-dnt="off"`.
- The tracker stamps each event with its age (`c`, in ms) when it sends, so retried and delayed events keep their real time. The server accepts ages up to 7 days and rejects older events with `400`. Trail never writes the raw IP address to disk (a proxy in front of it may, in its own log). It is used in memory for geo, bot checks and the private-mode hash only. No third parties are involved.

## Tracker cost

Measured, not promised. Sizes are gzip level 9; timings are the median of 15 runs of `tracker/bench/bench.mjs` in headless Chromium, as the difference from the same page without a tracker (2026-11-20).

| File | Gzipped | Script at load | Heap added | Requests per pageview |
|---|---|---|---|---|
| `t.p.js`, private only | 1,531 B | 1.33 ms | 117 KB | 2 |
| `t.js`, all modes, default private until consent | 2,045 B | 1.61 ms | 120 KB | 2 |
| `t.js` with `data-mode="full"` | same file | 2.15 ms | 126 KB | 2 |
| `t.x.js`, extras loaded on demand | 955 B | — | — | — |

Every tracker file must stay at or under 2,048 B gzipped; CI fails otherwise. Rerun with `cd tracker && npm run bench`. Method: [Tracker cost](https://trail.karanjot.co.in/docs/tracking/cost).

## API and MCP

Create a token in **Settings → API tokens** (scopes `read`, `notes`, `write`, `crawl`, optionally limited to one site), or set them in the environment:

```sh
TRAIL_API_TOKENS="laptop:$(openssl rand -hex 24):read"
```

Read API: the dashboard's reports under `/api/v1/` with `Authorization: Bearer <token>`.

```sh
curl -H "Authorization: Bearer $TOKEN" "https://stats.example.com/api/v1/stats?site=mysite&env=all"
# {"visitors":1,"pageviews":1,"bounce":1,"prev":{"visitors":0,"pageviews":0,"bounce":0},"online":1}
```

Every dashboard report is a route: `stats`, `series`, `breakdown`, `changes`, `live`, `visitors`, `sessions`, `journey`, `events`, `paths`, `campaigns`, `ai-referrals`, `goals`, `funnels`, `revenue`, `heatmap`, `crawlers`, `ai-visibility`, `agents` and more. Changes need a `write` token (chart notes: `notes`). 300 requests per minute per token.

MCP: `POST /mcp` speaks the Model Context Protocol over streamable HTTP, with 25 tools: `list_sites`, `what_changed`, `get_stats`, `get_series`, `get_breakdown`, `get_live`, `list_visitors`, `get_sessions`, `get_journey`, `goal_report`, `get_funnel`, `get_revenue`, `get_ai_visibility`, `get_crawlers`, `get_agents` and more. All read, except `add_note`.

```sh
claude mcp add --transport http trail https://stats.example.com/mcp \
  --header "Authorization: Bearer <read-token>"
```

Details: [Read API](https://trail.karanjot.co.in/docs/api/read-api), [MCP](https://trail.karanjot.co.in/docs/api/mcp).

## Development

Requirements: Go 1.26+, Node 22+, pnpm.

```sh
make build      # tracker, then dashboard, then ./trail (static, CGO_ENABLED=0)
make test       # go test, tracker (Playwright) and dashboard (Vitest) tests
make seed       # fill dev.db with fake data (2 sites, ~30 days)
make dev        # run the server on :8080 with dev.db; `cd web && pnpm dev` for the UI
make clean
```

The tracker is built from `tracker/t.ts` and `tracker/x.ts` into `internal/ingest/t.js`, `t.p.js` and `t.x.js`, all embedded in the binary; the dashboard is built into `web/dist` and embedded too. The landing page and docs live in `site/` (`cd site && pnpm install && pnpm dev`).

## Contributing

Issues and PRs welcome — see [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md). Security issues: [SECURITY.md](SECURITY.md).

## License

MIT © [Karanjot Singh](https://github.com/karanjot786). See [LICENSE](LICENSE). The embedded DB-IP Lite Country database is CC BY 4.0, not MIT; see [NOTICE](NOTICE).
