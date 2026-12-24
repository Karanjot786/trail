import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, waitFor, within } from '@testing-library/react'
import type { Basis, Changes, Heatmap, Series, Site, SiteSummary, Stats, Window } from '../../api/types'

const DAY = 86_400_000
const T0 = Date.UTC(2026, 10, 14)
const basis: Basis = { text: 'vs Nov 7 – Nov 13 (the previous 7 days)', short: 'prev. 7 days', why: '', dates: 'Nov 7 – Nov 13', custom: false, none: false }
const win: Window = { key: '7d', label: 'Last 7 days', from: T0, to: T0 + 7 * DAY - 1, prevFrom: T0 - 7 * DAY, prevTo: T0 - 1, bucket: 'day', tz: 'UTC', elapsed: false, lastBucket: 6, clamped: false, invalid: '', basis }
const totals = { visitors: 525, pageviews: 1450, sessions: 657, durationMs: 151000, bounce: 0.43, conversions: 50, convVisitors: 50, convRate: 0.1, baseVisitors: 525, revenueMinor: 120000, purchases: 12, eventPeople: 129 }
const prevTotals = { ...totals, visitors: 400, sessions: 3, bounce: 0.4 }
const site = (id: string, revenue: boolean): Site => ({ id, domain: `${id}.trail.dev`, origins: [], created: 0, lastEventAt: 1, events24h: 1, features: { revenue, crawlers: false, currency: 'USD' } })

const m = vi.hoisted(() => ({
  sites: [] as Site[],
  stats: null as unknown as Stats,
  heatmap: null as unknown as Heatmap,
  changes: { items: [] } as Changes,
  summary: [] as SiteSummary[],
  breakdownRows: 12,
}))
/** As the server answers: the extras only when they are asked for. */
const series = (metric: string, extras = true): Series => ({
  window: win,
  metric: metric as Series['metric'],
  bucket: 'day',
  points: [3, 5, 8, 4, 9, 7, 6].map((v, i) => ({ t: T0 + i * DAY, v: metric === 'visitors' ? v * 10 : v })),
  prev: [2, 4, 6, 3, 5, 4, 1].map((v, i) => ({ t: T0 - 7 * DAY + i * DAY, v: metric === 'visitors' ? v * 10 + 1 : v })),
  ...(extras && { extras: [0, 1, 2, 3, 4, 5, 6].map((i) => ({ t: T0 + i * DAY, topSources: [{ key: 'Google', visitors: 10 }], conversions: i % 2, revenueMinor: 0 })) }),
})
const api = vi.hoisted(() => ({}) as Record<string, ReturnType<typeof vi.fn> | ((...a: unknown[]) => unknown)>)
vi.mock('../../api/client', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, api }
})

import OverviewScreen from './index'
import { RowReportSheet } from '../../sheets/RowReportSheet'
import { FullReportSheet } from '../../sheets/FullReportSheet'
import { invalidate } from '../../api/useQuery'
import { navigate } from '../../state/useUrlState'
import { describeItem } from './WhatChanged'
import { kpiName } from './KpiStrip'
import { metricDefs } from './metrics'
import { columnCatalog } from '../../data/columns'

function setup() {
  m.sites = [site('demo', true), site('docs', false)]
  m.stats = { ...totals, window: win, prev: prevTotals, online: 3, botRequests: 10, conv: { goalId: 1, name: 'Signup' }, agentSessions: 0 }
  m.heatmap = {
    from: 0, to: 1, weeks: 4, cells: Array.from({ length: 7 }, () => Array.from({ length: 24 }, (_, h) => h % 4)), max: 3, total: 400, status: 'ok', threshold: 150,
    peak: { dow: 0, hour: 3, value: 3 }, clear: false, busiest: { label: 'Weekday nights', fromHour: 0, toHour: 4, dows: [0, 1, 2, 3, 4] },
  }
  m.changes = { items: [{ kind: 'day', day: '2026-11-18', cur: 41, prev: 22, added: 19, source: 'news.ycombinator.com', basis: 'vs the day before' }, { kind: 'rate', metric: 'bounce', cur: 0.45, prev: 0.4, n: 50, basis: 'vs the previous 7 days' }] }
  Object.assign(api, {
    sites: vi.fn(async () => m.sites),
    stats: vi.fn(async () => m.stats),
    series: vi.fn(async (_q: URLSearchParams, metric: string, extras?: boolean) => series(metric, !!extras)),
    notes: vi.fn(async () => [{ id: 1, site: 'demo', ts: T0 + 2 * DAY + 100, label: 'Launch', kind: 'deploy' }]),
    changes: vi.fn(async () => m.changes),
    heatmap: vi.fn(async () => m.heatmap),
    sessions: vi.fn(async () => ({ rows: [{ sessionId: 's1', person: 'p1', label: 'user_986', start: Date.now() - 60_000, durationMs: 1000, pages: 4, entry: '/', exit: '/pricing', source: 'Google', country: 'IN', city: 'Pune', device: 'Desktop', browser: 'Chrome', os: 'macOS', goals: [1], revenueMinor: 0 }], total: 1 })),
    goals: vi.fn(async () => [{ id: 1, name: 'Signup', kind: 'event', match: 'Signup' }]),
    breakdown: vi.fn(async (_q: URLSearchParams, dim: string) => {
      const rows = Array.from({ length: m.breakdownRows }, (_, i) => ({ key: dim === 'path' || dim === 'entry' || dim === 'exit' ? `/p${i}` : `${dim}${i}`, visitors: 120 - i * 5, pageviews: 200, total: 0, views: 150, exits: 10, exitRate: 0.2, convRate: 0.05 }))
      return { rows, total: rows.length }
    }),
    visitors: vi.fn(async () => ({ rows: [], total: 0 })),
    sitesSummary: vi.fn(async () => m.summary),
    exportUrl: (p: string, q: URLSearchParams, f: string) => `/api${p}?${q}&format=${f}`,
    shareMeta: vi.fn(async () => null),
    views: vi.fn(async () => []),
  })
}

