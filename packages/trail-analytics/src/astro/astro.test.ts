// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import trail from './index';
import { onRequest } from './middleware';

function setup(output: 'static' | 'server', opts?: Parameters<typeof trail>[0], extra: Record<string, unknown> = {}, command: 'dev' | 'build' = 'build', root?: URL) {
  const calls = { mw: [] as any[], routes: [] as any[], scripts: [] as [string, string][], warn: [] as string[], updates: [] as any[] };
  const integ = trail(opts);
  integ.hooks['astro:config:setup']!({
    command,
    config: { output, ...(root ? { root } : {}), ...extra },
    updateConfig: (c: any) => calls.updates.push(c),
    addMiddleware: (m: any) => calls.mw.push(m),
    injectRoute: (r: any) => calls.routes.push(r),
    injectScript: (stage: string, code: string) => calls.scripts.push([stage, code]),
    logger: { warn: (m: string) => calls.warn.push(m), info: () => {} },
  } as any);
  return calls;
}

describe('astro integration', () => {
  afterEach(() => vi.unstubAllEnvs());

  it('server output adds the middleware once, pre, and a first-party loader', () => {
    const c = setup('server', { site: 'demo' });
    expect(integName()).toBe('trail-analytics');
    expect(c.mw).toEqual([{ entrypoint: 'trail-analytics/astro/middleware', order: 'pre' }]);
    expect(c.scripts).toHaveLength(1);
    const [stage, code] = c.scripts[0];
    expect(stage).toBe('head-inline');
    expect(code).toContain('"demo"');
    expect(code).toContain('"/t/t.js"');
    expect(code).toContain('"/t/e"');
    expect(c.warn).toEqual([]);
  });

  it('server output gives /t/* routes of their own, so a prerendered 404 page does not answer them', () => {
    expect(setup('server', { site: 'demo' }).routes).toEqual(
      ['/t/t.js', '/t/t.x.js', '/t/t.p.js', '/t/e'].map((pattern) => ({ pattern, entrypoint: 'trail-analytics/astro/route', prerender: false })),
    );
    expect(setup('static', { site: 'demo', url: 'https://trail.example' }).routes).toEqual([]);
    expect(setup('static', { site: 'demo', url: 'https://trail.example' }, { adapter: { name: '@astrojs/node' } }).routes).toEqual([]);
  });

  it('static output adds no middleware, loads Trail directly and warns', () => {
    const c = setup('static', { site: 'demo', url: 'https://trail.example/' });
    expect(c.mw).toEqual([]);
    const code = c.scripts[0][1];
    expect(code).toContain('"https://trail.example/_t/t.js"');
    expect(code).toContain('"https://trail.example/_t/e"');
    expect(c.warn.some((w) => w.includes('Static Astro sites never run middleware at request time'))).toBe(true);
  });

  it("trailingSlash 'always' posts to /t/e/, which is not redirected", () => {
    expect(setup('server', { site: 'demo' }, { trailingSlash: 'always' }).scripts[0][1]).toContain('s.dataset.api="/t/e/"');
    expect(setup('server', { site: 'demo' }, { trailingSlash: 'never' }).scripts[0][1]).toContain('s.dataset.api="/t/e"');
    expect(setup('static', { site: 'demo', url: 'https://trail.example' }, { trailingSlash: 'always' }).scripts[0][1]).toContain('s.dataset.api="https://trail.example/_t/e"');
  });

  it('puts the base in front of the paths, where the routes are', () => {
    for (const base of ['/docs', '/docs/', 'docs']) expect(setup('server', { site: 'demo' }, { base }).scripts[0][1]).toContain('s.src="/docs/t/t.js"');
    expect(setup('server', { site: 'demo' }, { base: '/docs', trailingSlash: 'always' }).scripts[0][1]).toContain('s.dataset.api="/docs/t/e/"');
    expect(setup('server', { site: 'demo' }, { base: '/' }).scripts[0][1]).toContain('s.src="/t/t.js"');
    expect(setup('static', { site: 'demo', url: 'https://trail.example' }, { base: '/docs' }).scripts[0][1]).toContain('s.src="https://trail.example/_t/t.js"');
  });

  it('static output with an adapter adds the middleware for on-demand routes and keeps the direct script', () => {
    const c = setup('static', { site: 'demo', url: 'https://trail.example' }, { adapter: { name: '@astrojs/node' } });
    expect(c.mw).toEqual([{ entrypoint: 'trail-analytics/astro/middleware', order: 'pre' }]);
    expect(c.scripts[0][1]).toContain('"https://trail.example/_t/t.js"');
    expect(c.warn.join()).toContain('prerender = false');
    expect(c.warn.join()).not.toContain('never run middleware');
  });

  it('static output without a url warns about TRAIL_URL too', () => {
    const c = setup('static', { site: 'demo' });
    expect(c.warn).toHaveLength(2);
    expect(c.warn.some((w) => w.includes('TRAIL_URL'))).toBe(true);
  });

  it('trusts the declared site host so same-origin beacons pass the origin check', () => {
    const c = setup('server', { site: 'demo' }, { site: 'https://shop.example:8443/', adapter: { name: '@astrojs/node' } });
    expect(c.updates).toEqual([{ security: { allowedDomains: [{ protocol: 'https', hostname: 'shop.example', port: '8443' }] } }]);
    expect(c.warn).toEqual([]);
  });

  it('leaves configured allowedDomains alone and warns on node without a site', () => {
    expect(setup('server', { site: 'demo' }, { site: 'https://a.example', security: { allowedDomains: [{ hostname: 'b' }] } }).updates).toEqual([]);
    const c = setup('server', { site: 'demo' }, { adapter: { name: '@astrojs/node' } });
    expect(c.updates).toEqual([]);
    expect(c.warn.join()).toContain('allowedDomains');
  });

  it('hash puts data-hash on the injected script, for hash routers (#342)', () => {
    expect(setup('server', { site: 'demo', hash: true }).scripts[0][1]).toContain("s.dataset.hash=''");
    expect(setup('server', { site: 'demo' }).scripts[0][1]).not.toContain('dataset.hash');
  });

  it('reads the site from TRAIL_SITE when not given', () => {
    vi.stubEnv('TRAIL_SITE', 'envsite');
    expect(setup('server').scripts[0][1]).toContain('"envsite"');
  });
});

