---
title: Privacy modes and consent
description: Choose between private until consent, always private and full tracking, and wire up a consent banner.
---

# Privacy modes and consent

Trail has three modes. You pick one with an attribute on the script tag.

| | Private until consent | Private | Full |
|---|---|---|---|
| Set with | no `data-mode` (the default) | `data-mode="private"`, or load `t.p.js` | `data-mode="full"` |
| Browser storage | none until consent, then as full | none, ever | `_t_id` cookie and localStorage, from the first page |
| Visitor counted by | the server, with a daily key | the server, with a daily key | a random id in the browser |
| Journeys | from the visit in which consent is given | within one day | across days and devices |
| `identify` | upgrades to full | does nothing | works |
| Named clicks | after consent | no | yes |

## How a private visitor is counted

When the browser stores nothing, the server works out who is who. For each event it computes

```
"p_" + HMAC-SHA256(daily key, site | IP | user agent), first 22 hex characters
```

and groups that visitor's pages into sessions in memory: a session ends after 30 minutes idle or 24 hours, and a pageview that arrives from a new `utm_source` or a new outside site starts a new one, as in full mode. The daily key is 32 random bytes held only in memory and replaced at midnight in `TRAIL_TZ`. The IP and the key are never written to disk. Yesterday's key is kept until the next midnight so that a visit running past midnight stays one visitor.

For an IPv6 visitor the IP in that formula is the /64 network, not the full address, since devices rotate through addresses in it. Upgrading to a version with this rule gives IPv6 visitors a new private id once; IPv4 visitors are not affected.

As a result the same person on a different day is a different visitor, and a server restart starts every private visitor afresh. That is the price of storing nothing.

## The _t_id cookie

In full mode the tracker writes `_t_id` itself, in the browser, and mirrors it to localStorage. The server does not set it: Trail answers `/_t/e` with no `Set-Cookie` header, whatever the install.

Safari limits what a script can store. Its tracking prevention deletes script-written cookies and localStorage for a site that was not visited in 7 days. On a same-site install, where a server cookie would have lasted a year, a Safari visitor who comes back after more than a week now gets a new id and counts as a new visitor. Chrome and Firefox keep the id for the cookie's year. The [private modes](#how-a-private-visitor-is-counted) do not depend on storage and are not affected.

## IP addresses

Trail never stores an IP address, in any mode. The client IP is used in memory for a few things, then dropped:

- the location lookup (see [Geo database](/operations/geo));
- the per-IP rate limit, which keys its buckets by a hash under a random per-process key (IPv6 by /64);
- the private-mode visitor key above;
- recognising AI agents: checking the IP against the operators' published lists, and the relay below.

When your [server hook](/add/ai-crawlers) sees a verified signed page request from an AI agent, Trail remembers `SHA-256(site | IP | user agent)` and the agent's id, in memory only, for 30 minutes, so the beacons that follow from the same browser are marked as that agent. It holds at most 10,000 entries, drops the oldest first, and starts empty after a restart. The IP itself is not kept.

## Consent

In the default mode, call `consent` from your banner:

```js
acceptButton.onclick = () => trail.consent(true);
declineButton.onclick = () => trail.consent(false);
```

