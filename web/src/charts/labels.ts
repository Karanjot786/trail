import type { Window } from '../api/types'
import { dayIso, fmtDur, fmtInt, fmtMoney, fmtPct, fmtShortDay } from '../lib/format'

const hourFmts = new Map<string, Intl.DateTimeFormat>()
function hourFmt(tz: string): Intl.DateTimeFormat {
  let f = hourFmts.get(tz)
  if (!f) {
    try {
      f = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: tz })
    } catch {
      f = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'UTC' })
    }
    hourFmts.set(tz, f)
  }
  return f
}

/** "14:00" in the window's time zone. */
export function fmtHour(ms: number, tz: string): string {
  return hourFmt(tz).format(ms)
}

const YEAR = 366 * 86_400_000
/** ", 2024" on a chart of more than a year, where a day alone would come more than once; else nothing. */
export function yearOf(t: number, w: Pick<Window, 'from' | 'to' | 'tz'>): string {
  return w.to - w.from > YEAR ? `, ${dayIso(t, w.tz).slice(0, 4)}` : ''
}

/** The x-axis label of a bucket: "Nov 12" for days, "14:00" for hours. */
export function bucketLabel(t: number, w: Pick<Window, 'bucket' | 'from' | 'to' | 'tz'>): string {
  return w.bucket === 'hour' ? fmtHour(t, w.tz) : fmtShortDay(t, w.tz) + yearOf(t, w)
}

export type ValueKind = 'count' | 'rate' | 'duration' | 'money'

/** An axis label. Rates get as many decimals as the step needs, so that two ticks never read the same. */
export function fmtTick(v: number, step: number, kind: ValueKind, currency?: string): string {
  if (kind !== 'rate' || v === 0) return fmtValue(v, kind, currency)
  return `${(v * 100).toFixed(Math.max(0, -Math.floor(Math.log10(step * 100) + 1e-9)))}%`
}

/** Axis and value text per kind: rates are 0–1 fractions, durations ms, money hundredths of the main unit. */
export function fmtValue(v: number, kind: ValueKind, currency = 'USD'): string {
  if (kind === 'rate') return fmtPct(v)
  if (kind === 'duration') return fmtDur(v)
  if (kind === 'money') return fmtMoney(v, currency)
  return fmtInt(v)
}
