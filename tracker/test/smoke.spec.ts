import { test, expect, type Page } from '@playwright/test';
import { build } from 'esbuild';
import { readFileSync } from 'node:fs';
import http from 'node:http';
import { fileURLToPath } from 'node:url';
import { gunzipSync, gzipSync } from 'node:zlib';

type Ev = Record<string, any>;
const WIRE = new Set(['i', 's', 't', 'a', 'ss', 'uid', 'u', 'r', 'rt', 'n', 'd', 'e', 'sc', 'env', 'w', 'm', 'rc', 'c', 'k']);

// Intercept the ingest endpoint (fetch and sendBeacon): record every event of every body
// (one object or a batch array) and every request; answer 204, or the next of `statuses`.
async function capture(page: Page, statuses: number[] = [], headers: Record<string, string> = {}, delay = 0) {
  const events: Ev[] = [];
  const reqs: Ev[][] = [];
  const types: string[] = [];
  await page.route('**/_t/e', async (route) => {
    const req = route.request();
    types.push(req.headers()['content-type'] ?? '');
    const body = JSON.parse(req.postData() ?? 'null');
    const batch = Array.isArray(body) ? body : [body];
    reqs.push(batch);
    events.push(...batch);
    if (delay && !reqs.slice(1).length) await new Promise((r) => setTimeout(r, delay)); // first request only
    const status = statuses.shift() ?? 204;
    await (status ? route.fulfill({ status, headers }) : route.abort('connectionreset')); // 0: no answer
  });
  return { events, reqs, types, of: (t: string) => events.filter((e) => e.t === t) };
}

// A tab in the background: the core reads document.hidden, the extras document.visibilityState.
// A real browser changes both together, so the tests do too.
const hide = (page: Page) =>
  page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    document.dispatchEvent(new Event('visibilitychange')); // non-bubbling on purpose: tracker must listen on document
  });

// hidden, then visible again: the tracker flushes its queue on hide and keeps running
const cycle = (page: Page) =>
  page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true });
    document.dispatchEvent(new Event('visibilitychange'));
    delete (document as any).visibilityState;
    delete (document as any).hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  });

test('pageview on load: wire contract, text/plain, keepalive transport', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html?utm_source=tw');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  const pv = c.of('pageview')[0];
  expect(Object.keys(pv).every((k) => WIRE.has(k))).toBe(true);
  expect(pv).toMatchObject({ s: 'demo', t: 'pageview', env: 'production', w: 1 });
  expect(pv.u).toBe('http://127.0.0.1:4173/index.html?utm_source=tw');
  expect(pv.a).toMatch(/^[0-9a-f]{14,41}$/);
  expect(pv.ss).toMatch(/^[0-9a-f]{14,41}$/);
  expect(c.types[0]).toContain('text/plain');
  const cookie = await page.evaluate(() => document.cookie);
  expect(cookie).toContain('_t_id=' + pv.a);
});

test('script included twice -> exactly one pageview (window.__trail guard)', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/dup.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.waitForTimeout(300);
  expect(c.of('pageview')).toHaveLength(1);
});

test('localhost without data-dev stays silent', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/nodev.html');
  await page.waitForTimeout(300);
  expect(c.events).toHaveLength(0);
});

test('spa: pushState -> pageview, popstate -> pageview, hash-only -> none', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);

  await page.evaluate(() => history.pushState({}, '', '/a'));
  await expect.poll(() => c.of('pageview').length).toBe(2);
  expect(c.of('pageview')[1].u).toMatch(/\/a$/);
  expect(c.of('pageview')[1].r).toMatch(/\/index\.html$/);

  await page.evaluate(() => history.pushState({}, '', '/b'));
  await expect.poll(() => c.of('pageview').length).toBe(3);

  // hash-only change (pushState with hash, then location.hash): no pageview
  await page.evaluate(() => history.pushState({}, '', '/b#sec'));
  await page.evaluate(() => (location.hash = 'other'));
  await page.waitForTimeout(200);
  expect(c.of('pageview')).toHaveLength(3);

  // back to /b#sec (same path) -> none; back twice more reaches /a -> pageview
  await page.evaluate(() => history.go(-3));
  await expect.poll(() => c.of('pageview').length).toBe(4);
  expect(c.of('pageview')[3].u).toMatch(/\/a$/);
});

test('event age: a track() call waiting for the leave beacon reports its age', async ({ page }) => {
  await page.clock.install();
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.evaluate(() => (window as any).trail.track('x'));
  await page.clock.runFor(60000);
  await hide(page);
  await expect.poll(() => c.of('event').length).toBe(1);
  const age = c.of('event')[0].c;
  expect(age).toBeGreaterThanOrEqual(60000);
  expect(age).toBeLessThan(61000);
  expect(c.of('pageview')[0].c).toBeLessThan(1000);
});

test('user prop named c is not rewritten', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.evaluate(() => (window as any).trail.track('x', { c: 5 }));
  await hide(page);
  await expect.poll(() => c.of('event').length).toBe(1);
  expect(c.of('event')[0].d.c).toBe(5);
});

test('engage on hide sends e>0 and sc', async ({ page }) => {
  await page.clock.install();
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.clock.runFor(500);
  await hide(page);
  await expect.poll(() => c.of('engage').length).toBe(1);
  const en = c.of('engage')[0];
  expect(en.e).toBeGreaterThan(0);
  expect(en.sc).toBeGreaterThan(0);
  expect(en.sc).toBeLessThanOrEqual(100);
  expect(en.u).toMatch(/index\.html$/);
});

test('leave sends exactly one engage (pagehide + visibilitychange hidden)', async ({ page }) => {
  await page.clock.install();
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.clock.runFor(500);
  // Chromium fires pagehide first, then visibilitychange; a few ms pass in between
  await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
  await page.clock.runFor(5);
  await hide(page);
  await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
  await expect.poll(() => c.of('engage').length).toBeGreaterThan(0);
  await page.waitForTimeout(200);
  expect(c.of('engage')).toHaveLength(1);
});

test('replaceState: new path -> one pageview, same path -> none', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.evaluate(() => history.replaceState({}, '', '/r'));
  await expect.poll(() => c.of('pageview').length).toBe(2);
  expect(c.of('pageview')[1].u).toMatch(/\/r$/);
  await page.evaluate(() => history.replaceState({ x: 1 }, '', '/r'));
  await page.waitForTimeout(200);
  expect(c.of('pageview')).toHaveLength(2);
});

// Up to v0.2.0 a timer queued an engage at 10 s. It never left before the leave batch, so the
// server saw nothing earlier; the timer is gone and the same two facts hold.
test('time on page waits for the leave batch: nothing is sent at 10 s', async ({ page }) => {
  await page.clock.install();
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.clock.runFor(11000);
  await page.waitForTimeout(100);
  expect(c.reqs).toHaveLength(1);
  await hide(page);
  await expect.poll(() => c.reqs.length).toBe(2);
  expect(c.of('engage')[0].e).toBeGreaterThanOrEqual(10000);
});

test('outbound click sends d.url', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.click('#out');
  await page.click('#in');
  await hide(page);
  await expect.poll(() => c.of('outbound').length).toBe(1);
  expect(c.of('outbound')[0].d.url).toBe('https://example.com/x');
});

test('errors capped at 5 per page', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.evaluate(() => {
    for (let i = 0; i < 7; i++) setTimeout(() => { throw new Error('boom' + i); });
  });
  await page.waitForTimeout(200);
  await hide(page);
  await expect.poll(() => c.of('error').length).toBe(5);
  expect(c.of('error')[0].d.message).toMatch(/^(Uncaught )?Error: boom0$/); // Chromium and WebKit / Firefox
});

test('form submit sends id and never field values', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.click('#go');
  await hide(page);
  await expect.poll(() => c.of('form').length).toBe(1);
  expect(c.of('form')[0].n).toBe('signup');
  expect(JSON.stringify(c.events)).not.toContain('secret@example.com');
});

test('identify: same user keeps anon, other user rotates, reset rotates', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  const anon0 = c.of('pageview')[0].a;
  await page.evaluate(() => (window as any).trail.identify('u1'));
  await page.evaluate(() => (window as any).trail.identify('u1'));
  await cycle(page);
  await expect.poll(() => c.of('identify').length).toBe(2);
  const [i1, i2] = c.of('identify');
  expect(i1).toMatchObject({ uid: 'u1', a: anon0 });
  expect(i2.a).toBe(anon0);

  await page.evaluate(() => (window as any).trail.identify('u2'));
  await cycle(page);
  await expect.poll(() => c.of('identify').length).toBe(3);
  const i3 = c.of('identify')[2];
  expect(i3.uid).toBe('u2');
  expect(i3.a).not.toBe(anon0);
  expect(i3.ss).not.toBe(i1.ss);

  await page.evaluate(() => (window as any).trail.reset());
  await page.evaluate(() => (window as any).trail.track('after-reset'));
  await hide(page);
  await expect.poll(() => c.of('event').length).toBe(1);
  const ev = c.of('event')[0];
  expect(ev.a).not.toBe(i3.a);
  expect(ev.a).not.toBe(anon0);
  expect(ev.uid).toBeUndefined();
});

test('track() carries name and props; later events carry uid', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.evaluate(() => (window as any).trail.identify('u9'));
  await page.evaluate(() => (window as any).trail.track('signup', { plan: 'pro' }));
  await hide(page);
  await expect.poll(() => c.of('event').length).toBe(1);
  expect(c.of('event')[0]).toMatchObject({ n: 'signup', d: { plan: 'pro' }, uid: 'u9' });
});

test('session: 31 min idle -> new ss; new utm_source -> new ss; same utm keeps ss', async ({ page }) => {
  await page.clock.install();
  const c = await capture(page);
  await page.goto('/index.html?utm_source=a');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  const ss0 = c.of('pageview')[0].ss;

  await page.evaluate(() => (window as any).trail.pageview());
  await expect.poll(() => c.of('pageview').length).toBe(2);
  expect(c.of('pageview')[1].ss).toBe(ss0);

  await page.clock.fastForward('31:00');
  await page.evaluate(() => (window as any).trail.pageview());
  await expect.poll(() => c.of('pageview').length).toBe(3);
  const ss1 = c.of('pageview')[2].ss;
  expect(ss1).not.toBe(ss0);

  await page.evaluate(() => history.pushState({}, '', '/x?utm_source=b'));
  await expect.poll(() => c.of('pageview').length).toBe(4);
  expect(c.of('pageview')[3].ss).not.toBe(ss1);
});

