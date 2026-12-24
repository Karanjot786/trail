import { env, warnOnce } from './env';
import { CLOUDFLARE_PREFIXES } from './cloudflare.gen';

export interface EdgeGeo { country?: string; region?: string; city?: string; source: 'vercel' | 'cloudflare' | 'netlify' }
/** `socket`: the connection's own address. `socket-xff`: the same, although a forwarded header names someone else, so it may be a proxy's. `private`: only a private address was found. */
export type IpVia = 'vercel' | 'netlify' | 'cloudflare' | 'header' | 'xff' | 'option' | 'socket' | 'socket-xff' | 'private' | 'none';
export interface ClientAddr { ip: string; via: IpVia; geo?: EdgeGeo }

const dec = (v: string | null) => {
  if (!v) return '';
  try {
    return decodeURIComponent(v);
  } catch {
    return '';
  }
};

/**
 * A header value Cloudflare sent as raw UTF-8. Node, Bun and Deno give one character per byte, workerd gives the text:
 * only bytes that form valid UTF-8 are decoded, so a name that is text already stays as it is.
 */
const utf8 = (v: string) => {
  if (/[^\u0000-\u00ff]/.test(v)) return v;
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(v, (c) => c.charCodeAt(0)));
  } catch {
    return v;
  }
};

/** Location the host's edge attached to the request: Cloudflare `req.cf`, then Vercel, then Netlify headers. */
export function edgeGeo(req: Request): EdgeGeo | undefined {
  const cf = (req as { cf?: Record<string, unknown> }).cf;
  const s = (v: unknown) => (typeof v === 'string' ? v : '');
  if (cf && (cf.country || cf.city)) return { country: s(cf.country), region: s(cf.regionCode), city: s(cf.city), source: 'cloudflare' };
  const h = req.headers;
  const vc = h.get('x-vercel-ip-country');
  if (vc) return { country: vc, region: h.get('x-vercel-ip-country-region') ?? '', city: dec(h.get('x-vercel-ip-city')), source: 'vercel' };
  const nf = h.get('x-nf-geo');
  if (nf) {
    try {
      // atob gives one character per byte; the JSON inside is UTF-8.
      const g = JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(nf), (c) => c.charCodeAt(0))));
      return { country: s(g?.country?.code), region: s(g?.subdivision?.code), city: s(g?.city), source: 'netlify' };
    } catch {
      return undefined;
    }
  }
  return undefined;
}

/** An address as 4 (IPv4) or 16 (IPv6) bytes, or null. IPv4-mapped IPv6 is unwrapped to IPv4. */
function parseIp(raw: string): Uint8Array | null {
  const s = raw.trim();
  const v4 = (t: string): number[] | null => {
    const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(t);
    if (!m) return null;
    // Trail refuses a leading zero (octal or decimal?), so it is not an address here either.
    if (m.slice(1).some((x) => x.length > 1 && x[0] === '0')) return null;
    const o = m.slice(1).map(Number);
    return o.every((n) => n <= 255) ? o : null;
  };
  const a = v4(s);
  if (a) return Uint8Array.from(a);
  if (!s.includes(':') || !/^[0-9a-fA-F:.]+$/.test(s)) return null;
  let head = s;
  let tail = '';
  const dc = s.indexOf('::');
  if (dc >= 0) {
    if (s.indexOf('::', dc + 1) >= 0) return null;
    head = s.slice(0, dc);
    tail = s.slice(dc + 2);
  }
  const groups = (t: string): number[] | null => {
    if (t === '') return [];
    const out: number[] = [];
    const parts = t.split(':');
    for (let i = 0; i < parts.length; i++) {
      const p = parts[i];
      if (i === parts.length - 1 && p.includes('.')) {
        const o = v4(p);
        if (!o) return null;
        out.push((o[0] << 8) | o[1], (o[2] << 8) | o[3]);
      } else if (/^[0-9a-fA-F]{1,4}$/.test(p)) out.push(parseInt(p, 16));
      else return null;
    }
    return out;
  };
  const h = groups(head);
  const t = groups(tail);
  if (!h || !t) return null;
  let g: number[];
  if (dc >= 0) {
    const fill = 8 - h.length - t.length;
    if (fill < 1) return null;
    g = [...h, ...Array<number>(fill).fill(0), ...t];
  } else g = h;
  if (g.length !== 8) return null;
  if (g.slice(0, 5).every((x) => x === 0) && g[5] === 0xffff) return Uint8Array.from([g[6] >> 8, g[6] & 255, g[7] >> 8, g[7] & 255]);
  const out = new Uint8Array(16);
  g.forEach((x, i) => ((out[i * 2] = x >> 8), (out[i * 2 + 1] = x & 255)));
  return out;
}

