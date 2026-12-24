import { beforeEach, describe, expect, it, vi } from 'vitest';
import { consent, identify, inject, pageview, reset, track } from './index';

const w = window as any;
const scripts = () => document.querySelectorAll('script[data-site]');

beforeEach(() => {
  document.head.innerHTML = '';
  delete w.trail;
  delete w.trailq;
  delete w.__trail;
});

describe('inject', () => {
  it.each([
    ['/t/t.js', '/t/e'],
    ['https://trail.x/_t/t.p.js', 'https://trail.x/_t/e'],
    [undefined, '/_t/e'],
  ])('derives data-api from src %s', (src, api) => {
    inject({ site: 's', src });
    expect((scripts()[0] as HTMLScriptElement).dataset.api).toBe(api);
  });

  it('sends the landing page when the app has moved on before the tracker came', () => {
    history.replaceState(null, '', '/blog/one?utm_source=news');
    const landing = location.href;
    inject({ site: 's', route: '/blog/[slug]' });
    const s = scripts()[0] as HTMLScriptElement;
    w.__trail = vi.fn();
    s.onload!(new Event('load'));
    expect(w.__trail).not.toHaveBeenCalled(); // the tracker counts the page it finds
    history.pushState(null, '', '/pricing');
    s.onload!(new Event('load'));
    expect(w.__trail.mock.calls).toEqual([['pageview', { u: landing, r: '', rt: '/blog/[slug]', c: expect.any(Number) }]]);
  });

  it('adds one deferred script with data attributes', () => {
    inject({ site: 'mysite', api: '/a', env: 'prod', dev: true, route: '/x', vitals: true, rage: true });
    const s = scripts()[0] as HTMLScriptElement;
    expect(scripts()).toHaveLength(1);
    expect(s.getAttribute('src')).toBe('/_t/t.js');
    expect(s.defer).toBe(true);
    expect(s.dataset).toMatchObject({ site: 'mysite', api: '/a', env: 'prod', route: '/x' });
    expect(s.dataset.dev).toBe('');
    expect(s.dataset.vitals).toBe('');
    expect(s.dataset.rage).toBe('');
  });

  it('forms and errors set data-forms and data-errors only when true', () => {
    inject({ site: 's', forms: true, errors: true });
    const s = scripts()[0] as HTMLScriptElement;
    expect(s.dataset.forms).toBe('');
    expect(s.dataset.errors).toBe('');
    document.head.innerHTML = '';
    delete w.__trail;
    inject({ site: 's', forms: false, errors: false });
    const f = scripts()[0] as HTMLScriptElement;
    expect(f.dataset.forms).toBeUndefined();
    expect(f.dataset.errors).toBeUndefined();
  });

  it('hash and query set data-hash and data-query only when true', () => {
    inject({ site: 's', hash: true, query: true });
    const s = scripts()[0] as HTMLScriptElement;
    expect(s.dataset.hash).toBe('');
    expect(s.dataset.query).toBe('');
    document.head.innerHTML = '';
    delete w.__trail;
    inject({ site: 's', hash: false });
    const f = scripts()[0] as HTMLScriptElement;
    expect(f.dataset.hash).toBeUndefined();
    expect(f.dataset.query).toBeUndefined();
  });

  it('omits unset options and false flags', () => {
    inject({ site: 's', dev: false });
    const s = scripts()[0] as HTMLScriptElement;
    expect(s.dataset.dev).toBeUndefined();
    expect(s.dataset.api).toBe('/_t/e'); // derived from the default src
  });

  it('is idempotent', () => {
    inject({ site: 's' });
    inject({ site: 's' });
    inject({ site: 's', src: '/other.js' });
    expect(scripts()).toHaveLength(1);
  });

  it('does not inject when the tracker already loaded', () => {
    w.__trail = 1;
    inject({ site: 's' });
    expect(scripts()).toHaveLength(0);
  });
});

