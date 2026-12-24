---
title: Custom events
description: Send your own events with flat properties using trail.track(), and name them so goals keep matching.
---

# Custom events

```js
trail.track('Signup', { plan: 'pro', seats: 3 });
```

- The name is what the Events panel shows and what [event goals](/dashboard/conversions) match.
- Properties are optional and flat: each value is a string, number, boolean or `null`, with at most 20 keys. The server skips an event with nested objects, arrays or more keys. Events travel in batches, and the server keeps the valid ones in a batch and drops only the bad one. Keep properties flat so none get dropped.
- Long text is shortened when it is stored: names to 800 bytes, each text value to 1,024 bytes. If all properties together take more than 8 KB, the longest texts are shortened further until they fit; numbers and short texts are never changed. The server skips an event with a property name over 128 bytes. See [Size limits](/operations/configuration#size-limits).
- A value that cannot be written as JSON, such as a `BigInt` or an object that refers to itself, drops that one event in the browser. The call does not throw and the other events are sent.
- Custom events are queued and sent together when the page is hidden, so calling `track` costs no request of its own.

With the npm package the same call is typed:

```ts
import { track } from 'trail-analytics';

track('Signup', { plan: 'pro' });
```

## Calls before the tracker loads

`window.trail` exists only after the script runs. To call it earlier, add the queue stub before the tag; the tracker replays queued calls in order when it starts. The npm package does this for you.

```html
<script>
  window.trail = window.trail || function (...args) { (window.trailq = window.trailq || []).push(args); };
</script>
```

With the stub in place, call it as `trail('track', 'Signup')` until the tracker has loaded; see [Calls before the script loads](/add/script-tag#calls-before-the-script-loads).

## When the tracker is off

For a visitor who sends Do Not Track or Global Privacy Control, and on `localhost` without `data-dev`, the tracker sends and stores nothing, but `window.trail` is still there and its methods do nothing. Code such as `trail.track('Signup')` runs without an error.

When the script itself did not load, because a content blocker stopped it or the network failed, there is no `window.trail` and the same line throws. Write `window.trail?.track('Signup')` where the rest of the handler must run either way.

## Naming

Pick names a person would read in a report, such as `Signup` or `Invite sent`, and keep them stable: renaming an event starts a new row, and goals that match the old name stop counting.

To record a click without writing code, use a [named click](/tracking/named-clicks) instead.

## Next

- Count an event as a [goal](/dashboard/conversions).
- Link events to people with [identify](/tracking/identify).
