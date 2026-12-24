// Install snippets, the install state line and the domain helpers for Settings → Websites and Install.
// The status line, the test visit and the checklist all read one InstallCheck, so they never disagree.
import type { InstallCheck, ReasonCode } from '../api/types'

export type FrameworkKey = 'html' | 'next' | 'react' | 'astro' | 'vue' | 'svelte' | 'wordpress' | 'hugo'
export const FRAMEWORKS: { key: FrameworkKey; label: string }[] = [
  { key: 'html', label: 'HTML' },
  { key: 'next', label: 'Next.js' },
  { key: 'react', label: 'React / Vite' },
  { key: 'astro', label: 'Astro' },
  { key: 'vue', label: 'Vue / Nuxt' },
  { key: 'svelte', label: 'SvelteKit' },
  { key: 'wordpress', label: 'WordPress' },
  { key: 'hugo', label: 'Hugo / Jekyll' },
]

export interface Snippet {
  /** Where the code goes, in one sentence. */
  where: string
  filename?: string
  code: string
}

/** Install code for `site`, with the tracker served from the Trail server at `host` (the dashboard's origin). */
export function snippet(kind: FrameworkKey, site: string, host: string): Snippet {
  const o = host.replace(/\/+$/, '')
  const tag = `<script defer src="${o}/_t/t.js" data-site="${site}" data-api="${o}/_t/e"></script>`
  switch (kind) {
    case 'next':
      return {
        where: 'Install the package, then add the component to your root layout. Route changes are tracked by themselves.',
        filename: 'app/layout.tsx',
        code: `// npm i trail-analytics
import { Analytics } from 'trail-analytics/next'

export default function RootLayout({ children }) {
  return (
    <html>
      <body>
        {children}
        <Analytics site="${site}" src="${o}/_t/t.js" api="${o}/_t/e" />
      </body>
    </html>
  )
}`,
      }
    case 'react':
      return {
        where: 'Install the package, then add the component once, near the root of your app.',
        filename: 'src/App.tsx',
        code: `// npm i trail-analytics
import { Analytics } from 'trail-analytics/react'

export function App() {
  return (
    <>
      <Analytics site="${site}" src="${o}/_t/t.js" api="${o}/_t/e" />
      {/* your app */}
    </>
  )
}`,
      }
    case 'astro':
      return { where: 'Put it in the <head> of your base layout. View transitions are tracked.', filename: 'src/layouts/Base.astro', code: `<head>\n  ${tag}\n</head>` }
    case 'vue':
      return {
        where: 'Vue: add it to index.html. Nuxt: add it to app.head in nuxt.config. Router navigation is picked up from the History API.',
        filename: 'nuxt.config.ts',
        code: `// Vue: paste into index.html, inside <head>
${tag}

// Nuxt
export default defineNuxtConfig({
  app: { head: { script: [{ src: '${o}/_t/t.js', defer: true, 'data-site': '${site}', 'data-api': '${o}/_t/e' }] } },
})`,
      }
    case 'svelte':
      return { where: 'Add it to src/app.html, inside %sveltekit.head%.', filename: 'src/app.html', code: `<head>\n  %sveltekit.head%\n  ${tag}\n</head>` }
    case 'wordpress':
      return {
        where: 'Appearance → Theme file editor → header.php, just before </head>. Any "insert headers" plugin works too.',
        filename: 'header.php',
        code: `<?php /* before </head> */ ?>\n${tag}`,
      }
    case 'hugo':
      return {
        where: 'Hugo: add it to layouts/partials/head.html. Jekyll: add it to _includes/head.html.',
        filename: 'layouts/partials/head.html',
        code: tag,
      }
    default:
      return { where: 'Add it inside <head> on every page.', filename: 'index.html', code: tag }
  }
}

export interface InstallStatus {
  tone: 'wait' | 'ok' | 'warn' | 'bad'
  title: string
  code: ReasonCode | null
}

/** Why a site is blocked, in a few words, per reason code. */
export const REASON: Record<ReasonCode, string> = {
  ok: 'see the checks below',
  fetch_failed: 'the page did not load',
  script_missing: 'no Trail script in the server HTML',
  wrong_site_id: 'the snippet has another site ID',
  wrong_host: 'the snippet points at another Trail server',
  csp_blocked: 'your Content Security Policy blocks Trail',
  origin_not_allowed: 'this origin is not allowed',
  no_events: 'no events yet',
  events_preview_only: 'only preview events so far',
  bot_filtered: 'the visits were filtered out as bots',
  retries_high: 'many events need retries',
  api_missing: 'the snippet has no data-api',
  bot_protection: 'bot protection answered instead of the page',
  robots_blocks_ai: 'robots.txt turns AI crawlers away',
  proxy_unsigned: 'your proxy forwards events without a signature',
  proxy_bad_signature: 'your proxy token is wrong or revoked',
}

