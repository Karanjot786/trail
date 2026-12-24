import { describe, expect, it } from 'vitest'
import type { Point } from '../api/types'
import { fmtTick } from './labels'
import { alignPrev, areaFor, bucketIndex, laneMarks, lonePoints, niceTicks, pathFor, scaleX, todaySegment } from './geometry'

describe('niceTicks', () => {
  it('steps by 1, 2 or 5 × 10^n and reaches past the max', () => {
    expect(niceTicks(41)).toEqual([0, 10, 20, 30, 40, 50])
    expect(niceTicks(3)).toEqual([0, 1, 2, 3])
    expect(niceTicks(1000)).toEqual([0, 200, 400, 600, 800, 1000])
  })
  it('never returns an empty or flat axis', () => {
    expect(niceTicks(0)).toEqual([0, 1])
    expect(niceTicks(Number.NaN)).toEqual([0, 1])
  })
  it('keeps whole steps for counts and allows fractions for rates', () => {
    expect(niceTicks(2, { integer: true })).toEqual([0, 1, 2])
    expect(niceTicks(0.42)).toEqual([0, 0.1, 0.2, 0.3, 0.4, 0.5])
  })
  it('goes below zero for a day with more refunds than sales (#482)', () => {
    expect(niceTicks(5000, { min: -8000 })).toEqual([-10000, -5000, 0, 5000])
    expect(niceTicks(0, { min: -8000 })).toEqual([-8000, -6000, -4000, -2000, 0])
  })
  it('never writes the same label twice on a chart of rates or short times (#490)', () => {
    for (const max of [0.0004, 0.003, 0.008, 0.016, 0.024, 0.07, 0.42, 1]) {
      const t = niceTicks(max)
      const labels = t.map((v) => fmtTick(v, t[1] - t[0], 'rate'))
      expect(new Set(labels).size, labels.join()).toBe(t.length)
    }
    expect([0, 0.005, 0.01].map((v) => fmtTick(v, 0.005, 'rate'))).toEqual(['0%', '0.5%', '1.0%'])
    expect(fmtTick(0.2, 0.1, 'rate')).toBe('20%')
    expect(niceTicks(1800, { minStep: 1000 })).toEqual([0, 1000, 2000])
  })
})

describe('scaleX', () => {
  it('spreads points from 0 to w and centres a single point', () => {
    expect(scaleX(0, 5, 400)).toBe(0)
    expect(scaleX(4, 5, 400)).toBe(400)
    expect(scaleX(0, 1, 400)).toBe(200)
  })
})

describe('pathFor', () => {
  const x = (i: number) => i * 10
  const y = (v: number) => 100 - v
  it('breaks the line at a null instead of dropping to zero', () => {
    const d = pathFor([1, 2, 3, null, 5, 6], x, y)
    expect(d.match(/M/g)).toHaveLength(2)
    expect(d).not.toContain('100.0')
  })
  it('draws straight segments only, never curves', () => {
    expect(pathFor([1, 2, 3], x, y)).toBe('M0.0 99.0 L10.0 98.0 L20.0 97.0')
  })
  it('returns an empty path for no values', () => {
    expect(pathFor([null, null], x, y)).toBe('')
  })
})

describe('values with gaps', () => {
  const x = (i: number) => i * 10
  const y = (v: number) => 100 - v
  it('finds the points a line cannot join', () => {
    expect(lonePoints([1, null, 2, 3, null, 4])).toEqual([0, 5])
    expect(lonePoints([5])).toEqual([0])
    expect(lonePoints([null, 1, 2])).toEqual([])
  })
  it('fills each stretch down to its own baseline', () => {
    expect(areaFor([1, 2, null, 3, 4, null, 5], x, y, 100)).toBe(
      'M0.0 99.0 L10.0 98.0 L10.0 100 L0.0 100 Z M30.0 97.0 L40.0 96.0 L40.0 100 L30.0 100 Z',
    )
    expect(areaFor([null], x, y, 100)).toBe('')
  })
})

describe('todaySegment', () => {
  it('moves the running bucket out of the solid line into a dotted pair', () => {
    const r = todaySegment([1, 2, 3, null], 2)
    expect(r.solid).toEqual([1, 2, null, null])
    expect(r.dotted).toEqual([1, 2])
  })
  it('has no dotted part without a previous point', () => {
    expect(todaySegment([4, null], 0).dotted).toBeNull()
    expect(todaySegment([4, null, 3], 2).dotted).toBeNull()
  })
})

