// @vitest-environment node
import { readFileSync } from 'node:fs';
import ts from 'typescript';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as crawl from './crawl';

const page = (p: string) => readFileSync(new URL(`../../../site/docs/${p}`, import.meta.url), 'utf8');

/** The hook as the docs print it, compiled and loaded. */
function svelteHook() {
  const md = page('add/sveltekit.md');
  const src = /```ts \[src\/hooks\.server\.ts\]\n([\s\S]*?)```/.exec(md)![1];
  const js = ts.transpileModule(src, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText;
  const mods: Record<string, unknown> = {
    '$env/dynamic/private': { env: { TRAIL_URL: 'https://stats.example.com', TRAIL_SITE: 'mysite', TRAIL_CRAWL_TOKEN: 'tk_0123456789abcdef' } },
    'trail-analytics/crawl': crawl,
  };
  const out: { handle?: (a: unknown) => Promise<Response> } = {};
  new Function('require', 'exports', js)((m: string) => mods[m], out);
  const base = /inject\(\{[^}]*src: '([^']*)\/t\.js'/.exec(md)?.[1] ?? '/_t';
  return { handle: out.handle!, base };
}

describe('the SvelteKit hook in the docs (#336)', () => {
  afterEach(() => vi.unstubAllGlobals());
  const event = (path: string, init?: RequestInit) => {
    const request = new Request('https://shop.example.com' + path, init);
    return { event: { url: new URL(request.url), request, getClientAddress: () => '203.0.113.7' }, resolve: async () => new Response('page') };
  };

  it('sends no cookies or credentials, and the visitor IP signed', async () => {
    const up = vi.fn(async (_u: string, _i?: RequestInit) => new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', up);
    const { handle, base } = svelteHook();
    const res = await handle(event(base + '/e', { method: 'POST', body: '[{"s":"mysite"}]', headers: { cookie: 'session=secret', authorization: 'Basic c2VjcmV0', origin: 'https://shop.example.com', 'content-type': 'text/plain' } }));
    expect(res.status).toBe(204);
    expect(String(up.mock.calls[0][0])).toBe('https://stats.example.com/_t/e');
    const h = new Headers(up.mock.calls[0][1]!.headers);
    expect(h.get('cookie')).toBeNull();
    expect(h.get('authorization')).toBeNull();
    expect(h.get('origin')).toBe('https://shop.example.com');
    expect(h.get('x-trail-ip')).toBe('203.0.113.7');
    expect(h.get('x-trail-proxy')).toMatch(/^v1;/);
  });

  it('serves a script the browser can read', async () => {
    // fetch() has already unpacked the body; passing its content-encoding on breaks the script.
    vi.stubGlobal('fetch', async () => new Response('/*t*/', { headers: { 'content-type': 'text/javascript', 'content-encoding': 'gzip', 'content-length': '999' } }));
    const { handle, base } = svelteHook();
    const res = await handle(event(base + '/t.js'));
    expect(await res.text()).toBe('/*t*/');
    expect(res.headers.get('content-encoding')).toBeNull();
    expect(res.headers.get('content-length')).toBeNull();
  });

  it('leaves other pages alone', async () => {
    const { handle } = svelteHook();
    for (const p of ['/', '/t/shirts', '/t/e/x']) expect(await (await handle(event(p))).text()).toBe('page');
  });
});

it('the nginx and Caddy recipes drop cookies and credentials (#336)', () => {
  const md = page('install/rewrites.md');
  const block = (name: string) => new RegExp('```\\w+ \\[' + name + '\\]\\n([\\s\\S]*?)```').exec(md)![1];
  expect(block('nginx')).toMatch(/proxy_set_header Cookie "";/);
  expect(block('nginx')).toMatch(/proxy_set_header Authorization "";/);
  expect(block('Caddy')).toMatch(/header_up -Cookie\n/);
  expect(block('Caddy')).toMatch(/header_up -Authorization\n/);
});
