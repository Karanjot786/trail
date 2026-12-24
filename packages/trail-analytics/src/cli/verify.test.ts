// @vitest-environment node
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { main, type Io } from './index';
import { verify } from './verify';

type Route = { status?: number; body?: string; headers?: Record<string, string> };
function mock(routes: Record<string, Route>) {
  const calls: { url: string; init?: RequestInit }[] = [];
  const f = (async (u: any, init?: RequestInit) => {
    const url = String(u);
    calls.push({ url, init });
    const key = Object.keys(routes).find((k) => (init?.method ?? 'GET') + ' ' + url === k) ?? Object.keys(routes).find((k) => url.endsWith(k));
    const r = key ? routes[key] : { status: 404 };
    return new Response(r.status === 204 ? null : (r.body ?? ''), { status: r.status ?? 200, headers: r.headers });
  }) as unknown as typeof fetch;
  return { f, calls };
}
const PAGE = 'https://shop.example.com/';
const TAG = `<html><head><script defer src="/t/t.js" data-site="plumb" data-api="/t/e"></script></head></html>`;
const JS = { headers: { 'content-type': 'application/javascript' }, body: '/*t*/' };
const base = (over: Record<string, Route> = {}) => ({
  '/': { body: TAG, headers: { 'content-type': 'text/html' } },
  '/t/t.js': JS,
  '/t/e': { status: 204, headers: { 'x-trail-accepted': '1', 'x-trail-ip-via': 'cf-connecting-ip', 'x-trail-geo-src': 'cloudflare' } },
  '/robots.txt': { body: 'User-agent: *\nAllow: /\n' },
  ...over,
});
const by = (cs: Awaited<ReturnType<typeof verify>>, n: string) => cs.find((c) => c.name === n)!;

it('verify and the install check know every prop of <Analytics> (#427)', () => {
  // Both take an object with a prop they do not know for another component's, and say Trail is not on the page.
  const read = (f: string) => readFileSync(new URL(f, import.meta.url), 'utf8');
  const props = Array.from(/export interface InjectProps \{\n([\s\S]*?)\n\}/.exec(read('../index.ts'))![1].matchAll(/^  (\w+)\??:/gm), (m) => m[1]);
  const inVerify = Array.from(/const PROPS = new Set\(\[([^\]]*)\]/.exec(read('./verify.ts'))![1].matchAll(/'(\w+)'/g), (m) => m[1]);
  const inCheck = Array.from(/var trailProps = map\[string\]bool\{([^}]*)\}/.exec(read('../../../../internal/install/script.go'))![1].matchAll(/"(\w+)": true/g), (m) => m[1]);
  expect(props).toContain('site');
  expect(inVerify).toEqual(expect.arrayContaining(props));
  expect(inCheck.sort()).toEqual(inVerify.sort());
});

