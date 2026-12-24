import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { Window } from '../api/types'
import { basis, stats, win } from './testkit'

vi.mock('../api/client', async (orig) => {
  const real = await orig<typeof import('../api/client')>()
  const { apiMock } = await import('./testkit')
  return { ...real, api: { ...apiMock(), aiVisibility: vi.fn() } }
})

import { api } from '../api/client'
import { invalidate } from '../api/useQuery'
import { dayIso } from '../lib/format'
import { CompareMenu } from './CompareMenu'
import { Freshness } from './Freshness'
import { RangePicker } from './RangePicker'
import { current, navigate, startRouter } from './router'

const H = 3_600_000
const DAY = 24 * H
const flush = () => act(() => new Promise((r) => setTimeout(r, 20)))
function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const answer = (w: Partial<Window>) => vi.mocked(api.stats).mockImplementation(async () => ({ ...stats(), window: { ...win, ...w } }))
async function openMenu(name: RegExp) {
  const b = screen.getByRole('button', { name })
  b.focus()
  fireEvent.keyDown(b, { key: 'Enter' })
  await flush()
}
async function openCustom() {
  await openMenu(/compare/i)
  fireEvent.click(await screen.findByRole('menuitemradio', { name: /Custom period/ }))
  await flush()
  return screen.findByRole('dialog', { name: 'Custom comparison period' })
}

beforeEach(() => {
  invalidate()
  answer({})
})
afterEach(cleanup)

describe('CompareMenu', () => {
  it('the form opens on the comparison in the URL, not on the first one (#187)', async () => {
    visit('/?site=demo&range=7d&cmp=c:2026-12-03')
    render(<CompareMenu />)
    await flush()
    act(() => navigate({ cmp: 'c:2026-11-13' }))
    expect((await openCustom()).querySelector('input')!.value).toBe('2026-11-13')
  })

  it('takes the number of days from the server: its zone and the start of the data (#486)', async () => {
    // 76 days of data under a 90-day range.
    const from = Date.UTC(2026, 8, 30, 18, 30) // Oct 1 in Kolkata
    answer({ key: '90d', tz: 'Asia/Kolkata', from, to: from + 75 * DAY + H })
    visit('/?site=demo&range=90d')
    render(<CompareMenu />)
    await flush()
    expect((await openCustom()).textContent).toContain('Compare with the 76 days starting')
  })

  it('offers no custom period when the range already holds all the data (#486)', async () => {
    answer({ key: '90d', clamped: true, elapsed: true, basis: { ...basis, none: true } })
    visit('/?site=demo&range=90d')
    render(<CompareMenu />)
    await flush()
    await openMenu(/compare/i)
    expect((await screen.findByRole('menuitemradio', { name: /Custom period/ })).getAttribute('aria-disabled')).toBe('true')
    expect(screen.getByText(/holds all the data of the site/)).toBeTruthy()
  })

  it('gives the focus back to its button, on Esc and on submit (#215)', async () => {
    visit('/?site=demo&range=7d&cmp=c:2026-11-13')
    render(<CompareMenu />)
    await flush()
    const button = screen.getByRole('button', { name: /compare/i })
    await openCustom()
    fireEvent.keyDown(document.activeElement ?? window, { key: 'Escape' })
    await flush()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.activeElement).toBe(button)
    fireEvent.submit((await openCustom()).querySelector('form')!)
    await flush()
    expect(document.activeElement).toBe(button)
  })

  // The server cannot use a later start: the comparison would end after today (#271).
  it('a custom comparison cannot start so late that it ends after today', async () => {
    const latest = (days: number) => dayIso(Date.now() - (days - 1) * DAY, 'Asia/Kolkata')
    visit('/?site=demo&range=7d')
    render(<CompareMenu />)
    await flush()
    expect((await openCustom()).querySelector<HTMLInputElement>('input[type=date]')!.max).toBe(latest(7))
    cleanup()
    // counted with the days the server has: 76 of a 90-day range
    invalidate()
    const from = Date.UTC(2026, 8, 30, 18, 30)
    answer({ key: '90d', tz: 'Asia/Kolkata', from, to: from + 75 * DAY + H })
    visit('/?site=demo&range=90d')
    render(<CompareMenu />)
    await flush()
    expect((await openCustom()).querySelector<HTMLInputElement>('input[type=date]')!.max).toBe(latest(76))
  })
})

describe('RangePicker', () => {
  it('gives the focus back to its button after the custom range (#215)', async () => {
    visit('/?site=demo&range=7d')
    render(<RangePicker />)
    await flush()
    await openMenu(/date range/i)
    fireEvent.click(await screen.findByRole('menuitem', { name: /Custom range/ }))
    await flush()
    fireEvent.submit((await screen.findByRole('dialog', { name: 'Custom range' })).querySelector('form')!)
    await flush()
    expect(current().range).toMatch(/^c:/)
    expect(document.activeElement).toBe(screen.getByRole('button', { name: /date range/i }))
  })
  it.each([
    ['c:2020-01-01~2026-12-23', 'Jan 1, 2020 – Dec 23, 2026', 'Jan 1 ’20 – Dec 23 ’26'],
    ['c:2019-11-01~2019-11-30', 'Nov 1 – Nov 30, 2019', 'Nov 1–30 ’19'],
    ['d:2019-11-05', 'Nov 5, 2019', 'Nov 5 ’19'],
  ])('names the year of %s (#201)', async (range, text, short) => {
    answer({ key: range as Window['key'], label: 'Jan 1 – Dec 23' })
    visit(`/?site=demo&range=${range}`)
    render(<RangePicker />)
    await flush()
    expect(screen.getByRole('button', { name: /date range/i }).querySelector('.rl')!.textContent).toBe(text)
    expect(screen.getByRole('button', { name: /date range/i }).querySelector('.rs')!.textContent).toBe(short)
  })
})

describe('on AI visibility (#499)', () => {
  const week = { ...basis, text: 'vs Dec 10 – Dec 16 (the previous 7 days)', short: 'vs previous 7 days' }
  const day = { ...basis, text: 'vs Wed, Dec 23 up to 10:00 (same hours yesterday)', short: 'same hours yesterday' }
  beforeEach(() => {
    answer({ key: 'today', basis: day })
    vi.mocked(api.aiVisibility).mockResolvedValue({ window: { ...win, key: '7d', basis: week } } as never)
  })
  const text = async (url: string) => {
    visit(url)
    render(
      <>
        <Freshness />
        <CompareMenu />
      </>,
    )
    await flush()
    await flush()
    return `${screen.getByTestId('freshness').textContent} | ${screen.getByRole('button', { name: /compare/i }).textContent}`
  }
  it.each(['funnel', 'crawlers'])('the %s tab names the seven days that its numbers compare', async (tab) => {
    const t = await text(`/ai/${tab}?site=demo&range=today`)
    expect(t).toContain('Changes are vs Dec 10 – Dec 16')
    expect(t).toContain('vs previous 7 days')
    expect(t).not.toContain('vs vs')
    expect(t).not.toContain('yesterday')
  })
  it('the Agents tab is not widened', async () => {
    expect(await text('/ai/agents?site=demo&range=today')).toContain('same hours yesterday')
    expect(api.aiVisibility).not.toHaveBeenCalled()
  })
})
