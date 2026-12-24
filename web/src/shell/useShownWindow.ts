// The window behind the numbers on the screen, for the comparison that the header names. It is the one of the
// totals, except on AI visibility: crawler data is daily, so those two tabs widen a single day to seven.
import { api } from '../api/client'
import type { Window } from '../api/types'
import { useQuery } from '../api/useQuery'
import { apiQuery, reportSite } from '../state/url'
import { useUrlState } from '../state/useUrlState'
import { useStats } from './useStats'

export function useShownWindow(): { window: Window | undefined; daily: boolean } {
  const s = useUrlState()
  const stats = useStats()
  const daily = s.screen === 'crawlers' && s.tab !== 'agents' && reportSite(s)
  const q = apiQuery(s)
  // The same key as the report on the screen (conversions/kit useReport), so this asks nothing extra.
  const ai = useQuery(`f4|ai-visibility|${q}|${s.prefix}`, (sig) => api.aiVisibility(q, sig), { enabled: daily })
  return { window: daily ? ai.data?.window : stats.data?.window, daily }
}
