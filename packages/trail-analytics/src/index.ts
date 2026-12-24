export type Props = Record<string, string | number | boolean | null>;

export interface InjectProps {
  /** Site id, must match an entry in TRAIL_SITES on the server. */
  site: string;
  /** Tracker URL. Default `/_t/t.js`. */
  src?: string;
  /** Event endpoint (data-api). Default `/_t/e`. */
  api?: string;
  env?: string;
  /** Track on localhost too (data-dev). */
  dev?: boolean;
  /** Route template for the initial pageview, e.g. `/blog/[slug]`. */
  route?: string;
  /** Opt in to Core Web Vitals (needs the full tracker build). */
  vitals?: boolean;
  /** Opt in to rage-click detection (needs the full tracker build). */
  rage?: boolean;
  /** Opt in to form-submit tracking, records form id or name, never field values (data-forms). Loads t.x.js. */
  forms?: boolean;
  /** Opt in to JS error tracking, at most 5 per page (data-errors). Loads t.x.js. */
  errors?: boolean;
  /** Count hash-router navigation (`#/x`, `#!/x`) as pageviews (data-hash). Loads t.x.js. */
  hash?: boolean;
  /** Count a `history.replaceState` that changes only the query string as a pageview, as trackers up to v0.2.0 did (data-query). Loads t.x.js. */
  query?: boolean;
  /** `private` loads the cookieless `/_t/t.p.js` build (unless `src` is set). Maps to data-mode. */
  mode?: 'full' | 'private';
  /** `false` ignores Do Not Track / Global Privacy Control (data-dnt="off"). Default honours them. */
  dnt?: boolean;
}

type Method = 'track' | 'identify' | 'reset' | 'pageview' | 'consent';
type Queued = ((...a: unknown[]) => void) & { q?: unknown };

const MARK = 'data-trail-sdk';

const win = (): any => (typeof window === 'undefined' || typeof document === 'undefined' ? undefined : window);

// Same contract as t.ts: window.trail is a function while loading and collects
// ['track', name, props] style entries into window.trailq.
function stub(w: any) {
  if (w.trail) return;
  const q: unknown[][] = (w.trailq = w.trailq || []);
  w.trail = ((...a: unknown[]) => void q.push(a)) as Queued;
}

// The tags this package adds: inject() and the Astro integration.
const TAGS = `script[${MARK}],script[data-trail]`;
type Tag = HTMLScriptElement & { _trailHeld?: unknown[][] | 0 };

// Default mode: identify(id) and consent(true) upgrade the visitor, and the server joins the
// pages they saw before it through the private pageview of the page that upgrades. Run from the
// queue, the upgrade comes before that pageview: on a later page of a visit (the page after a
// sign-in) the earlier pages then stay behind as a second visitor, with the campaign. So from
// the first such call on, calls wait for the tag's load event, when the pageview is out, and
// run in their order.
const upgrades = (c: ArrayLike<unknown>) => (c[0] === 'identify' || c[0] === 'consent') && !!c[1];
const refuses = (c: ArrayLike<unknown>) => c[0] === 'consent' && !c[1];

// Starts the wait on tag s. Not when a refusal is queued or a choice is stored: after a no the
// page sends no private pageview, and after a yes it is in full mode from its start, with
// nothing to join. The queue has the calls in the right order then: an identify() for another
// user comes before the pageview.
function wait(w: any, s: Tag): boolean {
  if (w.trailq?.some(refuses)) return false;
  try {
    if (w.localStorage._t_c) return false;
  } catch {}
  const run = () => {
    const h = s._trailHeld;
    s._trailHeld = 0;
    if (h) for (const [m, ...a] of h as [Method, ...unknown[]][]) call(m, ...a);
  };
  s._trailHeld = [];
  // A prerendered page sends its pageview when it is shown; the tracker listens before this.
  s.addEventListener('load', () => (w.document.prerendering ? w.document.addEventListener('prerenderingchange', run, { once: true }) : run()));
  s.addEventListener('error', run); // no tracker: back to the queue, as before
  return true;
}