const NETS = CLOUDFLARE_PREFIXES.flatMap((c) => {
  const [addr, bits] = c.split('/');
  const b = parseIp(addr);
  return b ? [{ b, bits: Number(bits) }] : [];
});

/** True when `ip` (v4, v6 or IPv4-mapped v6) is inside a published Cloudflare range. */
export function isCloudflareIp(ip: string): boolean {
  const b = parseIp(ip);
  if (!b) return false;
  return NETS.some((n) => {
    if (n.b.length !== b.length) return false;
    let bits = n.bits;
    for (let i = 0; bits > 0; i++, bits -= 8) {
      const mask = bits >= 8 ? 0xff : (0xff << (8 - bits)) & 0xff;
      if ((b[i] & mask) !== (n.b[i] & mask)) return false;
    }
    return true;
  });
}

/** Strips a :port from IPv4, a bracketed IPv6, or an IPv6 written in full (cloudfront-viewer-address). Bare IPv6 is left alone. */
function stripPort(v: string): string {
  const br = /^\[([^\]]+)\](?::\d+)?$/.exec(v);
  if (br) return br[1];
  if (/^\d{1,3}(\.\d{1,3}){3}:\d+$/.test(v) || /^([0-9a-f]{1,4}:){8}\d+$/i.test(v)) return v.slice(0, v.lastIndexOf(':'));
  return v;
}

/** One forwarded entry as a bare address, '' when it is not one (`unknown`, a host name). IPv4-mapped IPv6 becomes IPv4. */
function bareIp(v: string | null | undefined): string {
  const s = stripPort((v ?? '').trim());
  const b = parseIp(s);
  if (!b) return '';
  return b.length === 4 ? b.join('.') : s;
}

const list = (v: string | null) => (v ?? '').split(',').map(bareIp).filter(Boolean);

/** Loopback, link-local, private and carrier-grade NAT ranges: a peer there is a proxy or load balancer, not a visitor. */
export function isPrivateIp(ip: string): boolean {
  const b = parseIp(ip);
  if (!b) return false;
  if (b.length === 4) return b[0] === 10 || b[0] === 127 || b[0] === 0 || (b[0] === 172 && b[1] >> 4 === 1) || (b[0] === 192 && b[1] === 168) || (b[0] === 169 && b[1] === 254) || (b[0] === 100 && b[1] >> 6 === 1);
  return (b[0] & 0xfe) === 0xfc || (b[0] === 0xfe && b[1] >> 6 === 2) || (b.slice(0, 15).every((x) => x === 0) && b[15] <= 1);
}

const cfGeo = (h: Headers): EdgeGeo | undefined => {
  const c = h.get('cf-ipcountry')?.trim().toUpperCase();
  if (!c || c === 'XX' || c === 'T1') return undefined;
  return { country: c, region: h.get('cf-region-code')?.trim() ?? '', city: dec(utf8(h.get('cf-ipcity') ?? '')), source: 'cloudflare' };
};

