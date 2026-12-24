---
title: Revenue
description: Revenue reported by your site through Purchase events, credited to a visit's first source.
---

# Revenue

Trail shows **Revenue** in the sidebar only for a site that has sent at least one `Purchase` event, so nobody sees an empty money screen. Send one from your site:

```js
trail.track('Purchase', { amount: 19, currency: 'USD' })
```

`amount` is a number in the currency's main unit (19 or 19.99), and `currency` is optional and defaults to `USD`. A `Purchase` sent with no properties at all has no amount and is not counted as a purchase; it still shows under Events. An amount that is not a number counts as 0, and one purchase counts for at most 100,000,000,000 in either direction.

For a refund, send a `Purchase` with a negative amount: `trail.track('Purchase', { amount: -19, currency: 'USD' })`. Send the same currency as the purchase: a refund in another currency is left out. It lowers net revenue, and it is not counted as a purchase or a buyer and does not change the average order, which is the average of the purchases before refunds. The list on the Revenue screen shows refunds between the purchases. Events and goals work with event names, so there a refund is one more `Purchase` event.

The numbers are labelled "reported by your site": Trail adds up what your page sends, and does not talk to a payment provider.

## One currency per site {#currency}

A site's money is shown in one currency: the one most of its purchases use, counted over the site's whole history without refunds. Every screen uses that currency (Overview, the chart, Acquisition, Sessions, goals and Revenue) for every range, every filter and the comparison period, so two amounts can always be compared.

Purchases in any other currency are never added in and never converted. The Revenue screen says how many it left out for the range you are looking at. The API and MCP name the currency next to the amount (`currency`) and count the purchases left out (`otherCurrencyPurchases`).

- If you sell in several currencies, convert the amount on your page and send one currency.
- If you change the currency you send, the site keeps the old one until most of its purchases use the new one. From then on the old purchases are the ones left out. The server works the currency out at most once a minute for each site, so the change shows on every screen up to a minute after the purchase that tips the balance. A site's first purchase sets the currency at once.
- Up to v0.2.0 each report chose the most common currency of its own range and filters, so two ranges, or a range and its comparison period, could show different currencies under one sign.

Each purchase is credited to the visitor's first source, so Revenue, [Acquisition](/dashboard/acquisition) and goals agree row for row. A purchase by someone who never viewed a page, such as one sent from your server under an id that the browser never used, has no first source and is credited to Direct on each of them.

For a buyer counted without a cookie (private mode, and the default mode before consent) the first source is the first one of the same day: Trail knows such a visitor for one day only. A buyer who first came from a search and returned on a later day to buy is credited to that later day's source, often Direct. The screen says how many of the range's purchases this applies to. See [what private counting cannot do](/tracking/privacy#limits). The chart is daily bars, and a day with no purchases reads "No purchases".

To hide it from a [shared link](/dashboard/navigating#share-a-read-only-link), turn on **Hide revenue** when you create the link.
