---
title: Delivery health
description: See how many events reached the server and how many needed a retry, and what a rising retry share means.
---

# Delivery health

Delivery health is on the [API](/api/read-api) (`GET /api/v1/delivery`). For a range it reports:

- **Events**: non-bot events that reached the server.
- **On a retry**: the share of them that arrived on a second or later attempt.

The tracker sends each pageview at once. Other events are queued and sent together when the page is hidden. If a send fails (a network error, a server error, a `408` or a `429`), the tracker tries again for as long as the page is open, first after 1 second and then after growing pauses of up to about 8 minutes, and marks the event with its retry count, which the server stores. Other errors, such as a `403` for an origin that is not allowed, are not retried.

In full mode, events that failed wait in the visitor's browser, and the page's next try or the next page of your site sends them. A browser does not tell a page that is going away whether its last batch arrived. So when that batch holds more than the time on one page, such as a purchase or a form submit, or when the page's previous send failed, the page sends the batch and also leaves a copy in the browser. The next page of your site sends the copy, and Trail counts the events once. This is why you can see a second request with the same purchase in the network panel.

These cases stay lost:

- In the private modes nothing is stored in the browser, so what has not arrived when the visitor leaves the page is gone.
- In full mode, a purchase that could not be delivered while the visitor left waits for their next page on your site. It is lost when they do not come back within 7 days.
- The time on a page is lost when nothing else happened on the page, its previous send arrived, and the server stops before the visitor leaves.

An event that is sent again counts once, also when the first copy was stored and only the answer got lost. Each event carries a random id, the same in all its copies, and Trail remembers the ids of the last 10 minutes or more. For an older copy, and for one from before a restart of Trail, it compares the visit, type, name, page, properties and time, within 60 seconds. So when a visitor does exactly the same thing twice within 60 seconds, Trail restarts, and the second one had to be sent again, the two can count as one.

A small retry share is normal: it is mostly phones on weak connections. A share that climbs suddenly points at a problem between visitors and your server, such as a proxy or rewrite that fails some of the time, or a [rate limit](/operations/configuration#rate-limit) set too low.

The API returns the same numbers at `GET /api/v1/delivery` as `{events, retried, retriedRate}`.

## Next

- Fix a failing proxy: [Rewrites](/install/rewrites).
- Tune the [rate limit](/operations/configuration#rate-limit).
