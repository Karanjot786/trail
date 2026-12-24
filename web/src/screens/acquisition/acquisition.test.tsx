import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { Campaign, Row } from '../../api/types'
import { site, stats } from '../../shell/testkit'

const m = vi.hoisted(() => ({ revenue: false }))
const rows: Row[] = [
  { key: 'Google', visitors: 120, pageviews: 300, total: 300, sessions: 140, bounce: 0.4, convRate: 0.1, revenueMinor: 4200 },
  { key: 'GitHub', visitors: 60, pageviews: 90, total: 90, sessions: 70, bounce: 0.5, convRate: 0.05, revenueMinor: 0 },
]
const camp: Campaign = { source: 'newsletter', medium: 'email', campaign: 'launch', term: 'analytics', content: 'hero', visitors: 30, sessions: 33, bounce: 0.3, convRate: 0.2, revenueMinor: 1900 }

vi.mock('../../api/client', async (orig) => {
  const real = await orig<typeof import('../../api/client')>()
  return {
    ...real,
    api: {
      ...real.api,
      sites: vi.fn(async () => [site('demo', m.revenue)]),
      stats: vi.fn(async () => ({ ...stats(), conv: { goalId: 1, name: 'Signup' } })),
      breakdown: vi.fn(async () => ({ rows, total: rows.length })),
      aiReferrals: vi.fn(async () => ({ rows: [], total: 0 })),
      acquisition: vi.fn(async () => ({ referred: 150, ai: 12, tagged: 1 })),
      campaigns: vi.fn(async () => ({ rows: [camp], total: 1 })),
    },
  }
})

import Acquisition from './index'
import { startRouter } from '../../shell/router'
import { invalidate } from '../../api/useQuery'
import { api, HttpError } from '../../api/client'

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
beforeEach(() => {
  vi.clearAllMocks()
  invalidate()
  m.revenue = false
  vi.mocked(api.breakdown).mockImplementation(async () => ({ rows, total: rows.length }))
  vi.mocked(api.aiReferrals).mockImplementation(async () => ({ rows: [], total: 0 }))
  vi.mocked(api.acquisition).mockImplementation(async () => ({ referred: 150, ai: 12, tagged: 1 }))
  vi.mocked(api.campaigns).mockImplementation(async () => ({ rows: [camp], total: 1 }))
})
afterEach(cleanup)