test('queued window.trailq calls are flushed; API is exposed', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/queue.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await hide(page);
  await expect.poll(() => c.of('event').length).toBe(1);
  expect(c.of('event')[0]).toMatchObject({ n: 'early', d: { k: 1 } });
  const keys = await page.evaluate(() => Object.keys((window as any).trail).sort());
  expect(keys).toEqual(['consent', 'identify', 'pageview', 'reset', 'track']);
});

test('pageview({route}) and data-route fill rt', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.evaluate(() => (window as any).trail.pageview({ route: '/blog/[slug]' }));
  await expect.poll(() => c.of('pageview').length).toBe(2);
  expect(c.of('pageview')[1].rt).toBe('/blog/[slug]');
  await page.goto('/extras.html');
  await expect.poll(() => c.of('pageview').length).toBe(3);
  expect(c.of('pageview')[2].rt).toBe('/home');
});

test('form with inputs named id/name still sends the form id as a string', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await page.evaluate(() => {
    document.body.insertAdjacentHTML('beforeend', '<form id="contact" onsubmit="return false"><input name="name"><input name="id"><button id="cb">go</button></form>');
  });
  await page.click('#cb');
  await hide(page);
  await expect.poll(() => c.of('form').length).toBe(1);
  expect(c.of('form')[0].n).toBe('contact');
});

test('identify(123) sends uid as a string', async ({ page }) => {
  const c = await capture(page);
  await page.goto('/index.html');
  await trail(page, 'identify', 123);
  await hide(page);
  await expect.poll(() => c.of('identify').length).toBe(1);
  expect(c.of('identify')[0].uid).toBe('123');
});

test('forms and errors are opt-in (data-forms, data-errors)', async ({ page }) => {
  const c = await capture(page);
  await page.setContent('<p>x</p>'); // blank first, so goto below is a fresh load
  await page.goto('/full.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.evaluate(() => {
    document.body.insertAdjacentHTML('beforeend', '<form id="f" onsubmit="return false"><button id="fb">go</button></form>');
  });
  await page.click('#fb');
  await page.addScriptTag({ content: 'throw new Error("nope")' });
  await hide(page);
  await page.waitForTimeout(200);
  expect(c.of('form')).toHaveLength(0);
  expect(c.of('error')).toHaveLength(0);
});

test.describe('delivery: batching, beacon, retry', () => {
  test('pageview is sent immediately (own request)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/index.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    expect(c.reqs[0].map((e) => e.t)).toEqual(['pageview']);
  });

  test('track + outbound + error wait for leave, then go as one request with the engage', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/index.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    await page.evaluate(() => (window as any).trail.track('t1'));
    await page.click('#out');
    await page.addScriptTag({ content: 'throw new Error("e1")' });
    await page.clock.runFor(500);
    await page.waitForTimeout(100);
    expect(c.reqs).toHaveLength(1);
    await hide(page);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
    await expect.poll(() => c.reqs.length).toBe(2);
    await page.waitForTimeout(100);
    expect(c.reqs).toHaveLength(2);
    expect(c.reqs[1].map((e) => e.t).sort()).toEqual(['engage', 'error', 'event', 'outbound']);
  });

  test('requests per pageview <= 2 (load, track one event, leave)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/index.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    await page.evaluate(() => (window as any).trail.track('t1'));
    // real navigation is covered by bench/bench.mjs (counted server-side); routes miss unload beacons
    await hide(page);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
    await expect.poll(() => c.of('event').length).toBe(1);
    await page.waitForTimeout(100);
    expect(c.reqs.length).toBeLessThanOrEqual(2);
  });

  test('failed send retries with backoff and rc=1', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page, [503]);
    await page.goto('/index.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    expect(c.reqs[0][0].rc).toBeUndefined();
    await page.clock.runFor(500);
    await page.waitForTimeout(100);
    expect(c.reqs).toHaveLength(1);
    await page.clock.runFor(2500);
    await expect.poll(() => c.reqs.length).toBe(2);
    expect(c.reqs[1]).toMatchObject([{ t: 'pageview', rc: 1 }]);
    await page.clock.runFor(120000);
    await page.waitForTimeout(100);
    expect(c.reqs).toHaveLength(2);
  });

  test('full mode: unsent events persist and are resent with rc>=1 on next load', async ({ page }) => {
    await page.route('**/_t/e', (r) => r.abort());
    await page.goto('/index.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
    await page.unroute('**/_t/e');
    const c = await capture(page);
    await page.reload();
    await expect.poll(() => c.of('pageview').length).toBe(2);
    const old = c.of('pageview').find((e) => e.rc >= 1);
    expect(old?.u).toMatch(/index\.html$/);
    expect(c.of('pageview').filter((e) => !e.rc)).toHaveLength(1);
    expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
  });

  test('full mode: several tabs opened after a failure send the stored events once', async ({ page }) => {
    const got: Ev[] = [];
    let status = 503;
    await page.context().route('**/_t/e', async (route) => {
      if (status === 204) {
        got.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
        await new Promise((r) => setTimeout(r, 300)); // the next tabs load before the answer
      }
      await route.fulfill({ status }).catch(() => {});
    });
    await page.goto('/full.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
    const ctx = page.context();
    await page.close();
    status = 204;
    const tabs: Page[] = [];
    for (let i = 0; i < 3; i++) {
      tabs.push(await ctx.newPage());
      await tabs[i].goto('/index.html');
    }
    await expect.poll(() => got.filter((e) => !e.rc && e.t === 'pageview').length).toBe(3);
    await tabs[2].waitForTimeout(2500); // past the first retry delay
    // the time on that page is stored with it (U7), so the pageview is not the only one
    expect(got.filter((e) => e.rc && e.t === 'pageview')).toMatchObject([{ rc: 1, u: expect.stringMatching(/full\.html$/) }]);
    expect(got.filter((e) => e.rc && e.t === 'engage').length).toBeLessThanOrEqual(1);
    expect(await tabs[2].evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
  });

  test('full mode: stored events the server refuses again stay stored', async ({ page }) => {
    await page.route('**/_t/e', (r) => r.fulfill({ status: r.request().postData()!.includes('full.html') ? 503 : 204 }));
    await page.goto('/full.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('full.html');
    await page.goto('/index.html'); // sends them, refused again
    await page.waitForTimeout(500);
    expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toContain('full.html');
  });

  test('full mode: resent _t_q events report their age', async ({ page }) => {
    await page.clock.install();
    await page.route('**/_t/e', (r) => r.abort());
    await page.goto('/index.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
    await page.unroute('**/_t/e');
    const c = await capture(page);
    await page.clock.fastForward('02:00:00');
    await page.reload();
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview').find((e) => e.rc >= 1)?.c).toBeGreaterThanOrEqual(7200000);
  });

  test('consent(false) queued before load stops the persisted-queue resend', async ({ page }) => {
    await page.route('**/_t/e', (r) => r.abort());
    await page.goto('/full.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
    await hide(page); // time on this page is stored now, not when the page unloads
    await page.unroute('**/_t/e');
    const c = await capture(page);
    await page.addInitScript(() => ((window as any).trailq = [['consent', false]]));
    await page.reload();
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(0);
    expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
  });

  test('deny then grant: a send that fails during the denial is never retried', async ({ page }) => {
    await page.clock.install();
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const sent: Ev[] = [];
    let first = true;
    await page.route('**/_t/e', async (route) => {
      if (first) {
        first = false;
        await held;
        return route.abort();
      }
      sent.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
      await route.fulfill({ status: 204 });
    });
    await page.goto('/full.html');
    await expect.poll(() => first).toBe(false); // pageview in flight
    await trail(page, 'consent', false);
    release();
    await page.waitForTimeout(200); // the failure lands while denied
    await trail(page, 'consent', true);
    await trail(page, 'track', 'after');
    await page.clock.runFor(60000);
    await hide(page);
    await expect.poll(() => sent.filter((e) => e.n === 'after').length).toBe(1);
    expect(sent.filter((e) => e.t === 'pageview')).toEqual([]);
  });

  test('no batch is larger than 50 events', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/index.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    await page.evaluate(() => { for (let i = 0; i < 80; i++) (window as any).trail.track('e' + i); });
    await hide(page);
    await expect.poll(() => c.of('event').length).toBeGreaterThanOrEqual(50);
    await page.waitForTimeout(200);
    expect(c.reqs.every((r) => r.length <= 50)).toBe(true);
  });
});

test.describe('opt-in vitals and rage clicks (t.x.js)', () => {
  test('rage click: 3 fast clicks -> rage_click event', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/extras.html');
    await page.click('#b', { clickCount: 3, delay: 20 });
    await hide(page);
    await expect.poll(() => c.of('event').filter((e) => e.n === 'rage_click').length).toBe(1);
  });

  test('vitals reported on hide only when data-vitals', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/extras.html'); // waits for load, which waits for the injected t.x.js
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForTimeout(300); // let PerformanceObserver deliver the LCP entry
    await hide(page);
    await expect.poll(() => c.of('vital').length).toBeGreaterThan(0);
    expect(c.of('vital').every((v) => ['LCP', 'CLS', 'INP'].includes(v.n) && typeof v.d.value === 'number')).toBe(true);
  });

  test('without the attributes nothing is observed', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/index.html');
    await page.click('#b', { clickCount: 3, delay: 20 });
    await hide(page);
    await page.waitForTimeout(200);
    expect(c.of('vital')).toHaveLength(0);
    expect(c.of('event')).toHaveLength(0);
  });

  test('no extras file is requested without data-vitals/-rage/-forms/-errors', async ({ page }) => {
    const urls: string[] = [];
    page.on('request', (r) => urls.push(r.url()));
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForTimeout(200);
    expect(urls.filter((u) => u.includes('t.x.js'))).toHaveLength(0);
  });

  test('extras file is loaded from next to t.js when asked for', async ({ page }) => {
    const req = page.waitForRequest('**/_t/t.x.js');
    await page.goto('/extras.html');
    await req;
  });
});

