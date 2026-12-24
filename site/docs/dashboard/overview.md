---
title: Overview
description: The dashboard's layout, the sidebar, and what each number and panel on the Overview screen means.
---

# Overview

![The Trail overview: key numbers over a chart, then pages, sources, location, devices, events and goals.](../../src/assets/overview.png)

## The sidebar

The sidebar is the dashboard's map. Each entry opens one screen:

| Screen | What it shows | Page |
|---|---|---|
| **Overview** | Key numbers, the chart, what changed, when people visit, recent journeys and the main panels | this page |
| **Live** | Who is on the site now | [Live](/dashboard/live) |
| **Acquisition** | Where visits come from | [Acquisition](/dashboard/acquisition) |
| **Activity** | Visitors, Sessions, Events and Paths | [Activity](/dashboard/activity) |
| **Conversions** | Goals and Funnels | [Conversions](/dashboard/conversions) |
| **Revenue** | Money from `Purchase` events. Shown only once a site has sent one | [Revenue](/dashboard/revenue) |
| **AI visibility** | Crawlers, AI referrals and agents | [AI visibility](/dashboard/ai-visibility) |
| **Settings** | Websites, install code, assistants, API tokens, sharing, data, config | [Settings](/dashboard/settings) |

Saved views sit under the entries. The site switcher is at the top, with **Add a website**. On a fresh install the [first-run walkthrough](/dashboard/first-run) opens instead.

## The header

- **Site**: one of your sites, or all of them.
- **Range**: the last 24 hours, 7 or 30 days, 3 or 12 months, or a custom range.
- **Compare**: against the previous period, a custom period, or nothing. See [Compare, filter and share](/dashboard/navigating).

The line under the header says how fresh the numbers are, in which time zone, and from which **environment**: Production (the default), Preview, Development or All environments. Click it to change it; every report and the online count follow. See [Environments](/operations/configuration#environments).

The whole state of the screen, including the open sheet, is in the address, so a link or Back brings you to the same view.

## How the numbers are defined

| Number | Definition |
|---|---|
| Visitors | Distinct people with at least one non-bot pageview in the range. Someone whose only activity in the range is an event, for example from a tab opened before it began, is not a visitor of that range. The chart, the heatmap and What changed count the same way. A person is the id from `identify` if there is one, otherwise the anonymous id. A person with a cookie (full mode, after consent, after `identify`) is counted once however many days they come. A private visitor, counted without a cookie, is a new visitor each day: over several days that part of the number adds up the daily visitors |
| Page Views | Pageview events in the range, including single-page-app navigations |
| Bounce Rate | `1 - engaged sessions / sessions`. A session is engaged after 10 s of visible time, 2 or more pageviews, or any custom event, submitted form or identify |

Each shows the change against the comparison period. Click one to chart it.

When a range of more than one day holds visitors counted without a cookie, a line above the numbers says how many: "900 of 1,200 visitors were counted without a cookie. Each is one person on one day, so someone who came on three days counts three times." On the default mode this is everyone who has not accepted your consent banner. Rates that divide by visitors, such as the goal rate and a source's conversion rate, are lower by the same factor. [What private counting cannot do](/tracking/privacy#limits) has the whole list.

A **session** ends after 30 minutes without activity, and lasts at most 24 hours. A pageview that arrives from a new outside site or with a new `utm_source` starts a new session, in every privacy mode. A visitor who returns from a hosted checkout or a login provider therefore starts a new session with that host as its source; revenue is still credited to the visitor's first source. Sessions do not split at midnight. A report counts the part of a session that is in its range, so a session that runs past midnight is in the reports of both days, each with the pages and the time of that day, and the sessions of single days can add up to more than those of the week. Time on a page counts for the session of its pageview, however long the page stays open. A tab left in the background for more than 30 minutes and then looked at again adds the time it was looked at to that session, not the time it sat hidden.

The tracker sends nothing while someone fills in a form, so a page can stay open for longer than 30 minutes before an event is sent from it, for example a signup after a long application. That event counts for the visit of its page: the path to a goal shows the pages and the source of that visit, the conversion is counted on that visit and not on a new one, and a purchase does not count the visit as an earlier one. For a private visitor this holds within one day; see [what private counting cannot do](/tracking/privacy#limits).

## What is on the screen

- **Key numbers and chart.** Hover for a day's numbers against the comparison. Chart notes (for example "deployed v2") appear on the day they were added.
- **What changed.** The few biggest changes against the comparison period. Its **How it's worked out** link explains the method.
- **When people visit.** A heatmap of weekday and hour, the average of one week. It covers the 28 days that end with the range, today so far included; the dates are beside the title.
- **Recent journeys.** The latest visitors; click one to open the [journey](/dashboard/activity#journeys).
- **Panels.** Pages, Sources, Location, Devices, Events and Goals, each with tabs for other views of the same data. Click a row to filter the whole dashboard by it. Source filters (referrer and UTM) keep whole sessions that arrived from that source, so the pages those visitors went on to read stay in view.

The location panel shows where the network is, and a city is often that network's hub rather than where the visitor sits.

Every panel and table can export CSV and JSON from its menu, with every row (50,000 at most).

## Next

- Narrow the view: [Compare, filter and share](/dashboard/navigating).
- Follow one person: [Activity](/dashboard/activity).
- Track a conversion: [Conversions](/dashboard/conversions).
