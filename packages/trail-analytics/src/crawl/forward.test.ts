// @vitest-environment node
import { createHash, createHmac } from 'node:crypto';
import { existsSync, readFileSync } from 'node:fs';
import { createServer, type RequestListener, type Server } from 'node:http';
import { connect, type AddressInfo } from 'node:net';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { edgeGeo, express, forward, proxySignature } from './index';

const TOKEN = 'tk_live_abcdefghijklmnop';
const opts = { url: 'https://trail.example', site: 'demo', token: TOKEN };

/** Independent §0.12 check, written from the spec with node:crypto. */
function expectedSig(site: string, t: string, ip: string, geo: string, src: string, host: string, body: string): string {
  const key = createHash('sha256').update(TOKEN).digest();
  const bodyHash = createHash('sha256').update(body).digest('hex');
  return createHmac('sha256', key).update(`v1\n${site}\n${t}\n${ip}\n${geo}\n${src}\n${host}\n${bodyHash}`).digest('hex');
}

function parseProxy(h: string | null) {
  const m = /^v1;k=([^;]+);t=(\d+);s=([0-9a-f]{64})$/.exec(h ?? '');
  if (!m) throw new Error('bad X-Trail-Proxy: ' + h);
  return { k: m[1], t: m[2], s: m[3] };
}

const beacon = (headers: Record<string, string> = {}, body = '[{"s":"demo","n":"pageview"}]', extra: object = {}) =>
  Object.assign(
    new Request('https://shop.example/t/e', {
      method: 'POST',
      body,
      headers: { host: 'shop.example', 'user-agent': 'UA', origin: 'https://shop.example', referer: 'https://shop.example/a', 'content-type': 'text/plain;charset=UTF-8', ...headers },
    }),
    extra,
  );

describe('edgeGeo', () => {
  it('reads Vercel headers and decodes the city', () => {
    const r = new Request('https://x/', { headers: { 'x-vercel-ip-country': 'BR', 'x-vercel-ip-country-region': 'SP', 'x-vercel-ip-city': 'S%C3%A3o%20Paulo' } });
    expect(edgeGeo(r)).toEqual({ country: 'BR', region: 'SP', city: 'São Paulo', source: 'vercel' });
  });
  it('prefers req.cf over headers', () => {
    const r = Object.assign(new Request('https://x/', { headers: { 'x-vercel-ip-country': 'BR' } }), { cf: { country: 'IN', regionCode: 'MH', city: 'Mumbai' } });
    expect(edgeGeo(r)).toEqual({ country: 'IN', region: 'MH', city: 'Mumbai', source: 'cloudflare' });
  });
  it('reads Netlify x-nf-geo', () => {
    const g = Buffer.from(JSON.stringify({ city: 'Pune', country: { code: 'IN', name: 'India' }, subdivision: { code: 'MH', name: 'Maharashtra' } })).toString('base64');
    expect(edgeGeo(new Request('https://x/', { headers: { 'x-nf-geo': g } }))).toEqual({ country: 'IN', region: 'MH', city: 'Pune', source: 'netlify' });
  });
  it('decodes a UTF-8 city in x-nf-geo', () => {
    const g = Buffer.from(JSON.stringify({ city: 'Łódź', country: { code: 'PL' } })).toString('base64');
    expect(edgeGeo(new Request('https://x/', { headers: { 'x-nf-geo': g } }))?.city).toBe('Łódź');
  });
  it('returns undefined with no edge data or a broken city', () => {
    expect(edgeGeo(new Request('https://x/'))).toBeUndefined();
    expect(edgeGeo(new Request('https://x/', { headers: { 'x-nf-geo': '!!notbase64' } }))).toBeUndefined();
    expect(edgeGeo(new Request('https://x/', { headers: { 'x-vercel-ip-country': 'US', 'x-vercel-ip-city': '%E0%A4%A' } }))?.city).toBe('');
  });
});

