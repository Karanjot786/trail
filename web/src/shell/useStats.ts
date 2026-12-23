// The shell's stats read: the freshness line, live counts, the range and comparison labels.
// It is the one poll on a report screen. When it brings new totals, the reports on screen are fetched again,
// so the lists and the chart never describe an older moment than the totals above them. A site where nothing
// happened costs one request a minute.
import { api } from '../api/client'
import type { Stats } from '../api/types'
import { onUpdate, refreshReports, useQuery } from '../api/useQuery'
import { apiQuery } from '../state/url'
import { useUrlState } from '../state/useUrlState'

/** The key the shell polls. A row report reads other stats keys, and those lead nobody. */
let polled = ''
const TOTALS = ['visitors', 'pageviews', 'sessions', 'durationMs', 'bounce', 'conversions', 'convVisitors', 'baseVisitors', 'revenueMinor', 'purchases', 'eventPeople'] as const

/** True when the totals changed, or the range moved on to a new hour or day. */
export function moved(a: Stats, b: Stats): boolean {
  return TOTALS.some((k) => a[k] !== b[k]) || a.window?.from !== b.window?.from || a.window?.lastBucket !== b.window?.lastBucket
}
onUpdate((key, prev, next) => {
  if (key === polled && moved(prev as Stats, next as Stats)) refreshReports()
})

export function useStats(enabled = true) {
  const s = useUrlState()
  const q = apiQuery(s)
  const key = `stats|${q.toString()}|${s.prefix}`
  polled = key
  return useQuery<Stats>(key, (sig) => api.stats(q, sig), { enabled: enabled && !!s.site && s.screen !== 'settings' && s.screen !== 'welcome', pollMs: 60_000, keepOnError: true })
}