beforeEach(() => {
  invalidate()
  setup()
  history.replaceState(null, '', '/?site=demo&range=7d')
})
afterEach(cleanup)

const metrics = () => document.querySelector('[role="tablist"][aria-label="Metrics"]') as HTMLElement

describe('KPI strip', () => {
  it('names each tab with its value and the basis', async () => {
    const r = render(<OverviewScreen />)
    const tab = await r.findByRole('tab', { name: /^Visitors 525/ })
    expect(document.getElementById(tab.getAttribute('aria-describedby')!)!.textContent).toContain('vs Nov 7 – Nov 13')
    expect(within(metrics()).getAllByRole('tab')).toHaveLength(7)
    expect(tab.textContent).toContain('vs 400')
  })

  it('says "too little data" when the earlier base is under 5', () => {
    const d = metricDefs(m.stats)
    expect(kpiName(d.bounce, m.stats, basis, true, 'USD')).toContain('too little data')
  })

  it('has no average and no rate where nobody came', async () => {
    const none = { visitors: 0, pageviews: 0, sessions: 0, baseVisitors: 0, durationMs: 0, bounce: 0, convRate: 0 }
    const { prev } = m.stats
    m.stats = { ...m.stats, prev: { ...prev!, ...none } }
    expect((await render(<OverviewScreen />).findByRole('tab', { name: /^Bounce rate/ })).textContent).toContain('No earlier visits')
    cleanup()
    invalidate()
    m.stats = { ...m.stats, ...none, prev }
    const tab = await render(<OverviewScreen />).findByRole('tab', { name: /^Avg. session/ })
    expect(tab.textContent).toContain('n/a')
    expect(tab.textContent).toContain('No visits')
  })

  it('labels revenue with the currency the report names, and says how many visitors had no cookie', async () => {
    m.stats = { ...m.stats, currency: 'EUR', privateVisitors: 300 } // the site list still says USD
    const r = render(<OverviewScreen />)
    expect(await r.findByRole('tab', { name: /^Net revenue €1,200/ })).toBeTruthy()
    expect(r.getByTestId('private-note').textContent).toMatch(/^300 of 525 visitors were counted without a cookie/)
  })

  it('says next to Net revenue how many purchases in other currencies are left out, and links to Revenue', async () => {
    m.stats = { ...m.stats, revenueMinor: 0, purchases: 0, otherCurrencyPurchases: 2 } // a filter that leaves only EUR purchases
    const r = render(<OverviewScreen />)
    await r.findByRole('tab', { name: /^Net revenue \$0/ })
    const note = r.getByTestId('currency-note')
    expect(note.textContent).toMatch(/^2 purchases in other currencies are not in Net revenue \(USD\)/)
    expect(within(note).getByRole('link', { name: 'See Revenue' }).getAttribute('href')).toMatch(/^\/revenue\?/)
    cleanup()
    m.stats = { ...m.stats, otherCurrencyPurchases: 1, currency: 'EUR' }
    invalidate()
    const one = render(<OverviewScreen />)
    expect((await one.findByTestId('currency-note')).textContent).toMatch(/^1 purchase in other currencies is not in Net revenue \(EUR\)/)
  })

  it('says nothing about other currencies when there are none, or when revenue is not shown', async () => {
    const r = render(<OverviewScreen />)
    await r.findByRole('tab', { name: /^Net revenue/ })
    expect(r.queryByTestId('currency-note')).toBeNull() // a server from before the field, or no such purchases
    cleanup()
    history.replaceState(null, '', '/?site=docs&range=7d') // a site without revenue: no tile, no note
    m.stats = { ...m.stats, otherCurrencyPurchases: 2 }
    invalidate()
    const docs = render(<OverviewScreen />)
    await docs.findByRole('tab', { name: /^Visitors/ })
    expect(docs.queryByTestId('currency-note')).toBeNull()
  })

  it('hides the revenue tile when the site has no revenue', async () => {
    history.replaceState(null, '', '/?site=docs&range=7d')
    const r = render(<OverviewScreen />)
    await r.findByRole('tab', { name: /^Visitors/ })
    await waitFor(() => expect(within(metrics()).getAllByRole('tab')).toHaveLength(6))
    expect(within(metrics()).queryByRole('tab', { name: /Net revenue/ })).toBeNull()
  })

  it('selecting a tile puts its metric in the URL', async () => {
    const r = render(<OverviewScreen />)
    fireEvent.click(await r.findByRole('tab', { name: /^Sessions/ }))
    expect(new URLSearchParams(location.search).get('metric')).toBe('sessions')
  })
})