export interface AddrOptions {
  ipHeader?: string;
  env?: Record<string, unknown>;
  /**
   * The address the server itself resolved (Express `req.ip`). A public one is the visitor, or a proxy nobody vouched
   * for, so forwarded headers from it are not believed.
   */
  peer?: string;
  /** The socket address: the visitor's when no header names one. Next to `peer` it only shows that Cloudflare connected. */
  socket?: string;
}

/**
 * The trusted client address and edge geo. Order: explicit header (TRAIL_IP_HEADER), Cloudflare Worker, a public
 * `peer`, Vercel / Netlify peer header (with cf-connecting-ip only when that peer is Cloudflare), then unknown
 * platform. Every value is a bare address Trail can parse, or ''.
 */
export function clientAddr(req: Request, o: AddrOptions = {}): ClientAddr {
  const h = req.headers;
  const ipHeader = o.ipHeader ?? env('TRAIL_IP_HEADER', o.env);
  if (ipHeader) {
    const v = list(h.get(ipHeader))[0];
    if (v) return { ip: v, via: 'header', geo: edgeGeo(req) };
  }
  const cfc = bareIp(h.get('cf-connecting-ip'));
  if ((req as { cf?: unknown }).cf && cfc) return { ip: cfc, via: 'cloudflare', geo: edgeGeo(req) };
  const xff = list(h.get('x-forwarded-for'));
  const real = bareIp(h.get('x-real-ip'));
  const peer = bareIp(o.peer);
  if (peer && !isPrivateIp(peer)) {
    // Express with `trust proxy` gives the visitor that Cloudflare names too: its location headers count, as in the last rule below.
    const viaCf = cfc === peer && [...xff, bareIp(o.socket)].some(isCloudflareIp);
    if (cfc && (viaCf || isCloudflareIp(peer))) return { ip: cfc, via: 'cloudflare', geo: cfGeo(h) };
    // Behind a proxy that Express does trust, the peer comes from x-forwarded-for: it is the visitor only when it is the first public one.
    const named = [...xff, real, cfc].filter(Boolean);
    if (named.length && named.find((x) => !isPrivateIp(x)) !== peer) {
      warnOnce('ip', 'trail-analytics: a forwarded header names another address than the connection and is not trusted. Behind a load balancer or CDN, set TRAIL_IP_HEADER (README, Client IP).');
      return { ip: peer, via: 'socket-xff', geo: edgeGeo(req) };
    }
    return { ip: peer, via: 'socket', geo: edgeGeo(req) };
  }
  const platform = (peerHeader: string, via: 'vercel' | 'netlify'): ClientAddr | undefined => {
    const edge = bareIp(h.get(peerHeader));
    if (!edge) return undefined;
    if (isCloudflareIp(edge) && cfc) return { ip: cfc, via: 'cloudflare', geo: cfGeo(h) };
    return { ip: edge, via, geo: edgeGeo(req) };
  };
  if (h.has('x-vercel-ip-country') || h.has('x-vercel-id')) {
    const r = platform('x-real-ip', 'vercel');
    if (r) return r;
  }
  if (h.has('x-nf-client-connection-ip')) {
    const r = platform('x-nf-client-connection-ip', 'netlify');
    if (r) return r;
  }
  if (cfc && xff.some(isCloudflareIp)) return { ip: cfc, via: 'cloudflare', geo: cfGeo(h) };
  if (xff.length) {
    warnOnce('ip', 'trail-analytics: no platform IP header; client IPs can be spoofed. Set TRAIL_IP_HEADER (README, Client IP).');
    return { ip: xff[0], via: 'xff', geo: edgeGeo(req) };
  }
  if (real) return { ip: real, via: 'xff', geo: edgeGeo(req) };
  const own = peer || bareIp(o.socket);
  if (own) return { ip: own, via: isPrivateIp(own) ? 'private' : 'socket', geo: edgeGeo(req) };
  return { ip: '', via: 'none', geo: edgeGeo(req) };
}
