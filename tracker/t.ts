// Trail tracker. Built with esbuild (build.mjs); budget: 2048 bytes gzipped per file.
// MODE (esbuild define) is 'full' for t.js and 'private' for t.p.js; every storage path sits
// behind `MODE == 'full' ?`/`&&`, so t.p.js compiles with no storage code at all.
//   t.js modes: no data-mode = private until consent(true)/identify(); data-mode="full"
//   stores from the start; data-mode="private" never upgrades.
// Private mode never touches storage: a goes out empty, ss is left out, and the server derives both.
// Vitals, rage clicks and the other opt-in extras are in x.ts (t.x.js), loaded only when asked for.
// let, never const: with one keyword for all of them t.js packs 19 bytes smaller, and it needs them.
declare const MODE: string;

((w: any, d: Document, l: Location, h: History, n: any) => {
  let s = d.currentScript as HTMLScriptElement | null;
  if (w.__trail || !s) return; // double-load guard
  let D = s.dataset;
  let site = D.site;
  let api = D.api || '/_t/e';
  // dead: no site, localhost unless data-dev, Do Not Track / GPC unless data-dnt="off".
  // window.trail is still set, so the site's own calls do not throw, but it stays stopped:
  // nothing is sent, stored or listened to.
  let dead =
    !site ||
    (D.dev == null && /^(localhost|127\.|\[::1\])/.test(l.hostname)) ||
    (D.dnt != 'off' && (n.doNotTrack == 1 || n.globalPrivacyControl));

  let ls: (k: string, v?: string) => any =
    MODE == 'full'
      ? (k, v) => {
          try {
            return (localStorage as any)[v == null ? 'getItem' : v ? 'setItem' : 'removeItem'](k, v); // v '': remove
          } catch {}
        }
      : (0 as any);
  // time-ordered id: ms time in hex, then 96 random bits as decimal digits
  let uuid = () => Date.now().toString(16) + crypto.getRandomValues(new Uint32Array(3)).join('');

  // consent: _t_c "1" = granted (upgraded), "0" = denied (send nothing, store nothing else)
  // data-mode="private" on t.js: never read or write storage, same as t.p.js
  let st = MODE == 'full' && !dead && D.mode != 'private';
  let stop: any = dead;
  let full: any = st && D.mode == 'full';

  // identity (full mode only): cookie wins over localStorage; both are (re)written
  // P: the session of this page's pageview. sr: the landing source of this page.
  let a = '', U: string | undefined, S: any = {}, P: any, sr = '';
  // v: the new anon id, '' for none. The session and the user id belong to the old one.
  let setA: (v: string) => void =
    MODE == 'full'
      ? (v) => {
          a = v;
          d.cookie = `_t_id=${v};Max-Age=${v ? 31536000 : 0};Path=/;SameSite=Lax`; // '' deletes
          ls('_t_id', v);
          S = {};
          U = undefined;
        }
      : (0 as any);
  let rot = MODE == 'full' ? (v: string) => (setA(v), ls('_t_s', ''), ls('_t_u', '')) : (0 as any);

  // the session in storage, if there is one
  let load: () => void =
    MODE == 'full'
      ? () => {
          try {
            S = JSON.parse(ls('_t_s')) || S;
          } catch {}
        }
      : (0 as any);
  // session {id,last,start,src}: 30 min idle, 24 h cap, new utm/external referrer
  let sess = (src: string) => {
    if (MODE != 'full' || !full) return;
    let t = Date.now();
    if (!S.id || t - S.last > 18e5 || t - S.start > 864e5 || (src && src != S.src)) S = { id: uuid(), start: t, src };
    S.last = t;
    ls('_t_s', JSON.stringify(S));
    return S.id;
  };

  // delivery: pageview posts at once; everything else waits in q for the leave batch.
  // Failed events (rc counts resends) retry with backoff. In full mode they wait in
  // localStorage._t_q, and the next page load sends them too; otherwise in F.
  // T: {k: the visit token of this page}. Events hold the object, not the token, so one made
  // before the pageview is answered has the token too when it is sent.
  // gone: the pagehide event, from pagehide until the page is shown again.
  let route: string | undefined;
  let q: any[] = [], F: any[] = [], tries = 0, rtm: any, T: any = {}, gone: any;
  // Takes what waits for another try. It has one place, so that nothing is sent by two pages:
  // storage in full mode, where the next page, another tab and a page back from the back/forward
  // cache find it, and F in private mode or when storage is blocked.
  let take = (e = F) => {
    F = [];
    if (MODE == 'full' && full)
      try {
        e = JSON.parse(ls('_t_q')) || e;
        ls('_t_q', '');
      } catch {}
    return e;
  };
  // denial: drop the queue and what failed (an armed retry finds nothing), wipe everything, keep only _t_c = "0";
  // data-mode="private" (st false) stops this page only and touches no storage
  let deny = () => {
    stop = 1;
    q = [];
    F = []; // two lists: as one, a delivered event made after a later yes would be saved as failed
    if (MODE == 'full' && st) {
      full = 0;
      rot('');
      ls('_t_q', '');
      ls('_t_c', '0');
    }
  };
  // Full mode from here on, and before every send in it: the id is read again, because another
  // tab may have rotated it (reset, or identify as someone else) and this one must follow.
  let on =
    MODE == 'full'
      ? () => {
          let v = d.cookie.match(/\b_t_id=([^;]+)/)?.[1] || ls('_t_id') || a || uuid();
          if (v != a) {
            setA(v);
            load();
          }
          U = ls('_t_u') || U;
          full || ((full = 1), (P = sess(sr)));
        }
      : (0 as any);
  // The choice lives in storage, not in this page: a denial or a yes given in another tab, or
  // while this page sat in the back/forward cache, counts here too. Every path that sends or
  // stores asks first. A page that is stopped does not ask again (that did not fit in the
  // budget): after a denial, a yes given in another tab counts here from the next load.
  let off = () => {
    // null (no choice made) equals neither. sr = '': a page that follows a yes it did not get
    // itself goes on in the stored session. Its own landing source would begin another one, for
    // this page's events alone (at load, source() runs after this and the pageview decides).
    if (MODE == 'full' && st && !stop) ls('_t_c') == 0 ? deny() : (full || (ls('_t_c') == 1 && !(sr = ''))) && on();
    return stop;
  };
  let fail = (evs: any[]) => {
    evs.map((e) => (e.rc = -~e.rc));
    F = [...take(), ...evs].slice(-50);
    MODE == 'full' && full && (ls('_t_q', JSON.stringify(F)), ls('_t_q') && (F = []));
    // 1, 2, 4 s and so on up to 512 s, then from 1 s again, for as long as the page is open: it
    // has to notice that the server is back, or it keeps what comes later for the next page
    rtm = rtm || setTimeout(() => ((rtm = 0), post(take())), 1e3 << tries++ % 10);
  };
  // c is the event's creation time in memory and in _t_q; on the wire it is the age in ms.
  // Not a JSON.stringify replacer: that would also rewrite a user prop named c inside d.
  // a string body is sent as text/plain, so no preflight
  // off: after consent(false) nothing goes out, not even a retry armed before it
  // gone: while the page is going away a batch leaves by sendBeacon, whose answer nobody sees.
  // Otherwise by fetch, also when the tab is only hidden, and what fails is sent again.
  // In full mode the queue goes into storage too, for the retry or the next page to send once more,
  // when it may be lost: the last answer was a failure (tries), or the page is going away with more
  // in it than one page's time, such as a purchase. The server counts the copies once, whichever
  // comes first (copies.go by i, resend.go).
  let post = (evs: any[], b = JSON.stringify(evs.map((v: any) => ({ ...v, k: v.k?.k, c: Date.now() - v.c })))) =>
    !evs[0] ||
    off() ||
    (full && evs == q && (tries || (gone && (evs[1] || evs[0].n)))
      ? (n.sendBeacon(api, b), fail(evs))
      : gone
      ? n.sendBeacon(api, b) || fail(evs)
      : fetch(api, { method: 'POST', keepalive: true, body: b })
          .then((r) => {
            if (/^5|408|429/.test(r.status as any)) throw 0;
            T.k = r.headers.get('x-trail-k') || T.k;
            tries = 0;
          })
          // A failure landing after a denial is dropped. So is the first send of an event when it
          // fails after pagehide: that comes from the unload itself, and the keepalive request
          // still arrives.
          .catch(() => off() || (gone && !evs[0].rc) || fail(evs)));
  let flush = () => {
    post(q);
    q = [];
  };
  // i: the same in every copy of the event, so that the server counts it once
  let send = (t: string, x?: any) => {
    if (off()) return;
    let ev = { i: uuid(), c: Date.now(), s: site, t, a, ss: sess(sr), uid: U, u: l.href, rt: route, env: D.env, w: +n.webdriver, m: full ? 'f' : 'p', k: T, ...x };
    try {
      JSON.stringify(ev); // throws for a BigInt or circular prop: that loses this event, not the batch
      t == 'pageview' ? ((P = ev.ss), post([ev])) : q.push(ev) > 49 && flush();
    } catch {}
  };

  // per-page state
  let pu = d.referrer, lp = l.pathname, lq = l.search;
  let acc = 0, t0 = 0, fl = 0, sc = 0, lt: any;
  let cur = () => acc + (t0 && Date.now() - t0);
  let scroll = () => (sc = Math.max(sc, ~~(((scrollY + innerHeight) / d.documentElement.scrollHeight) * 100 + 0.5))); // ~~: rounds, and NaN is 0. The server caps it at 100
  // ss: the session of this page's pageview, so the time folds into it however late it is sent
  // off() first: when it makes this tab follow a yes given in another one, that sets P
  let eng = () => {
    let e = cur();
    off() || (e > fl && send('engage', { e: (fl = e), sc: scroll(), u: pu, ss: P }));
  };
  // landing source: utm_source, else the host of an outside referrer (first page of a load only)
  let source = () => {
    sr = new URL(l as any).searchParams.get('utm_source') || '';
    try {
      let rh = new URL(pu).hostname;
      if (!sr && rh != l.hostname) sr = rh;
    } catch {}
  };

  let page = (rt?: any) => {
    eng(); // the page before this one, if any
    T.k && (T = { k: T.k }); // its events keep their token, also when this page's answer brings another
    source();
    route = rt || D.route;
    acc = fl = sc = 0;
    t0 = d.hidden ? 0 : Date.now();
    send('pageview', { r: pu });
    // stopped (the visitor said no): this pageview is held back, and consent(true) makes it.
    // fl = l is that mark. No time compares as more than it, so eng() sends none of the time
    // spent before the yes. pu stays, so the pageview has the referrer the visitor came with.
    stop ? (fl = l as any) : (pu = l.href);
  };
  // p: pushState or Back/Forward. A replaceState that changes only the query string is a filter
  // or a search box, not a new page (data-query, in t.x.js, counts it as before).
  let nav = (p?: any) => {
    let a = lp, b = lq;
    lp = l.pathname;
    lq = l.search;
    (lp != a || (p && lq != b)) && page();
  };

  // leaving (pagehide and/or hidden, in any order) sends one engage until visible again
  let leave = (e?: any) => {
    gone = e; // the pagehide event: the page is going away
    acc = cur();
    t0 = 0;
    eng();
    flush();
  };
  let hide = () => (d.hidden ? leave(gone) : (t0 = Date.now()));

  // upgrade to full mode: t.js default mode only; the callers check for a denial first
  let grant = () => MODE == 'full' && st && !full && (ls('_t_c', '1'), on());
  // t.p.js: identify/reset do nothing, consent(false) stops this page only (it stores nothing)
  let api_: any = {
    track: (name: string, p?: any) => send('event', { n: name, d: p }),
    pageview: (o?: { route?: string }) => page(o?.route),
    identify: (id: any) => {
      // no id, no call: undefined and null as in identify(user?.id), false as in
      // identify(loggedIn && user.id), and '', 0 and NaN
      if (!id || off()) return;
      grant();
      if (MODE != 'full' || !full) return; // private mode: the server takes no identify
      U && U != id && rot(uuid()); // != : U is a string, id can be a number
      ls('_t_u', (U = '' + id)); // a string, or the server rejects the batch
      send('identify');
    },
    reset: () => MODE == 'full' && !off() && full && rot(uuid()),
    consent: (g: boolean) => (g ? (off(), (stop = dead), grant(), fl == (l as any) && page(route)) : deny()),
  };

  // queue stub: calls made before load wait in window.trailq as [method, ...args]
  // (arrays or arguments objects: the stub printed in the docs up to v0.2.0 pushes the latter)
  w.trail = api_;
  if (dead) return;
  w.__trail = send; // also the double-load guard; t.x.js reports through it
  off(); // a stored denial stops here and wipes what is left; a stored yes loads the identity
  source(); // after it, and before the queued calls below, so they share the pageview's session
  w.trailq?.map(([m, ...x]: any) => api_[m]?.(...x));
  // last page's failed events, after the queue so a queued consent(false) wins
  post(take());

  d.addEventListener('visibilitychange', hide); // document, not window: Safari doesn't bubble it to window
  addEventListener('pagehide', leave);
  // back from the back/forward cache: a pageview, as when the browser reloads the page instead.
  // t0 = 0: Chromium shows the page first, and that moment must not count for the view before
  // load(): the session as the pages visited since left it, not this page's copy from before,
  // or a visitor who was active there all along begins a new session here after 30 minutes
  addEventListener('pageshow', (e) => e.persisted && (MODE == 'full' && full && load(), page((gone = t0 = 0))));
  addEventListener('scroll', scroll); // scroll events can't be cancelled, so no passive flag needed
  addEventListener('popstate', nav);
  (['pushState', 'replaceState'] as const).map((k) => {
    let o = h[k];
    h[k] = function () {
      o.apply(this, arguments as any);
      nav(k < 'q');
    };
  });

  d.addEventListener(
    'click',
    (e) => {
      let el = (e.target as Element).closest?.('a') as HTMLAnchorElement | null;
      if (el && /^http/.test(el.href) && el.host != l.host) send('outbound', { d: { url: el.href } });
      // named clicks: <button data-trail="Signup"> (full mode only)
      if (MODE == 'full' && full) {
        let t = (e.target as Element).closest?.('[data-trail]') as HTMLElement | null;
        // a click on a label is followed, in the same task, by one on its control: count one
        t && t != lt && send('event', { n: t.dataset.trail });
        lt = t;
        setTimeout(() => (lt = 0));
      }
    },
    true,
  );

  // t0 = 0: no time counts before the pageview (visibilitychange can come first)
  (d as any).prerendering ? ((d as any).onprerenderingchange = () => page((t0 = 0))) : page(); // arrow: page(event) would store the Event as route
  // Opt-in extras live in t.x.js, next to this file; it reads its data- attributes off this tag.
  // The pattern is the first letters of data-vitals, -rage, -forms, -errors, -hash and -query, to
  // save bytes: another attribute that starts like one of them only costs a request for t.x.js.
  // Last: a site that enforces Trusted Types refuses the src and this throws, and by now the
  // pageview is out and every listener is in place.
  if (/ data-(vi|ra|fo|er|ha|q)/.test(s.outerHTML)) {
    let x = d.createElement('script');
    x.src = new URL('t.x.js', s.src) as any;
    d.head.append(x);
  }
})(window, document, location, history, navigator);
