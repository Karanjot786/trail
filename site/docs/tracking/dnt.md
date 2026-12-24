---
title: Do Not Track and GPC
description: 'Trail skips visitors who send Do Not Track or Global Privacy Control. See how to count them anyway with data-dnt="off".'
---

# Do Not Track and GPC

If a visitor's browser sends **Do Not Track** (`navigator.doNotTrack == "1"`) or **Global Privacy Control** (`navigator.globalPrivacyControl`), the tracker stops before doing anything: no request, no storage, no listeners. They are simply not in your numbers.

`window.trail` still exists for these visitors, and every method on it does nothing. Your own calls, such as `trail.track('Signup')` in a click handler or `trail.consent(true)` in a banner, run without an error and have no effect. The same holds on `localhost` without `data-dev`.

The tracker does not clean up either. A visitor who was tracked in full mode before they turned the signal on keeps the `_t_id` cookie, unused, and `trail.consent(false)` is not remembered. If your banner should work for them too, save the refusal yourself and run the [clean-up lines](/tracking/privacy#leftovers) when they decline.

To count those visitors anyway, set `data-dnt="off"`:

```html
<script defer src="/_t/t.js" data-site="mysite" data-dnt="off"></script>
```

With the npm package, pass `dnt: false`. Only do this if you have decided the signals do not apply to your site; the rest of the mode rules (private until consent, and so on) still apply.

The check runs in the browser, so the server never learns that a visitor opted out.

## Next

- [Privacy modes and consent](/tracking/privacy).