// Records every storage write (setItem/removeItem, document.cookie sets) in __w and every getItem in __r.
const spy = () => {
  const w = window as any;
  w.__w = [];
  w.__r = []; // reads (getItem) go here, apart from writes
  for (const k of ['getItem', 'setItem', 'removeItem'] as const) {
    const f = Storage.prototype[k];
    Storage.prototype[k] = function (this: Storage, ...a: any[]) {
      (k == 'getItem' ? w.__r : w.__w).push(`${this === localStorage ? 'ls' : 'ss'}.${k}:${a[0]}`);
      return (f as any).apply(this, a);
    };
  }
  const c = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie')!;
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    get: () => c.get!.call(document),
    set: (v) => (w.__w.push('cookie:' + v), c.set!.call(document, v)),
  });
};
const writes = (page: Page): Promise<string[]> => page.evaluate(() => (window as any).__w);
const reads = (page: Page): Promise<string[]> => page.evaluate(() => (window as any).__r);
const trail = (page: Page, m: string, ...a: any[]) => page.evaluate(([m, a]) => (window as any).trail[m](...a), [m, a] as const);

test.describe('modes and consent', () => {
  test.beforeEach(({ page }) => page.addInitScript(spy));

  test('default: no storage writes, events have m:"p" and a:""', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'track', 'x');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    // no session id: the field is left out (up to v0.2.0 it went out as ""; the server reads both alike)
    expect(c.events.every((e) => e.m === 'p' && e.a === '' && e.ss === undefined)).toBe(true);
    expect(await writes(page)).toEqual([]);
  });

  test('default: consent(true) -> storage written, next events m:"f" with a uuid a; reload keeps full', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'consent', true);
    expect(await writes(page)).toEqual(expect.arrayContaining(['ls.setItem:_t_c', 'ls.setItem:_t_id']));
    expect(await page.evaluate(() => document.cookie)).toMatch(/_t_id=/);
    await trail(page, 'track', 'x');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0]).toMatchObject({ m: 'f', a: expect.stringMatching(/^[0-9a-f]{14,41}$/) });
    await page.reload();
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1]).toMatchObject({ m: 'f', a: c.of('event')[0].a });
  });

  test('consent(true) keeps events already queued', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'track', 'before');
    await trail(page, 'consent', true);
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0]).toMatchObject({ n: 'before', m: 'p', a: '' });
  });

  test('default: identify("u1") upgrades like consent(true)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'identify', 'u1');
    await hide(page);
    await expect.poll(() => c.of('identify').length).toBe(1);
    expect(c.of('identify')[0]).toMatchObject({ m: 'f', uid: 'u1', a: expect.stringMatching(/^[0-9a-f]{14,41}$/) });
    expect(await page.evaluate(() => localStorage.getItem('_t_c'))).toBe('1');
  });

  test('consent(false) after true -> state wiped, _t_c="0", nothing sent, reload sends nothing', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'consent', true);
    await trail(page, 'identify', 'u1');
    await trail(page, 'track', 'queued-before-denial');
    await trail(page, 'consent', false);
    const st = await page.evaluate(() => ({ c: document.cookie, ls: { ...localStorage }, ss: { ...sessionStorage } }));
    expect(st.c).not.toMatch(/_t_id=/);
    expect(st.ls).toEqual({ _t_c: '0' });
    expect(st.ss).toEqual({});
    const n = c.reqs.length;
    await trail(page, 'track', 'after');
    await trail(page, 'pageview');
    await hide(page);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
    await page.waitForTimeout(200);
    expect(c.reqs).toHaveLength(n);
    await page.reload();
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(n);
  });

  test('consent(false) while a send is failing: no retry goes out afterwards', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page, [503]);
    await page.goto('/full.html');
    await expect.poll(() => c.reqs.length).toBe(1);
    await page.waitForTimeout(100); // the 503 lands, a retry is armed
    await trail(page, 'consent', false);
    await page.clock.runFor(60000);
    await page.waitForTimeout(200);
    expect(c.reqs).toHaveLength(1);
    expect(await page.evaluate(() => document.cookie)).not.toMatch(/_t_id=/);
  });

  test('consent(true) after a denial resumes and clears the denial', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await trail(page, 'consent', false);
    await page.reload();
    await trail(page, 'consent', true);
    expect(await page.evaluate(() => localStorage.getItem('_t_c'))).toBe('1');
    await trail(page, 'track', 'back');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0].m).toBe('f');
  });

  // Refused on an earlier page, accepted on this one: the pageview held back goes out with the yes,
  // once, with its campaign and referrer and in the session of what follows.
  for (const url of ['/default.html', '/full.html'])
    test(`${url}: a no on an earlier page, a yes on a campaign page: that pageview is sent, once`, async ({ page }) => {
      const c = await capture(page);
      await page.goto(url);
      await expect.poll(() => c.of('pageview').length).toBe(1);
      await trail(page, 'consent', false);
      const n = c.reqs.length;
      const referer = 'https://news.example.com/post';
      await page.goto(url + '?utm_source=spring', { referer });
      await trail(page, 'track', 'while refused');
      await cycle(page);
      await page.waitForTimeout(1000);
      expect(c.reqs).toHaveLength(n); // still a no: nothing at all
      expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({ _t_c: '0' });

      await trail(page, 'consent', true);
      await trail(page, 'consent', true); // a second yes adds nothing
      await trail(page, 'track', 'Purchase');
      await cycle(page);
      await expect.poll(() => c.of('event').length).toBe(1);
      const sent = c.reqs.slice(n).flat();
      const pvs = sent.filter((e) => e.t === 'pageview');
      expect(pvs).toHaveLength(1);
      expect(pvs[0]).toMatchObject({ m: 'f', r: expect.stringContaining('https://news.example.com/'), u: expect.stringContaining('utm_source=spring'), a: expect.stringMatching(/^[0-9a-f]{14,41}$/) });
      expect(sent.every((e) => e.a === pvs[0].a && e.ss === pvs[0].ss)).toBe(true);
      expect(sent.filter((e) => e.t === 'engage').every((e) => e.e < 1000)).toBe(true); // not the time before the yes

      await page.evaluate(() => history.pushState({}, '', '/next')); // the page after it is one more, of the same person
      await expect.poll(() => c.of('pageview').length).toBe(3);
      expect(c.of('pageview')[2]).toMatchObject({ a: pvs[0].a, ss: pvs[0].ss });
    });

  test('a stored no and a yes waiting in the queue: one pageview', async ({ page }) => {
    const c = await capture(page);
    await page.addInitScript(() => {
      localStorage.setItem('_t_c', '0');
      (window as any).trailq = [['consent', true]];
    });
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForTimeout(300);
    expect(c.of('pageview')).toHaveLength(1);
  });

  test('data-mode=private: a no before load, then a yes: the pageview is sent, nothing is stored', async ({ page }) => {
    const c = await capture(page);
    await page.addInitScript(() => ((window as any).trailq = [['consent', false]]));
    await page.goto('/private.html');
    await page.waitForTimeout(200);
    expect(c.reqs).toHaveLength(0);
    await trail(page, 'consent', true);
    await trail(page, 'consent', true);
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(1);
    expect(c.of('pageview')[0]).toMatchObject({ m: 'p', a: '' });
    expect(await writes(page)).toEqual([]);
  });

  test('a yes, a no and a yes on one page: its pageview was sent already and is not sent again', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    for (const g of [true, false, true]) await trail(page, 'consent', g);
    await page.waitForTimeout(300);
    expect(c.of('pageview')).toHaveLength(1);
  });

  // A denial empties the queue and the list of failed events. They must stay two lists: as one,
  // every event made after a later yes is also "failed", is written to _t_q when its batch is
  // answered, and is sent a second time by the next page.
  for (const url of ['/default.html', '/full.html'])
    for (const reload of [true, false])
      test(`${url}: a no, ${reload ? 'a new load, ' : ''}a yes: an event that was delivered is not sent again`, async ({ page }) => {
        const c = await capture(page);
        await page.goto(url);
        await trail(page, 'consent', false);
        if (reload) await page.reload();
        await trail(page, 'consent', true);
        await trail(page, 'track', 'Purchase');
        await cycle(page); // a tab switch: the batch goes out and is answered 204
        await expect.poll(() => c.events.filter((e) => e.n === 'Purchase').length).toBe(1);
        await page.waitForTimeout(200); // the answer lands
        expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
        const n = c.of('pageview').length;
        await page.reload();
        await expect.poll(() => c.of('pageview').length).toBe(n + 1);
        await page.waitForTimeout(300);
        expect(c.events.filter((e) => e.n === 'Purchase')).toHaveLength(1);
      });

  test('data-mode=full: storage from first pageview, m:"f"', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    expect(c.of('pageview')[0]).toMatchObject({ m: 'f', a: expect.stringMatching(/^[0-9a-f]{14,41}$/) });
    expect(await writes(page)).toEqual(expect.arrayContaining([expect.stringMatching(/^cookie:_t_id=/), 'ls.setItem:_t_id', 'ls.setItem:_t_s']));
  });

  test('data-mode=private: consent(true) and identify do not upgrade, no storage ever', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/private.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'consent', true);
    await trail(page, 'identify', 'u1');
    await trail(page, 'track', 'x');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.events.every((e) => e.m === 'p' && e.a === '')).toBe(true);
    expect(c.of('identify')).toHaveLength(0); // the server rejects identify in private mode
    expect(await writes(page)).toEqual([]);
  });

  test('data-mode=private: no storage reads or writes, even after consent(false)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/private.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'consent', false);
    await trail(page, 'track', 'x');
    await hide(page);
    await page.waitForTimeout(100);
    expect(c.of('event')).toHaveLength(0);
    expect(await writes(page)).toEqual([]);
    expect(await reads(page)).toEqual([]);
  });

  for (const [name, init] of [
    ['DNT=1', () => Object.defineProperty(Navigator.prototype, 'doNotTrack', { get: () => '1' })],
    ['GPC', () => Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', { get: () => true })],
  ] as const)
    test(`${name} -> zero requests, no storage`, async ({ page }) => {
      await page.addInitScript(init);
      const c = await capture(page);
      await page.goto('/full.html');
      await page.waitForTimeout(300);
      await hide(page);
      await page.waitForTimeout(100);
      expect(c.reqs).toHaveLength(0);
      expect(await writes(page)).toEqual([]);
    });

  test('data-dnt=off with DNT=1 -> requests flow', async ({ page }) => {
    await page.addInitScript(() => Object.defineProperty(Navigator.prototype, 'doNotTrack', { get: () => '1' }));
    const c = await capture(page);
    await page.goto('/dnt.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
  });

  test('named click: click inside [data-trail] -> event n=<name>; not in private mode', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await page.click('#named');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0]).toMatchObject({ n: 'Signup', m: 'f' });

    const p = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => p.of('pageview').length).toBe(1);
    await page.click('#named');
    await hide(page);
    await page.waitForTimeout(200);
    expect(p.of('event')).toHaveLength(0);
  });

  test('t.p.js: no storage, no upgrade; pageview, engage, outbound, error still work', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/p.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'consent', true);
    await trail(page, 'identify', 'u1');
    await page.click('#out');
    await page.click('#named');
    await page.addScriptTag({ content: 'throw new Error("p1")' });
    await page.clock.runFor(500);
    await hide(page);
    await expect.poll(() => c.reqs.length).toBe(2);
    expect(c.reqs[1].map((e) => e.t).sort()).toEqual(['engage', 'error', 'outbound']);
    expect(c.events.every((e) => e.m === 'p' && e.a === '')).toBe(true);
    expect(await writes(page)).toEqual([]);
  });
});

