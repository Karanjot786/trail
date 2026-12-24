// Shared pieces of the F4 screens (Acquisition, Conversions, Revenue, AI crawlers): the report query hook,
// page tabs, the stat strip, the one-rule bar cell and the calm stale state. Look: proto-d `.stat-strip`,
// `.page-tabs`, `.share-bar`, `.lede`, `.method`.
import { useEffect, useRef, type CSSProperties, type ReactNode } from 'react'
import { ChevronLeft } from 'lucide-react'
import { invalidate, useQuery, type QueryResult } from '../../api/useQuery'
import { bar } from '../../lib/bar'
import { valueEm } from '../../lib/format'
import { apiQuery, reportSite, type UrlState } from '../../state/url'
import { useUrlState, type Patch } from '../../state/useUrlState'
import { RouteLink } from '../../shell/RouteLink'
import { EmptyState } from '../../ui/states'
import './kit.css'

/** After a goal was added, changed or deleted. Nearly every report counts goals, so all are read again. The list of
 *  sites stays in the cache: without it the page has nothing to stand on when the next read fails. */
export function goalsChanged(): void {
  invalidate('', (key) => key === 'sites')
}

/**
 * Fills the form of a dialog when it opens, or is about another goal or funnel. New data for the same one (a refresh,
 * a sign-in after the session ended) fills it again only while nobody has typed. Call the result on every edit.
 */
export function useFill(open: boolean, subject: { id: number } | null | undefined, fill: () => void): () => void {
  const typed = useRef(false)
  const filled = useRef<number | undefined>(undefined)
  useEffect(() => {
    if (open && typed.current && filled.current === subject?.id) return
    typed.current = false
    filled.current = subject?.id
    if (open) fill()
  }, [open, subject])
  return () => {
    typed.current = true
  }
}

/** A report read keyed by the URL's API query (site, range, cmp, env, tz, filters) plus `name`. */
export function useReport<T>(
  name: string,
  fn: (q: URLSearchParams, signal: AbortSignal) => Promise<T>,
  opts: { enabled?: boolean; dropGoal?: boolean } = {},
): QueryResult<T> & { q: URLSearchParams; s: UrlState } {
  const s = useUrlState()
  const q = opts.dropGoal ? dropGoalFilter(apiQuery(s)) : apiQuery(s)
  const r = useQuery<T>(`f4|${name}|${q.toString()}|${s.prefix}`, (sig) => fn(q, sig), { enabled: (opts.enabled ?? true) && reportSite(s), report: true })
  return { ...r, q, s }
}

/** Goal reports ignore a goal filter, so a rate never turns into "100% of the people who converted". */
export function dropGoalFilter(q: URLSearchParams): URLSearchParams {
  const p = new URLSearchParams(q)
  const keep = p.getAll('f').filter((f) => !f.startsWith('goal:'))
  p.delete('f')
  keep.forEach((f) => p.append('f', f))
  return p
}

export interface PageTab {
  value: string
  label: string
  count?: number | string
  patch: Patch
}
/** Screen-level tabs: real links (the URL holds the tab), so Back undoes a switch. */
export function PageTabs({ items, value, label }: { items: PageTab[]; value: string; label: string }) {
  return (
    <div className="page-tabs">
      <nav className="tabs tabs-lg" aria-label={label}>
        {items.map((t) => (
          <RouteLink key={t.value} className="tab" patch={t.patch} aria-current={t.value === value ? 'page' : undefined} data-on={t.value === value || undefined}>
            {t.label}
            {t.count != null && <span className="n">{t.count}</span>}
          </RouteLink>
        ))}
      </nav>
    </div>
  )
}

export function StatStrip({ children, label, n }: { children: ReactNode; label?: string; n?: number }) {
  return (
    <div className="stat-strip" role={label ? 'group' : undefined} aria-label={label} style={n ? ({ ['--n' as string]: n, ['--cols' as string]: n } as CSSProperties) : undefined}>
      {children}
    </div>
  )
}
export function Stat({ k, v, s, hint }: { k: ReactNode; v: ReactNode; s?: ReactNode; hint?: ReactNode }) {
  return (
    <div>
      <span className="k">
        {k}
        {hint}
      </span>
      <span className="v" style={typeof v === 'string' ? ({ ['--em' as string]: valueEm(v) } as CSSProperties) : undefined}>
        {v}
      </span>
      {s != null && <span className="s">{s}</span>}
    </div>
  )
}

/** The one bar rule: value / max of this list, drawn with scaleX, then the number. */
export function BarCell({ value, max, children }: { value: number; max: number; children: ReactNode }) {
  const f = bar(value, max)
  return (
    <span className="share-bar">
      <span className="barwrap" aria-hidden="true">
        <i data-bar="" style={{ transform: `scaleX(${Number(f.toFixed(4))})` }} />
      </span>
      <span>{children}</span>
    </span>
  )
}
export const maxOf = <T,>(rows: T[], f: (r: T) => number) => rows.reduce((m, r) => Math.max(m, f(r) || 0), 0)

export function Lede({ children }: { children: ReactNode }) {
  return <p className="lede">{children}</p>
}
export function Method({ children }: { children: ReactNode }) {
  return <p className="method">{children}</p>
}

/** A stale id in the URL: a calm state with a way back. */
export function StaleState({ title, body, back, backLabel }: { title: string; body?: string; back: Patch; backLabel: string }) {
  return (
    <EmptyState
      title={title}
      body={body ?? 'It may have been deleted, or the link points at another website.'}
      action={
        <RouteLink className="btn btn-sm" patch={back}>
          <ChevronLeft size={14} aria-hidden="true" />
          {backLabel}
        </RouteLink>
      }
    />
  )
}

/** "1 person" / "3 people". */
export const people = (n: number) => `${n.toLocaleString('en-US')} ${n === 1 ? 'person' : 'people'}`
export const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`

/** A 404 from the server: the id in the URL does not exist (any more). */
export const isNotFound = (e: Error | null) => !!e && 'status' in e && (e as { status: number }).status === 404
