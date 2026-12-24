// @vitest-environment node
import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CLOUDFLARE_PREFIXES } from './cloudflare.gen';
import { clientAddr, isCloudflareIp } from './ip';

const rq = (headers: Record<string, string>) => new Request('https://shop.example/t/e', { method: 'POST', headers });

describe('clientAddr', () => {
  afterEach(() => vi.unstubAllEnvs());
  const cases: [string, Record<string, string>, { ip: string; via: string; geo?: object }][] = [
    ['vercel plain', { 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2', 'x-vercel-ip-country': 'IN', 'x-vercel-ip-city': 'Pune' }, { ip: '49.36.1.2', via: 'vercel', geo: { country: 'IN', city: 'Pune', source: 'vercel' } }],
    [
      'cloudflare in front of vercel (termui)',
      { 'x-vercel-id': 'a', 'x-real-ip': '172.70.1.1', 'x-vercel-ip-country': 'US', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN', 'cf-region-code': 'MH', 'cf-ipcity': 'Mumbai' },
      { ip: '49.36.1.2', via: 'cloudflare', geo: { country: 'IN', region: 'MH', city: 'Mumbai', source: 'cloudflare' } },
    ],
    ['cf in front, no location transform', { 'x-vercel-id': 'a', 'x-real-ip': '172.70.1.1', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN' }, { ip: '49.36.1.2', via: 'cloudflare', geo: { country: 'IN', region: '', city: '', source: 'cloudflare' } }],
    ['cf in front, country XX gives no geo', { 'x-vercel-id': 'a', 'x-real-ip': '172.70.1.1', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'XX', 'x-vercel-ip-country': 'US' }, { ip: '49.36.1.2', via: 'cloudflare' }],
    ['vercel, spoofed cf-connecting-ip from a non-CF peer', { 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2', 'cf-connecting-ip': '1.1.1.1' }, { ip: '49.36.1.2', via: 'vercel' }],
    ['aws behind cloudflare (genzcareer)', { 'x-forwarded-for': '49.36.1.2, 172.70.1.1', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN' }, { ip: '49.36.1.2', via: 'cloudflare', geo: { country: 'IN', source: 'cloudflare' } }],
    ['self-hosted spoof', { 'cf-connecting-ip': '9.9.9.9', 'x-forwarded-for': '5.5.5.5' }, { ip: '5.5.5.5', via: 'xff' }],
    ['netlify plain', { 'x-nf-client-connection-ip': '49.36.1.2' }, { ip: '49.36.1.2', via: 'netlify' }],
    ['x-real-ip only', { 'x-real-ip': '7.7.7.7' }, { ip: '7.7.7.7', via: 'xff' }],
    ['nothing', {}, { ip: '', via: 'none' }],
    ['xff entry with a port', { 'x-forwarded-for': '49.36.1.2:51000, 10.0.0.1' }, { ip: '49.36.1.2', via: 'xff' }],
    ['xff with an unknown first entry', { 'x-forwarded-for': 'unknown, 49.36.1.2' }, { ip: '49.36.1.2', via: 'xff' }],
    ['xff with nothing usable', { 'x-forwarded-for': 'unknown, _hidden, 049.1.1.1' }, { ip: '', via: 'none' }],
    ['x-real-ip with a port', { 'x-real-ip': '[2405:201::1]:443' }, { ip: '2405:201::1', via: 'xff' }],
    ['cloudflare hop with a port', { 'x-forwarded-for': '49.36.1.2:1, 172.70.1.1:2', 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN' }, { ip: '49.36.1.2', via: 'cloudflare', geo: { country: 'IN' } }],
  ];
  it.each(cases)('%s', (_n, headers, want) => {
    vi.spyOn(console, 'warn').mockImplementation(() => {});
    const r = clientAddr(rq(headers));
    expect(r.ip).toBe(want.ip);
    expect(r.via).toBe(want.via);
    if (want.geo) expect(r.geo).toMatchObject(want.geo);
    else if (want.via === 'cloudflare') expect(r.geo).toBeUndefined();
  });

  // Cloudflare sends cf-ipcity as raw UTF-8, not percent-encoded. Node hands header bytes over as Latin-1 characters;
  // workerd decodes them. Request here refuses text above U+00FF as Node does, so that form comes from a stand-in.
  describe.each([
    ['cloudflare in front of vercel', { 'x-vercel-id': 'a', 'x-vercel-ip-country': 'US', 'x-real-ip': '172.70.1.1' }],
    ['cloudflare in front of netlify', { 'x-nf-client-connection-ip': '172.70.1.1' }],
    ['cloudflare in front of a node server', { 'x-forwarded-for': '49.36.1.2, 172.70.1.1' }],
  ])('%s: a city outside ASCII (#79)', (_n, host) => {
    const city = (v: string) => {
      const h = { ...host, 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'BR', 'cf-ipcity': v } as Record<string, string>;
      const headers = { get: (k: string) => h[k] ?? null, has: (k: string) => k in h };
      return clientAddr({ headers } as unknown as Request).geo;
    };
    it.each(['São Paulo', 'Łódź', '東京', "Sant'Àgata", 'Cefalà', 'Pune'])('%s, as bytes and as text', (name) => {
      const want = { country: 'BR', region: '', city: name, source: 'cloudflare' };
      expect(city(Buffer.from(name, 'utf8').toString('latin1'))).toEqual(want);
      expect(city(name)).toEqual(want);
    });
  });

  it('TRAIL_IP_HEADER strips the port', () => {
    expect(clientAddr(rq({ 'cloudfront-viewer-address': '49.36.1.2:51234' }), { ipHeader: 'cloudfront-viewer-address' })).toMatchObject({ ip: '49.36.1.2', via: 'header' });
    expect(clientAddr(rq({ 'cloudfront-viewer-address': '[2405:201::1]:443' }), { ipHeader: 'cloudfront-viewer-address' }).ip).toBe('2405:201::1');
    expect(clientAddr(rq({ 'x-my-ip': '2405:201::1' }), { ipHeader: 'x-my-ip' }).ip).toBe('2405:201::1');
    expect(clientAddr(rq({ 'x-my-ip': '8.8.8.8, 1.1.1.1' }), { env: { TRAIL_IP_HEADER: 'x-my-ip' } }).ip).toBe('8.8.8.8');
  });

  it('TRAIL_IP_HEADER strips the port of an IPv6 address written in full, and skips a value that is no address', () => {
    expect(clientAddr(rq({ 'x-a': '2001:db8:85a3:0:0:8a2e:370:7334:46532' }), { ipHeader: 'x-a' }).ip).toBe('2001:db8:85a3:0:0:8a2e:370:7334');
    expect(clientAddr(rq({ 'x-a': 'unknown', 'x-real-ip': '7.7.7.7' }), { ipHeader: 'x-a' })).toMatchObject({ ip: '7.7.7.7', via: 'xff' });
  });

  describe('with the address the server saw', () => {
    const at = (headers: Record<string, string>, o: Parameters<typeof clientAddr>[1]) => {
      vi.spyOn(console, 'warn').mockImplementation(() => {});
      const { ip, via } = clientAddr(rq(headers), o);
      return [ip, via];
    };
    it('ipHeader comes before the peer', () => {
      expect(at({ 'cloudfront-viewer-address': '49.36.1.2:5000' }, { ipHeader: 'cloudfront-viewer-address', peer: '10.0.0.9' })).toEqual(['49.36.1.2', 'header']);
      expect(at({ 'cloudfront-viewer-address': '49.36.1.2:5000' }, { env: { TRAIL_IP_HEADER: 'cloudfront-viewer-address' }, peer: '130.176.1.1' })).toEqual(['49.36.1.2', 'header']);
    });
    it('a private peer is a proxy: its headers count', () => {
      for (const peer of ['127.0.0.1', '::1', '::ffff:10.1.2.3', '172.16.0.4', '100.64.0.2', 'fd00::1']) expect(at({ 'x-forwarded-for': '49.36.1.2' }, { peer }), peer).toEqual(['49.36.1.2', 'xff']);
      expect(at({ 'x-vercel-id': 'a', 'x-real-ip': '49.36.1.2' }, { peer: '127.0.0.1' })).toEqual(['49.36.1.2', 'vercel']);
    });
    it('a public peer is the visitor: forwarded headers can be forged', () => {
      expect(at({}, { peer: '::ffff:49.36.1.2' })).toEqual(['49.36.1.2', 'socket']);
      expect(at({ 'x-forwarded-for': '6.6.6.6' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket-xff']);
      expect(at({ 'x-vercel-id': 'a', 'x-real-ip': '6.6.6.6' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket-xff']);
      expect(at({ 'cf-connecting-ip': '6.6.6.6' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket-xff']);
      // Express with 'trust proxy' already took the address out of x-forwarded-for
      expect(at({ 'x-forwarded-for': '49.36.1.2, 10.0.0.1' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket']);
      expect(at({ 'x-forwarded-for': '49.36.1.2', 'x-real-ip': '10.0.0.1' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket']);
      // ... but with one hop trusted and two in front, that address is the CDN's
      expect(at({ 'x-forwarded-for': '49.36.1.2, 34.1.2.3' }, { peer: '34.1.2.3' })).toEqual(['34.1.2.3', 'socket-xff']);
    });
    it('a Cloudflare peer vouches for cf-connecting-ip', () => {
      expect(at({ 'cf-connecting-ip': '49.36.1.2', 'x-forwarded-for': '49.36.1.2' }, { peer: '172.70.1.1' })).toEqual(['49.36.1.2', 'cloudflare']);
    });
    it('keeps the city when the server resolved the visitor behind Cloudflare', () => {
      const cf = { 'cf-connecting-ip': '49.36.1.2', 'cf-ipcountry': 'IN', 'cf-region-code': 'MH', 'cf-ipcity': 'Pune' };
      const city = (headers: Record<string, string>, o: Parameters<typeof clientAddr>[1]) => {
        const r = clientAddr(rq({ ...cf, ...headers }), o);
        return [r.ip, r.via, r.geo?.city];
      };
      // Express with 'trust proxy': Cloudflare and nginx in front, then Cloudflare alone
      expect(city({ 'x-forwarded-for': '49.36.1.2, 172.70.1.1' }, { peer: '49.36.1.2', socket: '127.0.0.1' })).toEqual(['49.36.1.2', 'cloudflare', 'Pune']);
      expect(city({ 'x-forwarded-for': '49.36.1.2' }, { peer: '49.36.1.2', socket: '172.70.1.1' })).toEqual(['49.36.1.2', 'cloudflare', 'Pune']);
      // nothing shows that the request came through Cloudflare, or it names someone else
      expect(city({ 'x-forwarded-for': '49.36.1.2' }, { peer: '49.36.1.2', socket: '127.0.0.1' })).toEqual(['49.36.1.2', 'socket', undefined]);
      expect(city({ 'x-forwarded-for': '6.6.6.6, 172.70.1.1', 'cf-connecting-ip': '6.6.6.6' }, { peer: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket-xff', undefined]);
    });
    it('falls back to a private peer or the socket when no header names the visitor', () => {
      expect(at({}, { peer: '127.0.0.1' })).toEqual(['127.0.0.1', 'private']);
      expect(at({}, { socket: '49.36.1.2' })).toEqual(['49.36.1.2', 'socket']);
      expect(at({ 'x-forwarded-for': '8.8.4.4' }, { socket: '49.36.1.2' })).toEqual(['8.8.4.4', 'xff']);
    });
  });

  it('Cloudflare Worker req.cf wins', () => {
    const r = Object.assign(rq({ 'cf-connecting-ip': '49.36.1.2' }), { cf: { country: 'IN', city: 'Pune', regionCode: 'MH' } });
    expect(clientAddr(r)).toMatchObject({ ip: '49.36.1.2', via: 'cloudflare', geo: { country: 'IN', source: 'cloudflare' } });
  });
});

describe('isCloudflareIp', () => {
  it.each([
    ['173.245.48.1', true],
    ['2400:cb00::1', true],
    ['::ffff:104.16.0.1', true],
    ['8.8.8.8', false],
    ['garbage', false],
    ['', false],
  ])('%s', (ip, want) => expect(isCloudflareIp(ip)).toBe(want));
});

describe('cloudflare.gen.ts', () => {
  it('matches internal/netx/*.txt', () => {
    const dir = resolve(__dirname, '../../../../internal/netx');
    if (!existsSync(resolve(dir, 'cloudflare-v4.txt'))) return;
    const read = (f: string) => readFileSync(resolve(dir, f), 'utf8').split(/\s+/).filter(Boolean);
    expect(new Set(CLOUDFLARE_PREFIXES)).toEqual(new Set([...read('cloudflare-v4.txt'), ...read('cloudflare-v6.txt')]));
  });
});