describe('forward', () => {
  const fetchMock = vi.fn();
  beforeEach(() => {
    fetchMock.mockReset().mockResolvedValue(new Response(null, { status: 202 }));
    vi.stubGlobal('fetch', fetchMock);
  });
  afterEach(() => vi.unstubAllGlobals());

  it('signs a beacon with edge geo per §0.12 and keeps the body', async () => {
    const body = '[{"s":"demo","n":"pageview","u":"https://shop.example/a"}]';
    const res = await forward(beacon({ 'x-vercel-ip-country': 'IN', 'x-vercel-ip-country-region': 'MH', 'x-vercel-ip-city': 'Navi%20Mumbai', 'x-real-ip': '49.36.1.2', 'x-forwarded-for': '49.36.1.2, 10.0.0.1' }, body), opts);
    expect(res.status).toBe(202);
    expect(await res.text()).toBe('');
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('https://trail.example/_t/e');
    expect(init.method).toBe('POST');
    const h = new Headers(init.headers);
    expect(new TextDecoder().decode(init.body)).toBe(body);
    expect(h.get('x-trail-ip')).toBe('49.36.1.2');
    expect(h.get('x-trail-geo')).toBe('IN|MH|Navi Mumbai');
    expect(h.get('x-trail-geo-src')).toBe('vercel');
    expect(h.get('x-trail-host')).toBe('shop.example');
    expect(h.get('origin')).toBe('https://shop.example');
    expect(h.get('referer')).toBe('https://shop.example/a');
    expect(h.get('user-agent')).toBe('UA');
    const p = parseProxy(h.get('x-trail-proxy'));
    expect(p.k).toBe(TOKEN.slice(0, 12));
    expect(Math.abs(Number(p.t) - Date.now() / 1000)).toBeLessThan(5);
    expect(p.s).toBe(expectedSig('demo', p.t, '49.36.1.2', 'IN|MH|Navi Mumbai', 'vercel', 'shop.example', body));
  });

  it('never sends the token in any header', async () => {
    await forward(beacon({ authorization: 'Bearer x' }), opts);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    h.forEach((v) => expect(v.includes(TOKEN)).toBe(false));
    expect(h.get('authorization')).toBeNull();
  });

  it('signs with an empty geo when there is none', async () => {
    const body = '[]';
    await forward(beacon({}, body), opts);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('x-trail-geo')).toBe('');
    expect(h.get('x-trail-geo-src')).toBe('');
    const p = parseProxy(h.get('x-trail-proxy'));
    expect(p.s).toBe(expectedSig('demo', p.t, '', '', '', 'shop.example', body));
  });

  it('strips | from geo values and uses opts.geo when given', async () => {
    await forward(beacon(), { ...opts, geo: { country: 'US', region: 'C|A', city: 'San|Jose', source: 'cloudflare' } });
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('x-trail-geo')).toBe('US|CA|SanJose');
    expect(h.get('x-trail-geo-src')).toBe('cloudflare');
  });

  // What a server reads from the socket: header values go out as Latin-1 bytes, and Trail reads them as UTF-8.
  const onWire = (h: Headers, k: string) => Buffer.from(h.get(k) ?? '', 'latin1').toString('utf8');

  it.each([
    ['S%C3%A3o%20Paulo', 'São Paulo'],
    ['%C5%81%C3%B3d%C5%BA', 'Łódź'],
    ['%C4%B0stanbul', 'İstanbul'],
    ['%E6%9D%B1%E4%BA%AC', '東京'],
  ])('sends the city %s as the UTF-8 bytes it signed', async (raw, city) => {
    const body = '[]';
    const res = await forward(beacon({ 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2', 'x-vercel-ip-country': 'PL', 'x-vercel-ip-city': raw }, body), opts);
    expect(res.status).toBe(202);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(onWire(h, 'x-trail-geo')).toBe(`PL||${city}`);
    const p = parseProxy(h.get('x-trail-proxy'));
    expect(p.s).toBe(expectedSig('demo', p.t, '49.36.1.2', `PL||${city}`, 'vercel', 'shop.example', body));
  });

  it('drops control characters and outer spaces from a city, so the header is sent as signed', async () => {
    const res = await forward(beacon({ 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2', 'x-vercel-ip-country': 'IN', 'x-vercel-ip-city': 'Pu%0D%0Ane%20' }, '[]'), opts);
    expect(res.status).toBe(202);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('x-trail-geo')).toBe('IN||Pune');
    const p = parseProxy(h.get('x-trail-proxy'));
    expect(p.s).toBe(expectedSig('demo', p.t, '49.36.1.2', 'IN||Pune', 'vercel', 'shop.example', '[]'));
  });

  it('sends the visit without its location when the runtime refuses the location header', async () => {
    const set = Headers.prototype.set;
    const spy = vi.spyOn(Headers.prototype, 'set').mockImplementation(function (this: Headers, k: string, v: string) {
      if (k === 'x-trail-geo' && v) throw new TypeError('invalid header value');
      set.call(this, k, v);
    });
    try {
      const res = await forward(beacon({ 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2', 'x-vercel-ip-country': 'IN' }, '[]'), opts);
      expect(res.status).toBe(202);
      expect(res.headers.get('x-trail-geo-src')).toBe('');
    } finally {
      spy.mockRestore();
    }
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('x-trail-geo')).toBe('');
    expect(h.get('x-trail-geo-src')).toBe('');
    const p = parseProxy(h.get('x-trail-proxy'));
    expect(p.s).toBe(expectedSig('demo', p.t, '49.36.1.2', '', '', 'shop.example', '[]'));
  });

  it('copies Signature headers', async () => {
    await forward(beacon({ signature: 'sig1=:AA==:', 'signature-input': 'sig1=("@authority");created=1', 'signature-agent': '"https://chatgpt.com"' }), opts);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('signature')).toBe('sig1=:AA==:');
    expect(h.get('signature-input')).toBe('sig1=("@authority");created=1');
    expect(h.get('signature-agent')).toBe('"https://chatgpt.com"');
  });

  it('answers 502 when Trail is down', async () => {
    fetchMock.mockRejectedValue(new Error('down'));
    const res = await forward(beacon(), opts);
    expect(res.status).toBe(502);
  });

  it('answers 504 on timeout', async () => {
    fetchMock.mockRejectedValue(new DOMException('t', 'TimeoutError'));
    const res = await forward(beacon(), opts);
    expect(res.status).toBe(504);
  });

  it('answers 504 for the script when Trail does not answer, or stops halfway', async () => {
    const abort = new AbortController();
    const timeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValue(abort.signal);
    const stuck = [
      (signal: AbortSignal) => new Promise<Response>((_, no) => signal.addEventListener('abort', () => no(signal.reason))),
      async (signal: AbortSignal) =>
        new Response(new ReadableStream({ start: (c) => (c.enqueue(new TextEncoder().encode('(()=>')), signal.addEventListener('abort', () => c.error(signal.reason))) })),
    ];
    const answers = stuck.map((up) => {
      fetchMock.mockImplementationOnce((_: string, init: RequestInit) => up(init.signal!));
      return forward(new Request('https://shop.example/t/t.js'), opts);
    });
    setTimeout(() => abort.abort(new DOMException('t', 'TimeoutError')), 10);
    expect((await Promise.all(answers)).map((r) => r.status)).toEqual([504, 504]);
    timeout.mockRestore();
  });

  it('serves a no-op t.js with 200 when TRAIL_URL is unset', async () => {
    vi.stubEnv('TRAIL_URL', '');
    const res = await forward(new Request('https://shop.example/t/t.js'), {});
    expect(res.status).toBe(200);
    expect(res.headers.get('x-trail-error')).toBe('no-url');
    expect(res.headers.get('content-type')).toContain('javascript');
    expect(await res.text()).toContain('TRAIL_URL is not set');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('answers 503 for /t/e when TRAIL_URL is unset', async () => {
    vi.stubEnv('TRAIL_URL', '');
    const res = await forward(beacon(), {});
    expect(res.status).toBe(503);
    expect(res.headers.get('x-trail-error')).toBe('no-url');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('answers 503 unsigned and does not forward when the token or site is missing', async () => {
    vi.stubEnv('TRAIL_SITE', '');
    vi.stubEnv('TRAIL_CRAWL_TOKEN', '');
    const res = await forward(beacon(), { url: 'https://trail.example' });
    expect(res.status).toBe(503);
    expect(res.headers.get('x-trail-error')).toBe('unsigned');
    expect(fetchMock).not.toHaveBeenCalled();
    fetchMock.mockResolvedValue(new Response('/*t*/', { status: 200 }));
    expect((await forward(new Request('https://shop.example/t/t.js'), { url: 'https://trail.example' })).status).toBe(200);
  });

  it('proxies /t/t.x.js and /t/t.p.js to /_t/t.x.js and /_t/t.p.js', async () => {
    for (const f of ['t.x.js', 't.p.js']) {
      fetchMock.mockResolvedValue(new Response('/*' + f + '*/', { status: 200, headers: { 'content-type': 'text/javascript' } }));
      const res = await forward(new Request('https://shop.example/t/' + f), opts);
      expect(fetchMock.mock.calls.at(-1)![0]).toBe('https://trail.example/_t/' + f);
      expect(await res.text()).toBe('/*' + f + '*/');
    }
  });

  it('passes X-Trail-Accepted, X-Trail-Rejected and X-Trail-Proxy-Status back', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204, headers: { 'x-trail-accepted': '1', 'x-trail-rejected': '2', 'x-trail-proxy-status': 'ok' } }));
    const res = await forward(beacon(), opts);
    expect(res.status).toBe(204);
    expect(res.headers.get('x-trail-accepted')).toBe('1');
    expect(res.headers.get('x-trail-rejected')).toBe('2');
    expect(res.headers.get('x-trail-proxy-status')).toBe('ok');
  });

  it('passes the visit token X-Trail-K back to the browser', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204, headers: { 'x-trail-k': 'TOK' } }));
    expect((await forward(beacon(), opts)).headers.get('x-trail-k')).toBe('TOK');
  });

  it('accepts /t/e/ (trailingSlash)', async () => {
    const res = await forward(Object.assign(new Request('https://shop.example/t/e/', { method: 'POST', body: '[]', headers: { host: 'shop.example' } })), opts);
    expect(res.status).toBe(202);
    expect(fetchMock.mock.calls[0][0]).toBe('https://trail.example/_t/e');
  });

  it('signs the Cloudflare client IP and geo when Cloudflare fronts Vercel', async () => {
    const res = await forward(beacon({ 'x-vercel-id': 'a', 'x-real-ip': '172.70.1.1', 'x-vercel-ip-country': 'US', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN', 'cf-region-code': 'MH', 'cf-ipcity': 'Mumbai' }), opts);
    const h = new Headers(fetchMock.mock.calls[0][1].headers);
    expect(h.get('x-trail-ip')).toBe('49.36.1.2');
    expect(h.get('x-trail-geo')).toBe('IN|MH|Mumbai');
    expect(h.get('x-trail-geo-src')).toBe('cloudflare');
    expect(res.headers.get('x-trail-ip-via')).toBe('cloudflare');
  });

  it('proxies /t/t.js with its cache headers', async () => {
    fetchMock.mockResolvedValue(new Response('/*tracker*/', { status: 200, headers: { 'content-type': 'text/javascript', 'cache-control': 'public, max-age=300', etag: '"v1"', 'set-cookie': 'x=1' } }));
    const res = await forward(new Request('https://shop.example/t/t.js'), opts);
    expect(fetchMock.mock.calls[0][0]).toBe('https://trail.example/_t/t.js');
    expect(res.status).toBe(200);
    expect(await res.text()).toBe('/*tracker*/');
    expect(res.headers.get('cache-control')).toBe('public, max-age=300');
    expect(res.headers.get('etag')).toBe('"v1"');
    expect(res.headers.get('content-type')).toBe('text/javascript');
    expect(res.headers.get('set-cookie')).toBeNull();
  });

  it('answers 404 for other /t paths and 405 for GET /t/e', async () => {
    expect((await forward(new Request('https://shop.example/t/other'), opts)).status).toBe(404);
    expect((await forward(new Request('https://shop.example/t/e'), opts)).status).toBe(405);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('matches the Go vector when G-1 has committed it', async () => {
    const file = resolve(__dirname, '../../../../internal/edgegeo/testdata/proxy-vector.json');
    if (!existsSync(file)) return;
    const v = JSON.parse(readFileSync(file, 'utf8'));
    const s = await proxySignature(v.token, { site: v.site, t: String(v.t), ip: v.ip, geo: v.geo, geoSrc: v.geoSrc, host: v.host }, new TextEncoder().encode(v.body));
    expect(s).toBe(v.header ?? v.s);
  });
});

describe('express() on a real Node server', () => {
  const open: Server[] = [];
  const listen = async (h: RequestListener) => {
    const s = createServer(h);
    open.push(s);
    await new Promise<void>((ok) => s.listen(0, '127.0.0.1', ok));
    return (s.address() as AddressInfo).port;
  };
  afterEach(() => open.splice(0).forEach((s) => s.close()));

  it.each(['São Paulo', 'Łódź', '東京', 'Pune'])('Cloudflare sends the city %s as raw UTF-8; Trail gets the same bytes, signed (#79)', async (city) => {
    const body = '[{"s":"demo"}]';
    let got: Record<string, string> = {};
    const trail = await listen((req, res) => {
      got = req.headers as Record<string, string>;
      res.writeHead(202).end();
    });
    const mw = express({ ...opts, url: `http://127.0.0.1:${trail}` });
    const site = await listen((req, res) => mw(req, res, () => res.writeHead(500).end()));
    const answer = await new Promise<string>((ok, fail) => {
      const c = connect(site, '127.0.0.1');
      let out = '';
      c.on('data', (d) => (out += d)).on('end', () => ok(out)).on('error', fail);
      c.write(
        Buffer.from(
          `POST /t/e HTTP/1.1\r\nHost: shop.example\r\nConnection: close\r\nContent-Length: ${body.length}\r\nX-Forwarded-For: 49.36.1.2, 172.70.1.1\r\n` +
            `CF-Connecting-IP: 49.36.1.2\r\nCF-IPCountry: BR\r\nCF-IPCity: ${city}\r\n\r\n${body}`,
          'utf8',
        ),
      );
    });
    expect(answer).toMatch(/^HTTP\/1\.1 202 /);
    expect(Buffer.from(got['x-trail-geo'], 'latin1').toString('utf8')).toBe(`BR||${city}`);
    const p = parseProxy(got['x-trail-proxy']);
    expect(p.s).toBe(expectedSig('demo', p.t, '49.36.1.2', `BR||${city}`, 'cloudflare', 'shop.example', body));
  });

  it('sends a beacon that a JSON parser read first, and reports one that is gone', async () => {
    let got = '';
    const trail = await listen(async (req, res) => {
      for await (const c of req) got += c;
      res.writeHead(202).end();
    });
    const mw = express({ ...opts, url: `http://127.0.0.1:${trail}` });
    const post = async (keep: boolean) => {
      const site = await listen(async (req, res) => {
        let text = '';
        for await (const c of req) text += c;
        if (keep) (req as any).body = JSON.parse(text);
        mw(req, res, (e) => res.writeHead(500).end(String(e)));
      });
      return fetch(`http://127.0.0.1:${site}/t/e`, { method: 'POST', body: '[{"s":"demo"}]', signal: AbortSignal.timeout(2000) });
    };
    expect((await post(true)).status).toBe(202);
    expect(got).toBe('[{"s":"demo"}]');
    const gone = await post(false);
    expect(gone.status).toBe(500);
    expect(await gone.text()).toContain('put app.use(express()) above your body parsers');
  });
});
