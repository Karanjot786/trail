---
title: AI crawlers
description: Capture AI crawler requests and serve the Trail script first-party with one command, npx trail-analytics init, for Next.js and Astro.
---

# AI crawlers

AI crawlers fetch your pages but never run JavaScript, so the Trail script cannot see them. Your server can. One command adds a server hook to a Next.js or Astro project. The hook does two jobs:

- it reports requests from known AI crawlers to Trail, for the [AI visibility](/dashboard/ai-visibility) funnel and the Crawlers tab;
- it serves the script and its beacons from your own domain at `/t/t.js` and `/t/e`, and forwards the beacons to Trail with your host's edge location.

AI browsing agents that run your script need none of this: Trail recognises them from the requests the script already sends. The hook only helps verify ChatGPT agent, which signs page requests but not the script's requests.

## Run init

In Trail, open **AI visibility** and click **Create token and copy command** on the **Unlock AI crawlers** card. Run the copied command in your project's root:

```sh
npx trail-analytics@latest init --url https://trail.example.com --site mysite --token <token>
```

| Flag | What it does |
|---|---|
| `--url <url>` | Your Trail server |
| `--site <id>` | The site id in Trail |
| `--token <token>` | The crawl token from the card. It is kept in your env file only. `--token -` reads it from stdin |
| `--yes`, `-y` | Apply without asking |
| `--dry-run` | Show the changes and write nothing |
| `--cwd <dir>` | Project directory (default: the current directory) |
| `--no-install` | Do not install `trail-analytics` |
| `--offline` | Skip the check that your Trail server is reachable and accepts the token |
| `--help`, `-h` | Show the help |

The token can come from `--token`, `--token -` (stdin, which keeps it out of shell history), the `TRAIL_CRAWL_TOKEN` variable, the existing env file, or a hidden prompt on a terminal. `--url` must be https (http is allowed for localhost and private networks).

Before it writes anything, init checks that your Trail server is reachable and accepts the token. `--offline` skips that check.

Init prints a diff, the warnings and any manual steps, then asks `Apply these changes? [y/N]`. Without a terminal it refuses unless you pass `--yes`. Running it again changes only Trail's own lines. It detects pnpm, yarn, bun and workspaces from `packageManager` and the lockfile, and writes `trail-analytics@^0.3.1` into `package.json`. It runs an install only when a lockfile exists and you did not pass `--no-install`.