describe('main chart', () => {
  // The legend names the goal as its owner wrote it, "Signup": the name takes no plural.
  // Seven tiles asked for the same extras, and each cost the server a scan of the range.
  it('asks for the extras once, and shows them whatever metric is on the chart', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&metric=pageviews')
    const { container, findByText } = render(<OverviewScreen />)
    await findByText('Signup (count above)')
    const calls = (api.series as ReturnType<typeof vi.fn>).mock.calls
    expect(calls.filter((c) => c[2]).map((c) => c[1])).toEqual(['visitors'])
    expect(new Set(calls.map((c) => c[1])).size).toBeGreaterThan(3)
    expect(container.querySelector('.chart-card')).toBeTruthy()
  })

  // The extras come with the visitors series. While that one still loads, the ones of the old range are no match.
  it('does not put the goals of the old range on the new one', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&metric=pageviews')
    const { findByText, queryByText, container } = render(<OverviewScreen />)
    await findByText('Signup (count above)')
    api.series = vi.fn(async (_q: URLSearchParams, metric: string) =>
      metric === 'visitors' ? new Promise(() => {}) : { ...series(metric, false), window: { ...win, from: win.from - 23 * DAY }, points: [1, 2].map((v, i) => ({ t: T0 + i * DAY, v })), prev: [] })
    act(() => navigate({ range: '30d' }))
    await waitFor(() => expect(container.querySelector('.chart-card')?.textContent).not.toContain('vs'))
    expect(queryByText('Signup (count above)')).toBeNull()
  })

  // A filter keeps the window and the bucket, so those do not say which numbers a series holds.
  it('does not put the sources and visitors of the old filter next to the new points', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&metric=pageviews')
    const r = render(<OverviewScreen />)
    await r.findByText('Signup (count above)')
    api.series = vi.fn(async (_q: URLSearchParams, metric: string) => (metric === 'visitors' ? new Promise(() => {}) : { ...series(metric, false), points: series(metric).points.map((p) => ({ ...p, v: 1 })) }))
    act(() => navigate({ filters: [{ dim: 'source', value: 'ChatGPT' }] }))
    const fig = await r.findByRole('figure', { name: 'Page views per day' })
    await waitFor(() => {
      act(() => void fireEvent.keyDown(fig, { key: 'Home' }))
      expect(r.getByTestId('chart-card').textContent).toMatch(/Page views1/)
    })
    expect(r.getByTestId('chart-card').textContent).not.toContain('Google')
    expect(r.getByTestId('chart-card').textContent).not.toContain('Visitors30')
  })

  it('names the figure, zooms into a picked day, and compares with the dashed series', async () => {
    const r = render(<OverviewScreen />)
    const fig = await r.findByRole('figure', { name: 'Visitors per day' })
    act(() => {
      fireEvent.keyDown(fig, { key: 'Home' })
    })
    act(() => {
      fireEvent.keyDown(fig, { key: 'ArrowRight' })
    })
    const card = r.getByTestId('chart-card')
    // bucket 1: 50 now, the dashed series has 41 at the same offset (not the day before, 30)
    expect(card.textContent).toContain('41')
    expect(card.textContent).toMatch(/dashed line/)
    expect(card.querySelectorAll('[data-key-dot]')).toHaveLength(1)
    expect(card.querySelectorAll('[data-delta]').length).toBeGreaterThanOrEqual(3)
    act(() => {
      fireEvent.keyDown(fig, { key: 'Enter' })
    })
    expect(new URLSearchParams(location.search).get('range')).toBe('d:2026-11-15')
  })

  it('says "too little data" for a day with almost nothing behind it, and gives an empty day no rate (#472)', async () => {
    api.series = vi.fn(async (_q: URLSearchParams, metric: string) => {
      const s = series(metric)
      if (metric !== 'bounce') return s
      const n = [4, 0, 9, 9, 9, 9, 9]
      const was = [0, 9, 3, 9, 9, 9, 9]
      return { ...s, points: s.points.map((p, i) => ({ ...p, v: n[i] ? 0.5 : 0, n: n[i] })), prev: s.prev.map((p, i) => ({ ...p, v: was[i] ? 1 : 0, n: was[i] })) }
    })
    history.replaceState(null, '', '/?site=demo&range=7d&metric=bounce')
    const r = render(<OverviewScreen />)
    const fig = await r.findByRole('figure', { name: 'Bounce rate per day' })
    const read = (i: number) => {
      fireEvent.keyDown(fig, { key: 'Home' })
      for (let k = 0; k < i; k++) fireEvent.keyDown(fig, { key: 'ArrowRight' })
      return r.getByTestId('chart-card').querySelector('.tt-r.on')!.textContent
    }
    expect(read(0)).toMatch(/50%.*no earlier data/)
    expect(read(1)).toMatch(/n\/a.*no data/)
    expect(read(2)).toMatch(/50%.*too little data/)
    expect(read(3)).toMatch(/50%.*50 pt/)
    fireEvent.click(r.getByRole('button', { name: 'Show as a table' }))
    const rows = within(r.getByRole('table', { name: 'Bounce rate by day' })).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(7)
    expect(rows[0].textContent).toMatch(/no earlier data/)
    expect(rows[1].textContent).toMatch(/n\/a.*no data/)
    expect(rows[2].textContent).toMatch(/too little data/)
  })

  const day = async (r: ReturnType<typeof render>, keys: string[], name = 'Visitors per day') => {
    const fig = await r.findByRole('figure', { name })
    for (const key of keys) fireEvent.keyDown(fig, { key })
    return { card: () => r.getByTestId('chart-card').textContent!, said: () => fig.querySelector('[aria-live]')!.textContent! }
  }
  const third = ['Home', 'ArrowRight', 'ArrowRight']

  it('shows every note of a day: in the card, the spoken text and the table (#487)', async () => {
    api.notes = vi.fn(async () => ['Deploy A', 'Campaign B'].map((label, i) => ({ id: i, site: 'demo', ts: T0 + 2 * DAY + (8 + 8 * i) * 3_600_000, label, kind: 'deploy' })))
    const r = render(<OverviewScreen />)
    await waitFor(() => expect(r.container.querySelectorAll('.note-m')).toHaveLength(2))
    const d = await day(r, third)
    expect(d.card()).toContain('Deploy A · Campaign B')
    expect(d.said()).toContain('Note: Deploy A · Campaign B')
    fireEvent.click(r.getByRole('button', { name: 'Show as a table' }))
    expect(r.getByRole('table', { name: 'Visitors by day' }).textContent).toContain('Deploy A · Campaign B')
  })

  it('writes the goal’s name as it is (#224)', async () => {
    m.stats = { ...m.stats, conv: { goalId: 1, name: 'Visited docs' } }
    const r = render(<OverviewScreen />)
    const d = await day(r, ['Home', 'ArrowRight'])
    expect(d.card()).toContain('Visited docs: 1')
    expect(d.said()).toContain('Visited docs: 1')
    expect(r.container.textContent).not.toMatch(/docss/i)
  })

  it('a day without an earlier partner has no empty bracket, and no line runs past the chart (#497, #498)', async () => {
    api.series = vi.fn(async (_q: URLSearchParams, metric: string) => {
      const s = series(metric)
      return { ...s, prev: metric === 'visitors' ? s.prev.slice(0, 5) : [...s.prev, { t: T0, v: 9 }] }
    })
    const r = render(<OverviewScreen />)
    const d = await day(r, ['End'])
    expect(d.said()).toMatch(/^Fri, Nov 20: 60 visitors, 6 page views/)
    expect(d.said()).not.toContain('n/a')
    cleanup()
    invalidate()
    history.replaceState(null, '', '/?site=demo&range=7d&metric=sessions')
    const r2 = render(<OverviewScreen />)
    await day(r2, [], 'Sessions per day')
    const xs = [...r2.container.querySelector('path.prev')!.getAttribute('d')!.matchAll(/[ML](\d+\.\d)/g)].map((x) => Number(x[1]))
    expect(xs).toHaveLength(7)
    expect(Math.max(...xs)).toBeLessThanOrEqual(640)
  })

  it('draws on the revenue chart what its legend names (#489)', async () => {
    m.stats = { ...m.stats, window: { ...win, elapsed: true } }
    history.replaceState(null, '', '/?site=demo&range=7d&metric=revenue')
    const r = render(<OverviewScreen />)
    await day(r, [], 'Net revenue per day')
    await waitFor(() => expect(r.container.querySelectorAll('.note-m')).toHaveLength(1))
    expect(r.container.querySelectorAll('[data-goal-mark]').length).toBeGreaterThan(0)
    const legend = r.getByTestId('chart-legend').textContent!
    expect(legend).toContain('Note')
    expect(legend).toContain('Signup (count above)')
    expect(legend).not.toContain('Today so far')
  })

  it('names the chart and the dashed period in the readout and legend', async () => {
    const r = render(<OverviewScreen />)
    // The readout renders before every query has settled; wait for the content, not a fixed moment.
    await waitFor(() => expect(r.getByTestId('chart-readout').textContent).toContain('Visitors per day · Nov 14 – Nov 20'), { timeout: 10_000 })
    await waitFor(() => expect(r.getByTestId('chart-legend').textContent).toContain('Nov 7 – Nov 13'), { timeout: 10_000 })
  }, 20_000)
})