describe('verify', () => {
  it('finds a server-rendered tag', async () => {
    const m = mock(base());
    const cs = await verify({ url: PAGE }, m.f);
    expect(by(cs, 'script').ok).toBe(true);
    expect(by(cs, 'script').detail).toContain('server-rendered tag');
    expect(cs.every((c) => c.ok === true)).toBe(true);
  });

  it('finds the Next component in the flight payload', async () => {
    const flight = `<html><script>self.__next_f.push([1,"{\\"site\\":\\"plumb\\",\\"src\\":\\"/t/t.js\\",\\"api\\":\\"/t/e\\"}"])</script></html>`;
    const m = mock(base({ '/': { body: flight } }));
    const cs = await verify({ url: PAGE }, m.f);
    expect(by(cs, 'script').ok).toBe(true);
    expect(by(cs, 'script').detail).toContain('added in the browser by <Analytics>');
    expect(by(cs, 'tracker').ok).toBe(true);
  });

  it('finds an unescaped flight payload', async () => {
    const flight = `<script>x = {"site":"plumb","src":"/t/t.p.js","api":"/t/e"}</script>`;
    const m = mock(base({ '/': { body: flight }, '/t/t.p.js': JS }));
    expect(by(await verify({ url: PAGE }, m.f), 'script').ok).toBe(true);
  });

  it('fails when there is no Trail script', async () => {
    const m = mock(base({ '/': { body: '<html></html>' } }));
    const c = by(await verify({ url: PAGE }, m.f), 'script');
    expect(c.ok).toBe(false);
    expect(c.detail).toContain('no Trail script found');
  });

  // #85, #427: every form a correct install ships in.
  describe('finds what each install ships', () => {
    /** The page a Next.js build serves for a component with these props (taken from Next 16.3.2), split into two chunks. */
    const flight = (props: object, name = 'Analytics') => {
      const rows = `4:I[60544,["/_next/static/chunks/a.js","/_next/static/chunks/b.js"],"${name}"]\n0:{"f":[["$","body",null,{"children":[["$","$L2",null,{}],["$","$L4",null,${JSON.stringify(props)}]]}]]}\n`;
      const at = rows.indexOf('"$L4"') + 20;
      const push = (t: string) => `<script>self.__next_f.push([1,${JSON.stringify(t)}])</script>`;
      return `<!DOCTYPE html><html><body>${push(rows.slice(0, at))}${push(rows.slice(at))}</body></html>`;
    };
    const run = async (html: string, routes: Record<string, Route> = {}, o: { site?: string; api?: string } = {}) => {
      const m = mock({ ...routes, '/robots.txt': { status: 404 }, '/': { body: html } });
      const cs = await verify({ url: PAGE, ...o }, m.f);
      const post = m.calls.find((c) => c.init?.method === 'POST');
      return { cs, post: post?.url, sent: post && JSON.parse(String(post.init!.body))[0].s };
    };
    const OK = { status: 204 };

    it.each<[string, object, string, string]>([
      ['only site, as the docs show', { site: 'plumb' }, '/_t/t.js', '/_t/e'],
      ['private mode', { site: 'plumb', mode: 'private' }, '/_t/t.p.js', '/_t/e'],
      ['mode before src', { site: 'plumb', mode: 'private', src: '/t/t.p.js', api: '/t/e' }, '/t/t.p.js', '/t/e'],
      ['src before site', { src: '/t/t.js', api: '/t/e', site: 'plumb' }, '/t/t.js', '/t/e'],
      ['the full build', { site: 'plumb', src: '/t/t.x.js', forms: true, api: '/t/e' }, '/t/t.x.js', '/t/e'],
      ['hash router', { site: 'plumb', hash: true }, '/_t/t.js', '/_t/e'],
      ['query pageviews', { site: 'plumb', query: true }, '/_t/t.js', '/_t/e'],
      ['props passed as undefined', { site: 'plumb', src: '$undefined', env: '$undefined' }, '/_t/t.js', '/_t/e'],
    ])('Next.js component: %s', async (_n, props, js, e) => {
      const r = await run(flight(props), { [js]: JS, [e]: OK });
      expect(r.cs.filter((c) => c.ok !== true)).toEqual([]);
      expect(r.post).toBe('https://shop.example.com' + e);
      expect(r.sent).toBe('plumb');
    });

    it("does not take another component's site prop for Trail", async () => {
      for (const html of [flight({ site: 'x' }, 'Banner'), flight({ site: 'x', theme: 'dark' }), `<script src="https://cdn.example.org/client.js" data-site="X"></script>`]) {
        expect(by((await run(html, { '/t/t.js': JS })).cs, 'script').ok).toBe(false);
      }
    });

    const loader = (site: string, src: string, api: string) =>
      `<script>(function(){if(document.querySelector('script[data-trail]'))return;var s=document.createElement('script');s.defer=true;s.src=${JSON.stringify(src)};s.setAttribute('data-trail','');s.dataset.site=${JSON.stringify(site)};s.dataset.api=${JSON.stringify(api)};document.head.appendChild(s)})();</script>`;
    it('Astro loader, first-party and straight from Trail', async () => {
      const own = await run(loader('blog', '/t/t.js', '/t/e/'), { '/t/t.js': JS, '/t/e/': OK });
      expect(own.cs.every((c) => c.ok === true)).toBe(true);
      expect(own.post).toBe('https://shop.example.com/t/e/');
      expect(own.sent).toBe('blog');
      const direct = await run(loader('blog', 'https://trail.example.net/_t/t.js', 'https://trail.example.net/_t/e'), { 'trail.example.net/_t/t.js': JS, 'trail.example.net/_t/e': OK });
      expect(direct.cs.every((c) => c.ok === true)).toBe(true);
      expect(direct.post).toBe('https://trail.example.net/_t/e');
    });
    it('a hand-written loader that uses setAttribute', async () => {
      const r = await run(`<script>(function(){var s=d.createElement("script");s.defer=true;s.src="/_t/t.js";s.setAttribute("data-site","skills");s.setAttribute("data-api","/_t/e");d.head.appendChild(s)})();</script>`, { '/_t/t.js': JS, '/_t/e': OK });
      expect(r.cs.every((c) => c.ok === true)).toBe(true);
      expect(r.sent).toBe('skills');
    });
    it('Astro loader built without TRAIL_SITE', async () => {
      const c = by((await run(loader('', '/t/t.js', '/t/e'), { '/t/t.js': JS })).cs, 'script');
      expect(c.ok).toBe(false);
      expect(c.detail).toContain('no site id');
    });

    const PAGES = `<html><head><link rel="preload" as="script" href="/_next/static/chunks/x.js"/></head><body><script id="__NEXT_DATA__" type="application/json">{}</script><script src="/_next/static/chunks/pages/_app-1.js" defer=""></script></body></html>`;
    const SDK = { body: 'const M="data-trail-sdk";' };
    it('a component in client code (Pages Router, React) is a warning, not a failure', async () => {
      const r = await run(PAGES, { '/pages/_app-1.js': SDK, '/_t/t.js': JS });
      expect(by(r.cs, 'script')).toMatchObject({ ok: 'warn' });
      expect(by(r.cs, 'tracker')).toMatchObject({ ok: true, detail: 'https://shop.example.com/_t/t.js served' });
      expect(by(r.cs, 'event')).toMatchObject({ ok: 'warn', detail: expect.stringContaining('--site') });
      expect(r.post).toBeUndefined();
      const direct = await run(PAGES, { '/pages/_app-1.js': SDK }); // tracker straight from Trail: the address is not known
      expect(direct.cs.some((c) => c.ok === false)).toBe(false);
    });
    it('without the SDK in the page scripts it still fails', async () => {
      const c = by((await run(PAGES, { '/pages/_app-1.js': { body: '1' }, '/t/t.js': JS })).cs, 'script');
      expect(c.ok).toBe(false);
      expect(c.detail).toContain('--site');
    });
    it('--site finds the default /_t/ path and --api names another one', async () => {
      const r = await run(PAGES, { '/_t/t.js': JS, '/_t/e': OK }, { site: 'plumb' });
      expect(r.cs.some((c) => c.ok === false)).toBe(false);
      expect(r.post).toBe('https://shop.example.com/_t/e');
      const d = await run(PAGES, { 'trail.example.net/_t/t.js': JS, 'trail.example.net/_t/e': OK }, { site: 'plumb', api: 'https://trail.example.net/_t/e' });
      expect(by(d.cs, 'tracker')).toMatchObject({ ok: true, detail: 'https://trail.example.net/_t/t.js served' });
      expect(d.cs.some((c) => c.ok === false)).toBe(false);
    });
  });

  it('posts a w:1 env:verify event to the api with origin and referer', async () => {
    const m = mock(base());
    await verify({ url: PAGE }, m.f);
    const post = m.calls.find((c) => c.init?.method === 'POST')!;
    expect(post.url).toBe('https://shop.example.com/t/e');
    const h = post.init!.headers as Record<string, string>;
    expect(h.origin).toBe('https://shop.example.com');
    expect(h.referer).toBe(PAGE);
    expect(h['content-type']).toBe('text/plain;charset=UTF-8');
    const [ev] = JSON.parse(String(post.init!.body));
    expect(ev).toMatchObject({ s: 'plumb', t: 'event', n: 'trail_verify', u: PAGE, env: 'verify', w: 1, m: 'f' });
    expect(ev.a).toMatch(/^verify[a-z0-9]{12}$/);
  });

  it('sends a Chrome user agent and accept text/html on every request', async () => {
    const m = mock(base());
    await verify({ url: PAGE }, m.f);
    for (const c of m.calls) {
      const h = c.init!.headers as Record<string, string>;
      expect(h['user-agent']).toMatch(/Chrome\//);
      expect(h.accept).toBe('text/html');
    }
  });

  it('--site and --api override what the page says', async () => {
    const m = mock(base({ '/x/e': { status: 204 } }));
    await verify({ url: PAGE, site: 'other', api: '/x/e' }, m.f);
    const post = m.calls.find((c) => c.init?.method === 'POST')!;
    expect(post.url).toBe('https://shop.example.com/x/e');
    expect(JSON.parse(String(post.init!.body))[0].s).toBe('other');
  });

  it('reports the stub tracker as TRAIL_URL missing', async () => {
    const m = mock(base({ '/t/t.js': { ...JS, headers: { 'content-type': 'application/javascript', 'x-trail-error': 'no-url' } } }));
    const c = by(await verify({ url: PAGE }, m.f), 'tracker');
    expect(c.ok).toBe(false);
    expect(c.detail).toContain('TRAIL_URL is not set on the server');
  });

  it('reports 403 origin, through the proxy and from Trail itself', async () => {
    for (const headers of [{ 'x-trail-proxy-status': 'ok', 'x-trail-ip-via': 'vercel' }, { 'access-control-expose-headers': 'X-Trail-K', server: 'cloudflare' }] as Record<string, string>[]) {
      const c = by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 403, headers } })).f), 'event');
      expect(c.ok).toBe(false);
      expect(c.detail).toBe('origin shop.example.com is not allowed for site plumb (Trail → Settings → Websites)');
    }
  });

  it('a 403 that does not come from Trail names the firewall first (#113)', async () => {
    const at = async (headers: Record<string, string>) => by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 403, headers } })).f), 'event');
    const elb = await at({ server: 'awselb/2.0' });
    expect(elb.ok).toBe(false);
    expect(elb.detail).toMatch(/^https:\/\/shop\.example\.com\/t\/e answered 403 \(server: awselb\/2\.0\) without Trail's own headers: a firewall/);
    // through the site's proxy, but something in front of Trail answered
    expect((await at({ 'x-trail-ip-via': 'vercel', 'x-trail-geo-src': 'vercel' })).detail).toContain('in front of the site or of Trail');
    expect((await at({ server: 'cloudflare', 'cf-mitigated': 'challenge' })).detail).toContain('Cloudflare bot protection');
    expect((await at({ 'x-vercel-mitigated': 'deny' })).detail).toContain('Vercel bot protection');
  });

  it('reports 400 body, 503 unsigned and 502', async () => {
    expect(by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 400, body: 'bad site' } })).f), 'event').detail).toContain('bad site');
    expect(by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 503, headers: { 'x-trail-error': 'unsigned' } } })).f), 'event').detail).toContain('TRAIL_SITE or TRAIL_CRAWL_TOKEN missing on the server');
    expect(by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 502 } })).f), 'event').detail).toContain("the site's proxy cannot reach Trail");
  });

  it('reports a revoked token from x-trail-proxy-status', async () => {
    const m = mock(base({ '/t/e': { status: 204, headers: { 'x-trail-proxy-status': 'invalid', 'x-trail-ip-via': 'x', 'x-trail-geo-src': 'y' } } }));
    const c = by(await verify({ url: PAGE }, m.f), 'event');
    expect(c.ok).toBe(false);
    expect(c.detail).toContain('the crawl token was rejected (revoked or for another site); visitors are recorded with your server');
  });

  it('explains an answer without ip and geo headers by the way the event went (useanytools)', async () => {
    const tag = (h: string) => `<script defer src="${h}/_t/t.js" data-site="plumb" data-api="${h}/_t/e"></script>`;
    const at = async (h: string) => by(await verify({ url: PAGE }, mock({ '/_t/t.js': JS, '/_t/e': { status: 204 }, '/robots.txt': { status: 404 }, '/': { body: tag(h) } }).f), 'event');
    expect(await at('https://stats.example.net')).toMatchObject({ ok: true, detail: expect.stringContaining('straight to Trail') });
    expect(await at('')).toMatchObject({ ok: true, detail: expect.stringContaining('a rewrite, or an older proxy') });
  });

  it('does not blame the token when the proxy found no visitor IP (#96)', async () => {
    for (const status of ['no-ip', 'invalid']) {
      const c = by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 204, headers: { 'x-trail-proxy-status': status, 'x-trail-ip-via': 'none' } } })).f), 'event');
      expect(c.ok).toBe(false);
      expect(c.detail).toContain('TRAIL_IP_HEADER');
      expect(c.detail).not.toContain('token');
    }
  });

  it('a missing x-trail-proxy-status is not an error', async () => {
    const c = by(await verify({ url: PAGE }, mock(base()).f), 'event');
    expect(c.ok).toBe(true);
    expect(c.detail).toContain('ip via cf-connecting-ip, geo source cloudflare');
  });

  it('names an empty geo source, which the proxy sends without edge location', async () => {
    const c = by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 204, headers: { 'x-trail-ip-via': 'header', 'x-trail-geo-src': '' } } })).f), 'event');
    expect(c.detail).toContain('ip via header, geo source unknown');
  });

  it('warns when the ip may not be the visitor\'s, and says what to set', async () => {
    for (const via of ['xff', 'none', 'private', 'socket-xff']) {
      const c = by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 204, headers: { 'x-trail-ip-via': via, 'x-trail-geo-src': 'none' } } })).f), 'event');
      expect(c.ok, via).toBe('warn');
      expect(c.detail).toContain('TRAIL_IP_HEADER');
    }
    for (const via of ['vercel', 'cloudflare', 'header', 'socket']) {
      expect(by(await verify({ url: PAGE }, mock(base({ '/t/e': { status: 204, headers: { 'x-trail-ip-via': via } } })).f), 'event').ok, via).toBe(true);
    }
  });

  it('reports a Cloudflare challenge', async () => {
    const m = mock(base({ '/': { status: 403, headers: { server: 'cloudflare', 'cf-mitigated': 'challenge' } } }));
    const cs = await verify({ url: PAGE }, m.f);
    expect(cs).toHaveLength(1);
    expect(cs[0].ok).toBe(false);
    expect(cs[0].detail).toContain('Cloudflare bot protection blocked the check');
    expect(cs[0].detail).toMatch(/--site.*--user-agent/);
  });

  // #114
  it('with --site a blocked page does not stop the other checks', async () => {
    for (const headers of [{ server: 'cloudflare', 'cf-mitigated': 'challenge' }, { 'x-vercel-mitigated': 'challenge' }] as Record<string, string>[]) {
      const cs = await verify({ url: PAGE, site: 'plumb' }, mock(base({ '/': { status: 403, headers } })).f);
      expect(cs.map((c) => [c.name, c.ok])).toEqual([['page', 'warn'], ['script', 'warn'], ['tracker', true], ['event', true], ['robots', true]]);
      expect(cs[1].detail).toContain('the page could not be read');
    }
  });
  it('a page that really fails still stops the check', async () => {
    const cs = await verify({ url: PAGE, site: 'plumb' }, mock(base({ '/': { status: 500 } })).f);
    expect(cs).toEqual([{ name: 'page', ok: false, detail: expect.stringContaining('answered 500') }]);
  });
  it('--user-agent is sent on every request', async () => {
    // agentskills.in: a rule that challenges Chrome 100 to 135
    const m = mock(base());
    const f = (async (u: any, init: any) => {
      const v = Number(/Chrome\/(\d+)/.exec(init.headers['user-agent'])?.[1]);
      return v >= 100 && v <= 135 ? new Response(null, { status: 403, headers: { server: 'cloudflare', 'cf-mitigated': 'challenge' } }) : m.f(u, init);
    }) as unknown as typeof fetch;
    expect((await verify({ url: PAGE }, f)).every((c) => c.ok === true)).toBe(true);
    const out: string[] = [];
    const io: Io = { stdout: (s) => out.push(s), stderr: (s) => out.push(s), isTTY: false, ask: async () => false, spawn: async () => 0, env: {}, readStdin: async () => '', askSecret: async () => '', fetch: m.f };
    m.calls.length = 0;
    expect(await main(['verify', '--url', PAGE, '--user-agent', 'My Browser/1'], io)).toBe(0);
    expect(m.calls.length).toBeGreaterThan(3);
    for (const c of m.calls) expect((c.init!.headers as Record<string, string>)['user-agent']).toBe('My Browser/1');
  });

  it('warns on robots Disallow for GPTBot', async () => {
    const m = mock(base({ '/robots.txt': { body: 'User-agent: GPTBot\nDisallow: /\n\nUser-agent: *\nAllow: /\n' } }));
    const c = by(await verify({ url: PAGE }, m.f), 'robots');
    expect(c.ok).toBe('warn');
    expect(c.detail).toContain('GPTBot');
  });

  // #86
  it.each<[string, string, 'warn' | true, string]>([
    ['the * group blocks all', 'User-agent: *\nDisallow: /', 'warn', 'every AI crawler'],
    ['a wildcard rule', 'User-agent: GPTBot\nDisallow: /*', 'warn', 'GPTBot'],
    ['bots outside the old list of four', 'User-agent: OAI-SearchBot\nUser-agent: CCBot\nUser-agent: Bytespider\nDisallow: /', 'warn', 'OAI-SearchBot, Bytespider, CCBot'],
    ['Google-Extended', 'User-agent: Google-Extended\nDisallow: /', 'warn', 'Google-Extended'],
    ['two groups for one bot', 'User-agent: GPTBot\nDisallow: /a\n\nUser-agent: gptbot\nDisallow: /', 'warn', 'GPTBot'],
    ['only paths below the root', 'User-agent: *\nDisallow: /admin\nDisallow: /*.pdf$\nDisallow:', true, 'does not block'],
    ['Allow wins a tie', 'User-agent: GPTBot\nDisallow: /\nAllow: /', true, 'does not block'],
    ['the longer rule wins', 'User-agent: *\nDisallow: /\nAllow: /$', true, 'does not block'],
    ['a rule with regex characters', 'User-agent: *\nDisallow: /(\nDisallow: /[a', true, 'does not block'],
  ])('robots: %s', async (_n, body, ok, text) => {
    const c = by(await verify({ url: PAGE }, mock(base({ '/robots.txt': { body } })).f), 'robots');
    expect(c.ok).toBe(ok);
    expect(c.detail).toContain(text);
  });
  it("robots: a bot's own group replaces the * group", async () => {
    const c = by(await verify({ url: PAGE }, mock(base({ '/robots.txt': { body: 'User-agent: *\nDisallow: /\n\nUser-agent: GPTBot\nAllow: /\n' } })).f), 'robots');
    expect(c.ok).toBe('warn');
    expect(c.detail).not.toContain('GPTBot');
    expect(c.detail).toContain('more');
  });

  it('robots: an allow-all file is ok, a missing file is ok', async () => {
    expect(by(await verify({ url: PAGE }, mock(base()).f), 'robots').ok).toBe(true);
    expect(by(await verify({ url: PAGE }, mock(base({ '/robots.txt': { status: 404 } })).f), 'robots').ok).toBe(true);
  });
});