test('prerender: no pageview until activation, then exactly one', async ({ page, browserName }) => {
  test.skip(browserName !== 'chromium', 'only Chromium prerenders pages and has document.onprerenderingchange');
  const c = await capture(page);
  await page.goto('/prerender.html');
  await page.waitForTimeout(300);
  expect(c.of('pageview')).toHaveLength(0);
  await page.evaluate(() => {
    (window as any).__pr = false;
    document.dispatchEvent(new Event('prerenderingchange'));
  });
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.waitForTimeout(200);
  expect(c.of('pageview')).toHaveLength(1);
  expect(c.of('pageview')[0].rt).toBeUndefined();
  expect(c.of('pageview')[0].r).toBe(await page.evaluate(() => document.referrer));
});

test.describe('data-hash (t.x.js)', () => {
  test('hashchange and pushState hash navigations are pageviews', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/hash.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => (location.hash = '#/a'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await page.evaluate(() => history.pushState(null, '', '#/b'));
    await expect.poll(() => c.of('pageview').length).toBe(3);
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(3);
    expect(c.of('pageview')[2].u).toMatch(/#\/b$/);
  });

  // The core leaves out a replaceState that changes only the query string (#354), so a new hash
  // route written together with one is counted here, and once, with data-query or without.
  for (const attrs of ['', 'data-query'])
    test(`a new hash route with a new query string is one pageview (data-hash ${attrs})`, async ({ page }) => {
      const c = await capture(page);
      await page.route('**/app', (r) =>
        r.fulfill({ contentType: 'text/html', body: `<!doctype html><script defer src="/_t/t.js" data-site="demo" data-mode="full" data-dev data-hash ${attrs}></script>` }),
      );
      const extras = page.waitForResponse('**/t.x.js');
      await page.goto('/app#/one');
      await extras;
      await page.waitForTimeout(200);
      for (const [how, url] of [
        ['replaceState', '/app?tab=2#/two'],
        ['replaceState', '/app?tab=2#/three'],
        ['pushState', '/app?tab=3#/four'],
        ['replaceState', '/other?tab=4#/five'],
      ])
        await page.evaluate(([how, url]) => (history as any)[how](null, '', url), [how, url]);
      await page.waitForTimeout(300);
      expect(c.of('pageview').map((e) => new URL(e.u).hash)).toEqual(['#/one', '#/two', '#/three', '#/four', '#/five']);
    });

  test('in-page anchors are not pageviews', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/hash.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => (location.hash = '#section'));
    await page.waitForTimeout(300);
    expect(c.of('pageview')).toHaveLength(1);
  });

  test('without data-hash, hash routes are not pageviews', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => (location.hash = '#/a'));
    await page.waitForTimeout(300);
    expect(c.of('pageview')).toHaveLength(1);
  });
});

test.describe('visit token', () => {
  test('private: pageview response x-trail-k is echoed as k on later events', async ({ page }) => {
    const c = await capture(page, [], { 'x-trail-k': 'TOK', 'access-control-expose-headers': 'x-trail-k' });
    await page.goto('/private.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    expect(c.of('pageview')[0]).not.toHaveProperty('k'); // no k before a token arrives
    await expect.poll(() => page.evaluate(() => 1)).toBe(1);
    await page.waitForTimeout(200);
    await page.evaluate(() => (window as any).trail.track('x'));
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0].k).toBe('TOK');
    expect(c.of('engage').every((e) => e.k === 'TOK')).toBe(true);
  });

  test('k from a late pageview response is still echoed', async ({ page }) => {
    const c = await capture(page, [], { 'x-trail-k': 'LATE' }, 500);
    await page.goto('/private.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => history.pushState({}, '', '/index.html?p=2')); // before the response arrives
    await page.waitForTimeout(900);
    await page.evaluate(() => (window as any).trail.track('later'));
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0].k).toBe('LATE');
  });
});

// The queue stub as site/docs/add/script-tag.md prints it today, read from the page itself so
// the two cannot drift apart, and the one printed up to v0.2.0, which sites have already pasted.
const docStub = () => {
  const md = readFileSync(new URL('../../site/docs/add/script-tag.md', import.meta.url), 'utf8');
  const m = md.match(/<script>\n\s*(window\.trail = [^\n]+)\n<\/script>/);
  if (!m) throw new Error('queue stub not found in site/docs/add/script-tag.md');
  return m[1];
};
const OLD_STUB = 'window.trail = window.trail || function () { (window.trailq = window.trailq || []).push(arguments); };';
const stubPage = async (page: Page, stub: string, call: string, attrs = '') => {
  const body = `<!doctype html><meta charset="utf-8"><script>${stub}\n${call}</script><script defer src="/_t/t.js" data-site="demo" data-dev ${attrs}></script>`;
  await page.route('**/stub.html', (r) => r.fulfill({ contentType: 'text/html', body }));
  await page.goto('/stub.html');
};

test.describe('queue stub from the docs (#34, #120)', () => {
  for (const [name, stub] of [['current docs', docStub()], ['docs up to v0.2.0', OLD_STUB]] as const) {
    test(`${name}: a queued track() is sent, and so is the pageview`, async ({ page }) => {
      const c = await capture(page);
      await stubPage(page, stub, "trail('track', 'Signup', { plan: 'pro' });");
      await expect.poll(() => c.of('pageview').length).toBe(1);
      await hide(page);
      await expect.poll(() => c.of('event').length).toBe(1);
      expect(c.of('event')[0]).toMatchObject({ n: 'Signup', d: { plan: 'pro' } });
    });

    test(`${name}: a queued consent(false) is honoured on this page and the next`, async ({ page }) => {
      const c = await capture(page);
      await stubPage(page, stub, "trail('consent', false);", 'data-mode="full"');
      await page.waitForTimeout(300);
      expect(c.reqs).toHaveLength(0);
      expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({ _t_c: '0' });
      expect(await page.evaluate(() => document.cookie)).not.toMatch(/_t_id=/);
      await page.goto('/full.html');
      await page.waitForTimeout(300);
      expect(c.reqs).toHaveLength(0);
    });
  }
});