const integName = () => trail().name;

describe('astro middleware', () => {
  const fetchMock = vi.fn();
  beforeEach(() => {
    fetchMock.mockReset().mockResolvedValue(new Response(null, { status: 202 }));
    vi.stubGlobal('fetch', fetchMock);
    vi.stubEnv('TRAIL_URL', 'https://trail.example');
    vi.stubEnv('TRAIL_SITE', 'demo');
    vi.stubEnv('TRAIL_CRAWL_TOKEN', 'tk_abcdefghijklmnop');
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.unstubAllEnvs();
  });
  const ctx = (path: string, ua: string, init: RequestInit = {}, locals: any = {}) => ({
    request: new Request('https://site.example' + path, { ...init, headers: { 'user-agent': ua, host: 'site.example', ...(init.headers as any) } }),
    locals,
  });

  it('reports GPTBot with the real status from next()', async () => {
    const res = await onRequest(ctx('/gone', 'GPTBot/1.2') as any, async () => new Response('x', { status: 404 }));
    expect(res!.status).toBe(404);
    await new Promise((r) => setTimeout(r, 0));
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toMatchObject({ path: '/gone', status: 404 });
  });

  it('middleware serves the stub without TRAIL_URL', async () => {
    vi.stubEnv('TRAIL_URL', '');
    const next = vi.fn();
    const res = await onRequest(ctx('/t/t.js', 'Mozilla/5.0 Chrome/131') as any, next);
    expect(res.status).toBe(200);
    expect(res.headers.get('x-trail-error')).toBe('no-url');
    expect(next).not.toHaveBeenCalled();
  });

  it('uses the Cloudflare waitUntil and env when present', async () => {
    const waitUntil = vi.fn();
    vi.stubEnv('TRAIL_URL', '');
    await onRequest(ctx('/', 'GPTBot/1.2', {}, { runtime: { ctx: { waitUntil }, env: { TRAIL_URL: 'https://cf.example', TRAIL_CRAWL_TOKEN: 't', TRAIL_SITE: 's' } } }) as any, async () => new Response('ok'));
    expect(waitUntil).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0][0]).toBe('https://cf.example/api/v1/crawls?site=s');
  });

  it('forwards POST /t/e signed with the body intact and skips next()', async () => {
    const next = vi.fn();
    const res = await onRequest(ctx('/t/e', 'Chrome', { method: 'POST', body: '[{"s":"demo"}]' }, { runtime: { cf: { country: 'IN', regionCode: 'KA', city: 'Bengaluru' } } }) as any, next);
    expect(next).not.toHaveBeenCalled();
    expect(res!.status).toBe(202);
    const init = fetchMock.mock.calls[0][1];
    expect(new TextDecoder().decode(init.body)).toBe('[{"s":"demo"}]');
    const h = new Headers(init.headers);
    expect(h.get('x-trail-geo')).toBe('IN|KA|Bengaluru');
    expect(h.get('x-trail-geo-src')).toBe('cloudflare');
    expect(h.get('x-trail-proxy')).toMatch(/^v1;k=/);
  });

  // What createLocals() of @astrojs/cloudflare 13 to 15 passes (dist/utils/cf-helpers.js).
  const cf13Locals = (cfContext: object) => {
    const gone = (k: string) => ({ get: () => { throw new Error(`Astro.locals.runtime.${k} has been removed in Astro v6.`); } });
    return Object.defineProperty({ cfContext }, 'runtime', { enumerable: false, value: Object.defineProperties({}, { env: gone('env'), cf: gone('cf'), caches: gone('caches'), ctx: gone('ctx') }) });
  };

  it('works when locals.runtime throws (@astrojs/cloudflare 13 and later)', async () => {
    const pending: Promise<unknown>[] = [];
    // waitUntil of a real ExecutionContext needs its own `this`
    const cfContext = { waitUntil(this: unknown, p: Promise<unknown>) { if (this !== cfContext) throw new TypeError('Illegal invocation'); pending.push(p); } };
    const page = await onRequest(ctx('/', 'Mozilla/5.0 Chrome/159', {}, cf13Locals(cfContext)) as any, async () => new Response('ok'));
    expect(await page.text()).toBe('ok');
    await onRequest(ctx('/', 'GPTBot/1.2', {}, cf13Locals(cfContext)) as any, async () => new Response('ok'));
    expect(pending).toHaveLength(1);
    const c = ctx('/t/e', 'Chrome', { method: 'POST', body: '[]', headers: { 'cf-connecting-ip': '49.36.1.2' } }, cf13Locals(cfContext));
    Object.assign(c.request, { cf: { country: 'IN', regionCode: 'KA', city: 'Bengaluru' } });
    expect((await onRequest(c as any, vi.fn())).status).toBe(202);
    const h = new Headers(fetchMock.mock.calls.at(-1)![1].headers);
    expect(h.get('x-trail-geo')).toBe('IN|KA|Bengaluru');
    expect(h.get('x-trail-ip')).toBe('49.36.1.2');
  });

  it('uses clientAddress when no header names the visitor, and survives its throwing getter', async () => {
    const post = () => ctx('/t/e', 'Chrome', { method: 'POST', body: '[]' });
    await onRequest({ ...post(), clientAddress: '49.36.1.2' } as any, vi.fn());
    expect(new Headers(fetchMock.mock.calls[0][1].headers).get('x-trail-ip')).toBe('49.36.1.2');
    const c = Object.defineProperty(post(), 'clientAddress', { get: () => { throw new Error('ClientAddressNotAvailable'); } });
    expect((await onRequest(c as any, vi.fn())).status).toBe(202);
  });

  it('names clientAddress for a crawler, but not when it is a balancer that every visitor shares', async () => {
    for (const [clientAddress, want] of [['49.36.1.2', '49.36.1.2'], ['10.0.0.1', undefined]]) {
      fetchMock.mockClear();
      await onRequest({ ...ctx('/', 'GPTBot/1.2'), clientAddress } as any, async () => new Response('ok'));
      expect(JSON.parse(fetchMock.mock.calls[0][1].body).ip).toBe(want);
    }
  });

  it('does nothing while a page is prerendered', async () => {
    const c = { ...ctx('/', 'GPTBot/1.2'), isPrerendered: true };
    expect(await (await onRequest(c as any, async () => new Response('built'))).text()).toBe('built');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('serves /t/t.js in dev when a prerendered 404 page matched it', async () => {
    const next = vi.fn();
    fetchMock.mockResolvedValue(new Response('js', { status: 200 }));
    const res = await onRequest({ ...ctx('/t/t.js', 'Mozilla/5.0 Chrome/159'), isPrerendered: true } as any, next);
    expect(res.status).toBe(200);
    expect(next).not.toHaveBeenCalled();
  });

  it('the /t/* route forwards without the middleware too', async () => {
    const { ALL, prerender } = await import('./route');
    expect(prerender).toBe(false);
    expect((await ALL(ctx('/t/e', 'Chrome', { method: 'POST', body: '[]' }) as any)).status).toBe(202);
    expect((await ALL(ctx('/t/other', 'Chrome') as any)).status).toBe(404);
  });

  it('serves /t/* below a base, and does not report it as a page', async () => {
    const { ALL } = await import('./route');
    const c = ctx('/docs/t/e/', 'GPTBot/1.2', { method: 'POST', body: '[{"s":"demo"}]' }) as any;
    expect((await onRequest(c, () => ALL(c))).status).toBe(202);
    await new Promise((r) => setTimeout(r, 0));
    expect(fetchMock.mock.calls.map((x) => x[0])).toEqual(['https://trail.example/_t/e']);
  });

  // `next` is the site's own middleware here. Astro 5 and later name the route without the base; Astro 4 and an edge middleware do not.
  it.each([['Astro 5 and later', undefined], ['Astro 4', {}], ['edge middleware', { routePattern: '' }]])('answers below a base before a login redirect of the site does (%s)', async (_n, unnamed) => {
    const login = vi.fn(async () => new Response(null, { status: 302, headers: { location: '/docs/login' } }));
    const ask = async (path: string, route: string, init: RequestInit = {}) =>
      (await onRequest({ ...ctx(path, 'Mozilla/5.0 Chrome/159', init), ...(unnamed ?? { routePattern: route }) } as any, login)).status;
    expect(await ask('/docs/t/t.js', '/t/t.js')).toBe(202);
    expect(await ask('/docs/t/e/', '/t/e', { method: 'POST', body: '[]' })).toBe(202);
    expect(login).not.toHaveBeenCalled();
    // a page of the site that only looks like it
    expect(await ask('/docs/glossary/t/e', '/glossary/[...term]')).toBe(302);
    if (!unnamed) expect(await ask('/docs/x/t/t.js', '/[...slug]')).toBe(302);
  });

  it('leaves people alone', async () => {
    await onRequest(ctx('/', 'Mozilla/5.0 Chrome/131') as any, async () => new Response('ok'));
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe('astro dev env', () => {
  it('loads TRAIL_ values from .env without overriding the environment', async () => {
    const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
    const { tmpdir } = await import('node:os');
    const { join } = await import('node:path');
    const { pathToFileURL } = await import('node:url');
    const { loadDevEnv } = await import('./index');
    const d = mkdtempSync(join(tmpdir(), 'astro-env-'));
    writeFileSync(join(d, '.env'), 'OTHER=1\nTRAIL_URL="https://from.file"\r\nTRAIL_SITE=filesite\n');
    vi.stubEnv('TRAIL_SITE', 'shell');
    vi.stubEnv('TRAIL_URL', '');
    loadDevEnv(pathToFileURL(d + '/'));
    expect(process.env.TRAIL_URL).toBe('https://from.file');
    expect(process.env.TRAIL_SITE).toBe('shell');
    expect(process.env.OTHER).toBeUndefined();
    vi.unstubAllEnvs();
    rmSync(d, { recursive: true });
  });
});

describe('astro build env', () => {
  afterEach(() => vi.unstubAllEnvs());
  it('astro static build reads TRAIL_URL from .env', async () => {
    const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
    const { tmpdir } = await import('node:os');
    const { join } = await import('node:path');
    const { pathToFileURL } = await import('node:url');
    const d = mkdtempSync(join(tmpdir(), 'astro-build-env-'));
    writeFileSync(join(d, '.env'), 'TRAIL_URL=https://from.env\nTRAIL_SITE=envsite\n');
    writeFileSync(join(d, '.env.development'), 'TRAIL_URL=https://dev.only\n');
    vi.stubEnv('TRAIL_URL', '');
    vi.stubEnv('TRAIL_SITE', '');
    const calls = setup('static', undefined, {}, 'build', pathToFileURL(d + '/'));
    expect(calls.scripts[0][1]).toContain('s.src="https://from.env/_t/t.js"');
    expect(calls.scripts[0][1]).toContain('s.dataset.site="envsite"');
    rmSync(d, { recursive: true });
  });

  it('build prefers .env.production over .env and never overrides process.env', async () => {
    const { mkdtempSync, writeFileSync, rmSync } = await import('node:fs');
    const { tmpdir } = await import('node:os');
    const { join } = await import('node:path');
    const { pathToFileURL } = await import('node:url');
    const { loadDevEnv } = await import('./index');
    const d = mkdtempSync(join(tmpdir(), 'astro-build-env2-'));
    writeFileSync(join(d, '.env'), 'TRAIL_URL=https://base\nTRAIL_SITE=base\n');
    writeFileSync(join(d, '.env.production'), 'TRAIL_URL=https://prod\n');
    writeFileSync(join(d, '.env.production.local'), 'TRAIL_SITE=local\n');
    vi.stubEnv('TRAIL_URL', '');
    vi.stubEnv('TRAIL_SITE', 'shell');
    loadDevEnv(pathToFileURL(d + '/'), 'production');
    expect(process.env.TRAIL_URL).toBe('https://prod');
    expect(process.env.TRAIL_SITE).toBe('shell');
    rmSync(d, { recursive: true });
  });
});