describe('What changed', () => {
  it('a day item zooms in and a rate item switches the metric', async () => {
    const r = render(<OverviewScreen />)
    const wc = await r.findByRole('region', { name: 'What changed' })
    expect(wc.textContent).toContain('41 vs 22')
    fireEvent.click(within(wc).getByRole('button', { name: /Bounce rate/ }))
    expect(new URLSearchParams(location.search).get('metric')).toBe('bounce')
    fireEvent.click(within(wc).getByRole('button', { name: /Biggest jump/ }))
    expect(new URLSearchParams(location.search).get('range')).toBe('d:2026-11-18')
  })

  it('separates thousands (#508) and says what a change is against (#226)', async () => {
    m.changes = { items: [
      { kind: 'day', day: '2026-11-18', cur: 4100, prev: 2200, added: 1900, source: null, basis: 'vs the day before' },
      { kind: 'source', key: 'Google', cur: 60, prev: 28, basis: 'vs Oct 25 – Nov 23 (the previous 30 days)' },
      { kind: 'rate', metric: 'bounce', cur: 0.45, prev: 0.4, n: 50, basis: 'vs Tue, Nov 17 (the day before)' },
    ] }
    const r = render(<OverviewScreen />)
    const wc = await r.findByRole('region', { name: 'What changed' })
    const texts = within(wc).getAllByRole('button').map((b) => b.textContent)
    expect(texts[0]).toContain('4,100 vs 2,200 the day before')
    expect(texts[1]).toMatch(/\+32 visitors.*vs prev\. 30 days/)
    expect(texts[2]).toMatch(/40% → 45%, vs the day before/)
    expect(describeItem(m.changes.items[0]).name).toContain('4,100 vs 2,200')
  })

  it('writes the day item with its basis', () => {
    const { name } = describeItem(m.changes.items[0])
    expect(name).toContain('+19 visitors (+86%)')
    expect(name).toContain('41 vs 22 the day before')
  })
})

