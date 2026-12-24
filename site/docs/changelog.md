---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## v0.3.0: numbers, privacy and reliability {#v0-3-0}

<time datetime="2026-12-24">2026-12-24</time>

This release makes Trail's numbers agree on every screen, keeps a visitor's refusal, protects small servers from long reports, and fixes installing, backups, revenue and the npm package.

### Before you upgrade {#before-v0-3-0}

[Back up the database](/operations/backups) first. The steps for each kind of install are in [Upgrades](/operations/upgrades).

The first start builds one small index and sets the version of the database to 5. On a database of about 200 MB this took a tenth of a second. Nobody is signed out.

To go back to v0.2.0, start the old version on the same database. Do not run `trail unfold` for this: it is only for versions older than v0.2.0. `<db>.pre-fold` is from the first start of v0.2.0, so it is no backup of this upgrade.

**Do this**

- **Check your backups if you use Docker Compose.** The old command on the Backups page named the wrong volume and saved an empty file without an error. The one on the landing page did the same outside the data folder. The [new commands](/operations/backups) work for each kind of install and fail loudly.
- **Docker Compose:** download [`compose.yaml`](/install/docker#compose) again and run `docker compose pull && docker compose up -d`. Your `.env` stays as it is. The new file passes every setting in `.env` to Trail, gives Trail 30 seconds to write the last events (`stop_grace_period: 30s`), and keeps visitors' addresses and browsers out of Caddy's log while Trail is down. The old file passed on only the password, the sites and the time zone, so `TRAIL_TRUSTED_PROXIES`, `TRAIL_API_TOKENS`, `TRAIL_GEO_DB` and others did nothing. Check that what stands in your `.env` is what you want. The new file starts Caddy again, once, so connections are refused for about 7 seconds. A page that is still open sends its events again.
- **Docker without Compose:** stop the old container with `docker stop -t 30 trail && docker rm trail`. The `docker rm -f` that the guide gave kills Trail before it writes the last events.
- **Fly.io:** add `kill_timeout = 30` to your `fly.toml`. If you listed the app's own address in `TRAIL_TRUSTED_PROXIES` as a workaround, you can remove it.
- **macOS:** the binary needs macOS 13 or newer.
- **If you ever removed a website with its data,** run [`trail compact`](/operations/upgrades#compact) once after the upgrade, and delete `<db>.pre-fold` if you no longer need it. v0.2.0 left the deleted rows readable in both files.
- **npm package:** upgrade the server first, then run `npm install trail-analytics@latest` in each site and deploy. Version 0.3.1 also works with a v0.2.0 server, but ChatGPT agent is recognised only when both are new.
- **Express behind a load balancer or CDN that connects from a public address** (Google Cloud and CloudFront do): set `TRAIL_IP_HEADER`, or an Express `trust proxy` that covers every proxy in front, when you upgrade the package. Otherwise visitors keep the balancer's address, as before, and Trail can no longer verify crawlers by IP or recognise a signed agent's later visits.
- **SvelteKit, nginx and Caddy:** if you copied the older server hook or proxy recipes from the docs, replace them. The new ones do not send your site's cookies to Trail, and the SvelteKit hook signs the visitor's IP.
- **Goals and funnel steps with an encoded path** such as `/caf%C3%A9`: open and save one that shows 0.
- **Consent:** the landing page, the README and the privacy page said that visits are "not joined" before consent. In fact the daily key joins one visitor's pages and visits of one day, as in the private mode. What Trail collects before consent did not change, but if you decided about a consent banner from that text, read [Privacy modes](/tracking/privacy) again.
- **Private mode with a consent banner:** `consent(false)` holds for the current page only, because this mode stores nothing. The privacy page said it was remembered. Repeat the refusal on each page; [the page](/tracking/privacy#consent) shows how.

**Numbers that change**

Most reports are worked out from the stored events, so past ranges change too. Expect these shifts:

- **Comparisons.** A range that is still running is compared up to the same time of day. Flat traffic used to show a fall every morning, up to 14% on 7 days and 3% on 30 days. There is no comparison when more than a tenth of the earlier period is before the site's first event.
- **Revenue.** Refunds no longer count as purchases or buyers. A site reports in one currency and leaves the others out of the sums. Yen, won and rupiah were shown 100 times too high, and dinars 10 times too low.
- **Sources.** `Google` and `google` are one row, and unknown `utm_source` tags are in small letters. Google sign-in and Gmail are referrals, not organic search. Yahoo, Startpage and Qwant are search engines, and the tags of Perplexity, Claude and Copilot count as AI.
- **Goals, pages and countries.** Rates divide the people who converted and viewed a page by the visitors. Lists of pages and countries no longer count people who only sent an event.
- **Forms.** Submitted forms (`data-forms`) count as events, for past submits too, and a visit with one is not a bounce.
- **Crawlers.** A page that crawlers wrote in two ways is one row. The share of crawler requests from listed addresses starts again with the first new requests, because older ones do not say whether they were checked.
- **New visits, once browsers have the new tracker** (within an hour of the upgrade): fewer pageviews on pages with a live search box or filter, more where visitors use the Back button, fewer visitors on sites that ask for consent, and more sessions in the default and private modes, mostly on sites that send visitors to a hosted checkout or login page and back.

As with every upgrade, the restart gives private visitors a new id, so Visitors for that day is a little too high. Upgrade in a quiet hour.

**Refused now, accepted before**

- The read API answers `400`, with the reason, for an unknown `range` or an unknown or impossible `cmp`; for `from` and `to` in seconds; for a `limit` of 0, below 0 or that is no number; for an `offset` below 0 or that is no number; for `format=csv` on `goals`, `funnels`, `views` and `sites`; for `tz=Local`; for an unknown `sort`; and for text after the JSON object of a body. Lists that come whole refuse `offset`, and every list but `visitors` and `sessions` refuses `sort`.
- `POST /mcp` refuses a batch of messages with `400`.
- `POST /api/login` from a browser must come from Trail's own page with `Content-Type: application/json`, or it gets `403`. Scripts such as `curl` are not affected.
- The dashboard sends a `Content-Security-Policy`, so browsers refuse scripts that your proxy adds to its pages.
- A new site cannot have the id `all`, and its domain needs a dot, except `localhost`. Sites that exist keep their id and domain. An entry of `TRAIL_SITES` that these rules refuse is left out with a line in the log.
- Events have [size limits](/operations/configuration#size-limits). `identify` ignores empty ids, ids over 256 bytes, ids with control characters, and `undefined`, `null`, `NaN`, `[object Object]`, `false` and `true`. A user whose id is the number `0` must be passed as the string `'0'`.
- `trail` commands that take no arguments refuse them. The install script refuses a home directory unless you set `TRAIL_NO_SERVICE=1`.
- Trail does not start when it cannot write the database, or cannot read or create the key for visit tokens. Before, it started and lost events, or matched private visitors by address and browser only.
- `trail unfold` does not run while a Trail server uses the database.

**If you read the API or MCP from a script**

- Source names of tagged visits are in small letters or have the name Trail knows.
- `convRate` is missing or `null` when there is nothing to divide by. `source` can be `(not known)` in a funnel's drop-off list.
- Every `...Minor` amount is hundredths of the main unit in every currency, so ¥500 is `50000`.
- `prevTo` in `window` follows the new comparison rule.
- Unknown addresses under `/mcp/` answer `404`, and a `POST` to an address that does not exist answers `405`. Both used to answer with a dashboard page.

### Accounts and security

- Failed logins from many addresses can no longer keep you out of the dashboard. From an address that is not locked, a correct password is answered at once. The lock after 5 wrong passwords in 15 minutes stays, and the IPv6 networks around an address now have a limit too. See [Login lock](/operations/configuration#login-lock).
- Another website open in your browser can no longer use up your login attempts.
- **Log out**, at the bottom of the sidebar and in the command palette, ends the session on this browser (`POST /api/logout`).
- One client can no longer store huge names or properties. Long paths, referrers, names, UTM tags and text properties are shortened. When the properties of an event take more than 8 KB together, only the longest texts are cut, so a purchase keeps its amount. Stored data does not change.
- Release binaries and the Docker image are built with Go 1.27.5. The Go version of the v0.2.0 binaries lacks known security fixes.
- The form for a new API token asks for one website or all of them. Clearing the checkbox of the current website used to select "All sites" without saying so.
- An API token for one site gets the same answer for every other site id, whether that site exists or not.
- The log warns at every start when `TRAIL_PASSWORD` has fewer than 12 characters. A short one still works.
- A new database, and the copy made before an upgrade, can be read only by the user Trail runs as. An existing database keeps its mode: see [Backups](/operations/backups).
- A second barrier protects the dashboard from text that visitors send: a `Content-Security-Policy` allows only its own files and your Trail server, and every answer carries `X-Content-Type-Options: nosniff`. The [install guide](/install/binary#caddy) shows how to turn on `Strict-Transport-Security` in the proxy.
- The install check visits your website once for everybody who asks at the same moment, and names only the Trail host that you opened. A read token used under another host name could put a foreign script address into the suggested fix for 30 seconds. The check also refuses the platform address of Azure and a few more special address ranges.
- In the public demo (`TRAIL_DEMO=1`), each address gets 10 requests a second, with a burst of 100, so one visitor cannot keep it busy for everybody.

### Privacy and share links

- **A visitor's "no" reaches every open page.** After `consent(false)`, another open tab, or a page restored with the Back button, went on sending events and wrote the ids back. `identify()` in a second tab could even turn the refusal into a yes. Each page now checks the stored choice before it sends or stores anything, and a load after a refusal removes ids that were left behind. If the visitor then says yes in another tab, a stopped tab records again from its next page load.
- **A share link no longer shows what a visitor did outside its range.** Its viewer could open a visitor and read every earlier visit, with pages and event properties. A journey in a share link now starts and ends with the range, and nothing on it says how often a person came outside it. Goals and revenue are still credited to the first visit. If that was before the range, the link shows its source, campaign, country and device, and lists the landing page as "(outside this link)".
- A share link no longer gives out session ids or the allowed origins of the site. The dialog that creates a link says that page paths, event properties and error messages are visible as they were recorded, and that a link can be passed on.
- **Referrers and outbound link URLs are stored without their query string and `#fragment`.** They could hold reset tokens, OAuth codes and email addresses, and share links showed them. `utm_` tags are read from the page's own address and work as before. Stored rows do not change.
- Email addresses in a page path are stored as `[email]`, signed tokens (JWT) as `[token]`, and `;jsessionid=...` is left out. The same goes for the paths of referrers, outbound links and AI crawler requests. An unusual user agent is listed as `Other`. This holds for new events. Trail cannot recognise other secrets in a path: see [Page addresses](/tracking/privacy#page-addresses).
- **Removing a website with its data clears much more of it from the disk.** Trail overwrites deleted rows, and also deletes the website from `<db>.pre-fold` and rebuilds that copy. Some leftovers can stay in the database file until you run [`trail compact`](/operations/upgrades#compact); the dialog says so. If the copy cannot be changed, or the disk is too full to rebuild it, the website stays and the dashboard says why. Your own backups are not touched.
- The id of a private visitor ends with the visit that crossed midnight. In a single-page app that stayed open, yesterday's id lived for up to 48 hours.
- The install screens, and the prompt they copy for an AI assistant, no longer say that you need no consent banner. That depends on your site. By default Trail stores nothing in the browser before `consent(true)` or `identify()`.
- The privacy page says what the tracker leaves in the browser when a site leaves full mode, or a visitor turns on Do Not Track or Global Privacy Control, and has [lines that remove it](/tracking/privacy#leftovers). It has the log settings for a Caddyfile of your own, says what nginx logs, and says that the `_t_id` cookie is not marked `Secure`.

### Installing, updating and running

- **A restart no longer loses events that Trail had accepted.** After a write outage, a clean stop stored only 10,000 of the waiting events. One slow connection could also hold up the stop until Fly.io or Docker killed Trail. Trail now keeps writing while it stops, gives open requests 3 seconds, and logs how many events are lost if it cannot write the database.
- The health check sees a full disk. `/healthz` and `trail health` answer `503` when Trail could write no event for a minute or more, and the log repeats the problem every 5 minutes. See [Health check](/operations/configuration#health).
- **The install script checks that Trail really runs.** It used to say "Trail is running" after a port conflict or a mistyped time zone. It now waits for the service, or shows the log and ends with an error. Running it again also updates a binary in another directory (`TRAIL_INSTALL_DIR`). A download that does not run on your machine no longer replaces the working binary.
- `trail <command> --help` shows help and does nothing else. `trail reset-password --help` reset the password, and `trail compact --help` compacted the database.
- On Fly.io, Trail sees each visitor's address, not the app's own. Before, everyone shared one login lock and one rate limit, countries were wrong, and private visitors with the same browser were merged. Past visits are not corrected.
- A tab left open across an upgrade reloads itself once when it needs a file of the old version, instead of going white. A missing file under `/assets/` is a `404`.
- **Rolling back and upgrading again is safe.** A second upgrade after `trail unfold`, or after restoring `<db>.pre-fold`, took the old copy for its backup. It now makes a new one. After an interrupted fold, `trail unfold` left rows that the next upgrade missed until another restart. It also keeps the scroll depth of a page view without reading time.
- `trail compact`, and the compacting after the fold, check for the space they need: about twice the data when the temp directory is on the same disk. They used to pass the check and then fail. `trail compact` also finishes while Trail is running. It waits up to 30 seconds for running reports, and says so when one still keeps the old content in place.
- When Trail cannot write the backup before the fold, it tries again after a growing pause and logs the reason once. Stopping Trail no longer waits for that backup or for compacting to end.
- The write-ahead file next to the database (`trail.db-wal`) no longer stays as large as the largest write, and no longer grows without limit while reports overlap.
- Trail names the file it cannot write when the database belongs to another user, as after a restore by root. The restore steps give the file back to Trail's own user.
- Trail warns in the log when a second Trail server uses the same database. A website added through one of them is accepted by the other after at most 10 seconds.
- The install check:
  - It no longer says "AI crawlers may read your site: Passed" when it could not reach the site.
  - It reads the site id from a loader of your own that uses `setAttribute`, and from the Next.js component with its props in any order. It warns when it cannot read the id, and reports a wrong one.
  - It says when a page is larger than the 512 KB it reads.
  - It warns when it cannot see how the page loads Trail and the security policy allows only one of the ways.
- The Docker image builds all three tracker files from source.
- The guides give the right commands for a source build, exact `unfold` and `compact` commands for each kind of install, and version pins that exist. They say when a plain copy of the database is not complete, and [when an event is on disk](/operations/configuration#durability).

### Websites and stored data

- Websites that are added, edited or removed at the same moment all take effect. A new website could be refused as "unknown site" until a restart, and an edit could be lost although both people got `200`.
- **Deleting a website with its data also deletes its last events.** Events that arrived during the deletion came back when the same id was added again.
- Deleting a large website no longer holds up the others. The website is gone at once, and the rest of a long deletion runs in the background, also after a restart. Until it is done, adding a website with the same id answers `409` with a `Retry-After` header.
- Reports read with an API token, MCP or a share link no longer pause for up to 5 seconds while another website's large write runs.
- One website with a flood of private visitors no longer splits the visits on others. Trail follows at most 200,000 private visits at once. When that is full, the website with the most gives up its longest idle ones, and the log says so.
- The log names every website whose events are refused because of the origin or a bad proxy signature, once a minute each.
- Each website can have 50 saved views, with room for 50 more that are for all websites. Before, 50 was the limit for all of them together.
- Regions that edge headers sent as codes before v0.2.0 (`MH`) get the name that is stored now (`Maharashtra`). This runs once in the background, and once more after a rollback with `trail unfold`.
- A page view keeps its reading time when the server's clock is set back by a few seconds.

### Long reports and exports

- **Reports use much less memory.** They run a few at a time: for one site one for each CPU, and at least two. On two CPUs, a 30 day Overview of a site with 200,000 events took about 240 MB and now takes about 95 MB. Three at once took 550 to 650 MB and now take about 105 MB, and finish sooner. Sites, API tokens and share links take turns, so a busy one does not hold up the others. Event collection, settings and the raw export do not wait. A report that gets no turn within 30 seconds answers `503` and says that the server is busy.
- A report that takes longer than 25 seconds is stopped and answers `503` with the reason, or an error in MCP. It used to end as a closed connection, which a browser silently asks for again. The log names the route.
- A report stops when nobody is waiting for it. Abandoned requests used to pile up and keep a CPU core and memory busy.
- Reports no longer hang in time zones where daylight saving starts at midnight, such as `America/Santiago`, `America/Havana`, `Atlantic/Azores` and `Asia/Beirut`.
- Reports on a short range no longer read the site's whole history. On a site with 390,000 events over a year, the Sessions list for Today takes a third of the time.
- An export of a table or panel has every row, up to 50,000. It stopped at 1,000 without a word. In a longer list, the `X-Total-Count` header has the real number.
- Exports finish on a slow connection. They were cut off after 30 seconds with a `200` and a broken file. Now an export stops only when the client takes nothing for 30 seconds.
- **Export all events** saves a real gzip file. A browser unpacked it while saving, so `gunzip` refused it. Files saved earlier are complete: rename them to `.ndjson`.
- The dashboard loads much less. Its scripts and styles are compressed and kept by the browser until the next version, instead of about 640 KB on every page load. JSON answers are compressed too.
- The journey of a person with a very long history shows the first visit and the latest ones: up to 200 visits, 5,000 steps together and 500 steps in one visit. It says what it leaves out, and a link to an older visit still opens it. `get_journey` in MCP lists up to 20 visits and 300 steps. In the API, `skipped` and `moreSteps` count what is left out.
- Live lists the 50 pages and sources with the most visitors, and counts all of them (`pagesTotal`, `sourcesTotal`).

### Visitors, sessions and goals

- Every screen counts visitors the same way: people with a pageview in the range. The heatmap, What changed, Live, and the lists of pages, routes, hosts, locations and devices also counted people who only sent an event or time on page, so a page could show more visitors than views.
- A running range is compared up to the same time of day, also a custom range that ends today and **Today** on the AI crawler and AI visibility reports. The comparison text says it: "vs Nov 7 – Nov 13 up to 10:05 (the previous 7 days)". The goals list uses the same period as the Overview. Ranges that have ended are compared with whole days as before. See [Compare](/dashboard/navigating#compare).
- A range is not compared with an earlier period for which the site has hardly any data. In its second week, a site was measured against its first day or two, so everything had grown by hundreds of percent. The text now says since when there is data.
- **Goals and funnels can be edited again.** Saving always answered "unknown site".
- **Filtering by a goal works** in the dashboard, share links, the API and MCP. Everything read 0, because the filter took only the goal's id and the dashboard sends its name. When the goal of a filter was renamed or deleted, the dashboard says so.
- A goal shows the same numbers on every screen. Conversions are every hit, converters are the people among them who viewed a page in the range, and a rate divides converters by visitors. Revenue credited to a source still includes every buyer.
- A goal or a funnel step for the event **Outbound link** counts the clicks on outbound links. It could never be reached before.
- A goal that nobody has reached yet says of how many visitors, not "Of visitors 0", and the first improvement of a new goal is no longer hidden as "too little data". The goal reports of the API have `baseVisitors`.
- A page goal or funnel step copied from the address bar, such as `/caf%C3%A9`, matches the page.
- A signup or purchase sent from a page that stayed open for more than 30 minutes, such as a long form, counts for the visit of that page. The path to the goal read "Direct, Signup" with no pages.
- Submitted forms (`data-forms`) are shown in Events, the Overview, Live and the journey, and a goal on a form's name counts. A form is named by its `id` or `name`. If your code sends an event with the same name, both are counted under it. See [forms](/tracking/extras).
- A source written in two ways is one row. A tag that spells a source Trail knows gets its name, and any other tag is shown in small letters, so `Newsletter` and `newsletter` are together. A filter such as `source:google` finds both, also in an old link or saved view. The **UTM source** report and Campaigns keep each tag as it was sent.
- Google and Yandex count as a search only when the visit came from the search. A return from a Google sign-in, a link in the Gmail app and other Google sites are referrals under their own name. Google Images, Lens, Scholar and custom search, and the phone and image search of Yandex, stay organic search.
- A site's own hosts are no longer listed as sources, for new visits. Such a visitor still has one id per hostname in full mode, as the [privacy page](/tracking/privacy#subdomains) explains. A host that only a wildcard among the allowed origins covers, such as `*.vercel.app`, and a subdomain that you track as a website of its own are still sources.
- **Top source** on Landing pages is the source that brought the most people. It counted visits, so one person who came back often could decide it.
- With a page filter, Exit pages lists where the visits that viewed the page left. It counted each of them as an exit on that page.
- The dashboard, the API and the docs say what the numbers for private visitors mean. A visitor counted without a cookie is one person on one day, by design. A line on the Overview, Revenue, goal and funnel screens says how many are counted this way, and the API and MCP have the counts as `privateVisitors`, `privatePurchases`, `privateConverters` and `privateStarted`. See [What private counting cannot do](/tracking/privacy#limits).
- Visitors without an id of yours have names that differ. In full mode, everybody who first came within the same three days was "Visitor 19B4". The name is now the last six characters of the id.
- A visitor's journey opens also after that visitor was identified in the meantime.
- The funnel drop-off list shows the right visit for a person with two visits open at once: the one they were last active in. A person who viewed no page in the range has a proper row, with "(not known)" as the source. It read "Jan 1, 00:00" and "Came directly".
- The hour and weekday filter and breakdown use the clock of each event's own day. Across a clock change, events were counted an hour off. In `Australia/Lord_Howe`, the hourly chart of a clock-change day has buckets that start on the hour.
- When a site sends its own event named `Outbound link`, that event and the built-in row no longer show each other's properties. The name opens the built-in row, so pick another name for your own event.
- An event sent without a name (`trail.track('')` or an empty `data-trail`) no longer adds a row with no name to Events. It stays in the database and in the raw export.
- Events that your own code posts in full mode without a session id (`ss`) are grouped into sessions per visitor, after the usual 30 minutes. They all fell into one session.
- Spaces around the id passed to `identify` are removed. Such ids counted as separate people.
- Routes are stored decoded, like paths: `/café`, not `/caf%C3%A9`. Time on page that reaches Trail before its pageview is added to that page. Stored rows do not change.

### Revenue

- A refund (a `Purchase` with a negative amount) no longer counts as a purchase or a buyer, and no longer lowers the average order. It still lowers net revenue. Three orders and one refund showed as 4 purchases. The Revenue screen lists refunds and says how many there are (`refunds` in the API). Refunds do not count when Trail picks the currency that most purchases use, so send a refund with the currency of its purchase.
- **A site has one currency,** the one most of its purchases use over its whole history, on every screen and for every range and filter. Each report used to pick its own, so euros could appear under a dollar sign, and a 7 day total could be larger than the 30 day total. Purchases in other currencies are counted and left out, and the Overview says how many. The API and MCP name the currency in `currency` and count the others in `otherCurrencyPurchases`. When most purchases move to another currency, the screens follow within a minute. See [One currency per site](/dashboard/revenue#currency).
- The average order is rounded to the nearest cent. It was cut, so $232 in 9 orders showed $25.77, not $25.78.
- Revenue in a currency without two decimals is right. Stored purchases were always correct.
- A `Purchase` sent without properties no longer makes the site list, Overview, Sessions, Acquisition and Campaigns answer `500`. It has no amount, so it counts as an event, not as a purchase. An absurd amount can no longer break reports either: one purchase counts for at most 100,000,000,000 in either direction, and an amount that is not a number counts as 0. Nothing stored needs repair.
- Acquisition credits a purchase by someone who never viewed a page to Direct, as the Revenue screen does. It left that money out. `revenueMinor` of `get_breakdown` in MCP follows.
- Acquisition by **Referrer URL** has no revenue and goal columns. They showed $0 for every row, because Trail credits goals and revenue to a source, not to a URL.
- Net revenue is compared by the same rule as on the Overview: with fewer than 5 earlier purchases it says "too little data", not "+12,900%".
- The table says "Latest 100 of 130 purchases" when there are more, the chart's spoken text counts every purchase of a day, and a day with more refunds than sales has a bar below the zero line. Revenue by campaign names its row of buyers without one: "No campaign (untagged)".

### AI crawlers and agents

- **ChatGPT agent is recognised again.** Its signature also covers the request method and path, and Trail refused every such signature, so the agent was counted as a person.
- The first visit an AI agent signs with a new key is recognised: Trail fetches the operator's keys and checks the request again. A made-up key id can no longer delay that fetch by 10 minutes.
- A session of a verified AI agent stays that agent's from its first event to its last. It could count as a human visitor too. Stored sessions do not change.
- An AI agent's signature on a beacon counts for one hour, and only for the first website and IP address that used it. One captured signature could mark visits to every website on the server for up to 24 hours.
- Trail no longer trusts a published IP list or key file blindly. It refuses an implausibly wide range such as `0.0.0.0/0`, waits for a second, equal download when a list suddenly loses most of its entries, and stops using a copy that it could not refresh for 7 days. The log and the **Agents** tab name the lists that could not be downloaded. Anthropic's list is refreshed about every hour.
- A crawler or a signed agent is matched by its IP address however the proxy wrote it: with a port, as `::ffff:1.2.3.4` or as a long IPv6 address.
- One website's crawl token can no longer push the signed agents of other websites out of the server's memory.
- One page is one row in the crawler and AI visibility reports. Crawlers write an address in different ways (`/@ann/x` or `/%40ann/x`), so a page appeared twice. A crawled path that holds another address, such as `/web/https://example.com/page`, is stored whole.
- **Requested pages** says when several crawlers asked for a page: "ClaudeBot and 2 more" (`crawlers` in the API). **Pages requested** counts every page, not only the 50 in the table.
- The share of crawler requests from listed addresses counts only requests that were compared with a list, and includes Anthropic's crawlers. A site with imported logs was told 0%, although nothing had been checked.
- A page filter applies to crawler requests: on the Crawlers tab, in the first two steps of the AI visibility funnel and in the crawler count on the Overview. Other filters cannot. The screens now name them, and the API and MCP list them in `ignoredFilters`. MCP refuses an unknown filter name on these reports.
- The AI crawler report and the AI visibility funnel name the days they show. A single day is widened to the seven days that end on it, but was called "Last 7 days".
- AI visibility lists the provider and the landing page of everybody in **Converted**, also when their visit from the assistant was before the range.
- The crawler and AI visibility reports are about two to three times as fast on a site with hundreds of thousands of crawled pages, and need half the memory.
- A burst of crawler requests is no longer cut to about 300 a minute. Crawler reports have their own limit of 6,000 a minute per token. The `trail-analytics` hook sends requests that arrive together in one report, and sends them again when Trail is busy (`429` or `503`).
- A crawler request with an impossible time is not stored. One from a wrong clock stayed in the reports as a request from the future.
- **Log import** (`trail crawlers import`):
  - `--url` works without `--since`, as the docs show it. Both sides need this version; with an older remote, pass `--since`.
  - A pipe such as `tail -F access.log | trail crawlers import ... -` stores new lines within about 5 seconds, and stopping it loses nothing that was read.
  - An import tries again when Trail is down or busy, for up to 5 minutes. If it still stops, run the same command again with the `--since` that the error names. What was already stored is not counted twice, for 7 days.
  - It ends with an error when it cannot read a single line, and says how many lines it could not read, left out or skipped because nothing is newer than the newest stored request.
  - It reads `.gz` files, every Caddy `time_format` and user names with a `[`. Caddy's `unix_milli_float` and `unix_nano` were stored thousands of years ahead.
  - It leaves out images, scripts, styles, fonts and media, as the server hook always did. Requests stored earlier stay.
  - `--url http://...` warns that the token travels without encryption, except to the same machine.

### API and MCP

- **MCP works with the official TypeScript (1.13 or newer) and Python client libraries,** and with assistants built on them. They refused the answer of the 12 tools that return a list, `list_sites` first. A client that names `MCP-Protocol-Version` 2025-06-18 or 2025-11-25 now gets a list only as JSON text in `content`. Requests without that header are answered as before.
- **The read API refuses a range or a comparison it cannot use.** `range=7days` answered `200` with the last 30 days, and an impossible `cmp` was replaced, sometimes with the range itself: "no change". In the dashboard, an impossible comparison is the previous period and is labelled so.
- A refused request names the parameter or field: `person is required` instead of `bad request`.
- `from` and `to`, and the time of a chart note, are refused when they are in seconds instead of milliseconds. They were read as a day in January 1970. `POST /api/v1/notes` without `ts` makes a note about now.
- `range=24h` works in the read API, as in MCP. An empty `range=` no longer hides `from` and `to`.
- `offset` pages through `GET /api/v1/breakdown` and `/api/v1/campaigns`, and both send the number of rows in `X-Total-Count`. It was ignored, so every page was the first one again.
- The MCP tools `list_visitors`, `get_sessions` and `get_funnel_dropoff` take an `offset`, and `get_campaigns` and `get_funnel_dropoff` a `limit`. `get_stats` has the crawler requests in `botRequests`. `get_event` answers an error for an event that the site never sent. `get_goal`, `get_funnel`, `get_heatmap` and `get_live` describe their arguments better.
- Lists that hold only the top entries say how many there are: `pagesTotal`, `sourcesTotal`, `landingsTotal`, `rowsTotal`, `propsTotal` and `distinct`.
- `POST /mcp` takes one JSON-RPC message, as the docs say. One small batch could run hundreds of reports at once.
- An MCP URL with a slash at the end (`/mcp/`) works. It answered `200` with the dashboard's page.
- `GET /api/v1/sites/summary?site=all` works with a token for one site and lists that site.
- A funnel with long steps in a script such as Japanese or Cyrillic can be saved. The body limit is 32 KB, not 4 KB, and a larger body gets `413`.
- Searching with `q` ignores case in every script: `SÃO` finds São Paulo.
- The name of a revoked API token can be used again.
- A CSV export keeps a negative amount as a number, so a spreadsheet includes refunds in its sums. Names and paths that look like a formula still get a quote.
- A range with more than 1,000 chart notes shows the newest 1,000, not the oldest. `GET /api/v1/notes` has the number of notes in `X-Total-Count`.
- The limits of 50 goals, 20 funnels and 50 saved views per site hold when many requests arrive at once.
- A request that meets a database locked by another program answers `503`, not `500`, and says to try again.
- The [Read API](/api/read-api) page lists every report route and parameter. It and the MCP page give the right default range, the last 30 days, and say that a journey lists the oldest session first.

### Dashboard

**Fresh and honest numbers**

- The reports on the screen refresh by themselves, not only the Overview totals. When the totals have moved, the lists and the chart follow every 5 minutes, less often when they take the server long, and at once when you come back to the tab. The line under the header gives their age.
- A report that failed says so everywhere, instead of zeros, "Nobody in this range" or endless loading, and is tried again by itself. One broken report no longer takes the whole page with it, and an answer that did not come from Trail (a sign-in page, a captive portal) counts as an error.
- While a new range or filter loads, the last numbers are faded. Live says "as of 10:05, not updating" when the server stops answering.
- The tiles for average session, bounce rate and goal rate say "n/a" when nobody came, not "0s" and "0%". The Overview chart leaves out hours and days without visits, and a change against fewer than 5 visits says "too little data". Points of these metrics in `/api/series` carry `n`, the visits or people behind the value.
- A row whose visitors all first came from somewhere else has no goal rate ("n/a") instead of 0%, and says why. A share of a little is "<1%", not "0%".
- The tiles on Acquisition count each person once.
- **When people visit** shows the average of one week, as it says. The cells showed the total of four weeks. It names the days that it covers, and no longer counts today, which is not over, against its weekday.
- A website that has sent nothing for a day or more says so under Settings > Websites and Install. It read "Receiving" for ever after its first event. The last event, the events of the last 24 hours and the delivery line leave bots out.
- Settings > Websites says how many events came in the last 24 hours, when the last one came, and when events were refused because of their address (`rejected24h` in `GET /api/v1/sites`).
- Charts compare each hour with the same hour by the clock when the clocks change. The Agents chart for Today stops at the current hour.
- Times such as "3 h ago" count from the server's clock, and "Yesterday" means the calendar day before.

**Lists, search and journeys**

- **Load more** on Activity > Visitors and Sessions reaches the end of the list; it stopped at 1,000 rows. The line under a table counts the whole list, "Rows 1–50 of 5,217".
- The search box there looks through everybody in the range, not only the rows on the page (`search` in `GET /api/visitors` and `/api/sessions`). On share links it still searches the loaded rows, and says so. Export CSV has the order of the table.
- Live lists clicks on links to other sites, as **Outbound link**. Only the other screens showed them.
- A journey says which site an outbound click went to, and which user id the visitor was identified as. It showed the visitor's own page, and nothing after "Identified as". In the API and MCP, the `name` of an `identify` step is the user id; share links leave it out.
- The journey explains how it measures times, no longer says that it covers 180 days, and starts its strip of visits on the right day around a clock change. Closing it returns the keyboard to the row that opened it.
- The visitor and session lists and the journey name the country where no city is known. They showed "US US".
- On Acquisition > Campaigns, a row without a campaign name opens the report of its first tag. A click did nothing.
- Activity > Events no longer says that "150% of 8 visitors" sent an event.
- The Overview chart shows every note of a day, draws notes and the goal line for Net revenue too, and labels small rates with decimals. What changed says what each number is against ("vs prev. 30 days").

**Finding your way**

- The environment picker is back: in the line under the header, **Production** opens Preview, Development and All environments.
- The command palette finds countries by name, goals, and visitors by any part of their ID, and lists every screen, website and range before you type. Filter chips, saved views and share links write "Country is India", not "IN".
- Typing in an open menu finds the item that starts with those letters. It triggered the single-key shortcuts, so a name could change the theme. You can turn those shortcuts off in Settings > Config and appearance; `⌘K` keeps working.
- Two websites with the same domain show their id behind the domain.
- Dates outside this year name their year. A day that does not exist in the address shows "Last 30 days". The browser tab names the open tab of a screen.
- The form for a custom comparison opens on the comparison you see, counts the days as the server does, and is off when the range already holds all the data of the site.
- Switching website leaves the open goal instead of saying "This goal no longer exists", clears a search typed in a table, and Activity > Paths works after it. A saved view opened from Settings shows on the Overview.
- A link with a word like `constructor` in its address opens the dashboard. It showed a blank page.

**Settings and forms**

- A new, changed or deleted goal shows at once on every screen. Deleting something that is already gone counts as done. A funnel step that you point at another page or event no longer keeps the name of the old one.
- When your session ends, a half-written goal or funnel is still there after you sign in again. A website deleted in another tab is reported as gone.
- Copy buttons work on plain HTTP, and say "Copied" only when the text was copied.
- Create token works for domains of any length and more than twice a minute.
- You can enter an international domain such as `münchen.de`. The first-run walkthrough takes an IP address or `localhost`.
- Settings > Install checks every 30 seconds until events arrive, as it says.

**Share links**

- **AI visibility works on share links,** also on links made before. A link with filters has no Agents tab, because that report covers the whole site. Agents have stand-in names, as visitors do. The Events screen and the journeys know the goals of the site.
- One viewer of a share link can no longer shut out the others. Each viewer has 300 requests a minute, and a link serves 3,000.
- A link that does not exist says so, and one that cannot reach the server tries again. Both showed a white page.
- A link opens on the screen it was made on, with its chart metric and panel tabs. Revoking one asks first.

**Layout, phones and accessibility**

- The Overview and Revenue tiles never cut off digits. The header fits between 641 and 1,010 px, and the Overview no longer scrolls sideways up to 1,100 px.
- On phones and tablets the open menu fits the screen. Titles, funnel names, amounts and long names no longer push each other out of view, and tables that are wider than the screen fade at the edge.
- Live on a phone shows who and when on one line and what they did below. Live lists people whose country is not known as "Unknown", its tile and list count the same events, and it no longer shows notes about the chosen range.
- The header no longer covers the control that has the keyboard, the copy button no longer covers the end of a command, small links are easier to hit, and the red button of a dialog is readable in the light theme.
- Smaller corrections: headers stand over their columns, long property values no longer push out the visitor's name, texts say which period, list or base a number covers (All websites, AI visibility, the goal-rate column, the latest 50 agent sessions), and a website without goals reads "No goals yet".

### Tracker

- **A visitor who accepts the consent banner, or is identified, is counted once.** The same person became a second visitor with a false bounce and no source, so a signup after consent was credited to Direct. The pages of the current visit, with its landing page and campaign, now move to the new id, also those from before a sign-in at an outside login provider or a hosted checkout. Limits:
  - Earlier visits, which ended 30 minutes or more before, and a visit that was open while the server restarted are not joined.
  - With the npm package, `identify()` or `consent(true)` at app start needs version 0.3.1. In a hand-written queue (`window.trailq`) on a later page of the visit, make the call from the tag's `load` event.
  - People behind one address with the same browser version share a private visit, so [pages the others opened in it](/tracking/privacy#shared-addresses) move too. See [Privacy modes](/tracking/privacy#consent).
- A visitor who refused earlier and accepts on a later page is counted from that page, with its campaign and referrer. Its pageview was never sent, so a sale after it was credited to Direct. While the answer is no, nothing is sent, as before.
- **The queue stub from the docs works.** A page that made one call before the tracker loaded recorded nothing at all, and a queued `consent(false)` was lost. Pages with the old stub need no change.
- `identify()` without an id does nothing. `trail.identify(user?.id)` on a page where the user had not loaded yet merged every such visitor into one person called "undefined". People merged this way in the past are not separated.
- With two tabs open, a tab that missed a sign-out and a new sign-in no longer records the new user's pages and purchases under the old user.
- Calls queued before the tracker loads land in the same session as the pageview.
- **Time on a page that stays open for more than 30 minutes is kept.** It was reported as about 10 seconds, or as 0 and a bounce, and could show up as a visit of its own. Hours in which the tab sat hidden do not count. In the default and private modes, a `trail.track()` call made in the first 30 minutes of a page and sent later stays in its visit too.
- In the default and private modes, a pageview from a new `utm_source` or a new outside site starts a new session, as in full mode. A second campaign click within 30 minutes used to show no visit. After a hosted checkout or a login provider, that host appears in Sources, and the purchase appears in that session. The purchase is still credited to the visitor's first source.
- **A `history.replaceState` that changes only the query string is no longer a pageview.** A search box that keeps `?q=` in the URL recorded one pageview per keystroke. `pushState`, a new path and Back still count. Add `data-query` to the tag, or pass `query: true` to the npm package, to count them as before.
- A page the browser restores from its back/forward cache counts as a pageview.
- In Chrome, a pageview is no longer stored twice when the visitor leaves before the server has answered it. In full mode, one page only sends a failed event again.
- **A purchase made while Trail restarts is no longer lost when the visitor moves on, in full mode.** A page that is left sends its last events and also keeps a copy in the browser, which the next page of your site sends; Trail counts the two once. A purchase is still lost when it could not be delivered and the visitor does not come back within 7 days, and in the private modes, which store nothing, when the visitor leaves before the server is back.
- A page keeps trying to send for as long as it is open, with pauses of up to about 8 minutes. It gave up after 31 seconds.
- A batch of events that fails is sent again when it was sent because the tab was hidden (another tab or app, a locked phone). For a batch sent while the visitor leaves the page, see the line on purchases.
- **An event that is sent again counts once.** When the server had stored it and only the answer got lost, a pageview or a purchase was stored twice. Each event now carries a random id (`i`) for this. Only after a restart of Trail can two equal events of a visitor within 60 seconds count as one, when the second one had to be sent again. See [Delivery health](/dashboard/delivery).
- One `trail.track()` call with a value that cannot be written as JSON, such as a `BigInt`, loses that event only. It used to lose every later event on the page.
- On a site that enforces Trusted Types, turning on an extra (`data-vitals`, `data-forms` and so on) no longer loses every pageview. The extras themselves still need the site's `default` policy to allow `t.x.js`.
- For visitors with Do Not Track or Global Privacy Control, and on `localhost` without `data-dev`, `window.trail` exists and does nothing, so your own calls no longer throw.
- A referrer with a bare `%` in its address, such as `/50%-off`, is no longer counted as Direct.
- A named click on a `<label>` that holds a checkbox or radio button counts once, not twice.

### npm package

These are in `trail-analytics` 0.3.1.

**Proxy and components**

- **Next.js 16 apps with `cacheComponents`, which `create-next-app` turns on, build with the tag.** With a dynamic route such as `/blog/[slug]`, `next build` stopped at `usePathname()`. No layout has to change, and a `<Suspense>` that you put around `<Analytics />` can go.
- Visits from cities with accented or non-Latin names, such as São Paulo, Łódź or 東京, keep their IP and location through the first-party proxy. With 0.3.0 on Vercel or behind Cloudflare they lost their location, and some were lost altogether. The new server also reads what older packages send.
- The proxy finds the visitor's IP in more setups: `x-forwarded-for` entries with a port, `unknown` entries, and servers with no reverse proxy in front.
- The Express adapter obeys `ipHeader` and `TRAIL_IP_HEADER`, and reads `x-forwarded-for` from a private proxy. Before, every visitor got the load balancer's address. Crawler reports follow the same rules.
- The Express adapter answers beacons that a JSON body parser read first. Such requests hung.
- The proxy answers `504` for the script after 5 seconds when Trail does not reply. Each request held a connection on your server for minutes.
- A forwarded visit without a visitor IP is answered with `X-Trail-Proxy-Status: no-ip`, not `invalid`, so it no longer looks like a wrong token.
- **Astro:** the integration works with `@astrojs/cloudflare` 13 and later (Astro 6 and 7), with `trailingSlash: 'always'`, with a prerendered 404 page and with `base`. Before, every page of such a site failed or every visit was lost. With `base: '/docs'` the script is at `/docs/t/t.js`. On Astro 4 a prerendered 404 page does not work together with `trailingSlash: 'always'`: render it on demand there. Static sites with an adapter report AI crawlers on their on-demand pages.
- **Next.js:** the component no longer labels each Pages Router navigation with the route of the page being left. `withTrail(auth)` and `withTrail(auth((req) => …))` type-check with Auth.js v5.
- A `hash` option for `inject`, the React and Next.js components and the Astro integration counts every route of a hash router.
- The landing page, with its campaign, is counted also when a visitor opens the next page before the tracker has loaded.
- TypeScript finds the types of the subpaths, such as `trail-analytics/react`, with `moduleResolution: "node"` too.

**`npx trail-analytics init`**

- It no longer ends with `Done` or `already set up` while a manual step is open, and exits with `2` then. On a project with both `app/` and `pages/`, it prints the step for `pages/_app`, whose visits were silently not recorded.
- It reads `astro.config` and `next.config` as code: comments, conditions, functions, spreads and computed values no longer lead to a wrong edit. When it cannot read a value or edit a file safely, it says so and prints the step.
- It installs in the right directory, recognises Cloudflare by `cloudflare.config.ts` and the `@astrojs/cloudflare` adapter, and wraps a `proxy.ts` that imports `withTrail` without using it.
- It no longer adds a second tag next to one from `trail-analytics/react` or a component of yours.
- It keeps `t.p.js` and `t.x.js` in an existing tag, and uses `t.p.js` for `mode="private"`. It switched such a tag to `t.js`, which can store data after consent. **If an earlier `init` changed your tag, set `src="/t/t.p.js"` again.**
- It reads a crawl token with a comment behind it in the env file, and the commands it prints for Vercel, Cloudflare and Netlify read the token correctly or ask for it. They could set a broken or empty token.
- It adds the env file to `.gitignore` when a later line, such as `!.env.local`, includes it again. The crawl token could be committed.
- `init` and `verify` stop when an option has no value (`--token --dry-run`) or a switch has one (`--yes=false`).
- It names the file it cannot write or read, such as an invalid `package.json`. It leaves a `trail-analytics` dependency from a workspace, a file or a Git repository alone, and a comment behind your last import in its place.

**`npx trail-analytics verify`**

- It recognises the Astro integration, the Next.js component with any props, private mode, the full build and the `/_t/` paths. A component that only runs in the browser is a warning, not a failure.
- It reads robots.txt by the standard, as the install check does: the `*` group, wildcards and the longest rule. A file with `User-agent: *` and `Disallow: /` passed as blocking none. It knows every AI crawler Trail does.
- It says when your server passes no visitor IP to Trail, or an address that may be wrong, and which setting fixes it. It blames the allowed origins for a refused event only when the answer came from Trail.
- It says it is a current Chrome, and `--user-agent` sets another one. With `--site`, it checks the tracker, the event and robots.txt even when bot protection blocks the page.

### Website, docs and demo

- The docker command at the end of the landing page names the published image, `ghcr.io/karanjot786/trail`.
- The landing page gives the real size of the server binary, 26 MB (it said 14 MB), and the real number of MCP tools, 25 (it said 7). Trail runs on Linux, macOS and FreeBSD; the data for search engines named Windows.
- An unknown address outside `/docs` shows the 404 page once. It reloaded itself without end, and a `//host` address sent the visitor to that host.
- In the public demo, visitors and sessions open. Most said "Could not load this". A missing file is a `404`, and an address with `env=all` shows the production data and says so. The demo holds 60 days, not 180.
- With `TRAIL_DEMO=1`, the Install, API tokens, Sharing and Config settings tabs show read-only notes instead of errors.
- Links in `llms-full.txt` and the `.md` pages for AI assistants are full addresses, and the tracker cost page's markdown has the size table.
- The tokens page says that token management, share links and the raw export are dashboard only. The Fly.io page says that the example config sets `TRAIL_TZ` to `UTC`. Tracker sizes come from the built files.
- "Was this helpful?" shows only where a vote can be sent. "Copy page" works on the Self-hosting page, which is now at `/docs/install` with no trailing slash.
- Shared demo links have a title and a preview. The items of the changelog feed link to headings that exist, so feed readers may show them as new once.
- `VITE_MOCK=1` development no longer opens with "Couldn't reach the Trail server" when a cancelled request shared a file with the next one. CONTRIBUTING says how to record the mock data.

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
