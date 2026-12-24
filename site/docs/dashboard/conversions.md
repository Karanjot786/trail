---
title: Conversions
description: Goals count a page or an event. Funnels follow people through ordered steps.
---

# Conversions

**Conversions** has two tabs: **Goals** and **Funnels**. Both follow the dashboard's filters, comparison and environment, so filtering by a referrer shows how well that source converts. They are worked out when you look, over the events already stored, so a new one shows history straight away.

## Goals

A goal marks something you want visitors to do. Each shows conversions, the visitors who converted and the conversion rate, against the comparison period. Open a goal for its detail, including its sources. The Overview also has a Goals panel.

Click **Add goal** and choose a type:

| Type | Match | Counts |
|---|---|---|
| Page | A path such as `/pricing`. End it with `*` to match a prefix: `/docs/*` | Pageviews of that path |
| Event | An event name such as `Signup` | Custom events or named clicks with that name |

Names are 1 to 60 characters and unique per site. Matches are 1 to 200 characters and exact, apart from the trailing `*`. Prefix matches are case-sensitive. A site can have up to 50 goals.

- **Conversions**: how many times the goal was hit in the range, by anyone.
- **Visitors** (converters): distinct people who hit it and are visitors of the range, that is, who viewed a page in it. Someone who converts in a tab they opened before the range began adds a conversion and no converter, because the range does not count them as a visitor either.
- **Rate**: converters divided by all visitors in the range, between 0 and 1.

The goals list, a goal's own page and its chart, the Overview and its Goals panel, and the goal rates in Acquisition all count this way.

A goal's page credits each converter to the source and landing page of their first visit, and says which visit converted. For a converter counted without a cookie (private mode, and the default mode before consent) that is the first visit of the same day, and the visit number counts that day's visits. Such visitors are also counted once per day, so over several days the rate divides by more visitors than there were people. The goal's page says how many converters this applies to. See [what private counting cannot do](/tracking/privacy#limits).

## Funnels

A funnel has 2 to 8 ordered steps, each a page (with `*` for a prefix) or an event. It shows how many people reach each step and where most drop off. Open a drop-off to see the people who reached a step and not the next one.

Steps are joined by person, within the funnel's window (1, 7 or 30 days) from step 1. A visitor counted without a cookie is known for one day, so the steps they took on different days are not joined, whatever the window: they show as someone who left after the earlier step, and as a new person at the later one. The funnel says how many of the people who started this applies to.

## From the API

`GET /api/v1/goals/report` returns the goal numbers, and a write token can create and delete goals. See [Read API](/api/read-api).

## Next

- Send the events goals match: [custom events](/tracking/custom-events) and [named clicks](/tracking/named-clicks).