describe('laneMarks', () => {
  const lane = Array.from({ length: 30 }, (_, i) => ({ i, count: i % 3 === 0 ? 1 : 0 }))
  it('keeps one mark per bucket when buckets are wide enough', () => {
    const m = laneMarks(lane, 12)
    expect(m.weekly).toBe(false)
    expect(m.marks).toHaveLength(10)
    expect(m.marks[0]).toMatchObject({ i: 0, count: 1, from: 0, to: 0 })
  })
  it('groups by week when a bucket is under 9 px', () => {
    const m = laneMarks(lane, 8)
    expect(m.weekly).toBe(true)
    expect(m.marks[0]).toMatchObject({ i: 3, from: 0, to: 6, count: 3 })
    expect(m.marks.reduce((a, g) => a + g.count, 0)).toBe(10)
  })
})

describe('alignPrev', () => {
  const H = 3_600_000
  const NY = { bucket: 'hour', tz: 'America/New_York' } as const
  // The hours of a day in New York, one point each, worth its position.
  const hours = (iso: string, n: number, off: number): Point[] => Array.from({ length: n }, (_, i) => ({ t: Date.parse(`${iso}T00:00Z`) + off * H + i * H, v: i }))
  const wall = (p: { t: number } | null) => (p ? new Date(p.t).toLocaleTimeString('en-GB', { hour: '2-digit', timeZone: NY.tz }) : null)
  it('matches the hours of a clock-change day by the clock (#478)', () => {
    const oct31 = hours('2026-10-31', 24, 4)
    const nov1 = hours('2026-11-01', 25, 4) // 01:00 comes twice
    const nov2 = hours('2026-11-02', 24, 5)
    const on = alignPrev(nov1, oct31, NY)
    expect(on).toHaveLength(25)
    expect(on[2]).toBeNull() // the second 01:00 has no partner
    expect(on.every((p, i) => !p || wall(p) === wall(nov1[i]))).toBe(true)
    expect(on.at(-1)!.v).toBe(23)
    const after = alignPrev(nov2, nov1, NY)
    expect(after).toHaveLength(24)
    expect(after.every((p, i) => wall(p) === wall(nov2[i]))).toBe(true)
  })
  it('and in spring, when 02:00 is missing', () => {
    const mar7 = hours('2026-03-07', 24, 5)
    const mar8 = hours('2026-03-08', 23, 5)
    const mar9 = hours('2026-03-09', 24, 4)
    expect(alignPrev(mar8, mar7, NY).every((p, i) => wall(p) === wall(mar8[i]))).toBe(true)
    expect(alignPrev(mar9, mar8, NY).map(wall).indexOf(null)).toBe(2)
  })
  it('gives days one entry each: a longer earlier month is cut, a shorter one ends in nulls (#497, #498)', () => {
    const days = (n: number): Point[] => Array.from({ length: n }, (_, i) => ({ t: i, v: i }))
    const w = { bucket: 'day', tz: 'UTC' } as const
    expect(alignPrev(days(30), days(31), w)).toHaveLength(30)
    expect(alignPrev(days(31), days(28), w).slice(27)).toEqual([{ t: 27, v: 27 }, null, null, null])
    expect(alignPrev(days(3), [], w)).toEqual([])
  })
})

describe('bucketIndex', () => {
  it('ends the last bucket where the window ends, also next to a day of 23 or 25 hours (#488)', () => {
    const H = 3_600_000
    // Oct 31 (24 h) and Nov 1 (25 h): 23:30 on the last day is 24.5 h after its start.
    const autumn = [{ t: 0 }, { t: 24 * H }]
    expect(bucketIndex(autumn, 24 * H + 24.5 * H, 49 * H - 1)).toBe(1)
    // Mar 8 (23 h) and Mar 9 (24 h).
    const spring = [{ t: 0 }, { t: 23 * H }]
    expect(bucketIndex(spring, 23 * H + 23.5 * H, 47 * H - 1)).toBe(1)
    expect(bucketIndex(spring, 48 * H, 47 * H - 1)).toBe(-1)
  })

  const pts = [{ t: 0 }, { t: 100 }, { t: 200 }]
  it('finds the bucket that holds a timestamp', () => {
    expect(bucketIndex(pts, 150)).toBe(1)
    expect(bucketIndex(pts, 200)).toBe(2)
    expect(bucketIndex(pts, 250)).toBe(2)
    expect(bucketIndex(pts, -1)).toBe(-1)
    expect(bucketIndex(pts, 400)).toBe(-1)
  })
})
