// Activity → Visitors (plan Task F3-3): people seen in the range, server-paged and server-sorted.
import { useEffect, useState } from 'react'
import { Monitor, Smartphone, Tablet } from 'lucide-react'
import { api, MAX_ROWS, type List } from '../../api/client'
import type { Person } from '../../api/types'
import { invalidate, peek, useQuery } from '../../api/useQuery'
import LazyTable from './LazyTable'
import type { TableColumn } from '../../data/DataTable'
import { countryName, fmtDur, fmtInt } from '../../lib/format'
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
interface Loaded<T> {
  rows: T[]
  /** Where the next page starts: the rows asked for so far. */
  next: number
  total: number
  search: string
  short: boolean
}
/** The state of a list the server pages, sorts and searches. */
export function useServerList<T>(name: string, fetch: (q: URLSearchParams, o: AskOpts, sig: AbortSignal) => Promise<List<T>>, idOf: (row: T) => string, defaultSort: string) {
  const { s, key, q, share } = useAq()
  const [limit, setLimit] = useState({ n: PAGE, from: 0 })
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
    setLimit({ n: PAGE, from: 0 })
  }
  const lim = seen !== view ? PAGE : limit.n
  const keyOf = (n: number) => `${name}|${key}|${sort}|${search}|${n}`
  // One request returns at most MAX_ROWS. Up to there the list is read whole, so its rows are of one moment, and
  // it follows the totals like every report. A longer list only gets its next rows and then stays as it is:
  // reading it again from the top takes many requests.
  const long = lim > MAX_ROWS
  const res = useQuery<Loaded<T>>(
    keyOf(lim),
    async (sig) => {
      const had = long ? peek<Loaded<T>>(keyOf(limit.from)) : undefined
      // The list can move between two requests, so a row counts once.
      const rows = new Map(had?.rows.map((r) => [idOf(r), r]))
      let next = had?.next ?? 0
      let total = 0
      let short = false // fewer rows than asked for although the list goes on: the recorded demo keeps only the first ones
      do {
        const want = Math.min(MAX_ROWS, lim - next)
        const page = await fetch(q, { limit: want, offset: next || undefined, sort, search: search || undefined }, sig)
        for (const r of page.rows) rows.set(idOf(r), r)
        total = page.total
        next += page.rows.length
        short = page.rows.length < want && next < total
      } while (next < lim && next < total && !short)
      return { rows: [...rows.values()], next, total, search, short }
    },
    { enabled: reportSite(s), report: long ? 'hold' : true },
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
    sort,
    setSort,
    searchProps,
    more: (
      <MoreRows
        loaded={rows.length}
        next={res.data?.next ?? 0}
        total={total}
        end={!!res.data?.short}
        busy={res.loading}
        onMore={(n) => setLimit({ n: lim + n, from: lim })}
        onReload={() => invalidate(`${name}|${key}|${sort}|${search}|`)}
      />
    ),
  }
}

/** Each step doubles the list, up to MAX_ROWS more, so the end of a long list is a few clicks away. */
function MoreRows({ loaded, next, total, end, busy, onMore, onReload }: { loaded: number; next: number; total: number; end: boolean; busy: boolean; onMore: (n: number) => void; onReload: () => void }) {
  if (loaded >= total) return null
  const step = Math.min(MAX_ROWS, Math.max(PAGE, next))
  return (
    <div className="foot-row" style={{ padding: '10px 12px', borderTop: '1px solid var(--border)' }}>
      {end ? (
        <span className="muted">Only the first {fmtInt(loaded)} rows are available here.</span>
      ) : next < total ? (
        <Button size="sm" onClick={() => onMore(step)} disabled={busy}>
          Load {fmtInt(Math.min(step, total - next))} more
        </Button>
      ) : (
        <>
          <span className="muted">The list changed while it was loading: {fmtInt(total - loaded)} {total - loaded === 1 ? 'row is' : 'rows are'} missing.</span>
          <Button size="sm" onClick={onReload} disabled={busy}>
            Load it again
          </Button>
        </>
      )}
    </div>
  )
}

export default function Visitors() {
  const { s, q, share } = useAq()
  const stats = useStats()
  const { res, rows, total, whole, sort, setSort, searchProps, more } = useServerList<Person>('visitors', (q, o, sig) => api.visitors(q, o, sig), (p) => p.person, '-last')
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
          {p.city || countryName(p.country) || 'Unknown'}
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
        getSearchText={(p) => `${p.label} ${p.city} ${p.country} ${countryName(p.country)} ${p.source} ${p.device} ${p.browser}`}
        getRowLabel={(p) => `Open the journey of ${p.label}`}
        onRowOpen={(p) => navigate({ sheet: { kind: 'journey', person: p.person } })}
        exportHref={csvHref('/visitors', q, share, sort)}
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