/** "No events for 7 days" when a site that has sent events has been silent for a day or more, else null. */
export function silence(lastEventAt: number | null, now: number): string | null {
  const days = lastEventAt == null ? 0 : Math.floor((now - lastEventAt) / 86_400_000)
  return !(days >= 1) ? null : `No events for ${days === 1 ? 'a day' : `${days} days`}`
}

/** The one-line install state, read from the same response as the checklist. */
export function installStatus(c: InstallCheck | undefined): InstallStatus {
  if (!c) return { tone: 'wait', title: 'Checking the install', code: null }
  if (c.state === 'receiving') {
    const silent = silence(c.lastEventAt, c.checkedAt)
    if (silent) return { tone: 'warn', title: silent, code: null }
    const warns = c.checks.filter((x) => x.status === 'warn' || x.status === 'fail')
    if (warns.length === 0) return { tone: 'ok', title: 'Receiving data', code: null }
    const code = warns[0].code
    return { tone: 'warn', title: warns.length === 1 ? `Receiving data, with a warning: ${REASON[code] ?? warns[0].label}` : `Receiving data, with ${warns.length} warnings`, code }
  }
  if (c.state === 'blocked') {
    const bad = c.checks.find((x) => x.status === 'fail')
    return { tone: 'bad', title: `Blocked: ${REASON[bad?.code ?? 'ok'] ?? bad?.label}`, code: bad?.code ?? null }
  }
  return { tone: 'wait', title: 'Waiting for first event', code: null }
}

/** A test visit has arrived once lastEventAt moves past the value seen when it was sent. */
export function testVisitArrived(before: number | null, c: InstallCheck | undefined): boolean {
  const at = c?.lastEventAt ?? null
  return at != null && (before == null || at > before)
}

/** A label outside ASCII in the form that browsers send and the server stores: münchen → xn--mnchen-3ya. A pattern
 *  such as *-münchen stays, and the server refuses it: an xn-- name depends on the whole label, so nothing matches its end. */
function toAscii(label: string): string {
  if (/^[\x00-\x7f]*$/.test(label) || label.includes('*')) return label
  try {
    return new URL(`http://${label}`).hostname
  } catch {
    return label // the check that follows refuses it
  }
}

// The server's own host rule (internal/sites reHost): dotted labels, IPv4 addresses, or localhost.
const RE_HOST = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/
/** The one check behind both forms that add a website. A single word such as "shop" is a typo unless it is localhost. */
export const isHost = (d: string) => d.length <= 253 && RE_HOST.test(d) && (d === 'localhost' || d.includes('.'))

/** A pasted URL or host → bare lowercase hostname (no scheme, path, port or trailing dot). */
export function normalizeDomain(input: string): string {
  return input
    .trim()
    .toLowerCase()
    .replace(/^[a-z][a-z0-9+.-]*:\/\//, '')
    .replace(/[/?#].*$/, '')
    .replace(/:\d*$/, '')
    .replace(/\.$/, '')
    .split('.')
    .map(toAscii)
    .join('.')
}

// Second-level labels and hosting platforms that say nothing about the site.
const GENERIC = new Set(['co', 'com', 'org', 'net', 'ac', 'gov', 'edu', 'vercel', 'netlify', 'pages', 'github', 'fly', 'onrender', 'herokuapp'])

/** A site id suggestion from a name or a domain: www.example.com → example, "Marketing site" → marketing-site. */
export function suggestId(input: string): string {
  const labels = normalizeDomain(input)
    .replace(/^www\./, '')
    .split('.')
    .filter(Boolean)
  if (labels.length > 1) labels.pop() // TLD
  if (labels.length > 1 && GENERIC.has(labels[labels.length - 1])) labels.pop()
  if (labels.join('-') === 'all') return 'all-site' // "all" means every site; the server refuses it as an id
  return labels
    .join('-')
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '')
    .slice(0, 40)
    .replace(/-$/, '')
}

/** Origins typed one per line or comma separated; pasted URLs become hosts. */
export function parseOrigins(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map(normalizeDomain)
    .filter(Boolean)
}
