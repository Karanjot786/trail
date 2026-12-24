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
| Journeys | within one day until consent, then as full | within one day | across days and devices |
| `identify` | upgrades to full | does nothing | works |
| Named clicks | after consent | no | yes |

## How a private visitor is counted

When the browser stores nothing, the server works out who is who. For each event it computes

```
"p_" + HMAC-SHA256(daily key, site | IP | user agent), first 22 hex characters
```

and groups that visitor's pages into sessions in memory (30 minutes idle, 24 hours at most). The daily key is 32 random bytes held only in memory and replaced at midnight in `TRAIL_TZ`. The IP and the key are never written to disk. Yesterday's key is kept until the next midnight so that a visit running past midnight stays one visitor.

For an IPv6 visitor the IP in that formula is the /64 network, not the full address, since devices rotate through addresses in it. Upgrading to a version with this rule gives IPv6 visitors a new private id once; IPv4 visitors are not affected.

As a result the same person on a different day is a different visitor, and after a server restart the next page load of a private visitor gets a new id. That is the price of storing nothing.

This is also how the default mode counts before consent: a visitor's pages and visits of one day are joined, as in the private mode, and nothing links them to another day.

### The visit token

The answer to an event of a private visitor carries a token, in the header `X-Trail-K`, that names the visitor's id of the day and the session. It is encrypted with a key that only the server has (kept in its database), so neither the page nor the site can read the id in it. The tracker keeps it in the page's memory, never in a cookie or in localStorage, and sends it back with the next event from that page, so a single-page app stays one visit when the address changes or the server restarts. It is gone when the page is closed or loaded again, works for its own site only, and is refused after 24 hours. What happens at midnight is described [below](#limits).

## What private counting cannot do {#limits}

Counting without a cookie is a choice: Trail stores nothing in the browser, and on the server no address and no id that outlives the day. The numbers for private visitors (private mode, and the default mode until the visitor accepts) mean less than the same numbers for visitors with a cookie, and the dashboard cannot repair that. This is what changes.

**Visitors are counted per day.** The id is made from a key that is replaced at midnight, so the same person is a different visitor on each day they come.

- For one day, Visitors is the number of people, apart from the other limits on this list.
- For a range of several days, Visitors adds up the daily visitors. Someone who came on three of the last seven days counts three times. On a site where most people come once, the number is close to the number of people; on a site with regular readers it is close to the sum of the daily numbers.
- Rates that divide by visitors (the goal rate, a source's conversion rate) are lower by the same factor.
- The Overview says how many of the visitors were counted without a cookie. `stats` and the MCP tool `get_stats` carry the count as `privateVisitors`.

**Revenue, goals and funnels cannot link to an earlier day.** Trail credits a purchase or a goal to the buyer's first visit. For a private visitor the first visit Trail can know is the first one of the same day.

- A buyer who found you through a search on Monday and typed your address on Thursday to buy is credited to Direct, and Thursday's purchase looks like a first-visit purchase.
- "Which visit converted" counts the visits of that day only.
- A funnel joins steps by person, so steps a private visitor took on different days are not joined, whatever the funnel's window. Steps on the same day are joined as usual.
- The Revenue screen, a goal's page and a funnel say how many purchases, converters and starters this applies to (`privatePurchases`, `privateConverters`, `privateStarted` in the API and MCP).

**People who share an address and a browser are one visitor.** The id is made from the site, the IP address (for IPv6 the /64 network) and the browser's user agent. Two people in one office, school, household or mobile carrier network with the same browser version get the same id. Visitors is then too low, their pages appear as one journey, and their pages can fall into one long session.

**The id can change in the middle of a visit.** It is made again for every page load, from what the server sees at that moment, and the key behind it lives only in memory.

- *The address or the browser changes.* A phone that moves from Wi-Fi to mobile data, a VPN or privacy relay that switches its exit address, a network that answers once over IPv4 and once over IPv6, or a browser that updates itself: the next page load gets a new id. On a site with ordinary page loads the person becomes a new visitor with a new session that has no outside source, so a purchase after the change is credited to Direct. A single-page app is better off: while the page stays open it hands the server a sealed token for its visit, so the visit stays one, until midnight.
- *Midnight.* A visit that runs past midnight in `TRAIL_TZ` keeps its id while it stays active. After a pause of 30 minutes or more it does not: the first event of the new day has a new id. Someone who opens a form at 23:20 and submits it at 00:05 is, for the new day, a conversion with no visitor and no source. A token for the id of the day before is not accepted either, so a single-page visit whose address changed, or which sat through a restart, before midnight is split at midnight too. This is deliberate: accepting yesterday's token would keep one id alive across days in a tab that stays open.
- *The server restarts.* The key is never written to disk, so a restart (every update is one) starts all private visitors afresh. Whoever was in the middle of a visit on a site with ordinary page loads, and whoever comes back later the same day, is counted again: Visitors for that day is a little too high, those people get a second session with no outside source, Live can show them twice for a few minutes, and a purchase after the restart is credited to Direct. What changed can report that day, or Direct, as growth. The size is the number of people active around the restart plus those who return that day, so a restart in a quiet hour costs least.

A report for one day counts a converter only if that person viewed a page on that day (see [Conversions](/dashboard/conversions#goals)). So any visit that crosses midnight, private or not, can leave the new day with a conversion and no converter; a range that holds both days counts it once.

Apart from that last point, visitors with a cookie are not affected by any of this: full mode, the default mode after `trail.consent(true)`, and anyone you [identify](/tracking/identify). If you need people counted across days, or revenue credited to the source that first brought the buyer, use one of those.

## The _t_id cookie

In full mode the tracker writes `_t_id` itself, in the browser, and mirrors it to localStorage. The server does not set it: Trail answers `/_t/e` with no `Set-Cookie` header, whatever the install.

Safari limits what a script can store. Its tracking prevention deletes script-written cookies and localStorage for a site that was not visited in 7 days. On a same-site install, where a server cookie would have lasted a year, a Safari visitor who comes back after more than a week now gets a new id and counts as a new visitor. Chrome and Firefox keep the id for the cookie's year. The [private modes](#how-a-private-visitor-is-counted) do not depend on storage and are not affected.

The cookie is not marked `Secure`, because full mode also has to work on a plain HTTP site. On an HTTPS site the browser therefore also sends it with a plain HTTP request to the same host, such as the one before a redirect to HTTPS. A `Strict-Transport-Security` header on your site prevents that.

### Clean up after full mode {#leftovers}

The tracker does not remove what full mode stored when you switch a site to the default or the private mode, and a visitor who says yes later goes on under the old id. It does not remove it either when a visitor turns on [Do Not Track or GPC](/tracking/dnt): nothing is sent then, but the cookie stays for up to a year. To delete it, put this before the script tag, and in the default mode leave it there for a year:

```html
<script>
  try {
    if (localStorage._t_c !== '1') { // '1': said yes in the default mode, so the id is wanted
      document.cookie = '_t_id=; Max-Age=0; Path=/';
      ['_t_id', '_t_s', '_t_u', '_t_q'].forEach((k) => localStorage.removeItem(k));
    }
  } catch {}
</script>
```

Do not use it on a site that has `data-mode="full"` on some of its pages: it would delete the ids of those pages too.

### A site on several hostnames {#subdomains}

The cookie and localStorage belong to one hostname. If one site id covers `example.com` and `app.example.com`, a visitor in full mode has an id on each: they count as two visitors, and moving from one to the other starts a new session without an outside source. Someone you [identify](/tracking/identify) with the same id on both is one person. Private visitors are not affected, because the server works out who is who. Trail does not widen the cookie to the whole domain, since every subdomain would then receive it.

A page on one of the site's own hosts is never listed as a source for another one. Its own hosts are its domain, the subdomains, and the [allowed origins](/operations/configuration#allowed-origins) that name one host. A wildcard such as `*.vercel.app` also covers other people's sites, so a host that only a wildcard allows is still listed as a source.

## IP addresses

Trail never stores an IP address, in any mode. The client IP is used in memory for a few things, then dropped:

- the location lookup (see [Geo database](/operations/geo));
- the per-IP rate limit, which keys its buckets by a hash under a random per-process key (IPv6 by /64);
- the private-mode visitor key above;
- recognising AI agents: checking the IP against the operators' published lists, and the relay below.

When your [server hook](/add/ai-crawlers) sees a verified signed page request from an AI agent, Trail remembers `SHA-256(site | IP | user agent)` and the agent's id, in memory only, for 30 minutes, so the beacons that follow from the same browser are marked as that agent. It holds at most 10,000 entries. When it is full, the site with the most entries gives up its oldest. It starts empty after a restart. The IP itself is not kept. A page request signed with a key Trail does not know yet waits up to 2 minutes for the operator's new keys, in the same way: the hash, the signature headers and the page's path, no IP.

**The proxy in front of Trail has a log of its own.** nginx writes the address of every visitor to its access log unless you turn that off (`access_log off;` in the `server` block). Caddy keeps no access log by default, but while Trail is down, for example during an update, it logs each request it could not pass on, with the visitor's address and browser. The [Compose file](/install/docker#compose) removes both from that log. In a Caddyfile of your own, put this at the top:

::: code-group
```txt [/etc/caddy/Caddyfile]
{
	log default {
		format filter {
			request>remote_ip delete
			request>client_ip delete
			request>headers delete
		}
	}
}
```
:::

## Page addresses {#page-addresses}

Trail stores the path of each page, without its query string (only the `utm_` tags are read from it), in every mode. In a path, an email address is stored as `[email]`, a signed token (JWT) as `[token]`, and a `;jsessionid=` is left out. Trail cannot recognise other secrets: `/reset/4f7a…` is stored as it is and shows in Pages, in journeys and in share links. Put such values in the query string or after a plain `#`, or leave the script tag out of that page.

The browser and system are stored as names ("Chrome", "Android"), never the whole user agent. One that Trail cannot read counts as `Other`.

## Consent

In the default mode, call `consent` from your banner:

```js
acceptButton.onclick = () => trail.consent(true);
declineButton.onclick = () => trail.consent(false);
```

- **`consent(true)`** upgrades the visitor to full mode and remembers it (`localStorage._t_c = "1"`), so later pages start in full mode. The journey starts from this moment.
- **`consent(false)`** stops all sending on this page and on later ones. It deletes `_t_id` (cookie and localStorage), `_t_s`, `_t_u` and any queued events, and keeps only `localStorage._t_c = "0"` so the choice survives the next page load.
- Calling `consent(true)` after a denial clears it and resumes.

With `data-mode="private"`, `consent(true)` never upgrades; `consent(false)` still stops sending and is remembered as above. `t.p.js` contains no storage code at all, so there `consent(false)` stops sending for the current page only.

::: info
Whether you need a banner at all depends on your site and where your visitors are, not only on Trail. In the default mode the tracker itself writes nothing to the browser before consent.
:::

## Which file to load

`t.js` holds all three modes. If you know you will never ask for consent and never want journeys across days, `t.p.js` is smaller and contains no storage code at all. See [Tracker cost](/tracking/cost) for the sizes.

Do Not Track and Global Privacy Control are covered on [their own page](/tracking/dnt).

## Next

- [Do Not Track and GPC](/tracking/dnt).
- [Identify](/tracking/identify) known users.
- Pick your framework guide under [Add to a site](/add/script-tag).
