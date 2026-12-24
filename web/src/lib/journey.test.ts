import { describe, expect, it } from 'vitest'
import type { JourneySession, Step } from '../api/types'
import { dayIndex, foldSteps, gapText, goalBadge, goalMatches, rel, spanDays, stripLayout, tzOffset, visitsPhrase, visitsText } from './journey'

const IST = 'Asia/Kolkata'
const NY = 'America/New_York'
// Unix ms for an IST wall-clock time (IST = UTC+5:30, no DST).
const ist = (y: number, mo: number, d: number, h: number, mi = 0) => Date.UTC(y, mo - 1, d, h, mi) - 330 * 60_000

const step = (s: Partial<Step>): Step => ({ ts: 0, type: 'pageview', path: '/', name: '', engagedMs: 0, scrollPct: 0, props: {}, ...s })
const sess = (start: number, goals: JourneySession['goals'] = [], visit = 0): JourneySession => ({
  sessionId: `s${start}`, start, source: '', steps: [], visit, durationMs: 0, country: '', city: '', device: '', goals, agent: '', via: '', verified: false,
})

describe('tz days', () => {
  it('reads the IST offset', () => {
    expect(tzOffset(ist(2026, 11, 12, 9), IST)).toBe(330 * 60_000)
  })
  it('puts 00:10 IST on the IST day even though it is the previous UTC day', () => {
    expect(dayIndex(ist(2026, 11, 19, 0, 10), IST) - dayIndex(ist(2026, 11, 18, 23, 50), IST)).toBe(1)
  })
})

describe('spanDays', () => {
  it('counts calendar days in the viewer tz, both ends included', () => {
    expect(spanDays([sess(ist(2026, 11, 1, 23, 50)), sess(ist(2026, 11, 18, 0, 10))], IST)).toBe(18)
  })
  it('two visits 20 minutes apart across IST midnight span 2 days, but 1 day in New York', () => {
    const a = ist(2026, 11, 12, 23, 50)
    const b = ist(2026, 11, 13, 0, 10)
    expect(spanDays([sess(a), sess(b)], IST)).toBe(2)
    expect(spanDays([sess(a), sess(b)], NY)).toBe(1)
  })
  it('one visit is one day; none is zero', () => {
    expect(spanDays([sess(1)], IST)).toBe(1)
    expect(spanDays([], IST)).toBe(0)
  })
  it('phrases the header total', () => {
    expect(visitsPhrase(4, 18)).toBe('four visits over 18 days')
    expect(visitsPhrase(2, 1)).toBe('two visits on one day')
    expect(visitsPhrase(1, 1)).toBe('one visit')
  })
})

describe('goal badge', () => {
  it('comes from the data: two goals, each with the first visit that reached it', () => {
    const j = [
      sess(1000, [{ id: 2, name: 'Pricing', ts: 1100 }], 1),
      sess(5000, [{ id: 2, name: 'Pricing', ts: 5100 }], 2),
      sess(9000, [{ id: 7, name: 'Signup', ts: 9100 }], 3),
    ]
    expect(goalBadge(j)).toBe('2 goals: Pricing · visit 1, Signup · visit 3')
    expect(goalMatches(j).map((m) => m.count)).toEqual([2, 1])
  })
  it('one goal, and none', () => {
    expect(goalBadge([sess(1, [{ id: 1, name: 'Signup', ts: 2 }])])).toBe('Signup · visit 1')
    expect(goalBadge([sess(1)])).toBe('')
  })
})

describe('stripLayout', () => {
  const now = ist(2026, 11, 21, 12)
  it('stacks two visits on the same day into 2 lanes', () => {
    const l = stripLayout([ist(2026, 11, 20, 9), ist(2026, 11, 20, 15)], now, IST)
    expect(l.marks.map((m) => m.lane)).toEqual([0, 1])
    expect(l.lanes).toBe(2)
  })
  it('keeps far-apart visits on one lane and never runs past today', () => {
    const l = stripLayout([ist(2026, 10, 1, 9), ist(2026, 10, 20, 9), ist(2026, 11, 20, 9)], now, IST)
    expect(l.marks.every((m) => m.lane === 0)).toBe(true)
    expect(l.to).toBeLessThanOrEqual(ist(2026, 11, 22, 0))
    expect(l.marks.every((m) => m.left >= 0 && m.left <= 100)).toBe(true)
  })
})

