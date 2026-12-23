import { isTrailPath, shouldReport } from '../crawl/filter';
import { forward } from '../crawl/forward';
import { report } from '../crawl/send';

type WaitUntil = (p: Promise<unknown>) => void;
interface Exec { waitUntil?: WaitUntil }
interface Ctx {
  request: Request;
  /** Astro 5+: this page is built ahead of time, so the request is not a visitor's. */
  isPrerendered?: boolean;
  /** A getter that throws where the adapter does not know the address. */
  clientAddress?: string;
  locals?: { runtime?: { env?: Record<string, unknown>; cf?: Record<string, unknown>; ctx?: Exec }; cfContext?: Exec };
}

/** Reads a property that may be a throwing getter. */
function get<T>(read: () => T): T | undefined {
  try {
    return read();
  } catch {
    return undefined;
  }
}

/** Added by the `trail()` integration when the site renders pages on request. */
export const onRequest = async (ctx: Ctx, next: () => Promise<Response>): Promise<Response> => {
  const req = ctx.request;
  // A prerendered 404 page matches /t/* in `astro dev`, so ask for the path first.
  if (ctx.isPrerendered && !isTrailPath(req)) return next();
  // @astrojs/cloudflare 13 (Astro 6) replaced the fields of locals.runtime with getters that throw: the env is
  // process.env there, cf is on the request, and the execution context is locals.cfContext.
  const env = get(() => ctx.locals?.runtime?.env);
  const socket = get(() => ctx.clientAddress);
  if (isTrailPath(req)) {
    const cf = get(() => ctx.locals?.runtime?.cf);
    const r = cf && !(req as { cf?: unknown }).cf ? Object.assign(req, { cf }) : req;
    return forward(r, { env, socket });
  }
  const res = await next();
  try {
    if (!isTrailPath(req) && shouldReport(req)) {
      const exec = get(() => ctx.locals?.cfContext) ?? get(() => ctx.locals?.runtime?.ctx);
      report(req, { env, socket, status: res.status, waitUntil: exec?.waitUntil ? (p) => exec.waitUntil!(p) : undefined });
    }
  } catch {
    /* never break the page */
  }
  return res;
};
