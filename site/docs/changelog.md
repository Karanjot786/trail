---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- On the Overview, a line next to Net revenue says how many purchases in other currencies the range holds, with a link to Revenue. Only the Revenue screen said so. A site that changed its currency, or a filter that leaves only purchases in another currency, showed 0 in the tile, the chart and Acquisition with no reason given.

- Acquisition credits a purchase by someone who never viewed a page to Direct, by source and by channel, as the Revenue screen does. That is a purchase sent from a server under an id the browser never used, or one by a private visitor whose id changed before the purchase. Acquisition left that money out, so its Direct row showed less revenue than the Direct row on Revenue. Visitor counts and conversion rates do not change: such a buyer is no visitor. The `revenueMinor` of `get_breakdown` in MCP follows.

- The privacy page lists the moments at which a private visitor's id changes inside a visit, and what each does to the numbers: a change of address or browser (a new visitor and a purchase credited to Direct on sites with ordinary page loads), midnight after a 30 minute pause (a conversion with no visitor on the new day), and a server restart (people counted again that day; the upgrade guide says so too). These follow from counting without a cookie and from never writing the daily key to disk, and are left as they are.

- A signup or purchase sent from a page that stayed open for more than 30 minutes, such as a long form, counts for the visit of that page. The path to the goal read "Direct, Signup" with no pages, the conversion counted as a second-visit conversion, and the Revenue screen showed the purchase as made after one earlier visit. This holds in every mode. Across midnight a private visitor still gets a new id; that is part of the daily identity and is described in [What private counting cannot do](/tracking/privacy#limits).

- In the funnel drop-off list, a person who reached a step through an event and viewed no page in the range (a tab opened before the range began, or a private visitor after midnight) has a proper row. The row had no time, so it read "Jan 1, 00:00" (1970) and sorted last, a signed-in user was labelled as an anonymous "Visitor BOB@", and the source read "Came directly". It now shows the person's name, the time and page of their last step, and "(not known)" for the source, which the range does not hold. The API returns `(not known)` in `source` for these rows.

- The funnel drop-off list shows the right visit for a person with two visits open at once, such as a signed-in user on a laptop and a phone. It took a page from the middle of the older visit for the start of a new one, so the row showed a wrong last visit time and "Direct" in place of the source the visit came from. The row now describes the visit the person was last active in, as the Sessions list shows it.

- On a site that sends its own event named `Outbound link`, that event and the built-in row for outbound clicks no longer show each other's properties in the Events list. The name is still the built-in row's: opening or filtering by either row shows the outbound clicks, so pick another name for your own event.

- An event sent without a name (`trail.track('')`, `trail.track(undefined)` or an empty `data-trail` attribute) no longer adds a row with no name to the Events list. The row could not be opened or filtered and was missing from the Overview's Events panel, so the two disagreed. Such an event is not an event on any screen now, and "people who sent an event" no longer counts someone who only sent nameless ones. The rows stay in the database and in the raw export.

- In `Australia/Lord_Howe`, where the clocks move by half an hour, the hourly chart of a clock-change day no longer has buckets that start at half past. Each bucket starts on the hour, and the one that holds the change is 90 minutes long. Other time zones are not affected.

- The hour and weekday filter and breakdown use the clock of each event's own day. In a time zone with daylight saving, a range that crosses a clock change (about two months a year on 30 days, always on 12 months) used the offset at the end of the range for every event, so events on the far side of the change were counted an hour off, and half past midnight fell on the day before. Clicking a heatmap cell could then show other visits than the cell had counted. The heatmap itself was already exact.

- A goal shows the same numbers on every screen. When someone converted without viewing a page in the range (a tab opened the day before, or a range that starts in the middle of a visit), the goals list said 2 conversions and the goal's own page 1, the Overview's Goals panel counted a converter the list did not, the goal's chart added up to more converters than its headline, and a source could convert at a higher rate than the whole site. Now conversions are every hit, converters are the people among them who viewed a page in the range, and a rate divides converters by visitors, everywhere: the goals list, goal detail (also its comparison period and chart), the Goals panel, and the goal rates of sources, campaigns, landing pages and countries. Revenue credited to a source still includes every buyer.

- The dashboard, the docs and the README say what the numbers for private visitors mean. A visitor counted without a cookie (private mode, and the default mode before consent) is one person on one day. That is by design and has not changed, but the README and the Overview page said visitors are "not reset daily", and Revenue and goals said "first visit ever" without a word about it. Now a line above the Overview numbers says how many visitors of a range of several days were counted this way, the Revenue screen how many purchases are credited to the first source of the same day only, a goal's page how many converters, and a funnel how many starters can be followed for one day only. The API and MCP carry the counts as `privateVisitors`, `privatePurchases`, `privateConverters` and `privateStarted`. The privacy page has a new section, [What private counting cannot do](/tracking/privacy#limits), which also explains that people who share an address and a browser are one visitor. No number changed and nothing more is stored.

- Every screen counts visitors the same way: people with a pageview in the range. The heatmap and the day item of What changed also counted people whose only activity was an event, such as a click in a tab opened before the range began, so the heatmap total could be higher than Visitors and a day in What changed higher than the chart's value for that day. The README and the Overview page said "at least one event"; they now state the pageview rule.

- With a page filter (page, route or host), Exit pages lists where the visits that viewed the page left. It counted every visit that viewed the page as an exit on it, so the page showed an exit rate near 100% and the real exit pages were missing, while the Sessions list under the same filter showed them.

- A range that is still running is compared up to the same time of day. Last 7, 30 and 90 days and Last 12 months ended at the current minute but were compared with whole days, so flat traffic showed a fall every morning (up to 14% on 7 days, 3% on 30 days) that shrank until midnight, and What changed could report a source as having lost visitors when nothing had changed. A custom range that ends today and a custom comparison period follow the same rule, and the comparison text says it: "vs Nov 7 – Nov 13 up to 10:05 (the previous 7 days)". The goals list now compares with the same period as the Overview and the goal's own page; it used its own stretch just before the range. **Today** on the AI crawler report and the AI visibility funnel, which show the last 7 days for a single day, follows the rule too: it compared the six days plus today so far with seven whole days, so flat crawler traffic read 10% down at 06:00, and its text now reads "vs the previous 7 days up to 06:00". Ranges that have ended are compared with whole days as before. `prevTo` in the `window` of API and MCP results moves accordingly. See [Compare](/dashboard/navigating#compare).

- A site that sells in more than one currency no longer shows mixed money. Overview, the chart, Acquisition, Campaigns, Sessions, goal detail and Revenue each used to add up the most common currency of their own range and filters, and the dashboard put the site's all-time currency sign on the result: euros could appear under a dollar sign, a 7 day total could be larger than the 30 day total, a filter could change the currency, and a growth figure could compare euros with dollars. Now a site has one currency, the one most of its purchases use over its whole history, on every screen and for every range, filter and comparison period. Purchases in other currencies are counted and left out. `stats`, `revenue`, goal detail and the revenue series name the currency in a new `currency` field, and `stats` counts the purchases left out in `otherCurrencyPurchases`; MCP results carry the same fields. A site with one currency sees no change. The server works a site's currency out at most once a minute and uses the answer in every report, so a report on a short range does not read the whole sales history; when the currency most purchases use changes, the screens follow within a minute. See [One currency per site](/dashboard/revenue#currency).

- A `Purchase` event sent without properties, for example `trail.track('Purchase')` or a button with `data-trail="Purchase"`, no longer makes the site list, Overview, Sessions, Acquisition and Campaigns answer `500`. Rows already stored are handled too; nothing needs repair. Such an event has no amount, so it is not counted as a purchase on any screen. It still shows under Events.
- Reports no longer hang in time zones where daylight saving starts at midnight (`America/Santiago`, `America/Havana`, `Atlantic/Azores`, `Asia/Beirut` and others). A request whose range, or comparison range, held the day without a midnight never finished and kept a CPU core busy, from the dashboard with such a `TRAIL_TZ`, the API's `tz` parameter, MCP or a share link; with exact `from` and `to` it also used up memory. Such a day now starts at 01:00.
- A `Purchase` with an absurd amount can no longer make reports fail. One purchase counts for at most 100,000,000,000 in either direction, and an amount that is not a number counts as 0.
- A report that takes longer than 25 seconds is stopped and answers `503` with the reason (an MCP tool returns an error that says so). It used to run on past the server's 30 second limit and end as a closed connection with no status, which a browser silently asks for again. The server log names the route: `api /api/breakdown: stopped after 25s`.
- Reports run a few at a time: for one site one for each CPU the server may use, and at least two. The others wait their turn. One page of the dashboard asks for about twenty reports at once, and each used to run at the same moment with its own database connection, so memory grew with the number of requests. On two CPUs, a 30 day Overview of a site with 200,000 events took about 240 MB and now takes about 95 MB; three at once took 550 to 650 MB and now take about 105 MB, and finish sooner. Sites take turns by the time their reports need, and so do the dashboard, the API tokens and the share links of one site, so a busy site or link does not hold up the others. The dashboard, the API, share links and MCP share the limit. Event collection, the health check, the site list, chart notes, settings and the raw event export do not wait. A report that gets no turn within 30 seconds answers `503` and says the server is busy; the log has `api /api/…: no turn after 30s`. That can still happen when several people open a long range of a large site at once.
- Exports finish on a slow connection. The raw event export in Settings, and a panel or table saved as CSV or JSON, were cut off 30 seconds after the request, whatever had been sent by then: the answer was `200` and the file was broken (a gzip file that ends early). A large site hit the limit on a fast connection too. Now an export takes as long as it needs while the download keeps moving, and stops only when the client takes nothing for 30 seconds.
- A report stops when nobody is waiting for it. Closing the tab, switching the range or the site, or giving up on an API, MCP or share-link request used to leave the query running to the end, so abandoned requests piled up and kept a CPU core and memory busy.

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