describe('stripLayout where the clocks change (#510)', () => {
  // New York springs forward on 2026-03-08 at 02:00, so that day has 23 hours.
  const ny = (d: number, h: number) => Date.UTC(2026, 2, d, h + (d < 8 || (d === 8 && h < 3) ? 5 : 4))
  const day = (ms: number) => new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: NY }).format(ms)
  const ends = (starts: number[], now: number) => {
    const l = stripLayout(starts, now, NY)
    return [day(l.from), day(l.to - 1)]
  }
  it('starts the axis on the day before the first visit', () => {
    expect(ends([ny(8, 12)], ny(30, 12))).toEqual(['Mar 7', 'Mar 21'])
    expect(ends([ny(9, 12)], ny(30, 12))).toEqual(['Mar 8', 'Mar 22'])
  })
  it('shows 15 calendar days that end today for a visit of today', () => {
    expect(ends([ny(8, 12)], ny(8, 13))).toEqual(['Feb 22', 'Mar 8'])
    expect(ends([ny(15, 12)], ny(15, 13))).toEqual(['Mar 1', 'Mar 15'])
  })
  it('puts the ends at midnight', () => {
    const l = stripLayout([ny(9, 12)], ny(30, 12), NY)
    expect([l.from, l.to]).toEqual([ny(8, 0), ny(23, 0)])
  })
})

describe('text', () => {
  it('writes gaps', () => {
    expect(gapText(9 * 86_400_000 + 12 * 3_600_000)).toBe('9 days, 12 hours later')
    expect(gapText(3 * 3_600_000 + 5 * 60_000)).toBe('3 hours, 5 minutes later')
    expect(gapText(60_000)).toBe('1 minute later')
  })
  it('writes relative times', () => {
    expect(rel(1000, 2000)).toBe('just now')
    expect(rel(0, 4 * 60_000)).toBe('4 min ago')
    expect(rel(ist(2026, 11, 20, 9), ist(2026, 11, 21, 8), IST)).toBe('23 h ago')
  })
  it('counts days on the calendar of the reports, so "yesterday" is yesterday (#502)', () => {
    const now = ist(2026, 11, 21, 15)
    expect(rel(ist(2026, 11, 20, 14), now, IST)).toBe('yesterday')
    expect(rel(ist(2026, 11, 19, 16), now, IST)).toBe('2 days ago') // 47 hours
    expect(rel(ist(2026, 11, 14, 16), now, IST)).toBe('7 days ago')
  })
})

describe('foldSteps', () => {
  it('folds engage events into the preceding pageview (max engagedMs and scrollPct) and drops them', () => {
    const out = foldSteps([
      step({ ts: 1, path: '/' }),
      step({ ts: 2, type: 'engage', path: '/', engagedMs: 4000, scrollPct: 30 }),
      step({ ts: 3, type: 'engage', path: '/', engagedMs: 12000, scrollPct: 80 }),
      step({ ts: 4, path: '/pricing' }),
      step({ ts: 5, type: 'event', name: 'Signup' }),
    ])
    expect(out.map((s) => s.type)).toEqual(['pageview', 'pageview', 'event'])
    expect(out[0]).toMatchObject({ engagedMs: 12000, scrollPct: 80 })
  })
})

describe('visitsText', () => {
  it('names the range count and the total only when they differ', () => {
    expect(visitsText({ visits: 3, visitsTotal: 4 })).toBe('3 visits in range · 4 total')
    expect(visitsText({ visits: 1, visitsTotal: 1 })).toBe('1 visit')
    expect(visitsText({ visits: 2 })).toBe('2 visits')
  })
})
