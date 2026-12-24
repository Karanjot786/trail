// The shell's stats read: the freshness line, live counts, the range and comparison labels.
// It is the one poll on a report screen. When it brings new totals, the reports on screen are fetched again as
// soon as their cost allows (api/useQuery refreshReports); until then the freshness line gives their age. A site
// where nothing happened costs one request a minute.
import { api } from '../api/client'
import type { Live, Stats } from '../api/types'
import { onUpdate, refreshReports, useQuery } from '../api/useQuery'
import { apiQuery } from '../state/url'
import { useUrlState } from '../state/useUrlState'

/** The key the shell polls. A row report reads other stats keys, and those lead nobody. */
let polled = ''
const TOTALS = ['visitors', 'pageviews', 'sessions', 'durationMs', 'bounce', 'conversions', 'convVisitors', 'baseVisitors', 'revenueMinor', 'purchases', 'otherCurrencyPurchases', 'eventPeople'] as const

// Set when somebody comes back to the tab, until the totals that this asks for are in.
let back = false
document.addEventListener('visibilitychange', () => {
  if (!document.hidden) back = true
})
onUpdate((key, prev, next) => {
  if (key !== polled) return
  const [a, b] = [prev as Stats, next as Stats]
  void refreshReports({
    moved: TOTALS.some((k) => a[k] !== b[k]),
    turned: a.window?.from !== b.window?.from || a.window?.lastBucket !== b.window?.lastBucket,
    back,
  })
  back = false
})

export function useStats(enabled = true) {
  const s = useUrlState()
  const q = apiQuery(s)
  const key = `stats|${q.toString()}|${s.prefix}`
  polled = key
  return useQuery<Stats>(key, (sig) => api.stats(q, sig), { enabled: enabled && !!s.site && s.screen !== 'settings' && s.screen !== 'welcome', pollMs: 60_000, keepOnError: true })
}

/** The people online for the badge in the sidebar. Beside the Live screen it says that screen's number, which is
 * asked for every 5 s; the totals come once a minute. Asks for nothing itself. */
export function useOnlineNow(): number | undefined {
  const s = useUrlState()
  const stats = useStats()
  const live = useQuery<Live>(`live|${s.prefix}|${apiQuery(s).toString()}`, () => Promise.reject(new Error('not asked here')), { enabled: false, keepPrevious: false })
  return (s.screen === 'live' ? live.data?.active : undefined) ?? stats.data?.online
}
