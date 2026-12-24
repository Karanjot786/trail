---
title: Read API
description: Query your stats over HTTP with a bearer token.
---

# Read API

Every report the dashboard shows is also available under `/api/v1/`, with the same JSON, behind an [API token](/api/tokens).

```sh
export TRAIL=https://stats.example.com TOKEN=your-read-token
curl -H "Authorization: Bearer $TOKEN" "$TRAIL/api/v1/stats?site=mysite&env=all"
```

```json
{"visitors":1,"pageviews":1,"bounce":1,"prev":{"visitors":0,"pageviews":0,"bounce":0},"online":1}
```

## Common parameters

| Parameter | Default | Meaning |
|---|---|---|
| `site` | required | A site id from Settings (or `TRAIL_SITES`). `site=all` is accepted only by `/api/v1/sites/summary` |
| `range` | `30d` | `today`, `yesterday`, `wtd`, `mtd`, `lastmonth`, `24h`, `7d`, `30d`, `90d`, `12mo`, one day as `d:2026-11-12`, or whole days as `c:2026-11-01~2026-11-20` (at most 3660 days). Any other value is a `400` |
| `from`, `to` | none | Exact times instead of `range`: Unix time in milliseconds, at most 400 days apart. With only `from`, the range ends now; with only `to`, it begins 24 hours ago. `range` wins when both are sent |
| `cmp` | `prev` | What the numbers are compared with: `prev`, `none`, or `c:2026-10-01` for a comparison of the same length that starts on that day. It must end by today, and before the range begins when the range is `24h` or `from` and `to`; otherwise the answer is a `400` that says why |
| `env` | `production` | `production`, `preview`, `development` or `all` |
| `tz` | the server's `TRAIL_TZ` | IANA zone for day boundaries, such as `Europe/Berlin`. Any other name is a `400`. Where the zone's clocks skip midnight (`America/Santiago` on the day daylight saving starts), that day begins at 01:00 |
| `f` | none | Filter as `dim:value`, repeatable with one value per dimension: `f=country:IN&f=device:mobile` |
| `actor` | `human` | `all` also counts AI browsing agents as visitors. See [Count AI agents](/dashboard/ai-visibility#count-ai-agents-as-visitors) |
| `conv` | the site's first goal | The id of the goal behind conversion numbers and `convRate` |
| `format` | JSON | `csv` or `json` sends a report that is a list as a file, with every row up to 50,000 whatever `limit` says |

Filter and breakdown dimensions: `path`, `route`, `host`, `entry`, `exit`, `referrer`, `source`, `channel`, `ai_source`, `utm_source`, `utm_medium`, `utm_campaign`, `utm_term`, `utm_content`, `country`, `region`, `city`, `device`, `browser`, `os`, `event`, `goal`, `dow` (0 is Monday) and `hour`. A goal filter takes the goal's name, as the `goal` breakdown returns it, or its id.

Times in answers are Unix time in milliseconds, and every rate and share is 0 to 1.

A bad parameter returns `400` with a plain-text reason. A report that takes longer than 25 seconds is stopped and returns `503` with a plain-text reason; ask for a shorter range or fewer filters. A request you abandon is stopped too. Reports run a few at a time (for one site one per CPU, at least two) and the rest wait their turn, so many requests sent at once are answered one after another. Sites take turns, and so do the tokens, share links and dashboard of one site, so a burst from one does not hold up the others. A report that gets no turn within 30 seconds returns `503` saying the server is busy: send it again. The wait is not counted in the 25 seconds, so allow a request up to a minute.

## Routes

Each report takes the common parameters above. `Total` means that the `X-Total-Count` header has the number of rows on all pages: read them with `limit` (default 100, at most 1000) and `offset`. A list without it comes whole.

| Route | Extra parameters | Returns |
|---|---|---|
| `GET /api/v1/stats` | | `{visitors, pageviews, sessions, durationMs, bounce, conversions, convRate, revenueMinor, currency, prev:{...}, online, window, ...}`. `prev` has the same numbers for the comparison period, or is `null`. `window` says which dates were counted and compared; a range that ends today is compared up to the same time of day, see [Compare](/dashboard/navigating#compare) |
| `GET /api/v1/series` | `metric` = `visitors`, `pageviews`, `sessions`, `duration`, `bounce`, `conversion` or `revenue`; `extras=1` adds the top sources, conversions and revenue of each bucket | `{metric, bucket, points:[{t, v}], prev:[{t, v}], window}`, by hour or by day. `v` is `null` for a bucket that has not begun. Points of `duration`, `bounce`, `conversion` and `revenue` also carry `n`, the sessions, visitors or purchases behind the value: with `n` 0 there was nothing to measure |
| `GET /api/v1/breakdown` | `dim`, optional `q` (substring, any case), `limit`, `offset`. Total | `[{key, visitors, pageviews, total, sessions, bounce, ...}]`, most visitors first (`exit`: most exits). `total` is filled for `dim=event` and `dim=goal`, and `convRate` and `revenueMinor` for `source`, `channel`, `ai_source`, `utm_campaign`, `entry`, `country` and `device` |
| `GET /api/v1/sites/summary` | `site=all` | `[{id, domain, visitors, prevVisitors, online, spark}]` for every site the token may read |
| `GET /api/v1/changes` | | `{items}`: up to 4 of the biggest changes against the comparison period |
| `GET /api/v1/heatmap` | | `{cells, max, total, peak, busiest, ...}`: visitors by weekday (Monday first) and hour, over the four weeks up to the end of the range |
| `GET /api/v1/live` | | `{active, events5m, countries, sources, pages, sourcesTotal, pagesTotal, stream, streamTotal}`: what is happening now, whatever the range |
| `GET /api/v1/visitors` | optional `q` (part of the person id), `search` (part of what the table shows: label, city, country code, source, device, browser or system), `searchCountry` (with `search`: country codes, separated by commas, that match too), `sort` = `last`, `visits`, `pages` or `duration` (`-last` is newest first, the default), `limit`, `offset`. Total | `[{person, label, identified, firstSeen, lastSeen, visits, pages, durationMs, country, device, source, ...}]` |
| `GET /api/v1/sessions` | optional `person`, `search`, `sort` = `start`, `duration` or `pages` (default `-start`), `limit`, `offset`. Total | `[{sessionId, person, start, durationMs, pages, entry, exit, source, goals, revenueMinor, ...}]` |
| `GET /api/v1/journey` | `person`, optional `session` | That person's sessions, oldest first and whatever the range, each with `{sessionId, visit, start, source, steps:[{ts, type, path, name, engagedMs, scrollPct, props}], ...}`. A long history is cut to the first session and the latest ones, up to 200 sessions with 5,000 steps together and 500 steps each: `skipped` is how many sessions were left out just before one, `moreSteps` how many steps at its end. `session` names one that must be there |
| `GET /api/v1/acquisition` | | `{referred, ai, tagged}`: people who came from another site or with UTM tags, from an AI assistant, or with UTM tags |
| `GET /api/v1/campaigns` | `limit`, `offset`. Total | `[{source, medium, campaign, term, content, visitors, sessions, bounce, convRate, revenueMinor}]` |
| `GET /api/v1/ai-referrals` | | `[{key, visitors, sessions, topEntry, convRate, revenueMinor}]`, one row for each AI assistant |
| `GET /api/v1/events` | | `[{name, kind, count, people, lastSeen, props:[{key, distinct, top}]}]`, up to 1000 events with 20 properties each |
| `GET /api/v1/events/detail` | `name` | `{count, people, prev, series, props, propsTotal, latest}`: the 20 most used of `propsTotal` properties, each with the 50 most common of `distinct` values, and the latest 15 occurrences |
| `GET /api/v1/goals` | `site` only | `[{id, name, kind, match}]` |
| `GET /api/v1/goals/report` | | `[{id, name, kind, match, conversions, visitors, rate, baseVisitors, prev:{...}}]`. `rate` is `visitors` / `baseVisitors` |
| `GET /api/v1/goals/{id}/detail` | | `{cur, prev, series, sources, sourcesTotal, landings, landingsTotal, byVisit, ...}`: the top 50 first-touch sources and landing pages |
| `GET /api/v1/paths` | `goal` (its id) | `{converters, rows:[{steps, people, share}], rowsTotal}`: the 20 most common paths |
| `GET /api/v1/funnels` | `site` only | `[{id, name, windowMs, steps, created}]` |
| `GET /api/v1/funnels/{id}/report` | | `{started, steps:[{label, reached, leftAfter, fromStart, fromPrev, medianMsFromPrev}], biggestDrop, ...}` |
| `GET /api/v1/funnels/{id}/dropoff` | `step` (from 1), `limit`, `offset`. Total | `[{person, label, lastVisit, exitPage, source}]`: people who reached the step and not the next one |
| `GET /api/v1/revenue` | | `{currency, cur:{netMinor, purchases, refunds, buyers, aovMinor}, prev, series, purchases, ...}` with the latest 100 purchases and refunds. A [refund](/dashboard/revenue) lowers `netMinor` only |
| `GET /api/v1/revenue/breakdown` | `dim` = `source`, `channel`, `campaign`, `entry`, `country` or `device` | `[{key, revenueMinor, purchases, buyers, share}]` |
| `GET /api/v1/crawlers` | | `{configured, total, prevTotal, categories, providers, series, pages, pagesTotal, window}` with the 50 most requested pages; on each, `requests` counts all its `crawlers` and `crawler` is the busiest. One day is widened to the 7 days that end on it, see `window` |
| `GET /api/v1/ai-visibility` | | `{steps, providers, pages, pagesTotal, conv, verifiedShare, window}` with the top 50 pages, widened like `crawlers` |
| `GET /api/v1/agents` | | `{sessions, pageviews, verifiedSessions, series, agents, pages, pagesTotal, latest, ...}` with the top 50 pages and the latest 50 sessions |
| `GET /api/v1/ai-setup` | `site` only | `{crawls, agents, lists}`: whether crawler requests and AI agent lists arrive |
| `GET /api/v1/delivery` | | `{events, retried, retriedRate}` |
| `GET /api/v1/notes` | | `[{id, site, ts, label, kind}]`: the newest 1000 chart notes in the range, oldest first. `X-Total-Count` has the number of notes in the range |
| `GET /api/v1/views` | none | `[{id, name, site, state, created}]`: the saved views, with `state` as a URL query string |
| `GET /api/v1/whoami` | none | `{name, scope, site}` of the token |

Of the filters, `crawlers` and the first two steps of `ai-visibility` apply only `path`, and `agents` applies none. Those answers name the others in `ignoredFilters`. `sort` works on `visitors` and `sessions`; on another list it is a `400`, and so is `offset` on a list that comes whole.

Writing needs a `write` token, and for notes a `notes` token is enough. A body is JSON of at most 32 KB:

| Route | Body or parameters | Returns |
|---|---|---|
| `POST /api/v1/goals` | `{site, name, kind, match}`, with `kind` `page` or `event` | `201` with the goal |
| `PATCH /api/v1/goals/{id}` | the same body | `200` with the goal |
| `DELETE /api/v1/goals/{id}` | `?site=` | `204` |
| `POST /api/v1/funnels` | `{site, name, windowMs, steps:[{kind, match, label}]}`, with 2 to 8 steps and a window of 1 hour, 1 day, 7 days or 30 days | `201` with the funnel |
| `PATCH /api/v1/funnels/{id}` | the same body | `200` with the funnel |
| `DELETE /api/v1/funnels/{id}` | `?site=` | `204` |
| `POST /api/v1/views` | `{name, site, state}`. `site` is `null` for a view of every site | `201` with the view |
| `DELETE /api/v1/views/{id}` | none | `204` |
| `POST /api/v1/notes` | `{site, label, ts?, kind?}`. `ts` is now when it is missing, and `kind` is `deploy`, `campaign`, `press` or `other` | `201` with the note |
| `DELETE /api/v1/notes/{id}` | `?site=` | `204` |

Share links, API tokens and the raw event export need the dashboard's login; a token gets `403`.

Money: every `revenueMinor`, `netMinor`, `aovMinor` and `amountMinor` is in hundredths of the main unit, whatever the currency (`1950` is $19.50 and `50000` is ¥500), of the site's one currency, the currency most of its purchases use. `stats`, `revenue` and `goals/{id}/detail` name it in `currency`, `series` does when it carries money, and `sites` has it under `features.currency`. Purchases in any other currency are never added in: `stats` and `revenue` count them in `otherCurrencyPurchases`. See [One currency per site](/dashboard/revenue#currency).

The site routes are in the next section.

## Sites

These are the routes behind **Settings** in the dashboard. `GET` works with a read token. Everything that changes a site needs a `write` token, and a read token gets `403`.

| Route | Body or parameters | Returns |
|---|---|---|
| `GET /api/v1/sites` | none | `[{id, domain, origins, created, lastEventAt, events24h, rejected24h?}]`. `rejected24h`, there when it is not 0, counts events refused for their address. `created` and `lastEventAt` are Unix ms, and `lastEventAt` is `null` before the first event |
| `POST /api/v1/sites` | JSON `{id, domain, origins?}` | `201` with the site. `400` for a bad id, domain or origin, and `409` if the id exists. A `409` with `Retry-After` means that the data of a deleted site with that id is still being removed: the same request works a little later |
| `PATCH /api/v1/sites/{id}` | JSON `{domain?, origins?}`. The id cannot change | `200` with the site, or `404` |
| `DELETE /api/v1/sites/{id}` | `?purge=1` also deletes the site's events, goals and identities. `?purge=0` (the default) keeps them | `204`, or `404`. Any other `purge` value is `400` |
| `GET /api/v1/sites/{id}/status` | none | `{lastEventAt, events24h, rejected24h}`, or `404` |
| `GET /api/v1/sites/{id}/check` | none | `{state, checkedAt, lastEventAt, checks}`: the install check of the dashboard, or `404` |

- `id` is 1 to 40 characters: lowercase letters, digits and dashes, starting with a letter or digit. `all` is reserved: it means every site.
- `domain` is a bare hostname such as `example.com`, with no scheme, path or port. Trail lowercases it. It needs a dot, except `localhost`; a host of one word, such as `intranet`, can be one of the `origins`.
- `origins` is a list of up to 20 extra hosts allowed to send events, each a hostname or a wildcard like `*.example.com`. The site's own domain and its subdomains are always allowed. See [Allowed origins](/operations/configuration#allowed-origins).
- Bodies must be `application/json` (anything else is `415`), and unknown fields are `400`.
- With `purge=1` the site is gone at once and its data is deleted in small steps. The answer waits up to about 10 seconds for that; the rest of a large site goes in the background, also after a restart.
- Deleting without `purge` stops ingest at once. The data stays, so adding the same id again brings it back.
- `rejected24h` counts events refused with a `403` because they came from a host that is not allowed. It is kept in memory for about the last 24 hours and resets when the server restarts. The dashboard's live check polls this route.

Add a site and then check it:

```sh
curl -X POST -H "Authorization: Bearer $WRITE_TOKEN" -H "Content-Type: application/json" \
  -d '{"id":"blog","domain":"example.com","origins":["*.vercel.app"]}' \
  "$TRAIL/api/v1/sites"

curl -H "Authorization: Bearer $TOKEN" "$TRAIL/api/v1/sites/blog/status"
```

```json
{"lastEventAt":null,"events24h":0,"rejected24h":0}
```

## Examples

Top pages for the last 7 days:

```sh
now=$(date +%s000); week=$((now - 7*24*3600*1000))
curl -H "Authorization: Bearer $TOKEN" \
  "$TRAIL/api/v1/breakdown?site=mysite&dim=path&limit=10&from=$week&to=$now"
```

```json
[{"key":"/index.html","visitors":1,"pageviews":1,"total":0}]
```

Create a goal (needs a `write` token):

```sh
curl -X POST -H "Authorization: Bearer $WRITE_TOKEN" -H "Content-Type: application/json" \
  -d '{"site":"mysite","name":"Signed up","kind":"event","match":"Signup"}' \
  "$TRAIL/api/v1/goals"
```

## Next

- Create a [token](/api/tokens).
- Ask an assistant instead: [MCP](/api/mcp).
