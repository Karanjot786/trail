import { describe, expect, it } from 'vitest'
import { countryCodes, countryName, fmtDay, fmtDur, fmtInt, fmtMoney, fmtPct, fmtRange, valueEm } from './format'

describe('format', () => {
  it('fmtDur', () => {
    expect(fmtDur(65000)).toBe('1m 05s')
    expect(fmtDur(0)).toBe('0s')
    expect(fmtDur(42_000)).toBe('42s')
    expect(fmtDur(3_725_000)).toBe('1h 02m')
  })
  it('fmtMoney', () => {
    expect(fmtMoney(1900, 'USD')).toBe('$19')
    expect(fmtMoney(1950, 'USD')).toBe('$19.50')
  })
  // The server sends amount × 100 for every currency (#20).
  it('fmtMoney in currencies without two decimals', () => {
    expect(fmtMoney(50_000, 'JPY')).toBe('¥500')
    expect(fmtMoney(120_000_000, 'KRW')).toBe('₩1,200,000')
    expect(fmtMoney(5_000_000, 'IDR').replace(/\s/g, ' ')).toBe('IDR 50,000')
    expect(fmtMoney(513, 'KWD').replace(/\s/g, ' ')).toBe('KWD 5.13')
    expect(fmtMoney(500, 'KWD').replace(/\s/g, ' ')).toBe('KWD 5')
    expect(fmtMoney(1950, 'not a code')).toBe('$19.50')
  })
  it('valueEm grows with the text and gives capitals more room than digits', () => {
    expect(valueEm('$19')).toBeLessThan(valueEm('$1,234.50'))
    expect(valueEm('CHF 19')).toBeGreaterThan(valueEm('123 19'))
  })
  it('fmtPct', () => expect(fmtPct(0.4567)).toBe('46%'))
  it('fmtPct does not call something nothing', () => expect([0, 0.0046, 0.005].map(fmtPct)).toEqual(['0%', '<1%', '1%']))
  it('countryCodes finds a country by a part of the name that is shown', () => {
    expect(countryName('IN')).toBe('India')
    expect(countryCodes('indi')).toContain('IN')
    expect(countryCodes('zzz')).toEqual([])
  })
  it('fmtInt', () => expect(fmtInt(12345)).toBe('12,345'))
  it('fmtDay', () => expect(fmtDay(Date.UTC(2026, 10, 12, 6), 'Asia/Kolkata')).toBe('Thu, Nov 12'))
  it('fmtRange', () => {
    expect(fmtRange(Date.UTC(2026, 10, 9, 6), Date.UTC(2026, 10, 13, 6), 'UTC')).toBe('Nov 9 – Nov 13')
    expect(fmtRange(Date.UTC(2026, 10, 9, 6), Date.UTC(2026, 10, 9, 9), 'UTC')).toBe('Nov 9')
  })
  it('fmtRange names the years when the range crosses one (#201)', () => {
    expect(fmtRange(Date.UTC(2025, 11, 24), Date.UTC(2026, 11, 23), 'UTC')).toBe('Dec 24, 2025 – Dec 23, 2026')
    expect(fmtRange(Date.UTC(2020, 11, 23), Date.UTC(2026, 11, 23), 'UTC')).toBe('Dec 23, 2020 – Dec 23, 2026')
  })
  it('never prints NaN', () => {
    expect(fmtInt(NaN)).toBe('0')
    expect(fmtDur(NaN)).toBe('0s')
    expect(fmtPct(Infinity)).toBe('0%')
  })
})
