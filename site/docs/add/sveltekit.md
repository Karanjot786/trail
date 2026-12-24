---
title: SvelteKit
description: Add Trail to a SvelteKit app with inject() in the root layout, and serve it from your own domain with a server hook.
---

# SvelteKit

## Install in SvelteKit

```sh
npm i trail-analytics
```

Inject it from the root layout, in the browser only:

::: code-group
```svelte [src/routes/+layout.svelte]
<script lang="ts">
  import { onMount } from 'svelte';
  import { inject } from 'trail-analytics';

  let { children } = $props();
  onMount(() => inject({ site: 'mysite' }));
</script>

{@render children()}
```
:::

The script then loads from `/_t/t.js`. Serve `/_t/*` from your domain with your host's rewrite (see [Rewrites](/install/rewrites)), or let a server hook do it.

## Serve Trail from a server hook

With `trail-analytics/crawl`, a hook serves the script at `/t/t.js` and the beacons at `/t/e`. It sends Trail the visitor's IP, signed with a crawl token, so Trail does not have to trust your server's address. Your site's cookies and `Authorization` header are not sent on.

1. In Trail, open **AI visibility**, create a crawl token and set `TRAIL_URL`, `TRAIL_SITE` and `TRAIL_CRAWL_TOKEN` in your server's environment.
2. Add the hook:

::: code-group
```ts [src/hooks.server.ts]
import type { Handle } from '@sveltejs/kit';
import { env } from '$env/dynamic/private';
import { forward } from 'trail-analytics/crawl';

export const handle: Handle = async ({ event, resolve }) => {
  if (/^\/t\/(t(\.[px])?\.js|e)$/.test(event.url.pathname)) {
    return forward(event.request, { env, peer: event.getClientAddress() });
  }
  return resolve(event);
};
```
:::

3. Point the layout at it: `inject({ site: 'mysite', src: '/t/t.js' })`.

This needs `trail-analytics` 0.3.1 or later. Behind a reverse proxy or load balancer, the visitor's address comes from its headers; see [Client IP](https://github.com/karanjot786/trail/tree/main/packages/trail-analytics#client-ip).

## Track an event in SvelteKit

```svelte
<script lang="ts">
  import { track } from 'trail-analytics';
</script>

<button onclick={() => track('Signup')}>Sign up</button>
```

## Set consent in SvelteKit

The tracker is private until consent: it stores nothing in the browser until you call `consent(true)` or `identify()`. Call `consent(true)` from your banner's accept button and `consent(false)` from decline. To skip consent, set `mode: 'full'` or `mode: 'private'`. See [Privacy modes and consent](/tracking/privacy).

## Avoid double pageviews in SvelteKit

SvelteKit navigates with `history.pushState`, which the tracker counts. Do not call `pageview()` in `afterNavigate`.

## Verify the SvelteKit install

Load a page. The network panel should show `POST /_t/e` (`/t/e` with the server hook) answered with `204`, and the dashboard header should show **1 online**. On `localhost`, add `data-dev` (`dev` in code) and pick **All environments** in the line under the dashboard's header; without it these visits are not shown, also not in the online count. If nothing arrives, see [Troubleshooting](/operations/troubleshooting).

## Next

- [Track events](/tracking/custom-events) and [named clicks](/tracking/named-clicks).
- Pick a [privacy mode](/tracking/privacy).
- Read your numbers in the [dashboard](/dashboard/overview).

<small>Reviewed on 2026-12-23 against `trail-analytics` 0.3.1.</small>
