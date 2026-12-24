import { CRAWLER_TOKENS } from '../crawl/ua.gen';

export interface Check { name: string; ok: boolean | 'warn'; detail: string }

// Firewalls challenge old browsers: at a release, set the major version of the current stable Chrome.
const CHROME = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/160.0.0.0 Safari/537.36';

/** The tracker builds, at whatever folder the site serves them from. */
const TRACKER = /(?:^|\/)t(?:\.[a-z]+)?\.js(?:[?#]|$)/;
/** The props of <Analytics>. A payload object with any other key belongs to another component. */
const PROPS = new Set(['site', 'src', 'api', 'env', 'dev', 'route', 'vitals', 'rage', 'forms', 'errors', 'hash', 'query', 'mode', 'dnt']);

/** A fetch that adds the browser's headers. */
type Get = (url: string, init?: { method?: string; redirect?: 'follow'; headers?: Record<string, string>; body?: string }) => Promise<Response>;

interface Found { site: string; src: string; api?: string; how: string }

const attr = (tag: string, name: string) => new RegExp(`\\s${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, 'i').exec(tag)?.slice(1).find((x) => x !== undefined);

/** The Next.js component's props: any order, and the component's own defaults for what is left out. */
function findFlight(html: string): Found | undefined {
  const parts: string[] = [];
  for (const m of html.matchAll(/self\.__next_f\.push\(\[1,("[^"\\]*(?:\\.[^"\\]*)*")\]\)/g)) {
    try {
      parts.push(JSON.parse(m[1]) as string);
    } catch {
      /* not a payload chunk */
    }
  }
  for (const text of [parts.join(''), html]) {
    // The modules exported as Analytics, read once: a page can hold thousands of other components with a site prop.
    const analytics = new Set(Array.from(text.matchAll(/(?:^|[^0-9a-f])([0-9a-f]+):I\[[^\]]*\],"Analytics"/g), (m) => m[1]));
    for (const m of text.matchAll(/"site":"/g)) {
      const from = Math.max(text.lastIndexOf('{', m.index), text.lastIndexOf('}', m.index));
      const end = text.slice(m.index).search(/[{}]/) + m.index;
      if (text[from] !== '{' || end < m.index || text[end] !== '}') continue;
      let p: Record<string, unknown>;
      try {
        p = JSON.parse(text.slice(from, end + 1)) as Record<string, unknown>;
      } catch {
        continue;
      }
      if (Object.keys(p).some((k) => !PROPS.has(k))) continue;
      const str = (k: string) => (typeof p[k] === 'string' && p[k] !== '$undefined' ? (p[k] as string) : '');
      let src = str('src');
      if (!src) {
        // Another component could take a site prop too, so ask which component this is.
        const ref = /"\$L([0-9a-f]+)",(?:null|"[^"]*"),$/.exec(text.slice(Math.max(0, from - 200), from))?.[1];
        if (!ref || !analytics.has(ref)) continue;
        src = str('mode') === 'private' ? '/_t/t.p.js' : '/_t/t.js';
      }
      if (TRACKER.test(src)) return { site: str('site'), src, api: str('api') || undefined, how: 'added in the browser by <Analytics> (not in view-source; that is expected)' };
    }
  }
  return undefined;
}

/** An inline loader, such as the one the Astro integration puts in the head: `s.src="…"` with the data attributes set in the same script. */
function findLoader(html: string): Found | undefined {
  const str = '("(?:[^"\\\\]|\\\\.)*")';
  const read = (re: string): string | undefined => {
    const m = new RegExp(re + str).exec(html);
    return m ? (JSON.parse(m[1]) as string) : undefined;
  };
  const data = (name: string) => read(`\\bs\\.dataset\\.${name}=`) ?? read(`\\bs\\.setAttribute\\("data-${name}",`);
  try {
    const src = read('\\bs\\.src=');
    const site = data('site');
    if (src && TRACKER.test(src) && site !== undefined) return { site, src, api: data('api'), how: 'added in the browser by an inline loader' };
  } catch {
    /* some other script's text */
  }
  return undefined;
}

function findScript(html: string): Found | undefined {
  for (const m of html.matchAll(/<script\b[^>]*>/gi)) {
    const src = attr(m[0], 'src');
    const site = attr(m[0], 'data-site');
    if (src && site && TRACKER.test(src)) return { site, src, api: attr(m[0], 'data-api'), how: 'server-rendered tag' };
  }
  return findFlight(html) ?? findLoader(html);
}

/** `/t/t.js` gives `/t/e`; `https://x/_t/t.p.js` gives `https://x/_t/e`. */
const apiFromSrc = (src: string) => src.replace(/[^/]*$/, 'e');
/** The other way: `/_t/e` gives `/_t/t.js`. */
const srcFromApi = (api: string) => api.replace(/[^/]*\/?$/, 't.js');

/** Whether a script the page loads contains the SDK (inject marks its tag with data-trail-sdk). */
async function sdkInBundle(f: Get, html: string, pageUrl: string): Promise<boolean> {
  const urls = new Set<string>();
  for (const m of html.matchAll(/<(script|link)\b[^>]*>/gi)) {
    const u = m[1].toLowerCase() === 'script' ? attr(m[0], 'src') : /preload/i.test(attr(m[0], 'rel') ?? '') ? attr(m[0], 'href') : undefined;
    if (!u || !/\.m?js(?:[?#]|$)/.test(u)) continue;
    try {
      urls.add(new URL(u.replace(/&amp;/g, '&'), pageUrl).href);
    } catch {
      /* not a URL */
    }
  }
  const hits = await Promise.all(
    [...urls].slice(0, 60).map(async (u) => {
      try {
        const r = await f(u);
        return r.ok && (await r.text()).includes('data-trail-sdk');
      } catch {
        return false;
      }
    }),
  );
  return hits.includes(true);
}

/** Google-Extended is not a crawler but a robots.txt name for the use of pages in Gemini. */
const AI_BOTS = [...CRAWLER_TOKENS, 'Google-Extended'];

/** The length of a robots.txt rule when it applies to "/", else 0 (RFC 9309: `*` is any text, a final `$` the end). */
function rootRule(v: string): number {
  const re = v.replace(/[.+?^{}()|[\]\\]/g, '\\$&').replace(/\*+/g, '.*').replace(/\$(?!$)/g, '\\$');
  return v && new RegExp(`^${re}`).test('/') ? v.length : 0;
}

/** The AI bots that robots.txt keeps from "/": a bot obeys the group that names it, else the `*` group; the longest rule wins, Allow on a tie. */
function robotsBlocking(txt: string): string[] {
  const groups = new Map<string, { allow: number; disallow: number }>();
  let agents: string[] = [];
  let inRules = false;
  for (const raw of txt.split(/\r?\n/)) {
    const m = /^\s*([A-Za-z-]+)\s*:\s*(.*)$/.exec(raw.replace(/#.*/, '').trim());
    if (!m) continue;
    const k = m[1].toLowerCase();
    if (k === 'user-agent') {
      if (inRules) agents = [];
      inRules = false;
      agents.push(m[2].toLowerCase());
    } else if (k === 'allow' || k === 'disallow') {
      inRules = true;
      for (const a of agents) {
        const g = groups.get(a) ?? { allow: 0, disallow: 0 };
        groups.set(a, { ...g, [k]: Math.max(g[k], rootRule(m[2])) });
      }
    }
  }
  return AI_BOTS.filter((b) => {
    const g = groups.get(b.toLowerCase()) ?? groups.get('*');
    return g !== undefined && g.disallow > g.allow;
  });
}

/** The firewall that answered in place of the site, when it says so. */
function challengedBy(r: Response): string | undefined {
  if (r.headers.get('cf-mitigated')) return 'Cloudflare';
  if (/^(challenge|deny)$/i.test(r.headers.get('x-vercel-mitigated') ?? '')) return 'Vercel';
  return undefined;
}

/** Why the beacon got a 403. Trail exposes X-Trail-K on every answer; through the first-party proxy its answer carries x-trail-proxy-status. */
function refused(r: Response, api: string, origin: string): string {
  const fromTrail = r.headers.has('x-trail-proxy-status') || /x-trail-k/i.test(r.headers.get('access-control-expose-headers') ?? '');
  if (fromTrail) return origin;
  const by = challengedBy(r);
  if (by) return `${by} bot protection answered ${api} with 403; let POST requests to it through`;
  const server = r.headers.get('server');
  return `${api} answered 403${server ? ` (server: ${server})` : ''} without Trail's own headers: a firewall, bot protection or another server, in front of the site or of Trail, refused it. If none does, ${origin}`;
}

/** The x-trail-ip-via answers that do not surely name the visitor. */
const WEAK_IP: Record<string, string> = {
  xff: 'a visitor can forge x-forwarded-for unless your proxy overwrites it',
  none: 'no address was found',
  private: 'that is a private address, so every visitor looks like your load balancer',
  'socket-xff': 'the address of the connection was used although a forwarded header names another one',
};

/** Drives the real endpoints the way a browser does. Read-only apart from one `w:1` verify event. */
export async function verify(o: { url: string; site?: string; api?: string; userAgent?: string }, fetcher: typeof fetch): Promise<Check[]> {
  const f: Get = (url, init) => fetcher(url, { ...init, headers: { 'user-agent': o.userAgent || CHROME, accept: 'text/html', ...init?.headers } });
  const checks: Check[] = [];
  const push = (name: string, ok: boolean | 'warn', detail: string) => checks.push({ name, ok, detail });
  let page: Response;
  try {
    page = await f(o.url, { redirect: 'follow' });
  } catch (e) {
    push('page', false, `cannot reach ${o.url}`);
    return checks;
  }
  const pageUrl = page.url || o.url;
  const wall = challengedBy(page) ?? ((page.status === 403 || page.status === 503) && /^cloudflare$/i.test(page.headers.get('server') ?? '') ? 'Cloudflare' : undefined);
  let html = '';
  if (wall) {
    const why = `${wall} bot protection blocked the check (${page.status}); this does not stop real visitors`;
    const ua = `if a rule stops old browsers, pass --user-agent "<your browser's>"`;
    if (!o.site) {
      push('page', false, `${why}. Pass --site <id> to check the rest without the page, or allow the check in your firewall; ${ua}`);
      return checks;
    }
    push('page', 'warn', `${why}. Checking the rest without the page; ${ua}`);
  } else if (!page.ok) {
    push('page', false, `${pageUrl} answered ${page.status}`);
    return checks;
  } else {
    push('page', true, `${page.status} ${pageUrl}`);
    html = await page.text();
  }

  const found = findScript(html);
  const site = o.site ?? found?.site;
  const abs = (u: string) => new URL(u, pageUrl).href;

  const tracker = async (src: string): Promise<[boolean, string]> => {
    try {
      const r = await f(src);
      if (r.headers.get('x-trail-error') === 'no-url') return [false, 'TRAIL_URL is not set on the server (see init\'s environment steps)'];
      if (r.status !== 200) return [false, `${src} answered ${r.status}${challengedBy(r) ? ` (${challengedBy(r)} bot protection)` : ''}`];
      if (!/javascript/i.test(r.headers.get('content-type') ?? '')) return [false, `${src} is not JavaScript (${r.headers.get('content-type') ?? 'no content type'})`];
      return [true, `${src} served`];
    } catch {
      return [false, `cannot fetch ${src}`];
    }
  };

  let srcRaw = found?.src;
  let served: [boolean, string] | undefined;
  if (!srcRaw) {
    // The page does not say where the tracker is: try the paths that init and the components use.
    for (const guess of o.api ? [srcFromApi(o.api)] : ['/t/t.js', '/_t/t.js']) {
      const r = await tracker(abs(guess));
      if (served && !r[0]) continue;
      srcRaw = guess;
      served = r;
      if (r[0]) break;
    }
  }
  const src = abs(srcRaw!);
  served ??= await tracker(src);
  const api = abs(o.api ?? found?.api ?? apiFromSrc(srcRaw!));

  if (found && !site) {
    push('script', false, `${found.how} has no site id; set it in the tag (Astro: TRAIL_SITE where the site is built, or trail({ site }))`);
    await robots(f, pageUrl, push);
    return checks;
  }
  if (!found) {
    const bundled = await sdkInBundle(f, html, pageUrl);
    const unseen = wall ? 'the page could not be read' : `the tag is not in the page HTML${bundled ? ', but trail-analytics is in its JavaScript, which adds the tag in the browser' : ''}`;
    if (!site) {
      if (bundled) {
        push('script', 'warn', `${unseen}, where this check cannot look`);
        if (served[0]) push('tracker', ...served);
        else push('tracker', 'warn', 'not at /t/t.js or /_t/t.js; if it loads from another address, pass --api <event URL>');
        push('event', 'warn', 'not tested: pass --site <id> to send a test event');
      } else {
        push('script', false, 'no Trail script found in the page, its component payload or its JavaScript; is <Analytics> in the root layout (Pages Router: pages/_app)? If your code adds it later in the browser, pass --site <id>, and --api <event URL> when events do not go to /t/e or /_t/e');
      }
      await robots(f, pageUrl, push);
      return checks;
    }
    push('script', 'warn', `${unseen}. Checking with --site: site ${site}, src ${src}, api ${api}`);
  } else push('script', true, `${found.how}: site ${site}, src ${src}, api ${api}`);
  push('tracker', ...served);

  const origin = new URL(pageUrl).origin;
  const id = Array.from({ length: 12 }, () => 'abcdefghijklmnopqrstuvwxyz0123456789'[Math.floor(Math.random() * 36)]).join('');
  const body = JSON.stringify([{ s: site, t: 'event', n: 'trail_verify', a: `verify${id}`, u: pageUrl, env: 'verify', w: 1, m: 'f' }]);
  try {
    const r = await f(api, { method: 'POST', headers: { origin, referer: pageUrl, 'content-type': 'text/plain;charset=UTF-8' }, body });
    const h = (n: string) => r.headers.get(n);
    if (r.status === 204 || r.status === 202) {
      const via = h('x-trail-ip-via');
      const geo = h('x-trail-geo-src');
      const info = via || geo ? `ip via ${via || 'unknown'}, geo source ${geo || 'unknown'}` : new URL(api).origin !== origin ? 'sent straight to Trail, which reads the IP and location itself' : 'no ip or geo headers (a rewrite, or an older proxy)';
      const verdict = h('x-trail-proxy-status');
      // A v0.2.0 server also says invalid when the proxy sent no address.
      if (verdict === 'no-ip' || (verdict === 'invalid' && via === 'none')) push('event', false, "the site's server found no visitor IP, so visitors are recorded with your server's IP; set TRAIL_IP_HEADER to the header your host puts it in");
      else if (verdict === 'invalid') push('event', false, 'the crawl token was rejected (revoked or for another site); visitors are recorded with your server\'s IP');
      else {
        const why = via ? WEAK_IP[via] : undefined;
        push('event', why ? 'warn' : true, `accepted ${h('x-trail-accepted') ?? ''}`.trim() + `; ${info}${why ? `: ${why}; set TRAIL_IP_HEADER (Client IP in the README)` : ''}`);
      }
    } else if (r.status === 403) push('event', false, refused(r, api, `origin ${new URL(pageUrl).host} is not allowed for site ${site} (Trail → Settings → Websites)`));
    else if (r.status === 400) push('event', false, `Trail rejected the event: ${(await r.text()).trim() || '400'}`);
    else if (r.status === 503 && h('x-trail-error') === 'unsigned') push('event', false, 'TRAIL_SITE or TRAIL_CRAWL_TOKEN missing on the server');
    else if (r.status === 502 || r.status === 504) push('event', false, "the site's proxy cannot reach Trail");
    else push('event', false, `${api} answered ${r.status}`);
  } catch {
    push('event', false, `cannot post to ${api}`);
  }
  await robots(f, pageUrl, push);
  return checks;
}

async function robots(f: Get, pageUrl: string, push: (n: string, ok: boolean | 'warn', d: string) => void) {
  try {
    const r = await f(new URL('/robots.txt', pageUrl).href);
    if (!r.ok) return push('robots', true, `no robots.txt (${r.status})`);
    const blocked = robotsBlocking(await r.text());
    if (blocked.length) push('robots', 'warn', `robots.txt disallows ${blocked.length === AI_BOTS.length ? 'every AI crawler' : blocked.slice(0, 5).join(', ') + (blocked.length > 5 ? ` and ${blocked.length - 5} more` : '')}: they will not read your home page`);
    else push('robots', true, 'robots.txt does not block AI crawlers');
  } catch {
    push('robots', true, 'robots.txt not reachable');
  }
}
