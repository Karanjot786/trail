// Single source for the changelog page and the RSS feed.
export const changes = [
  {
    id: 'v0-3-0',
    title: 'v0.3.0: numbers, privacy and reliability',
    date: '2026-12-24',
    summary:
      'Every screen counts visitors, goals and revenue the same way, a refused consent reaches every open tab, reports need much less memory, and a restart no longer loses accepted events. Goals can be edited and filtered by, MCP works with the official client libraries, and trail-analytics 0.3.1 fixes the first-party proxy, init and verify. Before you upgrade: some past numbers change, the read API refuses values it misread before, Docker Compose users need the new compose.yaml and should check their backups, Fly.io needs kill_timeout = 30, and the macOS binary needs macOS 13.',
  },
  {
    id: 'v0-2-0',
    title: 'v0.2.0: bug-fix pass',
    date: '2026-11-24',
    summary:
      'Bug-fix pass. Everyone signed in is signed out once, the server no longer sets the _t_id cookie, the tracker sends each event’s age so delayed events keep their real time, and trail-analytics 0.3.0 adds a verify command. The first start folds history in the background after copying the database to <db>.pre-fold (about 1.2x free disk; trail compact and trail unfold exist for big files and rollback) and builds new indexes before accepting events. trail-analytics 0.3 proxies answer 503 when TRAIL_SITE or TRAIL_CRAWL_TOKEN is missing.',
  },
  {
    id: 'v0-1-1',
    title: 'v0.1.1',
    date: '2026-11-22',
    summary:
      'Install fixes: the install check follows a site’s own www or apex redirect and names the host it refused, and the Compose steps save DOMAIN to .env so later commands work. The public demo moved to /demo on this site.',
  },
  {
    id: 'v0-1-0',
    title: 'v0.1.0',
    date: '2026-11-22',
    summary: 'The first tagged release. It holds everything in the older entries.',
  },
  {
    id: 'ai-visibility',
    title: 'AI visibility',
    date: '2026-11-21',
    summary:
      'An AI visibility screen with a funnel, Crawlers and Agents tabs. AI browsing agents are recognised from the script’s own requests, marked Verified or Claimed, and left out of visitor numbers unless you count them. npx trail-analytics init adds crawler capture and a first-party /t/* proxy with signed edge location to Next.js and Astro.',
  },
  {
    id: 'dashboard-v3',
    title: 'Dashboard v3',
    date: '2026-11-21',
    summary:
      'A new dashboard with a sidebar: Overview with what changed, Live with a globe, Acquisition, Activity, Conversions (goals and funnels), Revenue from Purchase events, and Settings with API tokens, share links and AI assistants. The whole state lives in the URL, old links redirect, and the MCP endpoint grows to 25 tools. The trail-analytics npm package is 0.2.0.',
  },
  {
    id: 'v2',
    title: 'Trail v2',
    date: '2026-11-20',
    summary:
      'Per-need tracker builds (t.js, t.p.js, t.x.js), batched delivery with retry, privacy modes with consent, named clicks, goals, a token read API and MCP endpoint, a public demo, and this site.',
  },
  {
    id: 'v1',
    title: 'Trail v1',
    date: '2026-11-19',
    summary: 'First release: one Go binary with SQLite, an embedded dashboard, visitor journeys and a tracker under 2 KB gzipped.',
  },
];