describe('heatmap wrapper', () => {
  it('adds weekday and hour filters and names no busiest hour when none stands out', async () => {
    const r = render(<OverviewScreen />)
    const grid = await r.findByRole('grid', { name: 'Visitors by weekday and hour' })
    const region = grid.closest('section')!
    expect(region.textContent).not.toMatch(/busiest/i)
    expect(region.textContent).toContain('No single hour stands out')
    expect(region.querySelectorAll('.peak')).toHaveLength(0)
    const cell = grid.querySelector<HTMLElement>('[tabindex="0"]')!
    cell.focus()
    fireEvent.keyDown(cell, { key: 'Enter' })
    expect(new URLSearchParams(location.search).getAll('f')).toEqual(['dow:0', 'hour:3'])
  })

  it('shows the average of a week, not the four-week total it gets (#469)', async () => {
    m.heatmap = { ...m.heatmap, cells: m.heatmap.cells.map((row, d) => row.map((v, h) => (d === 0 && h === 20 ? 46 : v))), max: 46, peak: { dow: 0, hour: 20, value: 46 }, clear: true, busiest: null }
    const r = render(<OverviewScreen />)
    const grid = await r.findByRole('grid')
    expect(within(grid).getByRole('gridcell', { name: 'Monday 20:00, 11.5 visitors on average, the busiest hour' }).title).toMatch(/11\.5 avg visitors/)
    expect(within(grid).getByRole('gridcell', { name: 'Tuesday 02:00, 0.5 visitors on average' })).toBeTruthy()
    expect(r.container.querySelector('.hm-legend')!.textContent).toMatch(/^011\.5/)
  })

  it('names the days it covers (#509)', async () => {
    m.heatmap = { ...m.heatmap, from: T0 - 21 * DAY, to: T0 + 7 * DAY - 1 }
    const r = render(<OverviewScreen />)
    const region = (await r.findByRole('grid')).closest('section')!
    expect(region.querySelector('.heat-sub')!.textContent).toBe('Oct 24 – Nov 20 · UTC time')
    expect(region.textContent).not.toMatch(/last 4/i)
  })

  it('shows the count so far when data is sparse', async () => {
    m.heatmap = { ...m.heatmap, status: 'sparse', total: 9 }
    const r = render(<OverviewScreen />)
    expect(await r.findByText('Not enough data yet')).toBeTruthy()
    expect(r.container.querySelector('.dotnum')!.textContent).toBe('9/150')
  })
})