test.describe('a denial reaches every open page (#37)', () => {
  const state = (page: Page) => page.evaluate(() => ({ cookie: document.cookie, ls: { ...localStorage } }));
  const deniedElsewhere = async (page: Page, url: string) => {
    const other = await page.context().newPage();
    await other.goto(url);
    await other.evaluate(() => (window as any).trail.consent(false));
    await other.close();
  };

  test('full mode: after consent(false) in another tab, this one sends and stores nothing', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await deniedElsewhere(page, '/full.html');
    const n = c.reqs.length;
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await page.evaluate(() => history.pushState({}, '', '/three'));
    await trail(page, 'identify', 'userA');
    await trail(page, 'track', 'x');
    await trail(page, 'reset');
    await hide(page);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(n);
    const st = await state(page);
    expect(st.ls).toEqual({ _t_c: '0' });
    expect(st.cookie).not.toMatch(/_t_id=/);
  });

  test('default mode: identify() in another tab does not undo the denial', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await deniedElsewhere(page, '/default.html');
    const n = c.reqs.length;
    await trail(page, 'identify', 'userA');
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await hide(page);
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(n); // not even private-mode events
    const st = await state(page);
    expect(st.ls).toEqual({ _t_c: '0' });
    expect(st.cookie).not.toMatch(/_t_id=/);
    await page.reload();
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(n);
  });

  test('a failure that lands after a denial in another tab is not written to storage', async ({ page }) => {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    await page.route('**/_t/e', async (route) => {
      await held;
      await route.abort();
    });
    await page.goto('/full.html');
    await deniedElsewhere(page, '/full.html');
    release();
    await page.waitForTimeout(300);
    expect((await state(page)).ls).toEqual({ _t_c: '0' });
  });

  test('a success that lands after a denial in another tab does not write an older failure to storage', async ({ page }) => {
    await page.clock.install(); // the retry of the failure must not run by itself
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    let n = 0;
    await page.route('**/_t/e', async (route) => {
      if (++n === 1) return route.fulfill({ status: 503 });
      await held;
      await route.fulfill({ status: 204 });
    });
    await page.goto('/full.html');
    await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await expect.poll(() => n).toBe(2); // in flight
    // what consent(false) in another tab leaves behind
    await page.evaluate(() => {
      localStorage.clear();
      localStorage.setItem('_t_c', '0');
      document.cookie = '_t_id=;Max-Age=0;Path=/';
    });
    release();
    await page.waitForTimeout(300);
    expect((await state(page)).ls).toEqual({ _t_c: '0' });
  });

  test('a page restored from the back/forward cache after the denial stays silent', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
    await expect.poll(() => c.of('engage').length).toBe(1);
    await deniedElsewhere(page, '/full.html'); // the next page says no
    const n = c.reqs.length;
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))); // Back
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await hide(page);
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(n);
    expect((await state(page)).ls).toEqual({ _t_c: '0' });
  });

  test('a load after a denial removes identifiers left behind', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/nodev.html'); // same origin, tracker off: set the state up by hand
    await page.evaluate(() => {
      for (const [k, v] of Object.entries({ _t_c: '0', _t_id: 'left', _t_s: '{"id":"left"}', _t_u: 'userA', _t_q: '[]' })) localStorage.setItem(k, v);
      document.cookie = '_t_id=left;Path=/';
    });
    await page.goto('/full.html');
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(0);
    const st = await state(page);
    expect(st.ls).toEqual({ _t_c: '0' });
    expect(st.cookie).not.toMatch(/_t_id=/);
  });

  test('consent(true) in another tab upgrades this one too, under the same id', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const other = await page.context().newPage();
    await other.goto('/default.html');
    await other.evaluate(() => (window as any).trail.consent(true));
    const id = await other.evaluate(() => localStorage.getItem('_t_id'));
    await other.close();
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1]).toMatchObject({ m: 'f', a: id });
  });

  // The first thing this tab sends after the yes is its time on page. It must already be a
  // complete full-mode event: the id and the session of the yes, not an engage with no session
  // (the session was read before the tab followed), which the server can put nowhere.
  test('consent(true) in another tab: time on this page goes out under the id and the session of the yes', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/default.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const other = await page.context().newPage();
    await other.goto('/default.html');
    await other.evaluate(() => (window as any).trail.consent(true));
    const yes = await other.evaluate(() => ({ a: localStorage.getItem('_t_id'), ss: JSON.parse(localStorage.getItem('_t_s')!).id }));
    await other.close();
    await page.clock.runFor(5000);
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    expect(c.of('engage')[0]).toMatchObject({ m: 'f', ...yes });
  });

  // This tab landed from a campaign, the yes is given on an inside page in another tab. This
  // page did not land again: it goes on in the session of the yes and does not begin one for
  // its own landing source, which would hold its events and no pageview.
  test('consent(true) in another tab: a page that landed from a campaign joins the session of the yes', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/default.html?utm_source=newsletter');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const other = await page.context().newPage();
    await other.goto('/default.html');
    await other.evaluate(() => (window as any).trail.consent(true));
    const yes = await other.evaluate(() => ({ a: localStorage.getItem('_t_id'), ss: JSON.parse(localStorage.getItem('_t_s')!).id }));
    await other.close();
    await page.clock.runFor(5000);
    await trail(page, 'track', 'x');
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    expect(c.of('event')[0]).toMatchObject({ m: 'f', ...yes });
    expect(c.of('engage')[0]).toMatchObject({ m: 'f', ...yes });
    // the next page of a single-page app stays in it too
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1]).toMatchObject({ m: 'f', ...yes });
  });

  // The visitor says no in one tab and yes in this one, which has not sent anything since and so
  // has not seen the no. The yes must not carry on with what the no covered: the old id, the
  // signed-in user and the events still waiting here.
  for (const [mode, url] of [['full', '/full.html'], ['default', '/default.html']] as const)
    test(`${mode} mode: consent(true) after a denial in another tab starts clean`, async ({ page }) => {
      const c = await capture(page);
      await page.goto(url);
      await expect.poll(() => c.of('pageview').length).toBe(1);
      await trail(page, 'consent', true); // default mode: full from here on
      await trail(page, 'identify', 'userA');
      await hide(page);
      await expect.poll(() => c.of('identify').length).toBe(1);
      const old = c.of('identify')[0].a;
      expect(old).toMatch(/^[0-9a-f]+\d+$/);
      const sent = c.events.length;
      await page.evaluate(() => {
        delete (document as any).visibilityState;
        delete (document as any).hidden;
        document.dispatchEvent(new Event('visibilitychange'));
      });
      await trail(page, 'track', 'before the no'); // waits in this tab's queue
      await deniedElsewhere(page, url);
      expect((await state(page)).ls).toEqual({ _t_c: '0' });

      await trail(page, 'consent', true);
      await page.evaluate(() => history.pushState({}, '', '/after-yes'));
      await expect.poll(() => c.of('pageview').length).toBe(2);
      const pv = c.of('pageview')[1];
      expect(pv.m).toBe('f');
      expect(pv.a).toMatch(/^[0-9a-f]+\d+$/);
      expect(pv.a).not.toBe(old);
      expect(pv.uid).toBeUndefined();
      await hide(page);
      await page.waitForTimeout(300);
      expect(c.events.filter((e) => e.n === 'before the no')).toEqual([]);
      expect(c.events.slice(sent).filter((e) => e.a === old || e.uid)).toEqual([]);
      const st = await state(page);
      expect(st.ls._t_c).toBe('1');
      expect(st.ls._t_id).toBe(pv.a);
      expect(st.ls._t_u).toBeUndefined();
      expect(st.cookie).toContain('_t_id=' + pv.a);
    });

  // A tab that has seen the no stays stopped when the yes is given in another tab: reading the
  // choice again on a stopped page did not fit in t.js. Its next load starts in full mode.
  test('after a no and then a yes in another tab, this tab records again from its next load', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const other = await page.context().newPage();
    await other.goto('/full.html');
    await other.evaluate(() => (window as any).trail.consent(false));
    await trail(page, 'track', 'x'); // this tab sees the no
    expect((await state(page)).ls).toEqual({ _t_c: '0' });
    await other.evaluate(() => (window as any).trail.consent(true));
    const id = await other.evaluate(() => localStorage.getItem('_t_id'));
    await other.close();
    await page.reload();
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1]).toMatchObject({ m: 'f', a: id });
  });
});

test.describe('two tabs, one identity (#36)', () => {
  test('two tabs: the tab that missed an account switch follows the current id (#36)', async ({ page }) => {
    const c = await capture(page); // this tab loads signed out and is never reloaded
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const x = c.of('pageview')[0].a;
    const tab1 = await page.context().newPage();
    await tab1.goto('/full.html');
    await tab1.evaluate(() => {
      const t = (window as any).trail;
      t.identify('userA'); // x now belongs to userA
      t.reset();
      t.identify('userB');
    });
    const y = await tab1.evaluate(() => localStorage.getItem('_t_id'));
    expect(y).not.toBe(x);
    await trail(page, 'identify', 'userB'); // the app in this tab sees the new login
    await page.evaluate(() => history.pushState({}, '', '/b-private-page'));
    await trail(page, 'track', 'Purchase', { amount: 99, currency: 'USD' });
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('identify')).toMatchObject([{ a: y, uid: 'userB' }]);
    expect(c.of('pageview')[1]).toMatchObject({ a: y, uid: 'userB' });
    expect(c.of('event')[0]).toMatchObject({ a: y, uid: 'userB', n: 'Purchase' });
    expect(c.events.filter((e) => e.uid === 'userB' && e.a === x)).toEqual([]); // nothing of B's under A's id
  });

  test('two tabs: reset() in one tab ends the identity in the other (#36)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await trail(page, 'identify', 'userA');
    const x = await page.evaluate(() => localStorage.getItem('_t_id'));
    const tab1 = await page.context().newPage();
    await tab1.goto('/full.html');
    await tab1.evaluate(() => (window as any).trail.reset());
    await page.evaluate(() => history.pushState({}, '', '/after-logout'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    const pv = c.of('pageview')[1];
    expect(pv.a).not.toBe(x);
    expect(pv.uid).toBeUndefined();
  });
});

test.describe('identify() without an id (#38)', () => {
  // false: trail.identify(loggedIn && user.id) for a visitor who is not signed in
  for (const v of ['undefined', 'null', "''", 'false', '0', 'NaN'])
    test(`identify(${v}) is ignored: no upgrade, no storage, no event (#38)`, async ({ page }) => {
      await page.addInitScript(spy);
      const c = await capture(page);
      await page.goto('/default.html');
      await expect.poll(() => c.of('pageview').length).toBe(1);
      await page.evaluate(`trail.identify(${v})`); // identify(user?.id) before the user has loaded
      await trail(page, 'track', 'x');
      await hide(page);
      await expect.poll(() => c.of('event').length).toBe(1);
      expect(c.of('identify')).toHaveLength(0);
      expect(c.events.every((e) => e.m === 'p' && e.a === '' && e.uid === undefined)).toBe(true);
      expect(await writes(page)).toEqual([]);
    });

  test('identify(undefined) in full mode keeps the visitor anonymous (#38)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate('trail.identify(undefined); trail.identify(null); trail.identify(false)');
    await trail(page, 'track', 'x');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('identify')).toHaveLength(0);
    expect(c.of('event')[0].uid).toBeUndefined();
    expect(await page.evaluate(() => localStorage.getItem('_t_u'))).toBeNull();
  });
});

test.describe('time on page (#121, #355)', () => {
  test('a page read for 40 minutes: the engage carries the session of its pageview (#121, #355)', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.clock.fastForward('40:00');
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    const en = c.of('engage')[0];
    expect(en.ss).toBe(c.of('pageview')[0].ss);
    expect(en.e).toBeGreaterThanOrEqual(40 * 60 * 1000);
  });

  test('a tab hidden for 40 minutes and read again: the later time folds into the same pageview (#121)', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.clock.runFor(5000);
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    await page.clock.fastForward('40:00');
    await page.evaluate(() => {
      delete (document as any).visibilityState;
      delete (document as any).hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await page.clock.runFor(5000);
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(2);
    expect(c.of('engage').map((e) => e.ss)).toEqual([c.of('pageview')[0].ss, c.of('pageview')[0].ss]);
    expect(c.of('engage')[1].e).toBeGreaterThanOrEqual(10000);
    expect(c.of('engage')[1].e).toBeLessThan(60000); // the hidden 40 minutes do not count
  });
});

test.describe('calls queued before the tracker loads (#139)', () => {
  test('calls queued before load share the session of the pageview (#139)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html'); // an earlier visit leaves a session behind
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.goto('/queuefull.html?utm_source=newsletter'); // back through a campaign link
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    const pv = c.of('pageview')[1];
    expect(pv.ss).not.toBe(c.of('pageview')[0].ss); // a new source is a new session
    expect(c.of('event')[0]).toMatchObject({ n: 'early', ss: pv.ss });
  });

  test('no engage goes out before the first pageview (prerender)', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'only Chromium prerenders pages and has document.onprerenderingchange');
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/prerender.html');
    // activation: the page turns visible, then prerenderingchange fires
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await page.clock.runFor(50);
    await page.evaluate(() => {
      (window as any).__pr = false;
      document.dispatchEvent(new Event('prerenderingchange'));
    });
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.clock.runFor(500);
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    expect(c.of('engage')[0].u).toMatch(/prerender\.html$/);
  });
});