describe('Acquisition', () => {
  it('hides the Revenue column on a site without purchases', async () => {
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    const table = await screen.findByRole('table')
    await within(table).findByText('Google')
    const heads = within(table).getAllByRole('columnheader').map((h) => h.textContent)
    expect(heads.some((h) => /Revenue/.test(h ?? ''))).toBe(false)
    expect(heads.some((h) => /Signup rate/.test(h ?? ''))).toBe(true)
  })

  it('shows "Revenue (first touch)" when the site has purchases, and the top row has a full bar', async () => {
    m.revenue = true
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    const table = await screen.findByRole('table')
    await within(table).findByText('Google')
    expect(within(table).getByRole('columnheader', { name: /Revenue \(first touch\)/ })).toBeTruthy()
    const bars = table.querySelectorAll<HTMLElement>('[data-bar]')
    expect(bars[0].style.transform).toBe('scaleX(1)')
    expect(bars[1].style.transform).toBe('scaleX(0.5)')
  })

  /** A tile of the strip by its label: [value, note]. */
  const tile = (k: string) => {
    const box = screen.getByText(k).parentElement!
    return [box.querySelector('.v')!.textContent, box.querySelector('.s')?.textContent ?? '']
  }

  it('the tiles count people once, although the rows overlap (#174)', async () => {
    vi.mocked(api.breakdown).mockResolvedValue({ rows: [...rows, { key: 'Direct', visitors: 160, pageviews: 1, total: 0 }], total: 3 })
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    await screen.findByText(/^12$/)
    const total = stats().visitors
    expect(tile('Referred visitors')[0]).toBe(`${Math.round((150 / total) * 100)}%`)
    expect(tile('From AI assistants')).toEqual(['12', `${Math.round((12 / total) * 100)}% of visitors · 0 assistants`])
    expect(tile('Tagged campaigns')).toEqual(['1', '1 visitor with UTM tags'])
  })

  it('a report that failed shows a dash in its tile, never a number (#167)', async () => {
    const down = async () => Promise.reject(new HttpError(500, 'boom'))
    for (const f of [api.breakdown, api.aiReferrals, api.campaigns, api.acquisition]) vi.mocked(f as () => Promise<never>).mockImplementation(down)
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    await screen.findByRole('alert')
    for (const k of ['Referred visitors', 'From AI assistants', 'Top source', 'Tagged campaigns']) expect(tile(k)[0], k).toBe('–')
    expect(screen.queryByText(/0 assistants|none yet|no visits in this range/)).toBeNull()
  })

  it('Referrer URL shows no goal rate or revenue, which are not credited to a URL (#475)', async () => {
    m.revenue = true
    vi.mocked(api.breakdown).mockImplementation(async (_q, dim) => {
      const some = dim === 'referrer' ? [{ key: 'google.com', visitors: 120, pageviews: 300, total: 0, sessions: 140, bounce: 0.4 }] : rows
      return { rows: some, total: some.length }
    })
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    fireEvent.click(await screen.findByRole('radio', { name: 'Referrer URL' }))
    const table = await screen.findByRole('table')
    await within(table).findByText('google.com')
    expect(table.textContent).not.toMatch(/\$0|too few|Revenue|rate/)
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toContain('Bounce')
  })

  it('a campaign row shows its five UTM tags as chips', async () => {
    visit('/acquisition/campaigns?site=demo')
    render(<Acquisition />)
    const table = await screen.findByRole('table')
    await within(table).findAllByText('launch')
    expect(table.querySelectorAll('[data-utm]').length).toBe(5)
    expect(within(table).getByRole('button', { name: 'Filter by UTM medium email' })).toBeTruthy()
  })

  it('a row without a campaign opens the report of its first tag (#494)', async () => {
    vi.mocked(api.campaigns).mockResolvedValue({ rows: [{ ...camp, campaign: '', source: 'x', medium: 'social', term: '', content: '' }], total: 1 })
    visit('/acquisition/campaigns?site=demo')
    render(<Acquisition />)
    fireEvent.click(await screen.findByText('(no campaign)'))
    expect(new URLSearchParams(location.search).get('dr')).toBe('utm_source|x')
  })

  it('failed totals are not presented as a site without goals', async () => {
    vi.mocked(api.stats).mockRejectedValue(new HttpError(500, 'internal error'))
    vi.mocked(api.breakdown).mockImplementation(async () => ({ rows: [rows[0], { ...rows[1], convRate: null }], total: 2 }))
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    const table = await screen.findByRole('table')
    const google = (await within(table).findByText('Google')).closest('tr')!
    expect(google.textContent).toContain('10%')
    expect(table.textContent).not.toContain('no goal on this site yet')
    expect(within(table).getByText('GitHub').closest('tr')!.textContent).toContain('the goal is not known yet')
    vi.mocked(api.stats).mockImplementation(async () => ({ ...stats(), conv: null }))
  })

  it('a site without a goal says so', async () => {
    vi.mocked(api.stats).mockImplementation(async () => ({ ...stats(), conv: null }))
    vi.mocked(api.breakdown).mockImplementation(async () => ({ rows: [{ ...rows[0], convRate: null }], total: 1 }))
    visit('/acquisition?site=demo')
    render(<Acquisition />)
    const table = await screen.findByRole('table')
    await within(table).findByText('Google')
    expect(await within(table).findByText(/no goal on this site yet/)).toBeTruthy()
    vi.mocked(api.stats).mockImplementation(async () => ({ ...stats(), conv: { goalId: 1, name: 'Signup' } }))
  })

  it('asks for one website under All websites', async () => {
    visit('/acquisition?site=all')
    render(<Acquisition />)
    expect(await screen.findByText('Pick a website')).toBeTruthy()
    await act(() => new Promise((r) => setTimeout(r, 30)))
    expect(api.breakdown).not.toHaveBeenCalled()
    expect(api.aiReferrals).not.toHaveBeenCalled()
    expect(api.campaigns).not.toHaveBeenCalled()
  })
})
