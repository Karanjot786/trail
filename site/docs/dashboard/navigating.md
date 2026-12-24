---
title: Compare, filter and share
description: Compare periods, filter every screen, jump with the command palette and share a read-only link.
---

# Compare, filter and share

## Compare

The **Compare** menu in the header offers three choices:

- **Previous period**: the range just before this one, of the same length.
- **Custom period**: pick the start date; the comparison covers the same number of days and must end by today.
- **No comparison**.

There is no comparison when more than a tenth of the earlier period is before the site's first event: against one or two days of data, everything seems to have grown.

One day is always compared with the day before. The button shows what it compares with, and hovering it shows the dates.

A range that includes today is still running, so its last day is only part of a day. Trail compares it with the same part of the comparison period: every range that ends today is compared up to the same time of day. At 10:05, **Last 7 days** is the last six days plus today until 10:05, and it is compared with the seven days before, the last of them until 10:05. This holds for today, this week, this month, the last 7, 30 and 90 days, 12 months, a custom range that ends today and a custom comparison period. The comparison text says so: "vs Nov 7 – Nov 13 up to 10:05". A range that has ended is compared with whole days. The AI crawler report and the AI visibility funnel show the last 7 days when you pick a single day, and follow the same rule: for today that is the last 7 days so far against the 7 days before up to the same time of day.

Up to v0.2.0 the last 7, 30 and 90 days and 12 months were compared with whole days. Flat traffic then showed a fall every morning that shrank during the day: as much as 14% on 7 days and 3% on 30 days.

## Filter

Click a row in any panel or table to filter every screen by it. (On [AI visibility](/dashboard/ai-visibility), crawler requests and agent sessions are not filtered.) Filters show as chips under the header; remove a chip to widen the view, or **Clear all**. You can filter by page, source, country, device, event and campaign.

The [AI visibility](/dashboard/ai-visibility#filters) screens are the exception: of a crawler's request Trail knows only the page, and the Agents tab always covers the whole site. A line on those screens names the filters that do not apply.

A page filter keeps the visits that viewed the page. Page views and visitors are then those of the page itself, while sessions, time, bounce, sources, entry pages and exit pages are those of the whole visits: the exit pages are where the visits that saw the page left, each with its views in those visits.

Press `F` to add a filter from the keyboard, and `Shift X` to clear them all. Browser Back undoes the last filter.

## Search and jump with ⌘K

`⌘K` (`Ctrl K` on Windows and Linux) opens the command palette. Type to:

- jump to a screen or tab (`G` then a letter also works, for example `G L` for Live);
- switch site or range;
- open a goal, or a visitor by name or ID;
- filter by a page, source, country, device, event or campaign;
- open a saved view;
- run an action: share a link, save the view, add a website, switch theme, collapse the sidebar.

`?` opens the full list of shortcuts. If you dictate, or often press a key by accident, turn the single-key ones off in **Settings → Config and appearance**; `⌘K` keeps working.

## Saved views

Press `S` (or the **+** under the sidebar entries) to save the current filters as a named view. It appears in the sidebar and applies those filters on the current screen when clicked; from Settings it opens the Overview. Removing a view asks first. A view never includes an open sheet.

## Share a read-only link

Open **Share a read-only link…** from `⌘K`. Anyone with the link can open that view, read-only, and pass the link on. It opens on the screen, chart metric and panel tabs you made it on. The site, range, comparison and filters are fixed; the rest the viewer can change. A visitor's journey shows only what they did inside the range and filters. You choose:

- **Expires after**: 1 day, 7 days, 30 days or never.
- **Hide revenue**: removes Revenue everywhere in the shared view.

Visitors are shown as "Visitor K7QD": no visitor or session IDs, no names from `identify`. Page paths, event names, event properties and error messages are shown as your site sent them, so do not share a site that puts names or email addresses there. Settings, such as a site's allowed origins, are left out. Goals and revenue are [credited to a visitor's first visit](/dashboard/revenue), also when it was before the range: the link shows its source, campaign, country and device, but lists its landing page as "(outside this link)". **Live** always shows the last five minutes.

Every active link is listed in [Settings → Sharing](/dashboard/settings#sharing), where you can revoke it. A revoked link stops working at once.

One viewer can make 300 requests a minute through a link, and all viewers together 3,000, which is about two screens a second. The **Agents** tab of AI visibility covers the whole site, so a link with filters does not have it.

## Next

- Read the numbers: [Overview](/dashboard/overview).
