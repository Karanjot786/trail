// useQuery (plan §0.10, Task F1-7): an in-memory cache by key, keep-previous data while refetching,
// abort of superseded requests, polling that pauses while the tab is hidden or the browser is offline,
// `stale` (data older than 10 minutes), and the two app-wide signals: Unauthorized → login gate, Gone → share banner.
// A failed request is tried again by itself, with a growing pause, until it works or the page moves on.
import { useCallback, useEffect, useReducer, useRef, useSyncExternalStore } from 'react'
import { Gone, HttpError, Unauthorized } from './client'
import { apiQuery } from '../state/url'
import { useUrlState } from '../state/useUrlState'

export interface QueryOpts {
  staleMs?: number
  pollMs?: number
  /** false skips fetching (the hook returns the cached value, if any). */
  enabled?: boolean
  /** Keep the previous key's data on screen while a new key loads (default true; never across a site switch). */
  keepPrevious?: boolean
  /** Also keep the previous key's data (same site only) when the new key fails; for views whose subject is unchanged and only the window moves. */
  keepOnError?: boolean
  /** A report over the selected range: refreshReports() fetches it again, so it stays in step with the totals.
   * 'hold' is a report too big for that: it keeps its rows, and the freshness line says how old they are. */
  report?: boolean | 'hold'
}
export interface QueryResult<T> {
  data: T | undefined
  error: Error | null
  loading: boolean
  stale: boolean
  refetch: () => void
  /** The key that the shown data belongs to: an older one while the data of a new key loads. */
  of: string | null
  /** When the shown data arrived (ms), or null. */
  updatedAt: number | null
}

interface Entry {
  data?: unknown
  at: number
  error: Error | null
  /** When the last request for this key was sent, and how many failed in a row since the last good one. */
  asked: number
  fails: number
  /** How long that request took to fail. */
  took?: number
}
const cache = new Map<string, Entry>()
/** The cache holds at most this many keys; the least recently set go first. */
export const CACHE_MAX = 300
function setCache(key: string, e: Entry): void {
  cache.delete(key)
  cache.set(key, e)
  while (cache.size > CACHE_MAX) cache.delete(cache.keys().next().value as string)
  for (const f of [...(readers.get(key) ?? [])]) f()
}
// Every mounted hook on a key repaints when that key's entry changes, whichever hook fetched it.
const readers = new Map<string, Set<() => void>>()
// One request per key at a time: a second hook with the same key joins the request in flight.
const inflight = new Map<string, { p: Promise<unknown>; users: number; ctl: AbortController }>()
export const STALE_AFTER_MS = 10 * 60_000
/** A polled request that nobody answers is given up after this long, else it would stop the polling for good. The
 * server lets a report wait 30 s for its turn and run for 25 s, so a slow answer still arrives in time. */
export const POLL_TIMEOUT_MS = 65_000

// Hooks that still show the numbers of the range or filters before the current ones.
const outdated = new Set<object>()
const outdatedListeners = new Set<() => void>()
/** True while a report on screen shows the previous range or filters, because the new ones are still loading. */
export function useOutdated(): boolean {
  return useSyncExternalStore(
    (f) => (outdatedListeners.add(f), () => void outdatedListeners.delete(f)),
    () => outdated.size > 0,
    () => false,
  )
}

type Signal = 'unauthorized' | 'gone'
const signals: Record<Signal, Set<(e: Error) => void>> = { unauthorized: new Set(), gone: new Set() }
export function onUnauthorized(f: (e: Error) => void): () => void {
  signals.unauthorized.add(f)
  return () => void signals.unauthorized.delete(f)
}
export function onGone(f: (e: Error) => void): () => void {
  signals.gone.add(f)
  return () => void signals.gone.delete(f)
}
/** Reports an error thrown outside useQuery (a write) to the same gates. */
export function reportError(e: unknown): void {
  if (e instanceof Unauthorized) signals.unauthorized.forEach((f) => f(e))
  else if (e instanceof Gone) signals.gone.forEach((f) => f(e))
}

