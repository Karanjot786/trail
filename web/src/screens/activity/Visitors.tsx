// Activity → Visitors (plan Task F3-3): people seen in the range, server-paged and server-sorted.
import { useEffect, useState } from 'react'
import { Monitor, Smartphone, Tablet } from 'lucide-react'
import { api, MAX_ROWS, type List } from '../../api/client'
import type { Person } from '../../api/types'
import { useQuery } from '../../api/useQuery'
import LazyTable from './LazyTable'
import type { TableColumn } from '../../data/DataTable'
import { fmtDur, fmtInt } from '../../lib/format'
import { rel } from '../../lib/journey'
import { inWindow } from '../../lib/phrases'
import { navigate } from '../../state/useUrlState'
import { useStats } from '../../shell/useStats'
import { Button } from '../../ui/button'
import { EmptyState } from '../../ui/states'
import { reportSite } from '../../state/url'
import { Banner } from './Banner'
import { CountryCode, sourceText, useAq, Who, csvHref } from './shared'

export const PAGE = 50
/** Plan F-6: the same words as the Overview Location panel's city hint (overview/panels.tsx CITY_HINT). */
export const CITY_DEF =
  'City: rough estimate, often the ISP’s hub city. Often the city of your visitor’s network hub, not where they are. Mobile networks route through a few hub cities; independent GPS checks put only 20–37% of Indian visitors within 25 km of the city shown, whatever the database.'

export function DeviceIcon({ device }: { device: string }) {
  const d = device.toLowerCase()
  const I = d.includes('mobile') || d.includes('phone') ? Smartphone : d.includes('tablet') ? Tablet : Monitor
  return <I aria-hidden="true" size={14} />
}

/** Server sort keys per column; other columns do not sort. */
const SORTS: Record<string, string> = { last: 'last', visits: 'visits', pages: 'pages', time: 'duration' }

export function sortParam(sort: { id: string; desc: boolean } | null, keys: Record<string, string>): string {
  if (!sort || !keys[sort.id]) return ''
  return `${sort.desc ? '-' : ''}${keys[sort.id]}`
}

interface AskOpts {
  limit: number
  offset?: number
  sort: string
  search?: string
}
/** The state of a list the server pages, sorts and searches. */
export function useServerList<T>(name: string, fetch: (q: URLSearchParams, o: AskOpts, sig: AbortSignal) => Promise<List<T>>, idOf: (row: T) => string, defaultSort: string) {
  const { s, key, q, share } = useAq()
  const [limit, setLimit] = useState(PAGE)
  const [sort, setSort] = useState(defaultSort)
  const [typed, setTyped] = useState('')
  const [search, setSearch] = useState('')
  useEffect(() => {
    const id = window.setTimeout(() => setSearch(typed.trim()), typed ? 300 : 0)
    return () => window.clearTimeout(id)
  }, [typed])
  // A new site, range, filter, sort or search starts from the first page. Adjusted during render (no effect),
  // so the old limit is never sent for the new view.
  const view = `${key}|${sort}|${search}`
  const [seen, setSeen] = useState(view)
  if (seen !== view) {
    setSeen(view)
    setLimit(PAGE)
  }
  const lim = seen !== view ? PAGE : limit
  const res = useQuery(
    `${name}|${key}|${lim}|${sort}|${search}`,
    async (sig) => {
      // One request returns at most MAX_ROWS. The list can move between two requests, so a row counts once.
      const rows = new Map<string, T>()
      let total = 0
      let short = false // fewer rows than asked for although the list goes on: the recorded demo keeps only the first ones
      for (let at = 0; at < lim && !short; at += MAX_ROWS) {
        const want = Math.min(MAX_ROWS, lim - at)
        const page = await fetch(q, { limit: want, offset: at || undefined, sort, search: search || undefined }, sig)
        for (const r of page.rows) rows.set(idOf(r), r)
        total = page.total
        if (at + page.rows.length >= total) break
        short = page.rows.length < want
      }
      return { rows: [...rows.values()], total, search, short }
    },
    { enabled: reportSite(s), report: true },
  )
  const rows = res.data?.rows ?? []
  const total = res.data?.total ?? 0
  // A share link cannot search on the server (that could test whether somebody was here), so its box searches
  // the loaded rows and the table says so.
  const searchProps = share ? {} : { onSearch: setTyped, searching: res.data != null && !res.error && res.data.search !== typed.trim() }
  return {
    res,
    rows,
    total,
    /** The answer is for the whole list, not for a search. */
    whole: !res.data?.search,
    setSort,
    searchProps,
    more: <MoreRows loaded={rows.length} total={total} end={!!res.data?.short} busy={res.loading} onMore={(n) => setLimit(lim + n)} />,
  }
}

