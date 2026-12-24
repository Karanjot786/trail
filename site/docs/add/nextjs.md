---
title: Next.js
description: Add Trail to a Next.js app, with route templates such as /blog/[slug].
---

# Next.js

## Install in Next.js

```sh
npm i trail-analytics
```

Add the rewrite so `/_t/*` is served from your own domain:

::: code-group
```js [next.config.js]
module.exports = {
  async rewrites() {
    return [{ source: '/_t/:p*', destination: 'https://stats.example.com/_t/:p*' }];
  },
};
```
:::

Then render `<Analytics>` in the root layout:

::: code-group
```tsx [app/layout.tsx]
import { Analytics } from 'trail-analytics/next';

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body>
        {children}
        <Analytics site="mysite" />
      </body>
    </html>
  );
}
```
:::

The Next.js component also works out the route template, such as `/blog/[slug]`, from `useParams()` and `usePathname()`, so the dashboard's Routes panel groups pages by template. That works on the App Router. On the Pages Router, render `<Analytics>` from `trail-analytics/react` in `pages/_app`; pages are grouped by path there.

Next.js gives the component the parameter values, not the template itself, so two cases come out differently:

- An optional catch-all such as `app/docs/[[...path]]` has two templates: `/docs` for the bare URL and `/docs/[...path]` for every page below it.
- When a parameter has the same value as a folder before it, the folder is taken for the parameter: `/blog/blog` in `app/blog/[slug]` becomes `/[slug]/blog`.

Paths, visitors and pageviews are right in both cases; only the Routes panel is affected.

## Track an event in Next.js

```tsx
'use client';
import { track } from 'trail-analytics';

export function SignupButton() {
  return <button onClick={() => track('Signup')}>Sign up</button>;
}
```

## Set consent in Next.js

The tracker is private until consent: it stores nothing in the browser until you call `consent(true)` or `identify()`. Call `consent(true)` from your banner's accept button and `consent(false)` from decline. To skip consent, set `mode: 'full'` or `mode: 'private'`. See [Privacy modes and consent](/tracking/privacy).

## Avoid double pageviews in Next.js

The component never sends a pageview of its own. The tracker counts each client navigation once, and the component only keeps the route template in step. Do not add `pageview()` calls on navigation.

A page that redirects in the browser is the exception: a link to a route whose server component calls `redirect()`, or that calls `router.replace()` on mount, counts once for that route and once for the page it leads to. Put such redirects in `next.config`, or in your proxy file, to count only the final page.

## Verify the Next.js install

Load a page. The network panel should show `POST /_t/e` answered with `204`, and the dashboard header should show **1 online**. On `localhost`, add `data-dev` (`dev` in code) and pick **All environments** in the line under the dashboard's header; without it these visits are not shown, also not in the online count. If nothing arrives, see [Troubleshooting](/operations/troubleshooting).

## Next

- [Track events](/tracking/custom-events) and [named clicks](/tracking/named-clicks).
- Pick a [privacy mode](/tracking/privacy).
- Read your numbers in the [dashboard](/dashboard/overview).
- Capture AI crawlers and serve the script first-party with [`npx trail-analytics init`](/add/ai-crawlers).

<small>Reviewed on 2026-11-20 against `trail-analytics` 0.2.0.</small>