/** Drops cached entries (all, or those whose key starts with `prefix`), e.g. after a write or a login. */
export function invalidate(prefix = '', keep: (key: string) => boolean = () => false): void {
  for (const k of [...cache.keys()]) if (k.startsWith(prefix) && !keep(k)) cache.delete(k)
  // Mounted hooks on those keys fetch again, so a write shows up without a reload.
  for (const f of [...mounted]) f(prefix)
}
const mounted = new Set<(prefix: string) => void>()

const updates = new Set<(key: string, prev: unknown, next: unknown) => void>()
/** The data of a key, if it is still in the cache. */
export const peek = <T>(key: string): T | undefined => cache.get(key)?.data as T | undefined

/** Calls `f` each time a key that already had data receives new data. */
export function onUpdate(f: (key: string, prev: unknown, next: unknown) => void): () => void {
  updates.add(f)
  return () => void updates.delete(f)
}

// The reports on screen (opts.report) follow the totals, and an open tab must not keep a small server busy.
// So they are refreshed only when the totals moved, one after the other, and as often as their cost allows:
// the time the last requests kept the server busy may be 3% of the time. Somebody who comes back to the tab
// is looking at it, so then it may be 20%.
const EVERY = { share: 0.03, min: 5 * 60_000 }
const ON_RETURN = { share: 0.2, min: 60_000 }
const EVERY_MAX = 60 * 60_000
interface Report {
  key: string
  hold: boolean
  run: () => Promise<void>
}
const reports = new Set<Report>()
// When the totals last moved, and when the range last moved on to a new hour or day.
let movedAt = 0
let turnedAt = 0
let refreshing = false

/** The report was asked for before the totals moved, so it describes an older moment than they do. */
function behind(r: Report): boolean {
  const e = cache.get(r.key)
  return e?.data !== undefined && e.asked < Math.max(movedAt, turnedAt)
}
/** The time in which at least one of the last requests behind the reports on screen was running. */
function busyMs(): number {
  let ms = 0
  let end = 0
  const runs = [...new Set([...reports].filter((r) => !r.hold).map((r) => r.key))].flatMap((k) => cache.get(k) ?? [])
  for (const e of runs.sort((a, b) => a.asked - b.asked)) {
    ms += Math.max(0, e.at - Math.max(e.asked, end))
    end = Math.max(end, e.at)
  }
  return ms
}
/** New totals came in. `moved`: they differ from the last ones. `turned`: the range is on a new hour or day, so
 * the reports are of another window and cannot wait. `back`: somebody just came back to the tab. */
export async function refreshReports({ moved = false, turned = false, back = false }): Promise<void> {
  const now = Date.now()
  if (moved) movedAt = now
  if (turned) turnedAt = now
  if (refreshing) return
  const { share, min } = back ? ON_RETURN : EVERY
  // The totals come once a minute, so a report that is nearly due goes now, with the others.
  const wait = 0.9 * Math.min(EVERY_MAX, Math.max(min, busyMs() / share))
  const due = (r: Report) => {
    const e = cache.get(r.key)
    return !r.hold && behind(r) && !e!.error && !inflight.has(r.key) && (e!.asked < turnedAt || now - e!.at >= wait)
  }
  refreshing = true
  const done = new Set<string>()
  try {
    for (;;) {
      const next = [...reports].find((r) => !done.has(r.key) && due(r))
      if (!next || document.hidden || !online()) return
      done.add(next.key)
      await next.run()
      // It is tried again by itself; the others wait for the next totals, not pile onto a server in trouble.
      if (cache.get(next.key)?.error) return
    }
  } finally {
    refreshing = false
  }
}
/** When the oldest report on screen arrived, if the totals have moved since; else null. */
export function reportsAsOf(): number | null {
  const at = [...reports].filter(behind).map((r) => cache.get(r.key)!.at)
  return at.length ? Math.min(...at) : null
}
/** True while a report on screen shows older numbers because its refresh failed. */
export function reportsBehind(): boolean {
  return [...reports].some((r) => {
    const e = cache.get(r.key)
    return e?.error != null && e.data !== undefined
  })
}