describe('main verify', () => {
  const io = (f: typeof fetch) => {
    const out: string[] = [];
    const err: string[] = [];
    const i: Io = { stdout: (s) => out.push(s), stderr: (s) => err.push(s), isTTY: false, ask: async () => false, spawn: async () => 0, env: {}, readStdin: async () => '', askSecret: async () => '', fetch: f };
    return { i, out, err };
  };
  it('exit code 0 when all ok, 1 on any FAIL, prints ok/warn/FAIL lines', async () => {
    const good = io(mock(base()).f);
    expect(await main(['verify', '--url', PAGE], good.i)).toBe(0);
    expect(good.out.join('')).toMatch(/^ok\s+page/m);
    const bad = io(mock(base({ '/t/e': { status: 403 } })).f);
    expect(await main(['verify', '--url', PAGE], bad.i)).toBe(1);
    expect(bad.out.join('')).toMatch(/^FAIL\s+event/m);
  });
  it('--json prints the checks array', async () => {
    const r = io(mock(base()).f);
    await main(['verify', '--url', PAGE, '--json'], r.i);
    const j = JSON.parse(r.out.join(''));
    expect(j.map((c: any) => c.name)).toEqual(['page', 'script', 'tracker', 'event', 'robots']);
  });
  it('needs --url', async () => {
    const r = io(mock(base()).f);
    expect(await main(['verify'], r.i)).toBe(1);
    expect(r.err.join('')).toContain('--url');
  });
});
