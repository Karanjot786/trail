---
title: Identify and journeys
description: Link visits to your own user ids so journeys follow people across visits and devices.
---

# Identify and journeys

Call `identify` when a person signs in, and `reset` when they sign out:

```js
trail.identify(user.id); // on login, and on page load while signed in
trail.reset();           // on logout
```

- The id is stored as the user id on this device, and every visit from this browser, earlier anonymous ones included, joins that person's [journey](/dashboard/activity#journeys).
- Sign in on a phone and a laptop, and both journeys join under one person.
- If a different user signs in on the same device, the tracker starts a new anonymous id first, so the two people are never merged.
- `reset` starts a fresh anonymous id and forgets the user id.
- With several tabs open, each tab follows the id the browser holds now. After a sign-out and a new sign-in in one tab, the next event from another tab belongs to the new person, even if that tab was never reloaded.
- `identify()` with no id does nothing: `null`, `undefined`, `''`, `false`, the number `0` and `NaN` are ignored, so `trail.identify(user?.id)` is safe before the user has loaded and `trail.identify(loggedIn && user.id)` is safe for a signed-out visitor. Pass an id that is the number `0` as the string `'0'`. The server also refuses the ids `undefined`, `null`, `NaN`, `[object Object]`, `false` and `true`, which is what an older tracker made of a missing id.

Use an id that means nothing outside your app, such as a database key, of at most 256 bytes. A longer id is not stored: the `identify` call is skipped and the visits stay anonymous. The same goes for an id with a line break or another control character. Spaces around an id are removed. A long id is not shortened, because two people's ids could then become the same. Avoid email addresses: the id is visible in the dashboard and the API.

## Identify and consent

`identify` needs browser storage, so it only works in full mode.

| Mode | What `identify` does |
|---|---|
| Default (private until consent) | Upgrades the visitor to full mode, as `consent(true)` would, then identifies. The pages of the visit so far come along, with the sessions from before a sign-in at an outside login provider, and also those of [other people behind the same address](/tracking/privacy#shared-addresses). Call it only once you have the visitor's agreement |
| `data-mode="full"` | Identifies |
| `data-mode="private"` and `t.p.js` | Nothing |

In the default mode, the pages come along when `identify` is called on a page that has sent its pageview. The [npm package](/add/npm) sees to that for a call made when your app starts: it makes the call once the tracker has loaded. A call that waits in a hand-written [queue](/add/script-tag#calls-before-the-script-loads) before the tracker loads upgrades before that pageview, and on a later page of a visit the earlier pages then stay with the private visitor: the person is counted twice for that visit. [Privacy modes](/tracking/privacy#consent) has the details.

If the visitor has said no with `consent(false)`, `identify` does nothing until they say yes. That holds in every open tab, not only the one where they said no.

## Next

- Read a person's [journey](/dashboard/activity#journeys).
- Decide when to identify under [privacy modes](/tracking/privacy).
