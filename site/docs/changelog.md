---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

- Editing a goal or a funnel works again; it always answered "unknown site".
- Filtering by a goal works in the dashboard, share links, the API and MCP. The filter now takes the goal's name, which is what the dashboard sends; it only took the id, so everything read 0. Ids still work. When the goal of a filter was renamed or deleted, the dashboard says so above the zeros.
- **Log out**, at the bottom of the sidebar and in the command palette, ends the session on this browser (`POST /api/logout`).
- The reports on the screen refresh by themselves, not only the Overview totals. When the totals have moved, the lists and the chart follow every 5 minutes, less often when they take the server long, and at once when you come back to the tab. In between, the line under the header gives their age: "Updated 7s ago · reports from 3 min ago". When nothing new happened, only the totals are asked for.
- A report that failed is tried again by itself until the server answers. Before, it stayed broken until you pressed Try again.
- A report that failed to load says so everywhere. Recent journeys, What changed, the chart, the row report, a goal's paths and the Events tiles used to show zeros, "Nobody in this range" or a loading state without end.
- Activity > Paths works after you switch websites with a goal picked.
- **Load more** on Activity > Visitors and Sessions reaches the end of the list; it stopped at 1,000 rows. Each press loads as many rows again as are on the page, 1,000 at most. A list of more than 1,000 rows stays as you loaded it, and says so when it changed in the meantime.
- The search box on Activity > Visitors and Sessions looks through everybody in the range, not only the rows on the page. On share links it still searches the loaded rows, and now says so. `GET /api/visitors` and `/api/sessions` take the same text as `search`.
- A share link that does not exist says so, and one that cannot reach the server says that and tries again. Both showed a white page.
- A tab left open across a Trail upgrade reloads itself once when it needs a file of the old version, instead of going white. A missing file under `/assets/` is now a `404`, not the dashboard page.
- One broken report no longer takes the whole page with it, and an answer that did not come from Trail (a sign-in page, a captive portal) counts as an error.
- Revenue in a currency without two decimals is right: yen, won, rupiah and others were shown 100 times too high, and dinars 10 times too low. Stored purchases were always correct. In the API, every `...Minor` field is hundredths of the main unit in every currency, so ¥500 is `50000`.
- The tiles on Acquisition count each person once. **Referred visitors** left out everybody who also came directly, and the AI and campaign tiles counted people twice who came through two of them. When a report fails, its tile shows a dash instead of 0% or "none yet", and the tables no longer say that a site with goals has none.
- **Visitors** in the Pages, Routes, Hosts, Location and Devices lists are the people who viewed a page there, as in the totals and in each row's own report. The lists also counted people who only sent an event, so a page could show more visitors than views.
- A goal that nobody has reached yet says of how many visitors, not "Of visitors 0", and the first improvement of a new goal is no longer hidden as "too little data". The goal reports of the API carry `baseVisitors`.
- The Overview chart no longer shows a bounce rate, goal rate or session length for an hour or day without visits; it was drawn as 0%. A change against fewer than 5 visits says "too little data", as the tiles do. Points of these metrics in `/api/series` carry `n`, the visits or people behind the value.
- Revenue: the chart's spoken text counts every purchase of a day, not only those among the latest 100, and the table says "Latest 100 of 130 purchases" when there are more.
- AI visibility lists the provider and the landing page of everybody in **Converted**, also when their visit from the assistant was before the range. The funnel showed a number that no row explained.
- Acquisition by **Referrer URL** no longer shows $0 revenue and "too few visitors" for every row. Trail credits goals and revenue to a source, not to a URL, so the two columns are gone from that view.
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
- The dashboard has its environment picker back: in the line under the header, **Production** opens Preview, Development and All environments. The docs described it, but only `?env=all` in the address worked, so visits from `localhost` could not be found.
- A link with a word like `constructor` in its address opens the dashboard; it showed a blank page.
- Times such as "3 h ago" read the same on every screen and count from the server's clock, so a device whose clock is wrong no longer calls old visits "just now". "Yesterday" means the calendar day before, in the time zone of the reports; it was used for anything up to 48 hours old.
- The strip of visits in a journey starts on the right day around a clock change.
- A source, channel, campaign or other row whose visitors all first came from somewhere else has no goal rate ("n/a") instead of 0%. In the API and MCP `convRate` is missing or `null` there.
- Net revenue on the Revenue screen is compared by the same rule as on the Overview: with fewer than 5 earlier purchases it says "too little data", not "+12,900%". An amount of 0 made of sales and refunds is no longer called "no purchases", and a change from nothing reads "new" instead of "+new".
- Revenue by campaign names its row of buyers without one: "No campaign (untagged)".
- The command palette finds countries by name, goals, and visitors by any part of their ID, as its texts say. It lists every screen, website and range before you type; it stopped after six. Filter chips, saved views and share links write "Country is India", not "IN".
- Dates outside this year name their year, in the date button, saved views, share links and charts: "Dec 24, 2025 – Dec 23, 2026". A range over several years read like a few months, and one of a year like a single day.
- On phones the title of a screen is whole, also with a custom range. The date button is shorter there ("Nov 1–30") and has no icon.
- Charts compare each hour with the same hour by the clock on days when the clocks change; every hour after the change was one off.
- A day with more refunds than sales has a bar below the zero line on the revenue charts. It was a stray dash under the chart, and the small line in the Net revenue tile ran out of the tile.
- The Overview chart shows every note of a day, draws notes and the goal line for Net revenue too, writes the goal by its name ("Visited docs: 3", not "3 visited docss"), and labels small rates with decimals instead of 0%, 1%, 1%, 2%. The dashed line ends with the chart when the earlier month is longer.
- The Agents chart for Today stops at the current hour; it read out the rest of the day as zeros.
- What changed says what each number is against ("vs prev. 30 days"), separates thousands, and keeps **How it is worked out** on tablets.
- **When people visit** names the days that it covers. It said "Last 4 weeks" also for a range in the past.
- The goal-rate column of the Overview explains its base as Acquisition does: visitors whose first visit came from the row, not all visitors in it.
- The journey explains its times as they are measured (how long a page was visible) and no longer says that it covers 180 days: it holds every visit.
- A new, changed or deleted goal shows at once on every screen, also in the panels and the chart of the Overview, not after a reload. Deleting a goal, a funnel or a token that is already gone counts as done, and a second click on Delete does nothing.
- A funnel step that you point at another page or event no longer keeps the name of the old one.
- Export CSV on Activity > Visitors and Sessions has the order of the table.
- Activity > Events no longer says that "150% of 8 visitors" sent an event, when some senders had no page view.
- While a new range or filter loads, the numbers of the last one are faded, so they do not pass for the new ones.
- Live says "as of 10:05, not updating" when the server stops answering, and asks again by itself; it said "updated just now" for as long as nobody reloaded.
- When your session ends, the sign-in covers the page and a half-written goal or funnel is still there afterwards.
- A website that was deleted in another tab is reported as gone, not as "Refresh failed ... events are still being recorded".
- Switching website from the command palette or a saved view leaves the open goal instead of saying "This goal no longer exists". A saved view opened from Settings shows on the Overview. A search typed in a table is cleared when you switch website or report tab.
- The form for a custom comparison opens on the comparison you see, counts the days as the server does, and is off when the range already holds all the data of the site. After it, and after the custom range, the keyboard is back on the button.
- AI visibility with a single day selected says that its numbers compare seven days with the seven before, in the header too, also for a day picked as a custom range.
- AI visibility says beside the filters what they do not change: crawler requests and agent sessions are counted whole. The list of agent sessions says that it holds the latest 50.
- Create token works for domains of any length and more than twice a minute. The token name has the seconds, and a long domain is cut.
- You can enter an international domain such as `münchen.de`; it is saved in the form that browsers send (`xn--mnchen-3ya.de`). The first-run walkthrough takes an IP address or `localhost`, as Settings does.
- On Acquisition > Campaigns a row without a campaign name opens the report of its first tag; a click did nothing. Rows with a name open the report of the whole campaign, and the text above the table says so.
- A share link opens on the screen it was made on, with its chart metric and panel tabs; it always opened on a default Overview. Whoever has it can change those.
- AI visibility works on share links, those you made before included. Its Funnel and Agents tabs could not load there. Agents have stand-in names, as visitors do.
- Revoking a share link asks first, as revoking a token does. The Share dialog says that a link can be passed on, and shows every choice on phones.
- On share links the Events screen and the journeys know the goals of the site.
- Single-key shortcuts can be turned off in Settings > Config and appearance, for people who dictate or press keys by accident. `⌘K` keeps working.
- Live: the tile and the list count the same events, the globe no longer runs behind the caption, and an empty list does not ask you to select one.
- On phones: long names no longer push the numbers of a table, the close button of a sheet or a goal card off the screen, many goals on Paths scroll in their row, and the open section of Settings is in view.
- The copy button no longer covers the end of a command, the header no longer covers the control that has the keyboard, and the red button of a dialog is readable in the light theme.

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
