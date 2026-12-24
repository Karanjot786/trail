// Number, money, duration and date formatting for dashboard v3 (plan §0.9). Frozen after P0.
// Every function returns readable text for NaN/Infinity input: never "NaN".

const ok = (x: number) => (Number.isFinite(x) ? x : 0)
const intFmt = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 })

export function fmtInt(n: number): string {
  return intFmt.format(Math.round(ok(n)))
}

/** A 0–1 fraction as a whole percentage: 0.4567 → "46%". A little is "<1%", not "0%". */
export function fmtPct(f: number): string {
  if (f > 0 && f < 0.005) return '<1%'
  return `${Math.round(ok(f) * 100)}%`
}

const pad = (n: number) => String(n).padStart(2, '0')

/** 65000 → "1m 05s", 0 → "0s", 3725000 → "1h 02m". */
export function fmtDur(ms: number): string {
  const s = Math.max(0, Math.round(ok(ms) / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${pad(s % 60)}s`
  return `${Math.floor(m / 60)}h ${pad(m % 60)}m`
}

const moneyFmts = new Map<string, Intl.NumberFormat>()
function moneyFmt(currency: string, cents: boolean): Intl.NumberFormat {
  const key = `${currency}:${cents}`
  let f = moneyFmts.get(key)
  if (!f) {
    try {
      const digits = Math.min(2, new Intl.NumberFormat('en-US', { style: 'currency', currency }).resolvedOptions().maximumFractionDigits ?? 2)
      f = new Intl.NumberFormat('en-US', { style: 'currency', currency, minimumFractionDigits: cents ? digits : 0, maximumFractionDigits: cents ? digits : 0 })
    } catch {
      f = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: cents ? 2 : 0, maximumFractionDigits: cents ? 2 : 0 })
    }
    moneyFmts.set(key, f)
  }
  return f
}

/**
 * Hundredths of the currency's main unit → "$19" or "$19.50". The server sends amount × 100 for every
 * currency (amountMinorExpr in internal/query/defs.go), so ¥500 arrives as 50000. The currency only decides
 * how many decimals are shown, at most two: the server keeps no more.
 */
export function fmtMoney(minor: number, currency: string): string {
  const cur = (currency || 'USD').toUpperCase()
  const m = Math.round(ok(minor))
  return moneyFmt(cur, m % 100 !== 0).format(m / 100)
}

/** About how wide a value is, in em of its own font size (measured for the big numbers, with a little room). A tile
 * shrinks its number to fit instead of cutting digits off: font-size: min(…, 100cqi / var(--em)). */
export function valueEm(text: string): number {
  let w = 0.1
  for (const c of text) w += /[.,:\s]/.test(c) ? 0.3 : /[A-Z%₩]/.test(c) ? 0.8 : 0.62
  return Math.round(w * 100) / 100
}

const regions = (() => {
  try {
    return new Intl.DisplayNames(['en'], { type: 'region' })
  } catch {
    return null
  }
})()
/** "IN" → "India"; anything that is no country code stays as it is. */
export function countryName(code: string): string {
  if (!/^[A-Z]{2}$/.test(code)) return code
  try {
    return regions?.of(code) ?? code
  } catch {
    return code
  }
}

const dayFmts = new Map<string, Intl.DateTimeFormat>()
function dtf(tz: string, opts: Intl.DateTimeFormatOptions, tag: string): Intl.DateTimeFormat {
  const key = `${tag}|${tz}`
  let f = dayFmts.get(key)
  if (!f) {
    try {
      f = new Intl.DateTimeFormat('en-US', { ...opts, timeZone: tz })
    } catch {
      f = new Intl.DateTimeFormat('en-US', { ...opts, timeZone: 'UTC' })
    }
    dayFmts.set(key, f)
  }
  return f
}

/** "Thu, Nov 12" in the viewer's time zone. */
export function fmtDay(ms: number, tz: string): string {
  return dtf(tz, { weekday: 'short', month: 'short', day: 'numeric' }, 'day').format(ok(ms))
}

/** "Nov 12", the short day label used in ranges and chart axes. */
export function fmtShortDay(ms: number, tz: string): string {
  return dtf(tz, { month: 'short', day: 'numeric' }, 'short').format(ok(ms))
}

/** "Nov 9 – Nov 13", or "Nov 9" when both ends fall on the same day; "Dec 24, 2025 – Dec 23, 2026" across years. */
export function fmtRange(from: number, to: number, tz: string): string {
  const [ya, yb] = [dayIso(from, tz).slice(0, 4), dayIso(to, tz).slice(0, 4)]
  const [a, b] = [fmtShortDay(from, tz), fmtShortDay(to, tz)]
  if (ya !== yb) return `${a}, ${ya} – ${b}, ${yb}`
  return a === b ? a : `${a} – ${b}`
}

/** "2026-11-12" for a timestamp in the given zone. */
export function dayIso(ms: number, tz: string): string {
  try {
    return new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', day: '2-digit', timeZone: tz }).format(ms)
  } catch {
    return new Date(ms).toISOString().slice(0, 10)
  }
}

/** Today's date as "2026-11-12" in the given zone. */
export function todayIso(tz: string): string {
  return dayIso(Date.now(), tz)
}

let countries: [code: string, name: string][] | undefined
/** The codes of the countries whose name contains `text`: the server stores codes, and the tables show names. */
export function countryCodes(text: string): string[] {
  const t = text.trim().toLowerCase()
  if (t.length < 2) return []
  if (!countries) {
    const az = Array.from('ABCDEFGHIJKLMNOPQRSTUVWXYZ')
    countries = az.flatMap((a) => az.map((b): [string, string] => [a + b, countryName(a + b).toLowerCase()])).filter(([c, n]) => n !== c.toLowerCase())
  }
  return countries.filter(([, n]) => n.includes(t)).map(([c]) => c)
}
