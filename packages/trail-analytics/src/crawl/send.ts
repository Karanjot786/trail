import { resolve, warnOnce } from './env';
import { toLine } from './filter';
import type { AddrOptions } from './ip';
import type { TrailCrawlOptions, WaitUntil } from './types';

let warned = false;

export type ReportOptions = TrailCrawlOptions & AddrOptions & { status?: number; waitUntil?: WaitUntil };

// Lines wait here while a request is on its way, so a burst becomes a few requests and a 429 loses nothing. The
// report that finds no sender running becomes it and sends whatever other requests add: no request waits for
// another's I/O, which Workers does not allow.
interface Queue { lines: string[]; size: number; max: number; sender?: { at: number } }
const queues = new Map<string, Queue>();

const MAX_LINES = 1000; // per request
const MAX_BODY = 30_000; // characters per request, so the body stays under the 64 KiB a keepalive request may have
const MAX_QUEUE = 4_000_000; // characters waiting
const SEND_FOR = 20_000; // ms one report keeps sending: hosts stop background work after about 30 s
const STUCK = 30_000; // ms after which a sender is taken for dead: its host froze or ended it

const sleep = (ms: number) => new Promise<void>((ok) => setTimeout(ok, ms));

function take(q: Queue): string[] {
  let n = 0;
  let size = 0;
  while (n < q.lines.length && n < q.max && (n === 0 || size + q.lines[n].length < MAX_BODY)) size += q.lines[n++].length + 1;
  const batch = q.lines.splice(0, n);
  for (const l of batch) q.size -= l.length;
  return batch;
}

function putBack(q: Queue, batch: string[]): void {
  q.lines.unshift(...batch);
  for (const l of batch) q.size += l.length;
}

async function send(q: Queue, url: string, token: string, keepalive: boolean): Promise<void> {
  const me = { at: Date.now() };
  q.sender = me;
  let pause = 1000;
  while (q.lines.length && q.sender === me && Date.now() - me.at < SEND_FOR) {
    const batch = take(q);
    let status = 0;
    let after = 0;
    try {
      const init: RequestInit = {
        method: 'POST',
        headers: { authorization: `Bearer ${token}`, 'content-type': 'application/x-ndjson' },
        body: batch.join('\n') + '\n',
      };
      if (typeof AbortSignal !== 'undefined' && AbortSignal.timeout) init.signal = AbortSignal.timeout(3000);
      if (keepalive) init.keepalive = true;
      const res = await fetch(url, init);
      status = res.status;
      after = Number(res.headers.get('retry-after')) || 0;
    } catch {
      /* Trail may have stored the lines, so they are not sent again */
    }
    if (status === 429 || status === 503) {
      putBack(q, batch);
      await sleep(Math.min(Math.max(after * 1000, pause), 10_000));
      pause *= 2;
    } else if ((status === 400 || status === 413) && batch.length > 1) {
      // Trail refuses a request for one bad line: halve until that line is alone.
      putBack(q, batch);
      q.max = batch.length >> 1;
    } else {
      pause = 1000;
      q.max = Math.min(q.max * 2, MAX_LINES);
    }
  }
  if (q.sender === me) q.sender = undefined;
}

/** Sends one crawl line to Trail, together with others that wait. Never throws, never needs awaiting. */
export function report(req: Request, opts: ReportOptions = {}): void {
  try {
    const { url, site, token } = resolve(opts, opts.env);
    if (!url || !token) {
      if (!warned) {
        warned = true;
        console.warn('trail-analytics: TRAIL_URL or TRAIL_CRAWL_TOKEN is not set; AI crawler requests are not reported.');
      }
      return;
    }
    const to = `${url}/api/v1/crawls${site ? `?site=${encodeURIComponent(site)}` : ''}`;
    const key = `${token} ${to}`;
    let q = queues.get(key);
    if (!q) queues.set(key, (q = { lines: [], size: 0, max: MAX_LINES }));
    const line = JSON.stringify(toLine(req, opts.status ?? 0, opts));
    if (q.size + line.length > MAX_QUEUE) {
      warnOnce('crawl-queue', 'trail-analytics: Trail does not take AI crawler reports fast enough; some are not counted.');
    } else {
      q.lines.push(line);
      q.size += line.length;
    }
    if (q.sender && Date.now() - q.sender.at < STUCK) return;
    const p = send(q, to, token, !opts.waitUntil);
    opts.waitUntil?.(p);
  } catch {
    /* reporting must never break the site */
  }
}