test.describe('consent upgrade (#35, #123)', () => {
  test('default: after consent(true) the full session keeps the landing source and the visit token (#35, #123)', async ({ page }) => {
    const c = await capture(page, [], { 'x-trail-k': 'TOK', 'access-control-expose-headers': 'x-trail-k' });
    await page.goto('/default.html?utm_source=newsletter');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForTimeout(200); // the token arrives
    await trail(page, 'consent', true);
    await trail(page, 'track', 'Signup');
    // the same campaign URL again: it must not look like a new source, and so a new session
    await page.evaluate(() => history.pushState({}, '', '/default.html?utm_source=newsletter&step=2'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    const [ev] = c.of('event');
    const pv = c.of('pageview')[1];
    const landing = c.of('engage').find((e) => !e.u.includes('step=2'))!; // time on the landing page
    expect(ev).toMatchObject({ m: 'f', k: 'TOK' }); // k lets the server join the private visit to the new id
    expect(pv.ss).toBe(ev.ss);
    expect(landing).toMatchObject({ m: 'f', ss: ev.ss, k: 'TOK' });
  });
});

// The npm package as an app uses it, bundled from its source: inject() and the app's first calls
// run before the tracker file has arrived.
test('npm package: identify() at app start upgrades after the page\'s private pageview (#35, #123)', async ({ page }) => {
  const sdk = await build({
    entryPoints: [fileURLToPath(new URL('../../packages/trail-analytics/src/index.ts', import.meta.url))],
    bundle: true,
    format: 'iife',
    globalName: 'TA',
    write: false,
  });
  const body = `<!doctype html><meta charset="utf-8"><script>${sdk.outputFiles[0].text}\nTA.inject({ site: 'demo', dev: true }); TA.identify('u1');</script>`;
  await page.route('**/app.html', (r) => r.fulfill({ contentType: 'text/html', body }));
  const c = await capture(page, [], { 'x-trail-k': 'TOK', 'access-control-expose-headers': 'x-trail-k' });
  await page.goto('/app.html');
  await expect.poll(() => c.of('pageview').length).toBe(1);
  await page.waitForTimeout(200); // the token arrives
  await hide(page);
  await expect.poll(() => c.of('identify').length).toBe(1);
  // The server knows the visit, and the pages before this one, by this page's private pageview:
  // the identify must come after it and carry its token, or the person is counted twice.
  expect(c.of('pageview')[0]).toMatchObject({ m: 'p', a: '' });
  expect(c.of('identify')[0]).toMatchObject({ m: 'f', uid: 'u1', k: 'TOK' });
});

// The server puts a token on the answer to a pageview only (internal/ingest), and the page keeps it:
// a tab switch after a long read must not make it forget the visit it belongs to.
test('default: consent after a long read with a tab switch still names the landing visit (#35, #355)', async ({ page }) => {
  await page.clock.install();
  const seen: Ev[] = [];
  await page.route('**/_t/e', async (route) => {
    const batch: Ev[] = [].concat(JSON.parse(route.request().postData() ?? 'null'));
    seen.push(...batch);
    const pv = batch.some((e) => e.t === 'pageview');
    await route.fulfill({ status: 204, headers: { 'access-control-expose-headers': 'x-trail-k', ...(pv ? { 'x-trail-k': 'K' + new URL(batch[0].u).pathname } : {}) } });
  });
  const of = (t: string) => seen.filter((e) => e.t === t);
  await page.goto('/default.html?utm_source=newsletter');
  await expect.poll(() => of('pageview').length).toBe(1);
  await page.clock.fastForward('45:00');
  await cycle(page);
  await expect.poll(() => of('engage').length).toBe(1);
  await page.clock.fastForward('05:00');
  await cycle(page);
  await expect.poll(() => of('engage').length).toBe(2);
  await trail(page, 'consent', true);
  await page.evaluate(() => history.pushState({}, '', '/signup'));
  await expect.poll(() => of('pageview').length).toBe(2);
  expect(of('engage').map((e) => e.k)).toEqual(['K/default.html', 'K/default.html']);
  expect(of('pageview')[1]).toMatchObject({ m: 'f', k: 'K/default.html' });
});

// Answers like the server: a token on the answer to a private pageview only, named after its path.
const tokens = async (page: Page, delay = 0) => {
  const seen: Ev[] = [];
  await page.route('**/_t/e', async (route) => {
    const batch: Ev[] = [].concat(JSON.parse(route.request().postData() ?? 'null'));
    seen.push(...batch);
    const pv = batch.filter((e) => e.t === 'pageview' && e.m === 'p').pop();
    if (delay) await new Promise((r) => setTimeout(r, delay));
    await route.fulfill({ status: 204, headers: { 'access-control-expose-headers': 'x-trail-k', ...(pv ? { 'x-trail-k': 'K' + new URL(pv.u).pathname } : {}) } });
  });
  return (t: string) => seen.filter((e) => e.t === t);
};

test.describe('events made before the pageview is answered (#35, #123, #355)', () => {
  test('track() before load, then consent and a navigation: the event names the landing visit', async ({ page }) => {
    const of = await tokens(page);
    await page.goto('/queue.html?utm_source=newsletter');
    await expect.poll(() => of('pageview').length).toBe(1);
    await page.waitForTimeout(200); // the token arrives
    await trail(page, 'consent', true);
    await page.evaluate(() => history.pushState({}, '', '/signup'));
    await expect.poll(() => of('pageview').length).toBe(2);
    await hide(page);
    await expect.poll(() => of('event').length).toBe(1);
    expect(of('event')[0]).toMatchObject({ n: 'early', m: 'p', k: 'K/queue.html' });
    expect(of('pageview')[1]).toMatchObject({ m: 'f', k: 'K/queue.html' });
  });

  test('track() before load, then a read of 45 minutes', async ({ page }) => {
    await page.clock.install();
    const of = await tokens(page);
    await page.goto('/queue.html');
    await expect.poll(() => of('pageview').length).toBe(1);
    await page.waitForTimeout(200);
    await page.clock.fastForward('45:00');
    await hide(page);
    await expect.poll(() => of('event').length).toBe(1);
    expect(of('event')[0]).toMatchObject({ n: 'early', k: 'K/queue.html' });
  });

  test('every event names the visit of the page it was made on, also after a long read of the page before', async ({ page }) => {
    await page.clock.install();
    const of = await tokens(page, 100);
    await page.goto('/queue.html'); // tracks 'early' before load
    await expect.poll(() => of('pageview').length).toBe(1);
    await page.waitForTimeout(300);
    await page.clock.fastForward('45:00');
    await page.evaluate(() => {
      history.pushState({}, '', '/two');
      (window as any).trail.track('on mount'); // before /two is answered
    });
    await expect.poll(() => of('pageview').length).toBe(2);
    await page.waitForTimeout(300);
    await page.clock.fastForward('45:00');
    await hide(page);
    await expect.poll(() => of('event').length).toBe(2);
    expect(of('event').map((e) => [e.n, e.k])).toEqual([['early', 'K/queue.html'], ['on mount', 'K/two']]);
    expect(of('engage').map((e) => e.k)).toEqual(['K/queue.html', 'K/two']);
  });
});

// The yes at once, then a long read: the session the tracker began at the yes is over, so the
// next event has another one and the time on the page still names the first. The server sorts
// that out by the visit token (internal/ingest), so both must carry it, in full mode.
test.describe('a long read after the yes (#121, #355)', () => {
  for (const [what, act] of [
    ['an outbound click', (page: Page) => page.click('#out')],
    ['a pushState', (page: Page) => page.evaluate(() => history.pushState({}, '', '/two'))],
  ] as const)
    test(`consent(true), 40 minutes, then ${what}: the time on the page carries the token of its pageview`, async ({ page }) => {
      await page.clock.install();
      const of = await tokens(page);
      await page.goto('/default.html');
      await expect.poll(() => of('pageview').length).toBe(1);
      await page.waitForTimeout(200); // the token arrives
      await trail(page, 'consent', true);
      await page.clock.fastForward('40:00');
      await act(page);
      await hide(page);
      await expect.poll(() => of('engage').length).toBeGreaterThan(0);
      const next = of('outbound')[0] ?? of('pageview')[1];
      expect(next).toMatchObject({ m: 'f', k: 'K/default.html', ss: expect.any(String) });
      const en = of('engage')[0];
      expect(en).toMatchObject({ m: 'f', k: 'K/default.html', ss: expect.any(String), a: next.a });
      expect(en.u).toMatch(/default\.html$/);
      expect(en.e).toBeGreaterThanOrEqual(2400000);
    });
});

test.describe('leaving before the answer (#122)', () => {
  test('Chromium: leaving before the pageview is answered does not store it for a second send (#122)', async ({ page }) => {
    const seen: Ev[] = [];
    await page.route('**/_t/e', async (route) => {
      seen.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
      await new Promise((r) => setTimeout(r, 1200)); // a slow server: the visitor is gone before the answer
      await route.fulfill({ status: 204 }).catch(() => {});
    });
    await page.goto('/full.html');
    await expect.poll(() => seen.length).toBe(1);
    await page.reload();
    await expect.poll(() => seen.filter((e) => e.t === 'pageview' && !e.rc).length).toBe(2);
    await page.waitForTimeout(2500); // past the first retry delay
    expect(seen.filter((e) => e.rc)).toEqual([]);
    expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
  });
});

// A purchase made while the server restarts: the page knows that its pageview failed.
test('full mode: a purchase made while the server is down arrives once, on a later page (U7)', async ({ page }) => {
  let down = false;
  const got: Ev[] = [];
  await page.context().route('**/_t/e', async (route) => {
    if (!down) got.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
    await route.fulfill({ status: down ? 502 : 204 }).catch(() => {});
  });
  await page.goto('/index.html');
  await expect.poll(() => got.length).toBe(1);
  down = true;
  await page.goto('/full.html');
  await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('full.html');
  await trail(page, 'track', 'Purchase', { amount: 19 });
  await page.goto('/index.html'); // moves on, the server is still down
  await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('Purchase');
  down = false;
  await page.context().newPage().then((tab) => tab.goto('/index.html')); // a second tab, and Back
  await page.goBack();
  await page.waitForTimeout(4500); // past the retries of every page
  expect(got.filter((e) => e.n === 'Purchase')).toMatchObject([{ rc: 2, d: { amount: 19 } }]);
  expect(got.filter((e) => e.t === 'pageview' && e.rc)).toHaveLength(2); // the two pages opened while it was down, once each
});

// An outage: `got` holds what the server took once it was back.
async function outage(page: Page) {
  const o = { down: true, asked: 0, got: [] as Ev[], stored: () => page.evaluate(() => localStorage.getItem('_t_q')) };
  await page.clock.install();
  await page.route('**/_t/e', async (route) => {
    o.asked++;
    if (!o.down) o.got.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
    await route.fulfill({ status: o.down ? 502 : 204 });
  });
  await page.goto('/full.html');
  await expect.poll(o.stored).toContain('pageview');
  return o;
}

// On a phone the visitor switches app instead of going to another page.
test('full mode: a purchase made while the server is down arrives once when the page is only hidden (U7)', async ({ page }) => {
  const o = await outage(page);
  await trail(page, 'track', 'Purchase', { amount: 19 });
  await hide(page);
  await expect.poll(o.stored).toContain('Purchase');
  o.down = false;
  await page.clock.runFor(10000);
  await expect.poll(() => o.got.filter((e) => e.n === 'Purchase').length).toBe(1);
  await page.clock.runFor(600000);
  await page.waitForTimeout(100);
  expect(o.got.filter((e) => e.n === 'Purchase')).toMatchObject([{ d: { amount: 19 } }]);
  expect(o.got.filter((e) => e.t === 'pageview')).toHaveLength(1);
});

// The browser gives up a request when the page goes away, and the retry has taken the purchase out of storage.
test('full mode: a purchase whose retry is under way when the visitor leaves waits for the next page (U7)', async ({ page }) => {
  let asked = 0;
  await page.context().route('**/_t/e', async (route) => {
    if (++asked === 2) await new Promise((r) => setTimeout(r, 1500)); // the retry, 1 s after the pageview
    await route.fulfill({ status: 502 }).catch(() => {});
  });
  const stored = () => page.evaluate(() => localStorage.getItem('_t_q'));
  await page.goto('/full.html');
  await expect.poll(stored).toContain('pageview');
  await trail(page, 'track', 'Purchase', { amount: 19 });
  await cycle(page);
  expect(await stored()).toContain('Purchase');
  await expect.poll(() => asked).toBe(2);
  await page.goto('/index.html');
  await expect.poll(stored).toContain('Purchase');
});

// The page stopped trying after 31 seconds. From then on it kept what the visitor did for a next page.
test('full mode: a page that stays open notices that the server is back after a long outage (U7)', async ({ page }) => {
  const o = await outage(page);
  for (let i = 1; i < 8; i++) {
    await expect.poll(async () => o.asked >= i && !!(await o.stored())).toBe(true); // refused, and stored for the next try
    await page.clock.runFor(2 ** (i - 1) * 1000);
  }
  await expect.poll(async () => o.asked >= 8 && !!(await o.stored())).toBe(true); // two minutes
  o.down = false;
  await page.clock.runFor(200000);
  await expect.poll(() => o.got.map((e) => e.t)).toEqual(['pageview']);
});

test.describe('a leave batch that fails (#130)', () => {
  // 502 and 0 (the connection broke): the server may have stored it, and leaves out the second copy by its retry count
  for (const status of [503, 429, 502, 0])
    test(`a leave batch answered ${status} is sent again (#130, U7)`, async ({ page }) => {
      await page.clock.install();
      const c = await capture(page, [204, status]);
      await page.goto('/full.html');
      await expect.poll(() => c.reqs.length).toBe(1);
      await trail(page, 'track', 'Purchase', { amount: 5 });
      await cycle(page); // the visitor switches tabs and comes back
      await expect.poll(() => c.reqs.length).toBe(2);
      await page.clock.runFor(2500);
      await expect.poll(() => c.reqs.length).toBe(3);
      const again = c.reqs[2].find((e) => e.n === 'Purchase');
      expect(again).toMatchObject({ t: 'event', rc: 1, d: { amount: 5 } });
      expect(c.of('event')).toHaveLength(2); // the refused one and the resend
    });

  test('a full queue sent while the visitor is on the page is still sent again after a network error', async ({ page }) => {
    await page.clock.install();
    let n = 0;
    const got: Ev[] = [];
    await page.route('**/_t/e', async (route) => {
      if (++n === 2) return route.abort('internetdisconnected');
      got.push(...[].concat(JSON.parse(route.request().postData() ?? 'null')));
      await route.fulfill({ status: 204 });
    });
    await page.goto('/full.html');
    await expect.poll(() => n).toBe(1);
    await page.evaluate(() => { for (let i = 0; i < 50; i++) (window as any).trail.track('e' + i); });
    await expect.poll(() => n).toBe(2);
    await page.waitForTimeout(100);
    await page.clock.runFor(2500);
    await expect.poll(() => got.filter((e) => e.t === 'event').length).toBe(50);
  });
});

test.describe('back/forward cache (#124)', () => {
  test('a page restored from the back/forward cache is a pageview (#124)', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.clock.runFor(3000);
    // leave for another page: pagehide (kept in the cache), then hidden
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(1);
    await page.clock.fastForward(60000); // time spent on the other page
    // Back: real Chromium makes the restored page visible first, then fires pageshow
    await page.evaluate(() => {
      delete (document as any).visibilityState;
      delete (document as any).hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await page.clock.runFor(20);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1].u).toMatch(/full\.html$/);
    expect(c.of('pageview')[1].ss).toBe(c.of('pageview')[0].ss);
    await page.clock.runFor(2000);
    await hide(page);
    await expect.poll(() => c.of('engage').length).toBe(2);
    await page.waitForTimeout(200);
    // Exactly one engage per view: a second one for the first view, made of its old time plus
    // the moment before pageshow, could fold into the second pageview on the server.
    expect(c.of('engage')).toHaveLength(2);
    // the second view has its own clock: not the first view's time, not the time away
    expect(c.of('engage')[1].e).toBeGreaterThanOrEqual(2000);
    expect(c.of('engage')[1].e).toBeLessThan(3000);
  });

  // While this page sat in the back/forward cache, the visitor went on in the same session on
  // the next page. The restored page goes on in it too, as a reloaded one would: the session
  // in storage is the current one, not the copy this page kept from before it was left.
  test('a restored page goes on in the session that the next page kept alive (#124)', async ({ page }) => {
    await page.clock.install();
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    const ss = c.of('pageview')[0].ss;
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })));
    const next = await page.context().newPage(); // stands for the next page in this tab
    await next.goto('/full.html');
    for (let i = 0; i < 2; i++) {
      await page.clock.fastForward('20:00'); // one clock for the pages of a context
      await next.evaluate(() => (window as any).trail.track('still here'));
    }
    expect(JSON.parse(await next.evaluate(() => localStorage.getItem('_t_s')!)).id).toBe(ss);
    await next.close();
    await page.clock.fastForward(10000);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))); // Back
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1].ss).toBe(ss);
    // idle for real: 31 minutes later nothing kept the session alive, and it is a new one
    await page.clock.fastForward('31:00');
    await trail(page, 'track', 'late');
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('event')[0].ss).not.toBe(ss);
  });

  test('an ordinary load is not counted twice by pageshow (#124)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pageshow', { persisted: false })));
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(1);
  });
});

