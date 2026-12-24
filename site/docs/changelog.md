---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

### Accounts and security

- Failed logins from many addresses can no longer keep you out of the dashboard. A correct password is answered at once, whatever strangers are doing. The lock after 5 wrong passwords in 15 minutes stays, and IPv6 networks around an address now also have a limit, from 10 per /60 to 80 per /48. See [Login lock](/operations/configuration#login-lock).
- Another website open in your browser can no longer use up your login attempts. `POST /api/login` from a browser must come from Trail's own page and carry `Content-Type: application/json`, or it gets `403`. Scripts such as `curl` are not affected.
- **Log out**, at the bottom of the sidebar and in the command palette, ends the session on this browser (`POST /api/logout`).
- Event fields have [size limits](/operations/configuration#size-limits), so one client can no longer store huge names or properties. Long paths, referrers, names, UTM tags and text properties are shortened. If the properties of an event take more than 8 KB together, their longest texts are shortened further, and amounts and other short values stay whole. User ids over 256 bytes are not stored. Stored data is not changed.
- Release binaries and the Docker image are built with Go 1.27.5. The v0.2.0 binaries were built with Go 1.26.0, which has known security fixes missing. On a Mac, the binary now needs macOS 13 or newer.
- The install check visits your website once for all callers that ask at the same time, not once for each. Its answer names the Trail host that you opened: a read token used under another host name could put a foreign script address into the suggested fix for 30 seconds. And a check that its caller gave up no longer shows everybody else an error.
- The install check also refuses the platform address of Azure and a few more special address ranges.
- A new database, and the copy made before an upgrade, can be read only by the user Trail runs as. Other users of the same machine could read them, and with them visitor data and the key that signs logins. The install script's folder was already closed. An existing database keeps its mode: see [Backups](/operations/backups).
- One visitor of the public demo (`TRAIL_DEMO=1`) can no longer keep it busy for everybody: each address gets 10 requests a second, with a burst of 100.
- An API token for one site gets the same answer for every other site id, whether that site exists or not. (Whether an id is in use can still be seen from outside: a site's id is public in its pages, and the address that receives events answers differently for an unknown one.)
- Each website can have 50 saved views, and there is room for 50 more that are for all websites. Before, 50 was the limit for all of them together, so a token for one site could use it up.
- The log warns at every start when `TRAIL_PASSWORD` has fewer than 12 characters. A short one still works, so an upgrade locks nobody out.
- The dashboard sends a `Content-Security-Policy`: the page loads only its own files and talks only to your Trail server, a second barrier around text that visitors can send. Every answer carries `X-Content-Type-Options: nosniff`. If your proxy adds scripts to the page, the browser now refuses them. How to turn on `Strict-Transport-Security` in the proxy is in the [install guide](/install/binary#caddy).

### Privacy and share links

- **A share link shows nothing from outside its range.** Its viewer could open a listed visitor and read every earlier visit of that person, with pages and event properties, although the link is for fixed dates. A journey in a share link now starts and ends with the range, its visits are numbered within it, and the visitor list no longer says how often a person came in total. The dashboard still shows the whole history. In the private modes this concerned one day at most, because visitors there get a new id every day.
- A share link no longer gives out session IDs, which in full mode are also kept in the visitor's browser, nor the allowed origins of the site, which can name a staging host. The dialog that creates a link now says that page paths, event properties and error messages are visible as they were recorded.
- The install screens no longer say that no consent banner is needed, and the prompt they copy for an AI assistant no longer tells it to leave one out. Whether a site needs a banner depends on the site; by default Trail stores nothing in the browser before `consent(true)` or `identify()`.
- The landing page, the README and the privacy page now say how the default mode counts before consent: a visitor's pages and visits of one day are joined by the daily key, as in the private mode. They said that visits are "not joined" and that journeys start with consent. Nothing changed in what Trail collects. If you decided about a consent banner from that text, read [Privacy modes](/tracking/privacy) again.
- The id of a private visitor ends with the visit that crossed midnight, as the privacy page says. In a single-page app that stayed open, yesterday's id was handed on for the whole next day, up to 48 hours, and a page that is never closed, such as a screen on a wall, had one session of more than 24 hours.
- Email addresses in the path of a page, as in `/unsubscribe/jane@example.com`, are stored as `[email]`, signed tokens (JWT) as `[token]`, and `;jsessionid=...` is left out. An unusual user agent is listed as `Other`, not in full, under Browsers. This holds for new events; what is stored stays as it is. Other secrets in a path cannot be recognised: see [Page addresses](/tracking/privacy#page-addresses).
- **Removing a website with its data erases the data from the disk.** The rows were gone from the reports, but could still be read in the free space of the database file and in the copy `<db>.pre-fold` that the upgrade to v0.2.0 made. Both are cleaned now. If you removed a website with v0.2.0, run `trail compact` once, and delete `<db>.pre-fold` if you no longer need it: Trail never deletes that file. If that copy cannot be changed, the website stays and the dashboard says why. Your own backups are not touched.
- With the Docker Compose file, visitors' addresses and browsers no longer end up in Caddy's log while Trail is down, for example during an update. To get this, download [`compose.yaml`](/install/docker#compose) again and run `docker compose up -d`; your `.env` stays as it is. The [privacy page](/tracking/privacy#ip-addresses) has the lines for a Caddyfile of your own, and says what nginx logs.
- The privacy page says what the tracker leaves in the browser when a site changes from full mode to another one, or when a visitor turns on Do Not Track or Global Privacy Control, and has [lines that remove it](/tracking/privacy#leftovers). It also says that the `_t_id` cookie is not marked `Secure`.

### Installing, updating and running

- **Check your backups if you use Docker Compose.** The command on the Backups page named the wrong volume for Compose and saved an empty file without an error. The command on the landing page did the same when it was run outside the data folder. The [new commands](/operations/backups) work for each kind of install and fail loudly. The restore steps now also give the file back to Trail's own user.
- **A restart no longer loses events that Trail had accepted.** After a write outage, a clean stop stored only 10,000 of the waiting events and dropped the rest without a word. And one slow connection could hold up the stop for 10 seconds, long enough for Fly.io or Docker to kill Trail before it wrote the last second of events. Trail now keeps writing while it stops, gives open requests 3 seconds instead of 10, and logs how many events are lost if the database cannot be written. On Fly.io, add `kill_timeout = 30` to your `fly.toml`; with Docker Compose, add `stop_grace_period: 30s` to the `trail` service. When you upgrade a plain Docker container, use `docker stop -t 30 trail && docker rm trail`: the `docker rm -f` that the guide gave kills Trail before it can write the last events.
- The health check now sees a full disk. `/healthz` and `trail health` answer `503` when no event could be written for a minute or more, and the log repeats the problem every 5 minutes. A short lock does not turn them red. See [Health check](/operations/configuration#health).
- **The install script checks that Trail really runs.** It used to say "Trail is running" after a port conflict or a mistyped time zone, and "Restarted" after an update that did not start. It now waits for the service, and otherwise shows the log and ends with an error. Running it again also updates a binary that you put in another directory with `TRAIL_INSTALL_DIR`; before, the old version kept running. A home directory is refused unless you set `TRAIL_NO_SERVICE=1`, because the service cannot run a binary there. A download that does not run on your machine no longer replaces the working binary.
- The upgrade steps for a source build now install the new binary; before, they restarted the old one. The version pins in the guides name releases that exist.
- The Docker image builds all three tracker files from source. It took `t.p.js` and `t.x.js` from the repository.
- On Fly.io, Trail now sees each visitor's address instead of the app's own. Before, everyone shared one login lock and one rate limit, countries were wrong, and private-mode visitors with the same browser were merged. Past visits are not corrected. If you listed the app's address in `TRAIL_TRUSTED_PROXIES` as a workaround, you can remove it.
- A tab left open across a Trail upgrade reloads itself once when it needs a file of the old version, instead of going white. A missing file under `/assets/` is now a `404`, not the dashboard page.
- The install check reads the site id from a loader of your own that uses `setAttribute`, and warns when it cannot read the id. Before, it reported a wrong, empty id and showed the site as blocked.
- The install check says when a page is larger than the 512 KB it reads, so that a script further down is not reported as missing.
- The install check recognises the Next.js component with its props in any order and with only `site` set, as the docs show it. It also reports a wrong site id in those forms.
- The install check no longer says the security policy allows Trail when it cannot see how the page loads it and the policy allows only one of the ways. It warns and names what each way needs.

### Long reports and exports

- A report that takes longer than 25 seconds is stopped and answers `503` with the reason (an MCP tool returns an error that says so). It used to run on past the server's 30 second limit and end as a closed connection with no status, which a browser silently asks for again. The server log names the route: `api /api/breakdown: stopped after 25s`.
- Reports run a few at a time: for one site one for each CPU the server may use, and at least two. The others wait their turn. One page of the dashboard asks for about twenty reports at once, and each used to run at the same moment with its own database connection, so memory grew with the number of requests. On two CPUs, a 30 day Overview of a site with 200,000 events took about 240 MB and now takes about 95 MB; three at once took 550 to 650 MB and now take about 105 MB, and finish sooner. Sites take turns by the time their reports need, and so do the dashboard, the API tokens and the share links of one site, so a busy site or link does not hold up the others. The dashboard, the API, share links and MCP share the limit. The public demo is not part of it: it has its own small database and runs one report at a time. Event collection, the health check, the site list, chart notes, settings and the raw event export do not wait. A report that gets no turn within 30 seconds answers `503` and says the server is busy; the log has `api /api/…: no turn after 30s`. That can still happen when several people open a long range of a large site at once.
- A report stops when nobody is waiting for it. Closing the tab, switching the range or the site, or giving up on an API, MCP or share-link request used to leave the query running to the end, so abandoned requests piled up and kept a CPU core and memory busy.
- Exports finish on a slow connection. The raw event export in Settings, and a panel or table saved as CSV or JSON, were cut off 30 seconds after the request, whatever had been sent by then: the answer was `200` and the file was broken (a gzip file that ends early). A large site hit the limit on a fast connection too. Now an export takes as long as it needs while the download keeps moving, and stops only when the client takes nothing for 30 seconds.
- Reports no longer hang in time zones where daylight saving starts at midnight (`America/Santiago`, `America/Havana`, `Atlantic/Azores`, `Asia/Beirut` and others). A request whose range, or comparison range, held the day without a midnight never finished and kept a CPU core busy, from the dashboard with such a `TRAIL_TZ`, the API's `tz` parameter, MCP or a share link; with exact `from` and `to` it also used up memory. Such a day now starts at 01:00. The public demo (`TRAIL_DEMO=1`) rebuilt its sample data without a pause for the last hour before such a day; it now does so once, at 01:05.

### Visitors, sessions and goals

- Every screen counts visitors the same way: people with a pageview in the range. The heatmap and the day item of What changed also counted people whose only activity was an event, such as a click in a tab opened before the range began, so the heatmap total could be higher than Visitors and a day in What changed higher than the chart's value for that day. The README and the Overview page said "at least one event"; they now state the pageview rule.
- The dashboard, the docs and the README say what the numbers for private visitors mean. A visitor counted without a cookie (private mode, and the default mode before consent) is one person on one day. That is by design and has not changed, but the README and the Overview page said visitors are "not reset daily", and Revenue and goals said "first visit ever" without a word about it. Now a line above the Overview numbers says how many visitors of a range of several days were counted this way, the Revenue screen how many purchases are credited to the first source of the same day only, a goal's page how many converters, and a funnel how many starters can be followed for one day only. The API and MCP carry the counts as `privateVisitors`, `privatePurchases`, `privateConverters` and `privateStarted`. The privacy page has a new section, [What private counting cannot do](/tracking/privacy#limits), which also explains that people who share an address and a browser are one visitor. No number changed and nothing more is stored.
- The privacy page lists the moments at which a private visitor's id changes inside a visit, and what each does to the numbers: a change of address or browser (a new visitor and a purchase credited to Direct on sites with ordinary page loads), midnight after a 30 minute pause (a conversion with no visitor on the new day), and a server restart (people counted again that day; the upgrade guide says so too). These follow from counting without a cookie and from never writing the daily key to disk, and are left as they are.
- A range that is still running is compared up to the same time of day. Last 7, 30 and 90 days and Last 12 months ended at the current minute but were compared with whole days, so flat traffic showed a fall every morning (up to 14% on 7 days, 3% on 30 days) that shrank until midnight, and What changed could report a source as having lost visitors when nothing had changed. A custom range that ends today and a custom comparison period follow the same rule, and the comparison text says it: "vs Nov 7 – Nov 13 up to 10:05 (the previous 7 days)". The goals list now compares with the same period as the Overview and the goal's own page; it used its own stretch just before the range. **Today** on the AI crawler report and the AI visibility funnel, which show the last 7 days for a single day, follows the rule too: it compared the six days plus today so far with seven whole days, so flat crawler traffic read 10% down at 06:00, and its text now reads "vs the previous 7 days up to 06:00". Ranges that have ended are compared with whole days as before. `prevTo` in the `window` of API and MCP results moves accordingly. See [Compare](/dashboard/navigating#compare).
- The hour and weekday filter and breakdown use the clock of each event's own day. In a time zone with daylight saving, a range that crosses a clock change (about two months a year on 30 days, always on 12 months) used the offset at the end of the range for every event, so events on the far side of the change were counted an hour off, and half past midnight fell on the day before. Clicking a heatmap cell could then show other visits than the cell had counted. The heatmap itself was already exact.
- In `Australia/Lord_Howe`, where the clocks move by half an hour, the hourly chart of a clock-change day no longer has buckets that start at half past. Each bucket starts on the hour, and the one that holds the change is 90 minutes long. Other time zones are not affected.
- With a page filter (page, route or host), Exit pages lists where the visits that viewed the page left. It counted every visit that viewed the page as an exit on it, so the page showed an exit rate near 100% and the real exit pages were missing, while the Sessions list under the same filter showed them.
- **Visitors** in the Pages, Routes, Hosts, Location and Devices lists are the people who viewed a page there, as in the totals and in each row's own report. The lists also counted people who only sent an event, so a page could show more visitors than views.
- A goal shows the same numbers on every screen. When someone converted without viewing a page in the range (a tab opened the day before, or a range that starts in the middle of a visit), the goals list said 2 conversions and the goal's own page 1, the Overview's Goals panel counted a converter the list did not, the goal's chart added up to more converters than its headline, and a source could convert at a higher rate than the whole site. Now conversions are every hit, converters are the people among them who viewed a page in the range, and a rate divides converters by visitors, everywhere: the goals list, goal detail (also its comparison period and chart), the Goals panel, and the goal rates of sources, campaigns, landing pages and countries. Revenue credited to a source still includes every buyer.
- A goal that nobody has reached yet says of how many visitors, not "Of visitors 0", and the first improvement of a new goal is no longer hidden as "too little data". The goal reports of the API carry `baseVisitors`.
- Filtering by a goal works in the dashboard, share links, the API and MCP. The filter now takes the goal's name, which is what the dashboard sends; it only took the id, so everything read 0. Ids still work. When the goal of a filter was renamed or deleted, the dashboard says so above the zeros.
- Editing a goal or a funnel works again; it always answered "unknown site".
- A signup or purchase sent from a page that stayed open for more than 30 minutes, such as a long form, counts for the visit of that page. The path to the goal read "Direct, Signup" with no pages, the conversion counted as a second-visit conversion, and the Revenue screen showed the purchase as made after one earlier visit. This holds in every mode. Across midnight a private visitor still gets a new id; that is part of the daily identity and is described in [What private counting cannot do](/tracking/privacy#limits).
- The funnel drop-off list shows the right visit for a person with two visits open at once, such as a signed-in user on a laptop and a phone. It took a page from the middle of the older visit for the start of a new one, so the row showed a wrong last visit time and "Direct" in place of the source the visit came from. The row now describes the visit the person was last active in, as the Sessions list shows it.
- In the funnel drop-off list, a person who reached a step through an event and viewed no page in the range (a tab opened before the range began, or a private visitor after midnight) has a proper row. The row had no time, so it read "Jan 1, 00:00" (1970) and sorted last, a signed-in user was labelled as an anonymous "Visitor BOB@", and the source read "Came directly". It now shows the person's name, the time and page of their last step, and "(not known)" for the source, which the range does not hold. The API returns `(not known)` in `source` for these rows.
- On a site that sends its own event named `Outbound link`, that event and the built-in row for outbound clicks no longer show each other's properties in the Events list. The name is still the built-in row's: opening or filtering by either row shows the outbound clicks, so pick another name for your own event.
- An event sent without a name (`trail.track('')`, `trail.track(undefined)` or an empty `data-trail` attribute) no longer adds a row with no name to the Events list. The row could not be opened or filtered and was missing from the Overview's Events panel, so the two disagreed. Such an event is not an event on any screen now, and "people who sent an event" no longer counts someone who only sent nameless ones. The rows stay in the database and in the raw export.
- Events posted by your own code in full mode without a session id (`ss`) are grouped into sessions per visitor, after the same 30 minutes as everybody's. They all fell into one session. The tracker always sends a session id.
- Spaces around the id passed to `identify` are removed, and an id with a line break or another control character is refused. Such ids counted as separate people.
- A site's own hosts are no longer listed as sources. On a site that covers `example.com` and `app.example.com`, a visitor who moved between them in full mode seemed to arrive from the site itself. New visits only; stored ones keep their source. Such a visitor still has one id per hostname in full mode, which the [privacy page](/tracking/privacy#subdomains) now explains. A host that only a wildcard among the allowed origins covers, such as `*.vercel.app`, is still a source, because it can be somebody else's. If you run two sites, one for `example.com` and one for `app.example.com`, the first no longer shows the second as a source.
- Visitors without an id of yours have names that differ. In full mode, everybody who first came within the same three days was "Visitor 19B4", because the name was the start of an id that begins with the time. The name is now its last six characters, for example "Visitor 645023". Only the name changes, not who is counted, and the search box finds the new names.
- A visitor's journey opens also after that visitor was identified in the meantime. A list on the screen, a saved link or an API client still had the anonymous id, and the journey was empty. The same id now leads to the identified person.
- Routes are stored decoded, like paths: a Next.js page with a non-English name shows as `/café`, not `/caf%C3%A9`, in Routes. Rows from before the upgrade keep the old spelling.
- A page goal or funnel step copied from the address bar, such as `/caf%C3%A9`, matches the page. Open and save an existing goal or funnel that shows 0 for this reason.

### Revenue

- A site that sells in more than one currency no longer shows mixed money. Overview, the chart, Acquisition, Campaigns, Sessions, goal detail and Revenue each used to add up the most common currency of their own range and filters, and the dashboard put the site's all-time currency sign on the result: euros could appear under a dollar sign, a 7 day total could be larger than the 30 day total, a filter could change the currency, and a growth figure could compare euros with dollars. Now a site has one currency, the one most of its purchases use over its whole history, on every screen and for every range, filter and comparison period. Purchases in other currencies are counted and left out. `stats`, `revenue`, goal detail and the revenue series name the currency in a new `currency` field, and `stats` counts the purchases left out in `otherCurrencyPurchases`; MCP results carry the same fields. A site with one currency sees no change. The server works a site's currency out at most once a minute and uses the answer in every report, so a report on a short range does not read the whole sales history; when the currency most purchases use changes, the screens follow within a minute. See [One currency per site](/dashboard/revenue#currency).
- On the Overview, a line next to Net revenue says how many purchases in other currencies the range holds, with a link to Revenue. Only the Revenue screen said so. A site that changed its currency, or a filter that leaves only purchases in another currency, showed 0 in the tile, the chart and Acquisition with no reason given.
- Revenue in a currency without two decimals is right: yen, won, rupiah and others were shown 100 times too high, and dinars 10 times too low. Stored purchases were always correct. In the API, every `...Minor` field is hundredths of the main unit in every currency, so ¥500 is `50000`.
- A `Purchase` event sent without properties, for example `trail.track('Purchase')` or a button with `data-trail="Purchase"`, no longer makes the site list, Overview, Sessions, Acquisition and Campaigns answer `500`. Rows already stored are handled too; nothing needs repair. Such an event has no amount, so it is not counted as a purchase on any screen. It still shows under Events.
- A `Purchase` with an absurd amount can no longer make reports fail. One purchase counts for at most 100,000,000,000 in either direction, and an amount that is not a number counts as 0.
- Acquisition credits a purchase by someone who never viewed a page to Direct, by source and by channel, as the Revenue screen does. That is a purchase sent from a server under an id the browser never used, or one by a private visitor whose id changed before the purchase. Acquisition left that money out, so its Direct row showed less revenue than the Direct row on Revenue. Visitor counts and conversion rates do not change: such a buyer is no visitor. The `revenueMinor` of `get_breakdown` in MCP follows.
- Revenue: the chart's spoken text counts every purchase of a day, not only those among the latest 100, and the table says "Latest 100 of 130 purchases" when there are more.
- Acquisition by **Referrer URL** no longer shows $0 revenue and "too few visitors" for every row. Trail credits goals and revenue to a source, not to a URL, so the two columns are gone from that view.

### AI crawlers and agents

- ChatGPT agent is recognised again. Its signature also covers the request method and path, and Trail refused every such signature, so the agent was counted as a person. Upgrade the server first, then `trail-analytics` in each site that uses the hook: the new hook sends the method Trail needs for the check.
- The first visit an AI agent signs with a new key is recognised: Trail fetches the operator's keys and checks the page request again, instead of dropping it. A made-up key id can no longer delay that fetch by 10 minutes.
- An AI agent's signature on a beacon counts for one hour, and only for the first website and IP address that used it. Before, one captured signature could mark visits to every website on the server as a verified agent for up to 24 hours.
- A session of a verified AI agent stays that agent's from its first event to its last. Before, events that arrived before the signed page, after 30 minutes or after a restart counted the same session as a human visitor too. Sessions stored earlier do not change.
- Trail no longer trusts a published IP list or key file blindly. It refuses a file with an implausibly wide range such as `0.0.0.0/0`, which would have turned every visitor into an AI agent, waits for a second, equal download when a list suddenly loses most of its entries, and stops using a copy that could not be refreshed for 7 days. The log says when a list cannot be downloaded. Anthropic's list is refreshed about every hour, as the file asks.
- The **Agents** tab names the agent lists and signing keys that could not be downloaded. Before, it said "Lists updated just now" when only the crawler lists had loaded.
- A crawler or a signed agent is matched by its IP address however the proxy in front of the site wrote it: with a port, as `::ffff:1.2.3.4` or as a long IPv6 address.
- One website's crawl token can no longer push the signed agents of other websites on the same server out of memory: when that memory is full, the website with the most agents in it gives up its oldest.
- The share of crawler requests from listed addresses counts only requests that were compared with a list, and it now includes Anthropic's crawlers. Before, a site with imported logs was told that 0% came from the operators' addresses, although nothing had been checked. Requests stored by older versions do not say whether they were checked, so the share starts again with the first new requests.
- AI visibility lists the provider and the landing page of everybody in **Converted**, also when their visit from the assistant was before the range. The funnel showed a number that no row explained.
- A burst of crawler requests is no longer cut to about 300 a minute. Crawler reports have their own limit of 6,000 a minute per token; other API calls keep theirs of 300. The `trail-analytics` hook sends the requests that arrive together in one report, and when Trail answers `429` it waits and sends them again.
- `tail -F access.log | trail crawlers import ... -` stores new lines within about 5 seconds. Before, nothing was stored until thousands of crawler lines had piled up, and stopping the pipe lost them. Ctrl-C and a service stop now store what was read first; an import of a file that is stopped this way still ends with an error.
- `trail crawlers import` ends with an error when it cannot read a single line of the log, and says how many lines it could not read otherwise. Before, a wrong `--format` ended with "kept 0" and success. It also reads `.gz` files and every Caddy `time_format`. Caddy's `unix_milli_float` and `unix_nano` were stored thousands of years ahead, after which `--since auto` skipped every line; such rows no longer count for `--since auto`.
- `trail crawlers import --url ...` works without `--since`, as the dashboard and the docs show it: `--since auto` now asks the remote Trail for its newest record. Both sides need this version; with an older remote, pass `--since`.
- A remote log import tries again when Trail is down or busy, for up to 5 minutes, also when it has just started. If it still stops, run the same command again, with the `--since` that the error names: what was already stored is not counted twice, for 7 days, whether the log is a file or piped in. A local import tries again in the same way while another process keeps the database locked.
- Log import leaves out images, scripts, styles, fonts and media, as the server hook always did, so they no longer fill **Requested pages**. Requests stored earlier stay.
- The AI crawler report and the AI visibility funnel name the days they show. One day that is over, such as December 1, is widened to the seven days that end on it, but was called "Last 7 days". The API and MCP carry the real dates in `window` too.
- A page filter applies to crawler requests: the Crawlers tab, the first two steps of the AI visibility funnel and the crawler count on the Overview. Other filters cannot, because Trail knows only which page a crawler asked for, and the Agents tab always covers the whole site. A line on these screens now names the filters that do not apply, and the API and MCP list them in `ignoredFilters`. They were ignored without a word, so a funnel filtered by country compared the crawls of the whole site with the visits of one country. MCP also refuses an unknown filter name on these reports.

### API and MCP

- MCP works with the official TypeScript (1.13 or newer) and Python client libraries, and with assistants built on them. They refused the answer of the 12 tools that return a list, `list_sites` first, because their protocol versions allow only an object in `structuredContent`. A client that names such a version (`MCP-Protocol-Version` 2025-06-18 or 2025-11-25) now gets a list only as JSON text in `content`, where it always was too. Requests without that header, such as `curl` scripts, are answered as before.
- `POST /mcp` takes one JSON-RPC message, as the docs say. A batch of messages gets `400`. One small batch could run hundreds of reports at once and counted as one request of the token's 300 a minute.
- **The read API refuses a range or a comparison it cannot use.** With an API token, an unknown `range` such as `7days` answered `200` with the last 30 days, and an unknown or impossible `cmp` was replaced with the previous period, or with the days closest to it, which could be the range itself: "no change". Both are a `400` with the reason now, and MCP tools answer an error for such a `cmp` too. In the dashboard an impossible comparison is the previous period and is labelled so, and the date picker offers only days that work.
- `range=24h` works in the read API, as in MCP; it answered 30 days. An empty `range=` no longer hides `from` and `to`.
- `from` and `to` given in seconds instead of milliseconds are refused, in the API and in MCP. They were read as a day in January 1970 and answered with zeros. The same holds for the time of a chart note, which landed in 1970 and was never seen. `POST /api/v1/notes` without `ts` makes a note about now, as `add_note` does; it was refused.
- A refused request says why, by the name of the parameter or field: `person is required` instead of `bad request`. These requests are refused now and were misread before: a `limit` of 0, below 0 or that is no number (it gave 1 or 100 rows; above 1,000 is still 1,000, and MCP still reads 0 as no limit given), an `offset` below 0 or that is no number, `format=csv` on `goals`, `funnels`, `views` and `sites` (it answered JSON), `tz=Local`, and text after the JSON object of a body. An unknown `sort` is a `400`, not a `500`.
- `offset` pages through `GET /api/v1/breakdown` and `/api/v1/campaigns`, and both send the number of rows in `X-Total-Count`. It was ignored, so every page was the first one again. The lists that come whole (`events`, `ai-referrals`, `goals/report`, `revenue/breakdown`) refuse `offset`, and every list but `visitors` and `sessions` refuses `sort`, which did nothing.
- A funnel with long steps in a script such as Japanese or Cyrillic can be saved. The body limit was 4 KB, less than such a funnel needs, and the answer was only "bad body". The limit is 32 KB, and a larger body gets `413`.
- `GET /api/v1/sites/summary?site=all` works with a token for one site and lists that site. It answered `403`.
- Searching with `q` ignores case in every script: `SÃO` finds São Paulo. It did so only for the letters A to Z.
- The [Read API](/api/read-api) page lists every report route and parameter. It and the MCP page now give the right default range, the last 30 days (they said 24 hours and 7 days), and say that a journey lists the oldest session first, as does the description of `get_journey`.
- A new site cannot have the id `all`, which means every website: most of its reports could not be opened. Its domain needs a dot, except `localhost`: a site with the domain `com` accepted events from every `.com` website. The dashboard already asked for the dot; the API and `TRAIL_SITES` did not. Sites that exist keep their id and domain. A host of one word, such as `intranet`, can be listed in the site's origins. An entry of `TRAIL_SITES` that these rules refuse is left out with a line in the log, and the server starts with the other sites.
- Lists that hold only the top entries say how many there are: `pagesTotal` on the crawler, agents and AI visibility reports, `sourcesTotal` and `landingsTotal` on a goal, `rowsTotal` on the paths to a goal, and `propsTotal` and `distinct` for the properties of an event and their values. The MCP tools `get_campaigns` and `get_funnel_dropoff` take a `limit`; they stopped at 100 rows. **Pages requested** on the Crawlers tab counts every page, not only the 50 in the table.
- The limits of 50 goals, 20 funnels and 50 saved views per site hold when many requests arrive at once.
- An MCP URL with a slash at the end (`/mcp/`) works. It answered `200` with the dashboard's page, even without a token, which a client reports as a parse error. Other addresses under `/mcp/` are a `404`, and the dashboard's pages answer only `GET` and `HEAD`, so an API call to a mistyped address fails with `405` instead of a page.
- The name of a revoked API token can be used again. Creating a token with it answered "already exists", for a token that no list shows.
- A CSV export keeps a negative amount as a number. It was written as text, `'-1900`, so a spreadsheet left refunds out of its sums. Names and paths that look like a formula still get the quote.
- A range with more than 1,000 chart notes shows the newest 1,000. It showed the oldest, so the latest deploys were missing from the charts and from `list_notes`. `GET /api/v1/notes` has the number of notes in the `X-Total-Count` header.

### Dashboard

- The reports on the screen refresh by themselves, not only the Overview totals. When the totals have moved, the lists and the chart follow every 5 minutes, less often when they take the server long, and at once when you come back to the tab. In between, the line under the header gives their age: "Updated 7s ago · reports from 3 min ago". When nothing new happened, only the totals are asked for.
- A report that failed is tried again by itself until the server answers. Before, it stayed broken until you pressed Try again.
- A report that failed to load says so everywhere. Recent journeys, What changed, the chart, the row report, a goal's paths and the Events tiles used to show zeros, "Nobody in this range" or a loading state without end.
- One broken report no longer takes the whole page with it, and an answer that did not come from Trail (a sign-in page, a captive portal) counts as an error.
- A share link that does not exist says so, and one that cannot reach the server says that and tries again. Both showed a white page.
- **Load more** on Activity > Visitors and Sessions reaches the end of the list; it stopped at 1,000 rows. Each press loads as many rows again as are on the page, 1,000 at most. A list of more than 1,000 rows stays as you loaded it, and says so when it changed in the meantime.
- The search box on Activity > Visitors and Sessions looks through everybody in the range, not only the rows on the page. On share links it still searches the loaded rows, and now says so. `GET /api/visitors` and `/api/sessions` take the same text as `search`.
- Activity > Paths works after you switch websites with a goal picked.
- The dashboard has its environment picker back: in the line under the header, **Production** opens Preview, Development and All environments. The docs described it, but only `?env=all` in the address worked, so visits from `localhost` could not be found.
- The tiles on Acquisition count each person once. **Referred visitors** left out everybody who also came directly, and the AI and campaign tiles counted people twice who came through two of them. When a report fails, its tile shows a dash instead of 0% or "none yet", and the tables no longer say that a site with goals has none.
- The Overview chart no longer shows a bounce rate, goal rate or session length for an hour or day without visits; it was drawn as 0%. A change against fewer than 5 visits says "too little data", as the tiles do. Points of these metrics in `/api/series` carry `n`, the visits or people behind the value.
- **When people visit** shows the average of one week. The cells, the legend and the text read out showed the total of four weeks and called it the average. Colours, the busiest hour and the API are unchanged.
- All websites says that its picture and the line of each website are the last 7 days. The caption said that each column of dots is a day of the chosen range.
- Copy buttons work on plain HTTP, and say "Copied" only when the text was copied. On such an address an API token, a share link or a prompt was reported as copied when nothing was.
- The Overview tiles never cut off digits. A long amount such as $123,568.50 lost its last ones at laptop widths; the numbers in the strip now shrink together to fit, and so do the tiles of Revenue on phones.
- The header fits between 641 and 1,010 px: **Share link** was cut off, and could not be scrolled to. It turns into its icon first, then the comparison label shortens.
- The Overview no longer scrolls sideways between 641 and 1,100 px: **What changed** made the page wider than the window.
- On phones and tablets the open menu fits the screen. It was taller, so **Settings**, **Log out** and the theme switch were below its visible part.
- Live on a phone shows who and when on one line and what they did below; the columns had fallen apart and long paths covered names.
- In an event's sheet a long property value no longer pushes out the visitor's name and the time.
- Funnel names in the switcher are whole on phones; the row scrolls.
- Settings → Install said it updates by itself once the snippet is live, and did not. It now checks again every 30 seconds until events arrive. The README's description of the panel matches it.

### npm package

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
- `init` leaves a comment behind your last import, such as `// eslint-disable-line`, on that import.
- The first-party proxy answers `504` for the script after 5 seconds when Trail does not reply. Before, each request held a connection on your server for minutes.
- The Express adapter answers beacons that a JSON body parser read first. When something else used up the body, it reports an error that names the cause. Before, such requests hung.
- TypeScript finds the types of `trail-analytics/react`, `/next`, `/crawl` and the other subpaths with `moduleResolution: "node"` too, the default of `module: "commonjs"`.
- The npm package counts the landing page, with its campaign, also when a visitor opens the next page before the tracker has loaded. Before, the visit started on the second page.
- `withTrail(auth((req) => …))` and `withTrail(auth)` type-check with Auth.js v5, so a type error no longer stops the build in the file `init` edited.
- The Next.js component no longer labels each Pages Router navigation with the route of the page being left. Pages are grouped by path there.
- `npx trail-analytics verify` recognises the Astro integration, the Next.js component with any props, private mode and the full build. A component that only runs in the browser is a warning, not a failure, and `--site` also finds the `/_t/` paths.
- `verify` and the install check read robots.txt by the standard: the `*` group, wildcards such as `Disallow: /*`, and the longest rule. `verify` knows every AI crawler Trail does. Before, it said a file with `User-agent: *` and `Disallow: /` blocked none.
- `verify` blames the allowed origins for a refused event only when the answer came from Trail. Otherwise it names your firewall or server.
- `verify` says it is a current Chrome, and `--user-agent` sets another one. With `--site`, it checks the tracker, the event and robots.txt even when bot protection blocks the page.
- `verify` says when your server passes no visitor IP to Trail, or an address that may be wrong, and which setting fixes it. Before, a missing IP was reported as a rejected token.
- A `hash` option for `inject`, the React and Next.js components and the Astro integration, so apps with a hash router count every route.

### Website, docs and demo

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
- Demo and `VITE_MOCK=1` development: the dashboard could open with "Couldn't reach the Trail server" when a cancelled request shared a file with the next one. CONTRIBUTING now names the docs folder and how to record the mock data.
- Docs: the Fly.io page said the example config sets `TRAIL_TZ` to `Asia/Kolkata`. It sets `UTC`.
- Public site: shared demo links have a title and a preview, the docs home is titled 'Trail docs' once, the changelog has entries for v0.1.0 and v0.1.1, and the quickstart no longer says the server log ends with the listening line.
- Docs: the Self-hosting page is now at `/docs/install` with no trailing slash. 'Copy page' works on it, its ChatGPT and Claude links point at a file that exists, and the sitemap, sidebar and README links no longer go through a redirect.
- Changelog feed: every item linked to a heading that does not exist. Because the links changed, feed readers may show the items as new once.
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
