---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- `trail-analytics` 0.3.1: run `npm install trail-analytics@latest` in each site that uses the package, then deploy. It works with a v0.2.0 server, so the order of the two upgrades does not matter.
- Visits from cities with accented or non-Latin names, such as São Paulo, Łódź or 東京, keep their IP and location through the first-party proxy. With `trail-analytics` 0.3.0 on Vercel or behind Cloudflare, these visits lost their location, and some were lost altogether. The new package works with a v0.2.0 server, and the new server also reads what older packages send.
- The first-party proxy finds the visitor's IP in more setups: `x-forwarded-for` entries with a port, `unknown` entries, and servers with no reverse proxy in front.
- The Express adapter obeys `ipHeader` and `TRAIL_IP_HEADER`, and reads `x-forwarded-for` from a private proxy. Before, every visitor got the load balancer's address. Crawler reports now follow the same rules, so Trail can also verify crawlers and signed AI agents on an Express server with nothing in front. **Act on this if you use Express behind a load balancer or CDN that connects from a public address** (Google Cloud and CloudFront do): set `TRAIL_IP_HEADER`, or an Express `trust proxy` that covers every proxy in front, when you upgrade. Otherwise visitors keep the balancer's address, as before, and crawler reports now go out without an address, so Trail can no longer verify crawlers by IP or recognise a signed agent's later visits.
- A forwarded visit without a visitor IP is answered with `X-Trail-Proxy-Status: no-ip`, not `invalid`, so it no longer looks like a wrong token.
- The Astro integration works with `@astrojs/cloudflare` 13 and later (Astro 6 and 7); before, every page of such a site failed.
- Astro sites with `trailingSlash: 'always'` post to `/t/e/`, so the Node adapter no longer redirects and loses every visit.
- Astro sites with server output and a 404 page built ahead of time (`prerender = true`) serve the first-party `/t/*` path; before, the server answered it with that page and every visit was lost. With `base: '/docs'` the script is at `/docs/t/t.js`. On Astro 4 this does not work together with `trailingSlash: 'always'`: render the 404 page on demand there.
- Astro sites with static output, an adapter and on-demand pages report AI crawlers on those pages.
- `init` reads `astro.config` as code, not as text: a commented-out or nested `integrations` no longer gets the edit, and a config it cannot edit safely is left alone with a printed step and exit code 2.
- `init` no longer ends with `Done` or `already set up` while a manual step is open, and does not add the Astro integration twice when it sits behind a condition or in a variable.
- `init` finds `basePath` and `output: 'export'` in a `next.config` that is a function, uses shorthand or a spread, or is changed after it is declared. When a value cannot be read, it says so and shows how the tag paths must change, and a later run keeps the paths you corrected.
- `init` on a project with both `app/` and `pages/` prints the step for `pages/_app` and exits with `2`. Before, visits to the `pages/` routes were silently not recorded. The step goes away once `pages/_app` renders the tag or `pages/_document` has the script, also in projects with `pages/` only.
- `init` installs in the right directory: an app that the workspace does not list, or that only has an unrelated lockfile somewhere above it, is treated as its own project.
- `init` recognises Cloudflare by `cloudflare.config.ts` and by the `@astrojs/cloudflare` adapter too: it prints the Cloudflare steps and adds `.dev.vars` to `.gitignore`.
- `init` wraps a `proxy.ts` that imports `withTrail` without using it. Before, it reported such a file as done, although `/t/*` was not served.
- `init` no longer adds a second tag next to one from `trail-analytics/react`, or when a component of yours already loads Trail. It updates the tag in the root layout, and names the component when that one needs the change.
- `init` keeps `t.p.js` and `t.x.js` in an existing tag, and uses `t.p.js` for `mode="private"`. Before, it switched such a tag to `t.js`, which can store data after consent. If an earlier `init` changed your tag, set `src="/t/t.p.js"` again.
- `init` reads a token with a comment behind it in the env file, as in `TRAIL_CRAWL_TOKEN=trl_… # note`, and keeps the comment when it changes the line.
- The commands `init` prints for Vercel, Cloudflare and Netlify read the token correctly from a line with quotes, `export`, spaces, a comment or Windows line ends. Before, they set a broken or empty token.
- When `init` leaves an env file that git tracks alone, the host commands it prints ask for the token. Before, they read it from that file, where it was missing or old.
- `init` adds the env file to `.gitignore` when a later line, such as `!.env.local`, includes it again. Before, the crawl token could be committed.
- `init` and `verify` stop when an option has no value (`--token --dry-run`) or a switch has one (`--yes=false`). Before, `init --offline` could write files in what was meant as a dry run.
- `init` names the file it cannot write and what is still missing, instead of ending with a stack trace.
- `init` leaves a `trail-analytics` dependency from a workspace, a file or a Git repository alone also when it names a version.
- `init` reads a `package.json` that starts with a byte order mark, and says when the file is not valid JSON. Before, both read as "No Next.js or Astro project found".
- `init` no longer calls an Astro site static when `output` is computed or comes from another file: it says that it could not read the value.
- The first-party proxy answers `504` for the script after 5 seconds when Trail does not reply. Before, each request held a connection on your server for minutes.
- The Express adapter answers beacons that a JSON body parser read first. When something else used up the body, it reports an error that names the cause. Before, such requests hung.
- TypeScript finds the types of `trail-analytics/react`, `/next`, `/crawl` and the other subpaths with `moduleResolution: "node"` too, the default of `module: "commonjs"`.
- The npm package counts the landing page, with its campaign, also when a visitor opens the next page before the tracker has loaded. Before, the visit started on the second page.
- The install check reads the site id from a loader of your own that uses `setAttribute`, and warns when it cannot read the id. Before, it reported a wrong, empty id and showed the site as blocked.
- The install check says when a page is larger than the 512 KB it reads, so that a script further down is not reported as missing.
- Routes are stored decoded, like paths: a Next.js page with a non-English name shows as `/café`, not `/caf%C3%A9`, in Routes. Rows from before the upgrade keep the old spelling.
- A page goal or funnel step copied from the address bar, such as `/caf%C3%A9`, matches the page. Open and save an existing goal or funnel that shows 0 for this reason.
- `init` leaves a comment behind your last import, such as `// eslint-disable-line`, on that import.
- `withTrail(auth((req) => …))` and `withTrail(auth)` type-check with Auth.js v5, so a type error no longer stops the build in the file `init` edited.
- The Next.js component no longer labels each Pages Router navigation with the route of the page being left. Pages are grouped by path there.
- The install check recognises the Next.js component with its props in any order and with only `site` set, as the docs show it. It also reports a wrong site id in those forms.
- The install check no longer says the security policy allows Trail when it cannot see how the page loads it and the policy allows only one of the ways. It warns and names what each way needs.
- `npx trail-analytics verify` recognises the Astro integration, the Next.js component with any props, private mode and the full build. A component that only runs in the browser is a warning, not a failure, and `--site` also finds the `/_t/` paths.
- `verify` and the install check read robots.txt by the standard: the `*` group, wildcards such as `Disallow: /*`, and the longest rule. `verify` knows every AI crawler Trail does. Before, it said a file with `User-agent: *` and `Disallow: /` blocked none.
- `verify` blames the allowed origins for a refused event only when the answer came from Trail. Otherwise it names your firewall or server.
- `verify` says it is a current Chrome, and `--user-agent` sets another one. With `--site`, it checks the tracker, the event and robots.txt even when bot protection blocks the page.
- `verify` says when your server passes no visitor IP to Trail, or an address that may be wrong, and which setting fixes it. Before, a missing IP was reported as a rejected token.
- The SvelteKit guide's server hook no longer breaks the script or sends your site's cookies to Trail, and it signs the visitor's IP. The nginx and Caddy recipes drop cookies too. If you copied the older hook or recipes, replace them.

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