/** Asking again cannot change these answers: no session, a dead share link, no permission, no such thing. */
export function worthRetrying(e: Error): boolean {
  return !(e instanceof Unauthorized || e instanceof Gone || (e instanceof HttpError && (e.status === 403 || e.status === 404)))
}
/** 5 s, 10 s, 20 s, 40 s, then every minute. A request that ran long before it failed may have kept the server
 * busy all that time, so it waits ten times as long, up to 5 minutes. */
export const retryDelay = (fails: number, took = 0) => Math.max(Math.min(60_000, 5_000 * 2 ** Math.max(0, fails - 1)), Math.min(5 * 60_000, took * 10))

const online = () => (typeof navigator === 'undefined' ? true : navigator.onLine !== false)

export function useQuery<T>(key: string, fn: (signal: AbortSignal) => Promise<T>, opts: QueryOpts = {}): QueryResult<T> {
  const { staleMs = 30_000, pollMs, enabled = true, keepPrevious = true, keepOnError = false, report = false } = opts
  const state = useUrlState()
  const { site, prefix } = state
  const [, rerender] = useReducer((n: number) => n + 1, 0)
  const fnRef = useRef(fn)
  fnRef.current = fn
  const ctl = useRef<AbortController | null>(null)
  const loading = useRef(false)
  const wasLoading = useRef(false)
  // The last data this hook showed, so a new key keeps the previous numbers on screen while it loads.
  const shown = useRef<{ data?: unknown; at: number | null; scope: string; view: string; key: string | null }>({ at: null, scope: '', view: '', key: null })
  // Previous data is only ever shown within the same site (and share link).
  const scope = `${prefix}|${site}`
  const view = apiQuery(state).toString()
  const polled = !!pollMs

  // The promise settles when this hook is done with the request, whatever came of it.
  const ask = useCallback((): Promise<void> => {
    ctl.current?.abort()
    const mine = new AbortController()
    ctl.current = mine
    let req = inflight.get(key)
    if (!req) {
      const c = new AbortController()
      const net = new AbortController()
      let late = 0
      c.signal.addEventListener('abort', () => (window.clearTimeout(late), net.abort()))
      const asked = Date.now()
      const answer = fnRef.current(net.signal)
      const p = !polled
        ? answer
        : Promise.race([
            answer,
            new Promise<never>((_, reject) => {
              late = window.setTimeout(() => {
                reject(new Error('Trail did not answer in time'))
                net.abort()
              }, POLL_TIMEOUT_MS)
            }),
          ])
      req = { p, users: 0, ctl: c }
      const r = req
      inflight.set(key, r)
      p.then(
        (data) => {
          if (c.signal.aborted) return
          const prev = cache.get(key)?.data
          setCache(key, { data, at: Date.now(), error: null, asked, fails: 0 })
          if (prev !== undefined) for (const f of [...updates]) f(key, prev, data)
        },
        (e: unknown) => {
          if (c.signal.aborted) return
          const err = e instanceof Error ? e : new Error(String(e))
          const prev = cache.get(key)
          setCache(key, { data: prev?.data, at: prev?.at ?? 0, error: err, asked, fails: (prev?.fails ?? 0) + 1, took: Date.now() - asked })
          reportError(err)
        },
      ).finally(() => {
        window.clearTimeout(late)
        if (inflight.get(key) === r) inflight.delete(key)
      })
    }
    const r = req
    r.users++
    // This hook leaves the request exactly once: on abort (superseded, key change, disabled, unmount) or on settle.
    let done = false
    mine.signal.addEventListener('abort', () => {
      if (ctl.current === mine) loading.current = false
      if (done) return
      done = true
      if (--r.users <= 0 && inflight.get(key) === r) {
        inflight.delete(key)
        r.ctl.abort()
      }
    })
    loading.current = true
    rerender()
    return new Promise((left) => {
      mine.signal.addEventListener('abort', () => left())
      r.p.then(
        () => undefined,
        () => undefined,
      ).then(() => {
        left()
        if (mine.signal.aborted || done) return
        done = true
        r.users--
        loading.current = false
        rerender()
      })
    })
  }, [key, polled])
  const run = useCallback(() => void ask(), [ask])

  useEffect(() => {
    if (!enabled) {
      // A request that was in flight was just aborted by the cleanup: repaint without its loading state.
      if (wasLoading.current) {
        wasLoading.current = false
        rerender()
      }
      return
    }
    wasLoading.current = false
    const hit = cache.get(key)
    if (!hit || hit.error || hit.data === undefined || Date.now() - hit.at >= staleMs) run()
    else rerender()
    return () => {
      wasLoading.current = loading.current
      ctl.current?.abort()
    }
  }, [key, enabled, staleMs, run])

  useEffect(() => {
    const set = readers.get(key) ?? new Set()
    readers.set(key, set)
    set.add(rerender)
    return () => {
      set.delete(rerender)
      if (!set.size && readers.get(key) === set) readers.delete(key)
    }
  }, [key])

  useEffect(() => {
    if (!enabled || !report) return
    const r: Report = { key, hold: report === 'hold', run: ask }
    reports.add(r)
    return () => void reports.delete(r)
  }, [key, enabled, report, ask])

  useEffect(() => {
    if (!enabled) return
    const f = (prefix: string) => {
      if (key.startsWith(prefix)) run()
    }
    mounted.add(f)
    return () => void mounted.delete(f)
  }, [key, enabled, run])

  useEffect(() => {
    if (!enabled || !pollMs) return
    let id = 0
    const start = () => {
      if (id || document.hidden || !online()) return
      id = window.setInterval(() => {
        // Several hooks can poll one key: the first to come round asks, the others read its answer.
        if (Date.now() - (cache.get(key)?.asked ?? 0) < pollMs * 0.9) return
        if (!document.hidden && online() && !loading.current) run()
      }, pollMs)
    }
    const stop = () => {
      window.clearInterval(id)
      id = 0
    }
    const onVis = () => {
      if (document.hidden) stop()
      else {
        if (!loading.current) run()
        start()
      }
    }
    const onOnline = () => {
      if (!loading.current) run()
      start()
    }
    start()
    document.addEventListener('visibilitychange', onVis)
    window.addEventListener('offline', stop)
    window.addEventListener('online', onOnline)
    return () => {
      stop()
      document.removeEventListener('visibilitychange', onVis)
      window.removeEventListener('offline', stop)
      window.removeEventListener('online', onOnline)
    }
  }, [enabled, pollMs, run, key])

  const entry = cache.get(key)
  const failed = entry?.error && worthRetrying(entry.error) ? entry.error : null
  const pause = retryDelay(entry?.fails ?? 0, entry?.took)
  useEffect(() => {
    if (!enabled || !failed) return
    const again = () => {
      if (!document.hidden && online() && !loading.current) run()
    }
    const id = window.setTimeout(again, pause)
    // Hidden or offline at the time: the next look at the page asks at once.
    document.addEventListener('visibilitychange', again)
    window.addEventListener('online', again)
    return () => {
      window.clearTimeout(id)
      document.removeEventListener('visibilitychange', again)
      window.removeEventListener('online', again)
    }
  }, [enabled, failed, entry?.fails, pause, run])

  if (entry && entry.data !== undefined) shown.current = { data: entry.data, at: entry.at, scope, view, key }
  const prevOk = keepPrevious && shown.current.scope === scope && (keepOnError || !entry?.error)
  const data = (entry?.data ?? (prevOk ? shown.current.data : undefined)) as T | undefined
  // Reports only: they are what a range or filter changes. A failed one has its own notice.
  const old = enabled && (!!report || keepOnError) && !entry?.error && entry?.data === undefined && data !== undefined && shown.current.view !== view
  useEffect(() => {
    if (!old) return
    const me = {}
    const tell = () => outdatedListeners.forEach((f) => f())
    outdated.add(me)
    tell()
    return () => {
      outdated.delete(me)
      tell()
    }
  }, [old])
  const at = entry?.data !== undefined ? entry.at : prevOk ? shown.current.at : null
  return {
    data,
    error: entry?.error ?? null,
    loading: loading.current || (enabled && !entry),
    stale: at != null && Date.now() - at > STALE_AFTER_MS,
    refetch: run,
    of: entry?.data !== undefined ? key : prevOk ? shown.current.key : null,
    updatedAt: at,
  }
}
