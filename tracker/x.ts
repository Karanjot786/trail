// Trail opt-in extras, loaded by t.js / t.p.js only when data-vitals, -rage, -forms, -errors, -hash or -query is set.
// Reports through the core's window.__trail(type, extra); does nothing without it.
((w: any, d: Document) => {
  const D = (d.querySelector('script[data-site]') as HTMLScriptElement).dataset; // the core's tag
  const send = w.__trail;
  if (typeof send != 'function') return;
  if (D.vitals != null) {
    const m: any = { LCP: 0, CLS: 0, INP: 0 };
    const ob = (type: string, cb: (e: any) => void, o?: any) => {
      try {
        new PerformanceObserver((li) => li.getEntries().forEach(cb)).observe({ type, buffered: true, ...o });
      } catch {}
    };
    ob('largest-contentful-paint', (e) => (m.LCP = e.startTime));
    ob('layout-shift', (e) => e.hadRecentInput || (m.CLS += e.value));
    ob('event', (e) => e.interactionId && e.duration > m.INP && (m.INP = e.duration), { durationThreshold: 40 });
    let done = 0;
    d.addEventListener('visibilitychange', () => {
      if (d.visibilityState != 'visible' && !done) {
        done = 1;
        for (const k in m) m[k] && send('vital', { n: k, d: { value: +m[k].toFixed(3) } });
      }
    }, true); // capture: runs before the core's listener, so vitals join its leave batch
  }
  if (D.errors != null) {
    // ponytail: max 5 distinct errors per page load (not per SPA page); errors before this file loads are missed
    let c = 0;
    const seen: any = {};
    const err = (m: string) => c < 5 && !seen[m] && ((seen[m] = 1), c++, send('error', { d: { message: m.slice(0, 200) } }));
    addEventListener('error', (e) => err(e.message));
    addEventListener('unhandledrejection', (e) => err('' + (e.reason?.message || e.reason)));
  }
  if (D.hash != null) {
    // hash routers (#/x, #!/x): a hash change on an unchanged page is a pageview. The rest is counted
    // elsewhere, so it is left out here: a new path or query string by the core, and a new query string
    // by replaceState (r) by data-query. Without data-query nobody counts that one, so it is not left out.
    let k = location.hash, P = location.pathname, Q = location.search;
    const c = (r?: any) => {
      const h = location.hash, p = location.pathname, q = location.search;
      h != k && /^#!?\//.test(h) && p == P && (q == Q || r) && w.trail.pageview();
      k = h;
      P = p;
      Q = q;
    };
    addEventListener('hashchange', () => c());
    for (const m of ['pushState', 'replaceState'] as const) {
      const o = history[m];
      history[m] = function () {
        o.apply(this, arguments as any);
        c(m > 'q' && D.query == null);
      };
    }
  }
  if (D.query != null) {
    // The core does not count a replaceState that changes only the query string (a search box or a
    // filter writes one per keystroke). data-query counts them again, as every version up to 0.2.0 did.
    const o = history.replaceState;
    history.replaceState = function () {
      const p = location.pathname, q = location.search;
      o.apply(this, arguments as any);
      location.pathname == p && location.search != q && w.trail.pageview();
    };
  }
  if (D.forms != null)
    d.addEventListener('submit', (e: any) => send('form', { n: e.target.getAttribute('id') || e.target.getAttribute('name') }), true); // never field values; getAttribute because <input name="id"> shadows form.id
  if (D.rage != null) {
    let c: number[][] = [];
    d.addEventListener(
      'click',
      (e) => {
        const t = Date.now();
        c = c.filter((p) => t - p[0] < 1e3 && Math.abs(p[1] - e.clientX) < 30 && Math.abs(p[2] - e.clientY) < 30);
        c.push([t, e.clientX, e.clientY]);
        if (c.length > 2) (c = []), send('event', { n: 'rage_click' });
      },
      true,
    );
  }
})(window, document);