test.describe('values that cannot be sent as JSON (#128)', () => {
  for (const [name, bad] of [['a BigInt', '{ n: 10n }'], ['a circular value', '(() => { const o = {}; o.self = o; return o; })()']] as const)
    test(`track() with ${name} loses only that event (#128)`, async ({ page }) => {
      const c = await capture(page);
      await page.goto('/full.html');
      await expect.poll(() => c.of('pageview').length).toBe(1);
      const threw = await page.evaluate(`(() => {
        try {
          trail.track('good1');
          trail.track('bad', ${bad});
          trail.track('good2');
          for (let i = 0; i < 60; i++) trail.track('more');
          history.pushState({}, '', '/next');
          return '';
        } catch (e) { return String(e); }
      })()`);
      expect(threw).toBe('');
      await hide(page);
      await expect.poll(() => c.of('event').filter((e) => e.n === 'more').length).toBe(60);
      expect(c.of('event').map((e) => e.n).filter((n) => n !== 'more')).toEqual(['good1', 'good2']);
      expect(c.of('pageview')).toHaveLength(2);
      expect(c.of('engage').length).toBeGreaterThan(0);
    });
});

test.describe('Trusted Types (#131)', () => {
  // The page enforces Trusted Types, so the browser refuses the script src of the extras file.
  test('Trusted Types with an extra switched on: the pageview and the rest still work (#131)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/tt.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await trail(page, 'track', 'x');
    await page.evaluate(() => history.pushState({}, '', '/two'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await hide(page);
    await expect.poll(() => c.of('event').length).toBe(1);
    expect(c.of('engage').length).toBeGreaterThan(0);
  });
});

test.describe('window.trail when the tracker is off (#134)', () => {
  const handler = `(() => {
    try {
      trail.track('Newsletter signup');
      trail.identify('u1');
      trail.pageview();
      trail.reset();
      trail.consent(true);
      trail.consent(false);
      return 'ran to the end';
    } catch (e) { return String(e); }
  })()`;
  for (const [name, init, url] of [
    ['Do Not Track', () => Object.defineProperty(Navigator.prototype, 'doNotTrack', { get: () => '1' }), '/full.html'],
    ['Global Privacy Control', () => Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', { get: () => true }), '/full.html'],
    ['localhost without data-dev', () => {}, '/nodev.html'],
  ] as const)
    test(`${name}: the documented calls do not throw, and nothing is sent or stored`, async ({ page }) => {
      await page.addInitScript(spy);
      await page.addInitScript(init);
      const c = await capture(page);
      await page.goto(url);
      expect(await page.evaluate(handler)).toBe('ran to the end');
      await hide(page);
      await page.evaluate(() => dispatchEvent(new PageTransitionEvent('pagehide')));
      await page.evaluate(() => history.pushState({}, '', '/x'));
      await page.waitForTimeout(300);
      expect(c.reqs).toHaveLength(0);
      expect(await writes(page)).toEqual([]);
      expect(await reads(page)).toEqual([]);
    });

  test('Global Privacy Control with the queue stub: trail.track() is still callable', async ({ page }) => {
    await page.addInitScript(() => Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', { get: () => true }));
    const c = await capture(page);
    await stubPage(page, docStub(), "trail('track', 'early');", 'data-mode="full"');
    expect(await page.evaluate(handler)).toBe('ran to the end');
    await page.waitForTimeout(300);
    expect(c.reqs).toHaveLength(0);
  });
});

test.describe('named click on a label (#145)', () => {
  test('a label around its control: one click, one named event (#145)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/label.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.click('#in-label'); // the browser follows it with a click on the radio
    await page.click('#in-card'); // data-trail on an ancestor of label and control
    await page.click('#for-label'); // the control is outside the named label: its click is the only one
    await page.click('#radio'); // straight on a control
    await page.click('#btn');
    await page.click('#btn'); // two real clicks are two events
    await hide(page);
    await expect.poll(() => c.of('event').length).toBeGreaterThan(0);
    await page.waitForTimeout(200);
    expect(c.of('event').map((e) => e.n)).toEqual(['Plan', 'Card', 'Outside', 'Plan', 'Signup', 'Signup']);
    expect(await page.evaluate(() => (document.getElementById('box') as HTMLInputElement).checked)).toBe(true);
  });
});

test.describe('query string changes (#354)', () => {
  test('typing in a search box that rewrites ?q= with replaceState is not a pageview per key (#354)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => {
      for (const q of ['d', 'da', 'dat', 'data', 'data a']) history.replaceState(null, '', location.pathname + '?q=' + encodeURIComponent(q));
    });
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(1);
    // real navigation still counts: a new path by replaceState, a query-only pushState, and Back
    await page.evaluate(() => history.pushState(null, '', location.pathname + '?page=2'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await page.evaluate(() => history.replaceState(null, '', '/other?page=2'));
    await expect.poll(() => c.of('pageview').length).toBe(3);
    await page.evaluate(() => history.back());
    await expect.poll(() => c.of('pageview').length).toBe(4);
    expect(c.of('pageview')[3].u).toMatch(/full\.html\?q=data%20a$/);
  });

  test('stripping utm tags from the landing URL with replaceState is not a second pageview (#354)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/full.html?utm_source=chatgpt.com');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.evaluate(() => history.replaceState(null, '', location.pathname));
    await page.evaluate(() => history.pushState(null, '', '/next'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(2);
    expect(c.of('pageview')[1].ss).toBe(c.of('pageview')[0].ss);
  });

  test('data-query: a replaceState that changes only the query string counts, as before (#354)', async ({ page }) => {
    const c = await capture(page);
    await page.goto('/query.html');
    await expect.poll(() => c.of('pageview').length).toBe(1);
    await page.waitForFunction(() => performance.getEntriesByType('resource').some((r) => r.name.endsWith('t.x.js')));
    await page.waitForTimeout(100);
    await page.evaluate(() => history.replaceState(null, '', location.pathname + '?tab=billing'));
    await expect.poll(() => c.of('pageview').length).toBe(2);
    expect(c.of('pageview')[1].u).toMatch(/\?tab=billing$/);
    await page.evaluate(() => history.replaceState({ x: 1 }, '', location.pathname + '?tab=billing')); // same URL
    await page.evaluate(() => history.replaceState(null, '', '/elsewhere')); // a new path: the core counts it, once
    await expect.poll(() => c.of('pageview').length).toBe(3);
    await page.waitForTimeout(200);
    expect(c.of('pageview')).toHaveLength(3);
  });
});

// site/docs/tracking/privacy.md: a private-mode site that shows a banner repeats the refusal on
// every page, through the queue, because private mode stores nothing (#324).
test('data-mode=private: a refusal queued in window.trailq keeps the page silent and stores nothing (#324)', async ({ page }) => {
  await page.addInitScript(spy);
  await page.addInitScript(() => {
    (window as any).trailq = (window as any).trailq || [];
    (window as any).trailq.push(['consent', false]);
  });
  const c = await capture(page);
  await page.goto('/private.html');
  await page.waitForTimeout(300);
  await trail(page, 'track', 'x');
  await page.evaluate(() => history.pushState({}, '', '/two'));
  await hide(page);
  await page.waitForTimeout(200);
  expect(c.reqs).toHaveLength(0);
  expect(await writes(page)).toEqual([]);
  expect(await reads(page)).toEqual([]);
});

// site/docs/add/sveltekit.md: the hook runs here as written, against a server that answers like
// Trail does (gzip), and its answer is read as the Node adapter hands it to the browser.
test('docs: the SvelteKit server hook hands the tracker on unbroken (#323)', async () => {
  const md = readFileSync(new URL('../../site/docs/add/sveltekit.md', import.meta.url), 'utf8');
  const code = md.match(/```ts \[src\/hooks\.server\.ts\]\n([\s\S]*?)```/)?.[1];
  expect(code, 'hooks.server.ts block in sveltekit.md').toBeTruthy();
  const js = '/* tracker */ console.log("t.js");';
  const posted: string[] = [];
  const srv = http.createServer((req, res) => {
    if (req.method === 'POST') {
      let b = '';
      req.on('data', (d) => (b += d));
      req.on('end', () => (posted.push(b), res.writeHead(204, { 'X-Trail-Accepted': '1' }).end()));
      return;
    }
    res.writeHead(200, { 'Content-Type': 'application/javascript; charset=utf-8', 'Content-Encoding': 'gzip' }).end(gzipSync(js));
  });
  await new Promise<void>((r) => srv.listen(0, '127.0.0.1', r));
  try {
    // The hook imports SvelteKit's env module and the package: the first is given here, the second is its source.
    const env = { TRAIL_URL: `http://127.0.0.1:${(srv.address() as any).port}`, TRAIL_SITE: 'demo', TRAIL_CRAWL_TOKEN: 'tk_0123456789abcdef' };
    const out = await build({
      stdin: { contents: code, loader: 'ts', resolveDir: fileURLToPath(new URL('.', import.meta.url)) },
      bundle: true,
      write: false,
      format: 'esm',
      platform: 'node',
      alias: { 'trail-analytics/crawl': fileURLToPath(new URL('../../packages/trail-analytics/src/crawl/index.ts', import.meta.url)) },
      plugins: [
        {
          name: 'sveltekit-env',
          setup(b) {
            b.onResolve({ filter: /^\$env\/dynamic\/private$/ }, (a) => ({ path: a.path, namespace: 'env' }));
            b.onLoad({ filter: /.*/, namespace: 'env' }, () => ({ contents: `export const env = ${JSON.stringify(env)}` }));
          },
        },
      ],
    });
    const { handle } = await import('data:text/javascript,' + encodeURIComponent(out.outputFiles[0].text));
    const call = (request: Request) => handle({ event: { url: new URL(request.url), request, getClientAddress: () => '203.0.113.9' }, resolve: () => new Response('the app') });

    const res: Response = await call(new Request('http://site.test/t/t.js', { headers: { 'accept-encoding': 'gzip, br' } }));
    const bytes = Buffer.from(await res.arrayBuffer());
    // a browser decodes the bytes it receives by the Content-Encoding header it receives
    const text = res.headers.get('content-encoding') ? gunzipSync(bytes).toString() : bytes.toString();
    expect(text).toBe(js);
    const len = res.headers.get('content-length');
    if (len != null) expect(Number(len)).toBe(bytes.length);
    expect(res.headers.get('content-type')).toContain('javascript');

    const sent = await call(new Request('http://site.test/t/e', { method: 'POST', body: '[{"t":"pageview"}]' }));
    expect(sent.status).toBe(204);
    expect(sent.headers.get('x-trail-accepted')).toBe('1');
    expect(posted).toEqual(['[{"t":"pageview"}]']);
    expect(await (await call(new Request('http://site.test/pricing'))).text()).toBe('the app');
  } finally {
    srv.close();
  }
});

// A real server: route interception does not see requests sent while a page unloads. `got` holds the first copy of each
// event that it took: a page that is left sends its batch and leaves it in storage as well, and Trail counts the copies
// once, by their id (i).
async function realServer() {
  const o = { status: 204, asked: 0, got: [] as Ev[], base: '', of: (t: string) => o.got.filter((e) => e.t === t), close: () => srv.close() };
  const tag = '<script defer src="/_t/t.js" data-site="demo" data-mode="full" data-dev></script>';
  const srv = http.createServer((req, res) => {
    const path = new URL(req.url!, 'http://x').pathname;
    if (req.method === 'POST') {
      let b = '';
      req.on('data', (d) => (b += d));
      req.on('end', () => {
        o.asked++;
        if (o.status === 204) o.got.push(...[].concat(JSON.parse(b)).filter((e: Ev) => !o.got.some((g) => g.i === e.i)));
        res.writeHead(o.status).end();
      });
    } else if (path.startsWith('/_t/')) {
      res.writeHead(200, { 'Content-Type': 'text/javascript' }).end(readFileSync(new URL('../../internal/ingest/' + path.slice(4), import.meta.url)));
    } else {
      res.writeHead(200, { 'Content-Type': 'text/html' }).end(`<!doctype html><meta charset="utf-8">${tag}<a id="next" href="/b.html">next</a><div style="height:2000px"></div>`);
    }
  });
  await new Promise<void>((r) => srv.listen(0, '127.0.0.1', r));
  o.base = `http://127.0.0.1:${(srv.address() as any).port}`;
  return o;
}

test('real navigation: the leave batch reaches the server, once', async ({ page }) => {
  const o = await realServer();
  try {
    await page.goto(o.base + '/a.html');
    await expect.poll(() => o.of('pageview').length).toBe(1);
    await trail(page, 'track', 'Purchase', { amount: 5 });
    await page.waitForTimeout(300);
    await page.click('#next'); // unloads /a.html
    await expect.poll(() => o.of('pageview').length).toBe(2);
    await expect.poll(() => o.of('event').length).toBe(1);
    await expect.poll(() => o.of('engage').length).toBe(1);
    await page.waitForTimeout(1500); // nothing else is sent, and no copy under another id
    expect(o.of('event')).toMatchObject([{ n: 'Purchase', d: { amount: 5 } }]);
    expect(o.of('engage')).toHaveLength(1);
    expect(o.of('engage')[0].u).toMatch(/a\.html$/);
    expect(o.of('engage')[0].ss).toBe(o.of('pageview')[0].ss);
    expect(o.asked).toBe(4); // two pageviews, the batch and its copy
    expect(await page.evaluate(() => localStorage.getItem('_t_q'))).toBeNull();
  } finally {
    o.close();
  }
});

// The server restarts between two requests of a page, so what the page knows is out of date when the visitor leaves.
for (const [what, before, atLeave] of [
  ['back again before the page has noticed, and the visitor does not return', 502, 204],
  ['down when the visitor leaves, and back on the next page', 204, 502],
] as const)
  test(`full mode: a purchase arrives when the server is ${what} (U7)`, async ({ page }) => {
    const o = await realServer();
    try {
      o.status = before;
      await page.goto(o.base + '/a.html');
      await expect.poll(() => o.asked).toBe(1);
      if (before === 502) await expect.poll(() => page.evaluate(() => localStorage.getItem('_t_q'))).toContain('pageview');
      o.status = atLeave;
      await trail(page, 'track', 'Purchase', { amount: 19 });
      await page.goto('about:blank');
      await expect.poll(() => o.asked).toBeGreaterThan(1);
      o.status = 204;
      if (atLeave === 502) await page.goto(o.base + '/b.html');
      await expect.poll(() => o.of('event')).toMatchObject([{ n: 'Purchase', d: { amount: 19 } }]);
    } finally {
      o.close();
    }
  });
