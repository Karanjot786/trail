// Small helpers shared by the AI visibility tabs.
import type { Dim } from '../../api/types'
import { DIM_LABEL } from '../../shell/labels'

const ONE_DAY = /^(yesterday$|d:|c:(\d{4}-\d{2}-\d{2})~\2$)/
/** The server widens one day to the seven that end on it: today, a day as d:… or as a custom range, and a week or month
 *  that began today. It names them in the key of its window: 7d, or the dates when the day is over. */
export const widenedDay = (range: string, shown: string): boolean => shown !== range && (shown === '7d' || (shown.startsWith('c:') && ONE_DAY.test(range)))

/** " The Country filter does not apply to crawler requests…", or nothing when every filter applied. */
export function ignoredNote(dims: string[] | undefined, what: string): string {
  if (!dims?.length) return ''
  const names = dims.map((d) => DIM_LABEL[d as Dim] ?? d)
  const list = names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}` : names[0]
  return ` The ${list} ${names.length > 1 ? 'filters do' : 'filter does'} not apply to ${what}.`
}

export { rel as ago } from '../../lib/journey'

/** "37 answer fetches per visit": a ratio between two steps of different units, never a percentage. */
export function perVisit(fetched: number | null, visited: number | null): string {
  if (fetched == null) return 'answer fetches per visit: not set up'
  if (!visited) return 'no visits yet'
  const r = fetched / visited
  const n = r >= 10 ? Math.round(r) : Math.round(r * 10) / 10
  return `${n.toLocaleString('en-US')} answer ${n === 1 ? 'fetch' : 'fetches'} per visit`
}

/** Two-letter monogram of a provider name. */
export const monogram = (s: string) =>
  s
    .split(/\s+/)
    .map((x) => x[0] ?? '')
    .join('')
    .slice(0, 2)