After you deploy, run `npx trail-analytics verify --url https://your-site` to check the install end to end. See [the npm package](/add/npm#test-and-verify).

Exit codes: `0` applied or nothing to do, `1` error, `2` unsupported framework or manual steps needed (they are printed).

## What init writes

| Project | Hook file | Script | Env file |
|---|---|---|---|
| Next.js 16 | `proxy.ts` (or `.js`; in `src/` when you use it) | `<Analytics site="mysite" src="/t/t.js" api="/t/e" />` in `app/layout` | `.env.local` |
| Next.js 15 | `middleware.ts` (or `.js`; in `src/` when you use it) | the same | `.env.local` |
| Astro | none: `trail({ site: "mysite" })` in `integrations` in `astro.config` | added by the integration | `.env` |

For a new Next.js hook file, init writes a three-line wrapper:

::: code-group
```ts [proxy.ts]
import type { NextFetchEvent, NextRequest } from 'next/server';
import trail from 'trail-analytics/next/proxy';

// Reports AI crawlers to Trail and serves /t/t.js and /t/e first-party (signed, with your host's edge geo).
export default function proxy(req: NextRequest, event: NextFetchEvent) {
  return trail(req, event);
}

export const config = { matcher: ['/((?!_next/static|_next/image).*)'] };
```
:::

Next.js 15 gets the same file as `middleware.ts`, with `export function middleware`. The layout gains `import { Analytics } from 'trail-analytics/next'` after the last import and the tag just before `</body>`. If the layout already renders `<Analytics>` from `trail-analytics/next`, init only adds the `src` and `api` props.

If a `proxy` or `middleware` file already exists, init wraps it instead of replacing it: a default export, or a named `proxy` or `middleware` function or constant, becomes `withTrail(...)`. It also adds Trail's four paths to the file's `matcher`, so `/t/*` is served before your code runs. A matcher scoped to a few paths still serves the script, but crawlers are captured only on matching pages, and init prints how to widen it.

Init also finds root layouts under `[locale]` and route groups, and imports Trail's tag as `TrailAnalytics` when `Analytics` is already taken (Vercel Analytics, your own component).

Init prints a manual step instead of a change when:

- **it cannot edit your proxy or middleware file safely.** This covers an export list or re-export, more than one proxy export, a handler referenced elsewhere in the file, a file that does not parse, or a `matcher` built at runtime. Wrap the handler yourself:

  ```ts
  import { withTrail } from 'trail-analytics/next/proxy';

  export default withTrail(function proxy(req, event) {
    // your existing code; return NextResponse.next() (or nothing) to continue
  });
  ```

  Keep, or add, a matcher that includes `/t/t.js`, `/t/t.x.js`, `/t/t.p.js` and `/t/e`.
- **the app uses the Pages Router.** Render `<Analytics site="mysite" src="/t/t.js" api="/t/e" />` from `trail-analytics/react` in `pages/_app`. A project with both `app/` and pages under `pages/` gets the tag in its root layout and this step for `_app`. The step is gone once `_app` renders the tag with your site id and a `src`.
- **the layout has no `</body>`, or more than one**, uses both the names `Analytics` and `TrailAnalytics`, or the Astro config's `integrations` is not a plain list (a variable, a spread), is set again later in the file, or sits inside a function other than `defineConfig`.
- **the env file is tracked by git.** Init will not write the token into it. Run `git rm --cached <file> && echo <file> >> .gitignore`, then rerun init, or set the three variables only in your host.

When init cannot read `basePath` or `output` from `next.config` (a value from the environment, an import), it prints a warning with the paths to check. Correct `src` and `api` in the layout by hand if needed: a later init run leaves them as they are.

If `app/t`, `src/app/t`, `pages/t` or `src/pages/t` exists, init warns that `/t/t.js` and `/t/e` are now served by Trail. Other `/t/...` paths still reach your routes.

### Static sites

Static Astro output never runs code at request time. Init warns, crawlers are not captured, and the integration loads the script straight from `TRAIL_URL/_t/t.js` with no first-party path and no edge location. Use server output, or import your access logs (below).

Static output with an adapter and some on-demand pages (`export const prerender = false`) is in between. Crawlers are captured on the on-demand pages only, and the script still loads straight from your Trail server. To get the first-party path and edge location too, set `output: 'server'` and add `export const prerender = true` to the pages you build ahead of time. A 404 page can be one of them, but Astro then answers a missing path without running any code, so crawler requests for pages that do not exist are not captured. On Astro 4 with `trailingSlash: 'always'`, keep the 404 page on demand: a prebuilt one also answers the beacons, and every visit is lost. Astro 5 and later have no such limit.

On a Node adapter, set `site` in `astro.config` so Astro's origin check accepts the `/t/e` beacons.

On Cloudflare with `@astrojs/cloudflare` 13 or later (Astro 6), the integration reads `TRAIL_URL`, `TRAIL_SITE` and `TRAIL_CRAWL_TOKEN` from `process.env`. With a recent compatibility date (tested with 2026-12-17) nothing more is needed. With an older one, set the `nodejs_compat` flag, and before 2025-04-01 the `nodejs_compat_populate_process_env` flag too. For local preview, put the three values in `.dev.vars`; with a `cloudflare.config.ts`, also declare the three names there as secrets, or the preview does not get them and analytics are off in it.

A Next.js static export (`output: 'export'`) has no proxy or middleware either, so the same limits apply.

## The env file and the token

Init appends only the lines that are missing, and keeps the file's line endings:

```sh
TRAIL_URL=https://trail.example.com
TRAIL_SITE=mysite
TRAIL_CRAWL_TOKEN=<token>
```

If the env file is not git-ignored, init adds it to `.gitignore`. Add the same three variables to your host's environment settings before you deploy.

- The token is shown once in Trail, and init masks it in its output as `••••` plus its last four characters.
- It has the `crawl` scope: it can only add crawler requests to that one site. It cannot read your analytics; Trail only tells the log importer when the site's newest crawler request was.
- It stays on your server. It is never a `NEXT_PUBLIC_` or `PUBLIC_` variable.
- Revoke it in **Settings → API tokens**. That also stops Trail trusting the location your proxy sends.

## The first-party proxy

The hook serves two paths on your domain:

| Path | Forwards to |
|---|---|
| `GET /t/t.js` | `TRAIL_URL/_t/t.js`, with its cache headers |
| `POST /t/e` | `TRAIL_URL/_t/e`, with the original body, `Origin`, `Referer` and `User-Agent` |

Every other path is untouched. The path is `/t`, not `/_t`, because Next.js treats `_` folders as private and Astro skips `_` pages. A first-party script and beacon are not blocked as a third-party host, and they replace the manual [rewrite](/install/rewrites) for Next.js and Astro.

### The signed forward

Each beacon carries what the edge knows about the visitor:

| Header | Value |
|---|---|
| `X-Trail-IP` | The client IP the edge saw |
| `X-Trail-Geo` | `country\|region\|city` from the edge |
| `X-Trail-Geo-Src` | `vercel`, `cloudflare`, `netlify` or empty |
| `X-Trail-Host` | Your site's host |
| `X-Trail-Proxy` | `v1;k=<token prefix>;t=<unix seconds>;s=<HMAC>` |

The HMAC-SHA256 is keyed with the SHA-256 of your crawl token and covers the site, time, IP, location, source, host and a hash of the body. Trail accepts the headers only when the token prefix belongs to a crawl token of that site that is not revoked, the time is within 300 seconds, and the HMAC matches. Otherwise it ignores every `X-Trail-*` header and treats the beacon like any other. The token itself is never sent.

Web Bot Auth headers (`Signature`, `Signature-Input`, `Signature-Agent`) are passed through unchanged, so Trail can verify a signed AI agent.

### Location accuracy

The edge location comes from Cloudflare (`request.cf`), then Vercel's `x-vercel-ip-*` headers, then Netlify's `x-nf-geo`. Without a proxy, Trail uses Cloudflare's headers when it sits behind Cloudflare, then its own database. See [Geo database](/operations/geo).

The Overview's Location panel labels the result. Countries carry no label, the tabs read **Regions · approximate** and **Cities · rough estimate**, and a chip names the source, such as "Location: your edge (Vercel)".

## Other servers

Init does not support other frameworks yet. It prints this snippet and exits with `2`. Use `trail-analytics/crawl` with the same three env vars:

```ts
import { express, hono, withTrail } from 'trail-analytics/crawl';

app.use(hono());                              // Hono
app.use(express());                           // Express, before any body parser
export default { fetch: withTrail(handler) }; // Cloudflare Workers
```

Then load the script first-party:

```html
<script defer src="/t/t.js" data-site="mysite" data-api="/t/e"></script>
```

The hook never slows your site down, so its reports are best effort. It sends them again for about 20 seconds when Trail answers that it is busy (`429` or `503`). What it reports while Trail cannot be reached at all, for example during a restart, is not counted.

Without a server hook, import an nginx, Apache or Caddy access log with the Trail binary:

```sh
trail crawlers import --site mysite --format combined access.log
trail crawlers import --site mysite --format caddy --url https://trail.example.com --token <token> access.log
```

The first form writes to `TRAIL_DB` on the Trail server. The second ships the crawler requests to a remote Trail over HTTPS (set `TRAIL_TOKEN` instead of `--token` to keep the token out of the shell history and the process list; with an `http://` address other than this machine the command warns that the token can be read on the way). `--since auto` (the default) skips records up to the newest crawler request already stored for the site, in `TRAIL_DB` or on the remote Trail. To add an older log, such as a rotated one, name a start: `--since 2026-11-01T00:00:00Z`. With `auto` the command skips all of it and says so. Use `auto` for imports you repeat, for example from cron: with a fixed `--since`, lines can be counted again. A log has one time per second, so `auto` can miss requests from the same second as the newest stored one.

If the remote Trail is down or busy, the importer tries again for up to 5 minutes. If it gives up, run the same command again, with the `--since` that the error names if you used `auto`. Trail remembers for 7 days how much of the log it has stored and does not count that twice. This also works for a log that you pipe in, and for one that has grown since. Trail knows a log by its first crawler request. If two servers follow logs of the same website that start with exactly the same request (same second, crawler, address, path and status), Trail can take requests of one for repeats of the other and leave them out. An import into the local database waits in the same way while another process keeps the database locked.

The importer reads the nginx and Apache `combined` format and Caddy's JSON log with any `time_format`, plain or as a `.gz` file. The Apache `common` format has no user agent, so crawlers cannot be recognised in it. If no line can be read, the command ends with an error.

Images, scripts, styles, fonts and media are left out, as the server hook does. PDF and ZIP files in a log are kept; the hook does not report them.

To follow a live log, pipe it in: `tail -F access.log | trail crawlers import --site mysite -`. New lines are stored within about 5 seconds. Ctrl-C or a service stop stores what was read, then ends. If that happens while a file is imported, the command ends with an error, because the rest of the file is missing.

## Check it works

Deploy, then open **AI visibility**. The card's status turns to **Receiving** when the first crawler request arrives, which can take hours. To test sooner:

```sh
curl -A "GPTBot/1.2" https://example.com/
```

Your pages should still load the script from `/t/t.js` and send `POST /t/e`.

## Next

- Read the [AI visibility](/dashboard/ai-visibility) screen.
- Learn how Trail picks a location in [Geo database](/operations/geo).
