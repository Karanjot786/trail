---
title: Activity
description: Find a person, a visit or an event, and follow a visitor page by page.
---

# Activity

Four tabs, each a paged table:

| Tab | One row per |
|---|---|
| **Visitors** | person seen in the range: location, first source, visits, first and last seen |
| **Sessions** | visit in the range |
| **Events** | event name. A row opens a sheet for that event |
| **Paths** | way people reached a goal, ranked |

The search box on **Visitors** and **Sessions** looks through every row in the range, not only the loaded ones, for text the row shows: the visitor's name, city, country code and source, plus device, browser and system for visitors or the entry and exit page for sessions. A share link searches only the rows it has loaded.

## Journeys

Click a visitor to open their journey.

![A visitor journey: visits grouped by day, each a row of steps from the referrer through each page to a Signup event and the identify moment.](../../src/assets/journey.png)

Each visit is one row, grouped by day, read left to right:

- **Source**: the referrer or campaign that started the visit.
- **Pages**, in order, each with time on page and how far down the visitor scrolled.
- **Events**: custom events, named clicks, outbound links and form submits. An event sent without a name, such as `trail.track('')`, is stored but is not listed or counted as an event on any screen: give every event a name. Outbound clicks are one built-in row called **Outbound link**. Do not give an event of your own that exact name: it gets its own row with its own count and properties, but opening that row, or filtering by it, shows the outbound clicks, and the Overview's Events panel adds the two together.
- **identified**: the moment `trail.identify()` linked this anonymous visitor to your user id.
- **left**: the end of the visit.

Use `[` and `]` to move between visits.

## How visits join up

- In **full mode** the tracker keeps a random id in a first-party cookie and localStorage, so visits from the same browser join one journey across days.
- Call `trail.identify(userId)` when someone signs in. Their earlier anonymous visits on that device join the same person, and visits from any other device where they sign in join too.
- Calling `identify` with a different user on the same device starts a fresh anonymous id first, so two people sharing a laptop are never merged.
- In **private mode** nothing is stored in the browser. The server groups a visitor's pageviews within one day, so a journey covers a single day at most.

See [Privacy modes](/tracking/privacy) for how to choose.

## Next

- Join visits to your users with [identify](/tracking/identify).
- Count conversions with [goals](/dashboard/conversions).