describe('Overview', () => {
  it('renders all six panels, the heatmap and recent journeys', async () => {
    const r = render(<OverviewScreen />)
    for (const n of ['Pages', 'Sources', 'Location', 'Events', 'Devices', 'Goals']) expect(await r.findByRole('region', { name: n })).toBeTruthy()
    expect(await r.findByRole('grid', { name: 'Visitors by weekday and hour' })).toBeTruthy()
    expect(await r.findByTestId('journey-label')).toBeTruthy()
  })

  it('the full report starts afresh on every tab, and never shows the rows of the last one (#195)', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&rep=pages:pages')
    const r = render(<FullReportSheet />)
    const search = (await r.findByRole('searchbox')) as HTMLInputElement
    fireEvent.change(search, { target: { value: '/p3' } })
    let answer = () => {}
    api.breakdown = vi.fn(() => new Promise((ok) => (answer = () => ok({ rows: [{ key: 'docs.trail.dev', visitors: 5, pageviews: 9, total: 0 }], total: 1 }))))
    fireEvent.click(r.getByRole('tab', { name: 'Hosts' }))
    await waitFor(() => expect((r.getByRole('searchbox') as HTMLInputElement).value).toBe(''))
    expect(r.queryByText('/p3')).toBeNull()
    await act(async () => answer())
    expect(await r.findByText('docs.trail.dev')).toBeTruthy()
    expect(r.getByRole('columnheader', { name: /Visitors/ }).getAttribute('aria-sort')).toBe('descending')
  })

  it('the goal rate says whose share it is: not of the visitors in the row (#496)', () => {
    const text = columnCatalog({ goalName: 'Signup' }).conv.definition
    expect(text).toContain('whose first visit ever came from this source')
    expect(text).not.toContain('the visitors in this row')
  })

  it('a panel does not show the rows of its last tab under the next tab’s name (#188)', async () => {
    const r = render(<OverviewScreen />)
    const pages = await r.findByRole('region', { name: 'Pages' })
    await within(pages).findByRole('button', { name: '/p1' })
    api.breakdown = vi.fn(() => new Promise(() => {}))
    fireEvent.click(within(pages).getByRole('tab', { name: 'Hosts' }))
    expect(within(pages).queryByRole('button', { name: '/p1' })).toBeNull()
  })

  it('recent journeys on a share link name the goal (#480)', async () => {
    history.replaceState(null, '', '/share/shr_x/?site=demo&range=7d')
    api.shareMeta = vi.fn(async () => ({ site: site('demo', true), state: 'range=7d', hideRevenue: false, expires: null }))
    const r = render(<OverviewScreen />)
    const jr = await r.findByRole('region', { name: /Recent journeys/ })
    await waitFor(() => expect(jr.textContent).toContain('reached Signup'))
  })

  it('a row opens its report (dr=) and its Filter button adds f=', async () => {
    const r = render(<OverviewScreen />)
    const src = await r.findByRole('region', { name: 'Sources' })
    fireEvent.click(await within(src).findByRole('button', { name: 'source1' }))
    expect(new URLSearchParams(location.search).get('dr')).toBe('source|source1')
    fireEvent.click(within(src).getByRole('button', { name: 'Filter by source2' }))
    expect(new URLSearchParams(location.search).getAll('f')).toEqual(['source:source2'])
  })

  it('keeps the KPI strip when nothing matches the filters', async () => {
    m.stats = { ...m.stats, visitors: 0, pageviews: 0, sessions: 0 }
    history.replaceState(null, '', '/?site=demo&range=7d&f=country:GB')
    const r = render(<OverviewScreen />)
    expect(await r.findByText('No visits match these filters')).toBeTruthy()
    expect(metrics()).not.toBeNull()
    expect(metrics().textContent).not.toMatch(/NaN|Infinity|-100%/)
  })

  it('site=all renders one card per site', async () => {
    m.summary = [
      { id: 'demo', domain: 'demo.trail.dev', visitors: 525, prevVisitors: 400, online: 3, spark: [1, 2, 3] },
      { id: 'docs', domain: 'docs.trail.dev', visitors: 100, prevVisitors: null, online: 0, spark: [0, 1, null] },
    ]
    history.replaceState(null, '', '/?site=all')
    const r = render(<OverviewScreen />)
    await r.findByRole('button', { name: /demo\.trail\.dev.*525/ })
    expect(r.container.querySelectorAll('.scard')).toHaveLength(2)
    // docs has no earlier period: 525 against 400, not 625.
    expect(r.container.querySelector('.band-d')!.textContent).toContain('31%')
  })

  it('site=all says that its picture and lines are the last 7 days, whatever the range (#476)', async () => {
    m.summary = [{ id: 'demo', domain: 'demo.trail.dev', visitors: 525, prevVisitors: 400, online: 3, spark: [1, 2, 3, 4, 5, 6, 7] }]
    history.replaceState(null, '', '/?site=all&range=30d')
    const r = render(<OverviewScreen />)
    await r.findByRole('img', { name: /last 7 days/ })
    expect(r.container.querySelector('.terrain-band .cap')!.textContent).toBe('Visitors per day across all websites, over the last 7 days.')
    expect(r.getByText(/^Lines show the last 7 days\./)).toBeTruthy()
  })
})