- **`consent(true)`** upgrades the visitor to full mode and remembers it (`localStorage._t_c = "1"`), so later pages start in full mode. The journey starts with the visit in which they said yes: the pages of that visit, with its landing page and source, are moved to the new id, so the person is counted once and a signup after consent keeps its campaign. A visit is everything up to the yes without a gap of 30 minutes. It can hold several sessions, because a return from an outside login provider or a hosted checkout, or a second campaign link, starts a new one: the sessions before the yes, up to four, move too and stay separate sessions. A visitor who lands from a campaign, signs in with an outside provider and is identified on the return page is therefore one visitor, and their purchase is credited to the campaign. Visits from before that one are not joined. If several people share that visit, [their pages move too](#shared-addresses). Other open tabs switch to full mode with their next event.
  The server knows the visit by the private pageview of the page on which the yes is given, so the yes has to come after that pageview. The [npm package](/add/npm) sees to it: a `consent(true)` or `identify()` called when your app starts is made once the tracker has loaded and sent the pageview. A hand-written [queue](/add/script-tag#calls-before-the-script-loads) does not: a `consent(true)` or `identify()` waiting in it when the tracker loads comes before the pageview. On a later page of the visit, that page is then recorded in full mode from its first pageview, and the earlier pages stay with the private visitor, who is counted beside the new one. Make the call from the tag's `load` event instead.
- **`consent(false)`** stops all sending on this page, on later ones and in other open tabs, including a page the browser brings back with the Back button. It deletes `_t_id` (cookie and localStorage), `_t_s`, `_t_u` and any queued events, and keeps only `localStorage._t_c = "0"` so the choice survives the next page load. Another tab sees the choice when it next has something to send; it sends nothing and writes nothing after that.
- Calling `consent(true)` after a denial clears it and resumes on that page. Another open tab that had something to send while the answer was no has stopped: it stays silent until its next page load, and records again from then.

Two limits remain when a visitor is upgraded in the default mode:

- The server's answer to the page's pageview tells the browser which visit to join. A visitor who says yes, or is identified, and leaves the page before that answer has arrived, as on a page that redirects the moment it loads, counts as two visitors for that visit.
- The session that begins at the yes does not know the campaign of the visit, because the browser kept nothing before it. When the yes is given on a later page than the campaign's landing page and the visitor then returns to the landing address with its `utm_source`, by the Back button or the same link, that pageview starts a new session: the campaign shows two sessions for the one visit. The visitor is still counted once.

With `data-mode="private"` and with `t.p.js`, `consent(true)` never upgrades, and `consent(false)` stops sending for the current page only. Nothing is stored in these modes, not even the refusal, so the next page counts the visitor again. If your site shows a banner in a private mode, remember the answer yourself and repeat it on every page before the tracker loads:

```html
<script>
  window.trailq = window.trailq || [];
  if (visitorSaidNo) window.trailq.push(['consent', false]); // your own cookie or setting
</script>
<script defer src="/_t/t.js" data-site="mysite" data-mode="private"></script>
```

Or leave the script tag out for that visitor.

::: info
Whether you need a banner at all depends on your site and where your visitors are, not only on Trail. In the default mode the tracker itself writes nothing to the browser before consent.
:::

### People behind one address {#shared-addresses}

A private visitor is an address and a browser version, so people in one office or home who use the same browser version count as one private visitor and share a visit. In the default mode, when one of them accepts or is identified, the pages of the shared visit up to that moment move to that person, including pages the others opened and the earlier sessions of that visit. They stay in that person's journey, and the time spent on a page that was still open goes with it. What the others open afterwards does not. Trail keeps in memory which visits were joined, so after a server restart it joins no visit that began before the restart: a visitor who says yes on a page opened before it counts as a second visitor for that visit, and the sessions a visit had before the restart are not moved. Trail cannot tell the people apart: the browser stores nothing before consent. If journeys of identified users must never hold another person's page, use `data-mode="full"` where you have consent for it, or `data-mode="private"`, which has no journeys of named users.

## Addresses of other pages

A page's referrer and the link behind an outbound click can carry secrets: a reset token, an OAuth code, an email address. Trail stores them without the query string and the `#fragment`, as `https://host/path`, in every mode. The page's own address is stored as its path, plus the `utm_` tags that campaign reports need. This applies to events received after the upgrade; rows stored by v0.2.0 and older keep what they had.

## Which file to load

`t.js` holds all three modes. If you know you will never ask for consent and never want journeys across days, `t.p.js` is smaller and contains no storage code at all. See [Tracker cost](/tracking/cost) for the sizes.

Do Not Track and Global Privacy Control are covered on [their own page](/tracking/dnt).

## Next

- [Do Not Track and GPC](/tracking/dnt).
- [Identify](/tracking/identify) known users.
- Pick your framework guide under [Add to a site](/add/script-tag).
