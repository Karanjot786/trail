---
title: Changelog
description: What changed in each Trail release, newest first.
---

# Changelog

Subscribe with the [RSS feed](/changelog.xml).

## Unreleased {#unreleased}

The tracker changes below reach browsers within an hour of the server upgrade, when the cached `t.js` expires. Expect these shifts in your numbers: fewer pageviews on pages with a live search box or filter, more pageviews on sites where visitors use the Back button, fewer visitors on sites that ask for consent, and more sessions in the default and private modes, mostly on sites that send visitors to a hosted checkout or login page and back.

- **A visitor's "no" now reaches every open page.** After `consent(false)`, another open tab, or a page the browser restores with the Back button, went on sending events and wrote the ids back to storage; in the default mode `identify()` in a second tab even turned the refusal into a yes. Each page now checks the stored choice before it sends or stores anything, and a load after a refusal removes ids that were left behind. A tab stopped this way stays stopped if the visitor then says yes in another tab; it records again from its next page load.
- A visitor who accepts the consent banner, or is identified, is counted once. Before, the same person became a second visitor with a second session, a false bounce and no source, so a signup after consent was credited to Direct. The pages of the visit in which they said yes, with its landing page and campaign, now move to the new id. That includes the pages from before a sign-in at an outside login provider or a hosted checkout: the return page starts a new session, and the sessions of the same visit before it, up to four, move with it, so a visitor who lands from a campaign, signs in with such a provider and is identified on the return page is one visitor and their purchase is credited to the campaign. Earlier visits, which ended 30 minutes or more before, are not joined, and neither is a visit that was open while the server restarted. With the npm package this also holds for `identify()` or `consent(true)` called when the app starts, as on the page after a sign-in: from its next release the package makes these calls once the tracker has loaded and sent the page's pageview, so update `trail-analytics` as well as the server. Not fixed: the same calls waiting in a hand-written queue (`window.trailq`) when the tracker loads on a later page of the visit. There the earlier pages stay with the private visitor; make the call from the tag's `load` event instead. People behind one address with the same browser version share a private visit, so [pages the others opened in it](/tracking/privacy#shared-addresses) move too. [Privacy modes](/tracking/privacy#consent) describes it.
- `consent(false)` with `data-mode="private"` or `t.p.js` lasts for the current page only, because these modes store nothing. The privacy page said it was remembered. If your private-mode site shows a banner, repeat the refusal on each page; [the page](/tracking/privacy#consent) shows how.
- The queue stub from the docs works. A page that pasted it and made one call before the tracker loaded recorded nothing at all, and a queued `consent(false)` was lost. Pages that already have the old stub need no change. The docs now print a stub that pushes an array.
- `identify()` without an id does nothing: `undefined`, `null`, `''`, `false`, the number `0` and `NaN`. Before, `trail.identify(user?.id)` on a page where the user had not loaded yet merged every such visitor into one person called "undefined", `trail.identify(loggedIn && user.id)` made every signed-out visitor one person called "false", and in the default mode both switched them to stored ids. The server also refuses the user ids `undefined`, `null`, `NaN`, `[object Object]`, `false` and `true`. People merged this way in the past are not separated. A user whose id really is the number `0` must be passed as the string `'0'`.
- With two tabs open, a tab that missed a sign-out and a new sign-in no longer records the new user's pages and purchases under the old user.
- Calls queued before the tracker loads (the npm package queues `identify` and `track` at app start) land in the same session as the pageview, also for a visitor who arrives from a campaign or another site.
- **Time on a page that stays open for more than 30 minutes is kept.** It was reported as about 10 seconds, or as 0 and a bounce in the default mode, and the late report showed up as a visit of its own in journeys. Time on page now always goes to the session of its pageview, also after midnight and however often the visitor switches tabs. A tab left in the background for more than 30 minutes and looked at again later adds the time it was looked at, not the hours it sat hidden, so such a visit does not last for hours. In the default and private modes the same holds for a `trail.track()` call made in the first 30 minutes of a page and sent later, which used to become a visit of its own with no source.
- In the default and private modes, a pageview from a new `utm_source` or a new outside site starts a new session, as it always did in full mode. A second campaign click within 30 minutes used to stay in the first session, so that campaign showed no visit. The same rule applies to a visitor who comes back from another site in the middle of a visit, such as a hosted checkout or a login provider: the return page starts a new session whose source is that host, so the host appears in Sources and the purchase appears in that session in the Sessions list. Revenue by source does not change: a purchase is still credited to the visitor's first source, also when the visitor is identified or accepts consent on the return page.
- **A `history.replaceState` that changes only the query string is no longer a pageview.** A search box that keeps `?q=` in the URL recorded one pageview per keystroke, and a site that strips `utm_` tags after landing recorded two pageviews and no bounce. `pushState`, a new path and Back still count. Add `data-query` to the tag, or pass `query: true` to the npm package, to count them as before. The package also takes `hash: true`, the `data-hash` attribute for hash routers.
- A page the browser restores from its back/forward cache counts as a pageview, as it did when the browser loaded the page again. Chrome and Firefox visitors who pressed Back were missing from the page counts.
- In Chrome, a pageview is no longer stored twice when the visitor leaves before the server has answered it (a reload, a redirect by script, a popup). One case is left in full mode: an event that already failed once, and whose second send is cut off by a navigation, can still be stored twice.
- A batch of events refused with `503` or `429` is sent again when it was sent because the tab was hidden. After any other failure it is not sent again, as before: the server may already have stored it, and a second copy would count a purchase twice. A batch sent while the visitor leaves the page still cannot be sent again.
- One `trail.track()` call with a value that cannot be written as JSON, such as a `BigInt`, loses that event only. It used to lose every later event on the page and make later `track()` and `pushState` calls throw.
- On a site that enforces Trusted Types, turning on an extra (`data-vitals`, `data-forms` and so on) no longer loses every pageview. The extras themselves still need the site's `default` policy to allow `t.x.js`.
- For visitors with Do Not Track or Global Privacy Control, and on `localhost` without `data-dev`, `window.trail` exists and does nothing, so `trail.track(...)` or `trail.consent(...)` in your own handlers no longer throws for them.
- A named click on a `<label>` that holds a checkbox or radio button counts once, not twice.
- **Referrers and outbound link URLs are stored without their query string and `#fragment`.** They could hold reset tokens, OAuth codes and email addresses: the address of the previous page arrived whole on every single-page navigation, and outbound links such as payment or unsubscribe URLs were readable through share links. `utm_` tags are read from the page's own address and work as before. A referrer with a bare `%` in its address, such as `/50%-off`, is no longer counted as Direct. Rows stored earlier are not changed.
- The SvelteKit server hook in the docs served a broken `t.js`, so sites that used it recorded nothing. Copy the [new hook](/add/sveltekit).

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