describe('the reports follow the totals', () => {
  const REPORTS = ['breakdown', 'series', 'sessions', 'changes']
  const count = (name: string) => vi.mocked(api[name] as ReturnType<typeof vi.fn>).mock.calls.length
  const reports = () => REPORTS.map(count)
  const sum = (n: number[]) => n.reduce((a, b) => a + b, 0)
  const pass = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
  const look = () => act(async () => void document.dispatchEvent(new Event('visibilitychange')))
  const visit = () => (m.stats = { ...m.stats, visitors: m.stats.visitors + 1, pageviews: m.stats.pageviews + 1 })
  /** Every report takes `ms` on the server; the time it is busy with them adds up in `busy`. */
  function slow(ms: number) {
    const t = { busy: 0, now: 0, most: 0 }
    for (const n of REPORTS) {
      const f = api[n] as (...a: unknown[]) => Promise<unknown>
      api[n] = vi.fn(async (...a: unknown[]) => {
        t.most = Math.max(t.most, ++t.now)
        await new Promise((r) => setTimeout(r, ms))
        t.now--
        t.busy += ms
        return f(...a)
      })
    }
    return t
  }
  beforeEach(() => void vi.useFakeTimers())
  afterEach(() => {
    cleanup()
    vi.useRealTimers()
    m.breakdownRows = 12
  })

  it('an idle site costs one request a minute (#170)', async () => {
    render(<OverviewScreen />)
    await pass(1_000)
    const [r, s] = [reports(), count('stats')]
    await pass(30 * 60_000)
    expect(reports()).toEqual(r)
    expect(count('stats') - s).toBe(30)
  })

  it('a busy site refreshes every report, at most every 5 minutes (#170)', async () => {
    const r = render(<OverviewScreen />)
    await pass(1_000)
    const first = reports()
    expect(sum(first)).toBeGreaterThan(10)
    m.breakdownRows = 13
    for (let i = 0; i < 60; i++) {
      visit()
      await pass(60_000)
    }
    const more = reports().map((n, i) => (n - first[i]) / first[i])
    expect(Math.min(...more)).toBeGreaterThanOrEqual(9)
    expect(Math.max(...more)).toBeLessThanOrEqual(12)
    expect(r.container.textContent).toContain('Show all 13')
  })

  it('a purchase in another currency moves the totals too', async () => {
    render(<OverviewScreen />)
    await pass(1_000)
    const first = reports()
    m.stats = { ...m.stats, otherCurrencyPurchases: (m.stats.otherCurrencyPurchases ?? 0) + 1 }
    await pass(7 * 60_000)
    expect(reports()).toEqual(first.map((n) => n * 2))
  })

  it('slow reports are refreshed less often and one at a time, so an open tab takes a few percent of the server', async () => {
    const t = slow(2_000)
    render(<OverviewScreen />)
    await pass(60_000)
    const n = sum(reports())
    t.busy = t.most = 0
    for (let i = 0; i < 180; i++) {
      visit()
      await pass(60_000)
    }
    expect(sum(reports())).toBeGreaterThanOrEqual(n * 2)
    expect(t.busy / (180 * 60_000)).toBeLessThan(0.05)
    expect(t.most).toBe(1)
  })

  it('coming back to the tab refreshes at once, but not again on each look', async () => {
    render(<OverviewScreen />)
    await pass(1_000)
    const first = reports()
    visit()
    await pass(65_000)
    expect(reports()).toEqual(first)
    await look()
    await pass(1_000)
    expect(reports()).toEqual(first.map((n) => n * 2))
    for (let i = 0; i < 5; i++) {
      visit()
      await look()
      await pass(1_000)
    }
    expect(reports()).toEqual(first.map((n) => n * 2))
  })

  it('a new hour or day refreshes at once: the lists of yesterday do not stay under the totals of today', async () => {
    render(<OverviewScreen />)
    await pass(1_000)
    const first = reports()
    m.stats = { ...m.stats, window: { ...win, from: win.from + DAY } }
    await pass(61_000)
    expect(reports()).toEqual(first.map((n) => n * 2))
  })
})