/** Each step doubles the list, up to MAX_ROWS more, so the end of a long list is a few clicks away. */
function MoreRows({ loaded, total, end, busy, onMore }: { loaded: number; total: number; end: boolean; busy: boolean; onMore: (n: number) => void }) {
  if (loaded >= total) return null
  const step = Math.min(MAX_ROWS, Math.max(PAGE, loaded))
  return (
    <div className="foot-row" style={{ padding: '10px 12px', borderTop: '1px solid var(--border)' }}>
      {end ? (
        <span className="muted">Only the first {fmtInt(loaded)} rows are available here.</span>
      ) : (
        <Button size="sm" onClick={() => onMore(step)} disabled={busy}>
          Load {fmtInt(Math.min(step, total - loaded))} more
        </Button>
      )}
    </div>
  )
}

export default function Visitors() {
  const { s, q, share } = useAq()
  const stats = useStats()
  const { res, rows, total, whole, setSort, searchProps, more } = useServerList<Person>('visitors', (q, o, sig) => api.visitors(q, o, sig), (p) => p.person, '-last')
  const w = stats.data?.window

  const columns: TableColumn<Person>[] = [
    {
      id: 'who',
      header: 'Visitor',
      enableHiding: false,
      enableSorting: false,
      accessorFn: (p) => p.label,
      cell: (p) => <Who seed={p.person} label={p.label} line={`${sourceText(p.source)}`} />,
    },
    {
      id: 'loc',
      header: 'Location',
      enableSorting: false,
      meta: { hideSm: true, definition: CITY_DEF },
      accessorFn: (p) => p.city,
      cell: (p) => (
        <span className="inl">
          <CountryCode code={p.country} />
          {p.city || p.country || 'Unknown'}
        </span>
      ),
    },
    {
      id: 'dev',
      header: 'Device',
      enableSorting: false,
      meta: { hideSm: true },
      accessorFn: (p) => p.device,
      cell: (p) => (
        <span className="inl muted">
          <DeviceIcon device={p.device} />
          {[p.browser, p.os].filter(Boolean).join(' · ') || p.device}
        </span>
      ),
    },
    { id: 'visits', header: 'Visits', sortDescFirst: true, meta: { align: 'r' }, accessorFn: (p) => p.visits, cell: (p) => <VisitsCell p={p} /> },
    { id: 'pages', header: 'Pages', sortDescFirst: true, meta: { align: 'r', hideSm: true }, accessorFn: (p) => p.pages, cell: (p) => fmtInt(p.pages) },
    { id: 'time', header: 'Time', sortDescFirst: true, meta: { align: 'r', hideSm: true }, accessorFn: (p) => p.durationMs, cell: (p) => fmtDur(p.durationMs) },
    { id: 'last', header: 'Last active', sortDescFirst: true, meta: { align: 'r' }, accessorFn: (p) => p.lastSeen, cell: (p) => <span className="muted">{rel(p.lastSeen)}</span> },
  ]

  return (
    <>
      <Banner count={!res.data ? null : whole ? total : (stats.data?.visitors ?? null)} filtered={s.filters.length > 0} loading={res.loading && !res.data} noun="visitors" />
      <LazyTable<Person>
        columns={columns}
        data={rows}
        total={total}
        noun="visitors"
        nounOne="visitor"
        caption="Visitors"
        countText={`${fmtInt(total)} ${total === 1 ? 'person' : 'people'} · ${fmtInt(rows.length)} loaded`}
        loading={res.loading && !res.data}
        error={res.data ? null : res.error}
        onRetry={res.refetch}
        manualSorting
        initialSort={{ id: 'last', desc: true }}
        onSortingChange={(x) => setSort(sortParam(x, SORTS) || '-last')}
        {...searchProps}
        getSearchText={(p) => `${p.label} ${p.city} ${p.country} ${p.source} ${p.device} ${p.browser}`}
        getRowLabel={(p) => `Open the journey of ${p.label}`}
        onRowOpen={(p) => navigate({ sheet: { kind: 'journey', person: p.person } })}
        exportHref={csvHref('/visitors', q, share)}
        pageSize={PAGE}
        emptyState={
          <EmptyState
            title={`No visitors ${w ? inWindow(w) : 'in this range'}`}
            body={s.filters.length ? 'Filters at the top also apply. Clear one to see more people.' : 'People show up here as soon as the tracker sends their first page view.'}
          />
        }
        footer={more}
      />
    </>
  )
}

/** "3 in range · 4 total": the range count, and the journey's count when it has more. */
function VisitsCell({ p }: { p: Person }) {
  if (!(p.visitsTotal > p.visits)) return <>{fmtInt(p.visits)}</>
  return (
    <span title={`${p.visits} ${p.visits === 1 ? 'visit' : 'visits'} in the selected range, ${p.visitsTotal} in total`}>
      {fmtInt(p.visits)} in range <span className="muted">· {fmtInt(p.visitsTotal)} total</span>
    </span>
  )
}
