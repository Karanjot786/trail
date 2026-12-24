// Overview data hooks. Keys match the shell's (`stats|…`) so one request feeds every reader.
import { api } from '../../api/client'
import type { Metric, Note, Point, Series } from '../../api/types'
import { useQuery } from '../../api/useQuery'
import { alignPrev } from '../../charts/geometry'
import { useReportTz } from '../../shell/useReportTz'
import { apiQuery } from '../../state/url'
import { useUrlState } from '../../state/useUrlState'

export function useApiQuery() {
  const s = useUrlState()
  const tz = useReportTz()
  const q = apiQuery(s)
  return { s, tz, q, key: `${q.toString()}|${s.prefix}` }
}

/** A rate or an average of nothing is no value: a day without sessions has no bounce rate, it is not a 0% day. */
export function emptyIsNull(d: Series): Series {
  if (d.metric !== 'bounce' && d.metric !== 'duration' && d.metric !== 'conversion') return d
  const f = (p: Point): Point => (p.n === 0 ? { ...p, v: null } : p)
  return { ...d, points: d.points.map(f), prev: d.prev.map(f) }
}

/** A series whose earlier period has one entry per bucket of this one (alignPrev). */
export type ChartSeries = Omit<Series, 'prev'> & { prev: (Point | null)[] }
const aligned = (d: Series): ChartSeries => ({ ...d, prev: alignPrev(d.points, d.prev, d.window) })

/** One metric's series with its previous period. The per-bucket extras (sources, goals, revenue) are the same for every
 *  metric and cost the server a scan each, so only the visitors series carries them. */
export function useSeries(metric: Metric, enabled = true) {
  const { s, q, key } = useApiQuery()
  const pre = `chart|${metric}|`
  const r = useQuery<ChartSeries>(pre + key, async (sig) => aligned(emptyIsNull(await api.series(q, metric, metric === 'visitors', sig))), { enabled: enabled && !!s.site && s.site !== 'all', report: true })
  // `of` without the metric: two series with the same one are about the same range and filters.
  return { ...r, of: r.of && r.of.slice(pre.length) }
}

/** Notes in the range (deploys, campaigns). A failure only hides the diamonds. */
export function useNotes() {
  const { s, q, key } = useApiQuery()
  const r = useQuery<Note[]>(`notes|${key}`, async (sig) => api.notes(q, sig), { enabled: !!s.site && s.site !== 'all', staleMs: 60_000 })
  return r.error ? [] : (r.data ?? [])
}