describe('a report that cannot be drawn', () => {
  it('is drawn again as soon as the range or a filter changes', async () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    const heat = m.heatmap
    const broken = (q: URLSearchParams) => q.get('range') === '30d'
    const row = { visitors: 5, pageviews: 5, total: 5 }
    api.heatmap = vi.fn(async (q: URLSearchParams) => (broken(q) ? { status: 'ok' } : heat))
    api.breakdown = vi.fn(async (q: URLSearchParams) => ({ rows: broken(q) ? {} : [{ key: 'fine', ...row }], total: 1 }))
    history.replaceState(null, '', '/?site=demo&range=30d')
    const r = render(<OverviewScreen />)
    await waitFor(() => expect(r.getAllByText('Something went wrong here.')).toHaveLength(7))
    act(() => navigate({ range: '7d' }))
    await waitFor(() => expect(r.queryAllByText('Something went wrong here.')).toHaveLength(0))
    expect(await r.findAllByText('fine')).not.toHaveLength(0)
    quiet.mockRestore()
  })
})

describe('a report that failed says so (#167, #168)', () => {
  const fail = (...names: string[]) => names.forEach((n) => (api[n] = vi.fn(async () => Promise.reject(new Error('500')))))

  it('Recent journeys, the chart and What changed show an error, never an empty or loading state', async () => {
    fail('sessions', 'series', 'changes')
    const r = render(<OverviewScreen />)
    const journeys = within(await r.findByRole('region', { name: /Recent journeys/ }))
    await journeys.findByRole('alert')
    expect(journeys.queryByText(/No visits/)).toBeNull()
    const chart = document.querySelector<HTMLElement>('.chart-card')!
    expect(chart.querySelector('[role=alert]')).not.toBeNull()
    expect(chart.querySelector('[aria-busy]')).toBeNull()
    const changed = within(r.getByRole('region', { name: 'What changed' }))
    changed.getByRole('alert')
    api.changes = vi.fn(async () => m.changes)
    fireEvent.click(changed.getByRole('button', { name: 'Try again' }))
    await r.findAllByText(/19 visitors/)
  })

  it('every part of the row report shows an error, never "Nobody" or an endless skeleton', async () => {
    fail('series', 'visitors', 'breakdown')
    history.replaceState(null, '', '/?site=demo&range=7d&dr=source|Google')
    const r = render(<RowReportSheet />)
    const sheet = within(await r.findByRole('dialog', { name: /Google/ }))
    await waitFor(() => expect(sheet.getAllByRole('alert')).toHaveLength(4)) // trend, two breakdowns, visitors
    expect(sheet.queryByText(/Nobody/)).toBeNull()
    expect(document.querySelectorAll('.sheet .sk')).toHaveLength(0)
  })
})

describe('report sheets', () => {
  it('a goal rate stays readable while the totals cannot be read, and nobody is told there is no goal', async () => {
    api.stats = vi.fn(async () => Promise.reject(new Error('500')))
    history.replaceState(null, '', '/?site=demo&range=7d&rep=sources:sources')
    const r = render(<FullReportSheet />)
    await r.findByText('source0')
    expect(document.body.textContent).toContain('source01205%') // 120 visitors, 5%
    expect(document.body.textContent).not.toContain('no goal on this site yet')
  })

  it('the rep= sheet lists every row (at least 10)', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&rep=sources:sources')
    const r = render(<FullReportSheet />)
    const dialog = await r.findByRole('dialog', { name: 'Sources' })
    await waitFor(() => expect(within(dialog).getAllByRole('row').length).toBeGreaterThanOrEqual(11))
    expect(dialog.textContent).toContain('/api/v1/breakdown?')
  })

  it('full report under share has no export link and no API section', async () => {
    history.replaceState(null, '', '/share/shr_abc/?site=demo&range=7d&rep=sources:sources')
    const r = render(<FullReportSheet />)
    const dialog = await r.findByRole('dialog', { name: 'Sources' })
    await waitFor(() => expect(within(dialog).getAllByRole('row').length).toBeGreaterThanOrEqual(11))
    expect(within(dialog).queryByText(/Export CSV/)).toBeNull()
    expect(dialog.textContent).not.toContain('Same query over the API')
    expect(dialog.textContent).not.toContain('/api/v1/breakdown?')
  })

  it('the dr= sheet shows the row numbers and filters the dashboard', async () => {
    history.replaceState(null, '', '/?site=demo&range=7d&dr=source|Google')
    const r = render(<RowReportSheet />)
    const dialog = await r.findByRole('dialog', { name: 'Source: Google' })
    await within(dialog).findByText('525')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Filter dashboard' }))
    const q = new URLSearchParams(location.search)
    expect(q.getAll('f')).toEqual(['source:Google'])
    expect(q.get('dr')).toBeNull()
  })
})
