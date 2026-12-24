---
title: Web vitals, rage clicks, forms, errors and hash routes
description: Opt-in extras that load a small second file only when you ask for them.
---

# Web vitals, rage clicks, forms, errors and hash routes

Six features live in `t.x.js`, a separate file the tracker loads from the same folder only when the tag asks for one of them. Sites that do not use them never download it. It is 955 bytes gzipped.

| Attribute | Records |
|---|---|
| `data-vitals` | Largest Contentful Paint, Cumulative Layout Shift and Interaction to Next Paint, sent once when the page is hidden |
| `data-rage` | A `rage_click` event when someone clicks three times within a second in nearly the same spot |
| `data-forms` | An event on each submit, named by the form's `id` or `name`. Field values are never read |
| `data-hash` | A pageview on each change of a hash route (`#/x`, `#!/x`) when the path stays the same. See [Hash routers](/add/script-tag#hash-routers) |
| `data-errors` | Uncaught errors and unhandled promise rejections, up to 5 distinct messages per page load, cut to 200 characters |
| `data-query` | A pageview on each `history.replaceState` that changes only the query string, which the tracker otherwise leaves out. See [What counts as a pageview](/add/script-tag#avoid-double-pageviews-with-the-script-tag) |

```html
<script defer src="/_t/t.js" data-site="mysite" data-vitals data-errors></script>
```

They work with `t.js` and `t.p.js`, in every mode.

Errors thrown before `t.x.js` has loaded are not caught. The same goes for a hash route or a query string changed before then.

On a site that enforces [Trusted Types](https://developer.mozilla.org/docs/Web/API/Trusted_Types_API) (`require-trusted-types-for 'script'`), the browser refuses to load `t.x.js` unless the site's `default` policy allows its URL, and logs the refusal in the console. Pageviews, time on page and events are not affected; only the extras stay off. Rage clicks show in the Events panel as `rage_click`, so you can make one a [goal](/dashboard/conversions) to watch it.

A submitted form counts like a custom event with the form's name: `<form id="contact-form">` shows as `contact-form` under Events and in journeys, and it can be a goal, a funnel step or a filter. Give each form an `id` or a `name`; without one, the submit shows only in the visitor's journey. If your code also sends an event with the same name as the form, both are counted, so give the event another name.

## Next

- Watch an extra event as a [goal](/dashboard/conversions).
- See what each file costs in [Tracker cost](/tracking/cost).