describe('modes', () => {
  it('inject({mode:private}) uses t.p.js and data-mode', () => {
    inject({ site: 's', mode: 'private' });
    const s = scripts()[0] as HTMLScriptElement;
    expect(s.getAttribute('src')).toBe('/_t/t.p.js');
    expect(s.dataset.mode).toBe('private');
  });

  it('an explicit src wins over the mode default', () => {
    inject({ site: 's', mode: 'private', src: '/x.js' });
    expect((scripts()[0] as HTMLScriptElement).getAttribute('src')).toBe('/x.js');
  });

  it('mode full keeps t.js and sets data-mode', () => {
    inject({ site: 's', mode: 'full' });
    const s = scripts()[0] as HTMLScriptElement;
    expect(s.getAttribute('src')).toBe('/_t/t.js');
    expect(s.dataset.mode).toBe('full');
  });

  it('dnt:false sets data-dnt="off"; omitted sets no attribute', () => {
    inject({ site: 's', dnt: false });
    expect((scripts()[0] as HTMLScriptElement).getAttribute('data-dnt')).toBe('off');
    document.head.innerHTML = '';
    delete w.__trail;
    inject({ site: 's' });
    expect((scripts()[0] as HTMLScriptElement).hasAttribute('data-dnt')).toBe(false);
    document.head.innerHTML = '';
    inject({ site: 's', dnt: true });
    expect((scripts()[0] as HTMLScriptElement).hasAttribute('data-dnt')).toBe(false);
  });

  it('consent is queued before load and replayed in order', () => {
    track('a');
    consent(true);
    track('b');
    consent(false);
    expect(Array.from(w.trailq, (c: any) => Array.from(c))).toEqual([
      ['track', 'a', undefined],
      ['consent', true],
      ['track', 'b', undefined],
      ['consent', false],
    ]);
  });

  it('consent calls the real API once loaded', () => {
    const calls: unknown[][] = [];
    w.trail = { consent: (...a: unknown[]) => calls.push(a) };
    consent(true);
    expect(calls).toEqual([[true]]);
  });
});

describe('queue before load', () => {
  // The tracker has run: its API replaced the stub, and the first pageview is out.
  const loaded = () => {
    const calls: unknown[][] = [];
    w.trail = Object.fromEntries(['track', 'identify', 'reset', 'pageview', 'consent'].map((m) => [m, (...a: unknown[]) => calls.push([m, ...a])]));
    scripts()[0].dispatchEvent(new Event('load'));
    return calls;
  };

  it('queues calls in the shape t.js flushes; from identify() on they wait for the tag to load', () => {
    inject({ site: 's' });
    track('signup', { plan: 'pro', n: 1, ok: true, x: null });
    identify('u1');
    pageview({ route: '/a/[id]' });
    pageview();
    reset();
    expect(typeof w.trail).toBe('function');
    expect(Array.from(w.trailq, (c: any) => Array.from(c))).toEqual([['track', 'signup', { plan: 'pro', n: 1, ok: true, x: null }]]);
    expect(loaded()).toEqual([['identify', 'u1'], ['pageview', { route: '/a/[id]' }], ['pageview', undefined], ['reset']]);
  });

  it('consent(false) after a waiting consent(true) is queued, and nothing runs after it', () => {
    inject({ site: 's' });
    consent(true);
    track('b');
    consent(false);
    track('c');
    expect(Array.from(w.trailq, (c: any) => Array.from(c))).toEqual([
      ['consent', false],
      ['track', 'c', undefined],
    ]);
    expect(loaded()).toEqual([]);
  });

  it('identify() before inject(), as from the effect of a child component, waits too', () => {
    track('early');
    identify('u1');
    inject({ site: 's' });
    expect(Array.from(w.trailq, (c: any) => Array.from(c))).toEqual([['track', 'early', undefined]]);
    expect(loaded()).toEqual([['identify', 'u1']]);
  });

  it('the landing page goes in before a waiting identify(), which joins the visit it began', () => {
    const start = location.href;
    identify('u1');
    inject({ site: 's' });
    history.pushState(null, '', '/moved-on');
    const calls: unknown[][] = [];
    w.__trail = (...a: unknown[]) => calls.push(a);
    w.trail = { identify: (id: string) => calls.push(['identify', id]) };
    scripts()[0].dispatchEvent(new Event('load'));
    history.replaceState(null, '', start);
    expect(calls).toEqual([['pageview', { u: start, r: '', rt: undefined, c: expect.any(Number) }], ['identify', 'u1']]);
  });

  it('a visitor who said yes on an earlier page: identify() stays in the queue, before the pageview', () => {
    vi.stubGlobal('localStorage', { _t_c: '1' }); // full mode from the start of the page: another user's id must come first
    inject({ site: 's' });
    identify('u2');
    vi.unstubAllGlobals();
    expect(Array.from(w.trailq, (c: any) => Array.from(c))).toEqual([['identify', 'u2']]);
  });

  it('queues even if inject has not run yet', () => {
    track('early');
    expect(Array.from(w.trailq[0])).toEqual(['track', 'early', undefined]);
  });

  it('calls the real API once the tracker replaced the stub', () => {
    const calls: unknown[][] = [];
    w.trail = {
      track: (...a: unknown[]) => calls.push(['track', ...a]),
      identify: (...a: unknown[]) => calls.push(['identify', ...a]),
      reset: (...a: unknown[]) => calls.push(['reset', ...a]),
      pageview: (...a: unknown[]) => calls.push(['pageview', ...a]),
    };
    track('e', { a: 1 });
    identify('u');
    reset();
    pageview({ route: '/r' });
    expect(calls).toEqual([['track', 'e', { a: 1 }], ['identify', 'u'], ['reset'], ['pageview', { route: '/r' }]]);
  });
});
