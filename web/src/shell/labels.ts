// Labels the shell shows for dims, values and ranges. Copy: sentence case; "Came directly".
import type { Dim, RangeKey } from '../api/types'
import { countryName, todayIso } from '../lib/format'
import { reportTz } from '../lib/reportTz'

export const DIM_LABEL: Record<Dim, string> = {
  path: 'Page', route: 'Route', host: 'Host', entry: 'Entry page', exit: 'Exit page',
  referrer: 'Referrer', source: 'Source', channel: 'Channel', ai_source: 'AI source',
  utm_source: 'UTM source', utm_medium: 'UTM medium', utm_campaign: 'Campaign', utm_term: 'UTM term', utm_content: 'UTM content',
  country: 'Country', region: 'Region', city: 'City', device: 'Device', browser: 'Browser', os: 'OS',
  event: 'Event', goal: 'Goal', dow: 'Weekday', hour: 'Hour',
}
export const MONO_DIMS: ReadonlySet<Dim> = new Set<Dim>(['path', 'route', 'host', 'entry', 'exit', 'referrer'])

const DOW = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']

export function valueLabel(dim: Dim, value: string): string {
  if ((dim === 'source' || dim === 'referrer' || dim === 'channel') && (value === '' || value === '(direct)' || value === 'Direct')) return 'Came directly'
  if (dim === 'country' && value) return countryName(value)
  if (dim === 'dow' && /^\d$/.test(value)) return DOW[Number(value)] ?? value
  if (dim === 'hour' && /^\d{1,2}$/.test(value)) return `${value.padStart(2, '0')}:00`
  return value
}

export const RANGE_GROUPS: { label: string; keys: RangeKey[] }[] = [
  { label: 'Days', keys: ['today', 'yesterday'] },
  { label: 'Calendar', keys: ['wtd', 'mtd', 'lastmonth'] },
  { label: 'Rolling', keys: ['7d', '30d', '90d', '12mo'] },
]
const RANGE_LABEL: Record<string, [string, string]> = {
  today: ['Today', 'Today'],
  yesterday: ['Yesterday', 'Yest.'],
  wtd: ['This week', 'Week'],
  mtd: ['This month', 'Month'],
  lastmonth: ['Last month', 'Last mo.'],
  '7d': ['Last 7 days', '7 days'],
  '30d': ['Last 30 days', '30 days'],
  '90d': ['Last 90 days', '90 days'],
  '12mo': ['Last 12 months', '12 months'],
}
const MON = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
function isoLabel(iso: string, year = false): string {
  const [y, m, d] = iso.split('-').map(Number)
  return `${MON[m - 1] ?? ''} ${d}${year ? `, ${y}` : ''}`
}
/** [long, short] for a range of dates. A date outside this year names its year; a range that crosses years names both.
 *  The short one is for the header of a phone: "Nov 1–30", "Nov 1 – Dec 3 ’25". */
function datesLabel(a: string, b = a): [string, string] {
  const [ya, yb] = [a.slice(0, 4), b.slice(0, 4)]
  const [showA, showB] = [ya !== yb, ya !== yb || yb !== todayIso(reportTz()).slice(0, 4)]
  const end = isoLabel(b, showB)
  const brief = (iso: string, year: boolean) => isoLabel(iso) + (year ? ` ’${iso.slice(2, 4)}` : '')
  if (a === b) return [end, brief(b, showB)]
  const month = a.slice(0, 7) === b.slice(0, 7)
  return [`${isoLabel(a, showA)} – ${end}`, `${brief(a, showA)}${month ? `–${brief(b, showB).split(' ').slice(1).join(' ')}` : ` – ${brief(b, showB)}`}`]
}

/** [long, short] label for a range key. */
export function rangeLabel(r: RangeKey): [string, string] {
  if (RANGE_LABEL[r]) return RANGE_LABEL[r]
  if (r.startsWith('d:')) {
    return datesLabel(r.slice(2))
  }
  if (r.startsWith('c:')) {
    const [a, b] = r.slice(2).split('~')
    return datesLabel(a, b)
  }
  return [r, r]
}

/** "Asia/Kolkata" → "Kolkata". */
export function tzCity(tz: string): string {
  // One zone, two names (browsers still report the old one); the prototype says "India time".
  if (tz === 'Asia/Kolkata' || tz === 'Asia/Calcutta') return 'India'
  const last = tz.split('/').pop() ?? tz
  return last.replace(/_/g, ' ')
}