// Returns whether the call waits.
function hold(w: any, c: [Method, ...unknown[]]): boolean {
  const s = w.document.querySelector(TAGS) as Tag | null;
  // data-mode="full" has nothing to join and "private" never upgrades; 0: the tag has loaded
  if (!s || w.__trail || s.dataset.mode || s._trailHeld === 0) return false;
  if (refuses(c)) {
    if (s._trailHeld) s._trailHeld = 0; // the refusal wins: it goes to the queue, the waiting calls go nowhere
    return false;
  }
  if (!s._trailHeld && !(upgrades(c) && wait(w, s))) return false;
  (s._trailHeld as unknown[][]).push(c);
  return true;
}

function call(m: Method, ...a: unknown[]) {
  const w = win();
  if (!w) return;
  stub(w);
  const t = w.trail;
  if (typeof t !== 'function') t[m]?.(...a);
  else if (!hold(w, [m, ...a])) t(m, ...a);
}

/** Update the route template read by the tracker for its next pageview. Internal, used by the Next helper. */
export function setRoute(route: string | null | undefined) {
  const s = win()?.document.querySelector(`script[${MARK}]`) as HTMLScriptElement | null;
  if (!s) return;
  if (route) s.dataset.route = route;
  else delete s.dataset.route;
}

/** Install the queue stub and add the tracker script once. No-op on the server. */
export function inject(o: InjectProps): void {
  const w = win();
  if (!w) return;
  stub(w);
  if (w.__trail || w.document.querySelector(`script[${MARK}]`)) return;
  const s: HTMLScriptElement = w.document.createElement('script');
  s.defer = true;
  const src = o.src || (o.mode === 'private' ? '/_t/t.p.js' : '/_t/t.js');
  s.src = src;
  s.setAttribute(MARK, '');
  s.dataset.site = o.site;
  // data-api follows src: /t/t.js posts to /t/e, https://x/_t/t.p.js to https://x/_t/e.
  s.dataset.api = o.api || src.replace(/[^/]*$/, 'e');
  if (o.env) s.dataset.env = o.env;
  if (o.route) s.dataset.route = o.route;
  if (o.dev) s.dataset.dev = '';
  if (o.vitals) s.dataset.vitals = '';
  if (o.rage) s.dataset.rage = '';
  if (o.forms) s.dataset.forms = '';
  if (o.errors) s.dataset.errors = '';
  if (o.hash) s.dataset.hash = '';
  if (o.query) s.dataset.query = '';
  if (o.mode) s.dataset.mode = o.mode;
  if (o.dnt === false) s.dataset.dnt = 'off';
  // The tracker counts the page it finds when it starts. If the app has moved on by then, the landing page, with its
  // campaign and referrer, goes in as well: same event, with the time it had.
  // Before the waiting calls: they join the visit, and the landing page is part of it.
  const l: Location = w.location;
  const path = l.pathname;
  const landing = { u: l.href, r: w.document.referrer, rt: o.route, c: Date.now() };
  s.onload = () => void (l.pathname !== path && w.__trail?.('pageview', landing));
  // Calls made before inject(), as from the effect of a child component, wait in the same way.
  const q: ArrayLike<unknown>[] = w.trailq || [];
  const i = q.findIndex(upgrades);
  if (!o.mode && i >= 0 && wait(w, s)) (s as Tag)._trailHeld = q.splice(i).map((c) => Array.from(c));
  w.document.head.appendChild(s);
}

/** Custom event with flat props. */
export const track = (name: string, props?: Props): void => call('track', name, props);
/** Call on login. A different user id on the same device rotates the anonymous id. */
export const identify = (userId: string): void => call('identify', userId);
/** Call on logout. */
export const reset = (): void => call('reset');
/** Record the visitor's consent choice. Queued until the tracker loads. */
export const consent = (granted: boolean): void => call('consent', granted);
/** Manual pageview, optional route template. */
export const pageview = (opts?: { route?: string }): void => call('pageview', opts);

export { computeRoute } from './route';
