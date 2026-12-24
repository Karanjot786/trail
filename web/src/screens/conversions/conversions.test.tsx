import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { FunnelReport, GoalDetail, GoalRow } from '../../api/types'
import { site, stats, win } from '../../shell/testkit'

const m = vi.hoisted(() => ({ goalQ: [] as string[], createFunnel: 0, goalErr: null as null | Error, createGoalErr: null as null | Error }))

export const goalRow: GoalRow = { id: 1, name: 'Signup', kind: 'event', match: 'Signup', conversions: 60, visitors: 50, rate: 0.1, baseVisitors: 500, prev: { conversions: 40, visitors: 40, rate: 0.08, baseVisitors: 500 } }
const detail: GoalDetail & { privateConverters?: number } = {
  goal: { id: 1, name: 'Signup', kind: 'event', match: 'Signup' },
  cur: { conversions: 60, visitors: 50, rate: 0.1, baseVisitors: 500 },
  prev: { conversions: 40, visitors: 40, rate: 0.08, baseVisitors: 500 },
  series: [{ t: 0, v: 3 }, { t: 1, v: 5 }],
  prevSeries: [{ t: 0, v: 2 }, { t: 1, v: 4 }],
  sources: [
    { key: 'Google', converted: 30, share: 0.6, visitors: 200, rate: 0.15, lowBase: false, revenueMinor: 3800 },
    { key: 'Reddit', converted: 20, share: 0.4, visitors: 15, rate: 0.5, lowBase: true, revenueMinor: 0 },
  ],
  landings: [],
  byVisit: { first: 30, second: 10, later: 10 },
}
export const report: FunnelReport & { privateStarted?: number } = {
  funnel: { id: 7, name: 'Docs to signup', windowMs: 7 * 86_400_000, created: 0, steps: [
    { kind: 'page', match: '/docs/*', label: 'Any /docs page' },
    { kind: 'page', match: '/pricing', label: '/pricing' },
    { kind: 'event', match: 'Signup', label: 'Signup event' },
  ] },
  window: win,
  started: 364,
  steps: [
    { label: 'Any /docs page', reached: 364, leftAfter: 289, fromStart: 1, fromPrev: 1, medianMsFromPrev: null },
    { label: '/pricing', reached: 75, leftAfter: 55, fromStart: 75 / 364, fromPrev: 75 / 364, medianMsFromPrev: 151000 },
    { label: 'Signup event', reached: 20, leftAfter: 0, fromStart: 20 / 364, fromPrev: 20 / 75, medianMsFromPrev: 59000 },
  ],
  biggestDrop: { after: 1, people: 289 },
}

vi.mock('../../api/client', async (orig) => {
  const real = await orig<typeof import('../../api/client')>()
  const { HttpError } = real
  return {
    ...real,
    api: {
      ...real.api,
      sites: vi.fn(async () => [site('demo', true)]),
      stats: vi.fn(async () => stats()),
      goals: vi.fn(async () => [goalRow]),
      goalsReport: vi.fn(async (q: URLSearchParams) => {
        m.goalQ.push(q.toString())
        return [goalRow]
      }),
      goalDetail: vi.fn(async (_q: URLSearchParams, id: number) => {
        if (id !== 1) throw new HttpError(404, 'goal not found')
        return detail
      }),
      paths: vi.fn(async () => ({ goal: detail.goal, converters: 50, rows: [{ steps: ['Google', '/docs', '/pricing'], people: 12, share: 0.24 }] })),
      createGoal: vi.fn(async () => {
        if (m.createGoalErr) throw m.createGoalErr
        return detail.goal
      }),
      events: vi.fn(async () => ({ rows: [], total: 0 })),
      funnels: vi.fn(async () => [report.funnel]),
      funnelReport: vi.fn(async (_q: URLSearchParams, id: number) => {
        if (id !== 7) throw new HttpError(404, 'funnel not found')
        return report
      }),
      createFunnel: vi.fn(async () => {
        m.createFunnel++
        return report.funnel
      }),
    },
  }
})

import Conversions from './index'
import { api, HttpError } from '../../api/client'
import { httpTransport } from '../../api/transport'
import { startRouter } from '../../shell/router'
import { invalidate } from '../../api/useQuery'
import { GOAL_MSG } from '../../lib/goals'

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 20)))
beforeEach(() => {
  invalidate()
  m.goalQ = []
  m.createFunnel = 0
  m.createGoalErr = null
})
afterEach(() => {
  cleanup()
  delete detail.privateConverters
  delete report.privateStarted
})

describe('deleting and editing', () => {
  const deleteGoal = async () => {
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: 'Delete Signup' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Delete goal' }))
  }
  it('a goal that somebody else deleted first is gone: back to the list, no error (#200)', async () => {
    const send = vi.spyOn(httpTransport, 'send').mockResolvedValue({ status: 404, body: 'goal not found', headers: {} })
    await deleteGoal()
    await flush()
    expect(location.pathname).toBe('/conversions/goals')
    expect(send).toHaveBeenCalledWith('DELETE', '/goals/1?site=demo', undefined)
    // Any other failure is still one.
    send.mockResolvedValue({ status: 500, body: 'internal error', headers: {} })
    cleanup()
    await deleteGoal()
    await flush()
    expect(location.pathname).toBe('/conversions/goals/1')
    send.mockRestore()
  })
  it('two clicks on Delete send one request (#200)', async () => {
    const send = vi.spyOn(httpTransport, 'send').mockReturnValue(new Promise(() => {}))
    await deleteGoal()
    fireEvent.click(screen.getByRole('button', { name: 'Delete goal' }))
    expect(send).toHaveBeenCalledTimes(1)
    send.mockRestore()
  })
  it('a funnel step that matches something else loses the old label; the others keep theirs (#173)', async () => {
    const update = vi.spyOn(api, 'updateFunnel').mockResolvedValue(report.funnel)
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Docs to signup' }))
    fireEvent.change(await screen.findByLabelText('Step 1 path'), { target: { value: '/changelog' } })
    fireEvent.change(screen.getByLabelText('Step 2 path'), { target: { value: '/plans' } })
    fireEvent.change(screen.getByLabelText('Step 2 path'), { target: { value: '/pricing' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save funnel' }))
    await flush()
    expect(update.mock.calls[0][2].steps).toEqual([
      { kind: 'page', match: '/changelog', label: '/changelog' },
      { kind: 'page', match: '/pricing', label: '/pricing' },
      { kind: 'event', match: 'Signup', label: 'Signup event' },
    ])
    update.mockRestore()
  })
})

describe('new data for a goal or funnel that is being edited', () => {
  // As the sign-in does after a session ended: everything is read again and comes back as new objects.
  const readAgain = async () => {
    vi.mocked(api.goalDetail).mockResolvedValueOnce(structuredClone(detail))
    vi.mocked(api.funnels).mockResolvedValueOnce([structuredClone(report.funnel)])
    act(() => invalidate())
    await flush()
  }
  it('keeps what was typed (#193)', async () => {
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Signup' }))
    const goal = (await screen.findByLabelText('Name')) as HTMLInputElement
    fireEvent.change(goal, { target: { value: 'Renamed goal' } })
    await readAgain()
    expect(goal.value).toBe('Renamed goal')
    cleanup()
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit Docs to signup' }))
    const step = (await screen.findByLabelText('Step 1 path')) as HTMLInputElement
    fireEvent.change(step, { target: { value: '/changed' } })
    await readAgain()
    expect(step.value).toBe('/changed')
  })
})

describe('Goals', () => {
  it('a goal filter is dropped from goal reports, so the rate is never 100% of converters', async () => {
    visit('/conversions/goals?site=demo&f=goal:Signup&f=country:IN')
    render(<Conversions />)
    await screen.findByText('10%')
    expect(m.goalQ.length).toBeGreaterThan(0)
    for (const q of m.goalQ) {
      expect(q).not.toMatch(/goal%3A/)
      expect(q).toMatch(/country%3AIN/)
    }
    expect(screen.queryByText('100%')).toBeNull()
  })

  it('a goal nobody reached still says of how many visitors, and its first change shows (#471)', async () => {
    const none = { conversions: 0, visitors: 0, rate: 0 }
    vi.mocked(api.goalsReport).mockResolvedValueOnce([
      { ...goalRow, name: 'Never', ...none, baseVisitors: 50, prev: { ...none, baseVisitors: 60 } },
      { ...goalRow, id: 2, name: 'New', conversions: 5, visitors: 5, rate: 0.1, baseVisitors: 50, prev: { ...none, baseVisitors: 60 } },
    ])
    visit('/conversions/goals?site=demo')
    render(<Conversions />)
    const never = within(await screen.findByRole('link', { name: /Never/ }))
    expect(never.getByText('Of visitors').nextElementSibling!.textContent).toBe('50')
    expect(await never.findByText('no change')).toBeTruthy()
    const fresh = within(screen.getByRole('link', { name: /New/ }))
    expect(fresh.getByText('+10 pt')).toBeTruthy()
    expect(screen.queryByText('too little data')).toBeNull()
    cleanup()
    vi.mocked(api.goalDetail).mockResolvedValueOnce({ ...detail, cur: { ...none, baseVisitors: 50 } })
    invalidate()
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    expect(await screen.findByText('of 50 visitors')).toBeTruthy()
  })

  it('goal detail Sources: first touch, converted adds up to the goal’s people, low-base rates get a *', async () => {
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('tab', { name: 'Sources' }))
    const table = await screen.findByRole('table')
    await within(table).findByText('Google')
    const heads = within(table).getAllByRole('columnheader').map((h) => h.textContent ?? '')
    expect(heads).toEqual(expect.arrayContaining(['First-touch source', 'Converted', 'Conversion rate', 'Revenue (first touch)']))
    expect(screen.getByText(/50 of 50 converters are listed/)).toBeTruthy()
    expect(within(table).getByText(/fewer than 20 visitors/)).toBeTruthy()
    expect(table.querySelector<HTMLElement>('[data-bar]')!.style.transform).toBe('scaleX(1)')
  })

  it('goal detail says how many converters were counted without a cookie, next to "first visit ever"', async () => {
    detail.privateConverters = 12
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('tab', { name: 'Sources' }))
    await screen.findByRole('table')
    const lede = document.querySelector('.lede')!
    expect(lede.textContent).toMatch(/their first visit ever/)
    expect(lede.textContent).toMatch(/12 of the 50 were counted without a cookie: Trail knows them for one day, so for them it is the first visit of that day\./)
  })

  it('goal detail says nothing about cookies when every converter is known across days', async () => {
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('tab', { name: 'Sources' }))
    await screen.findByRole('table')
    expect(document.querySelector('.lede')!.textContent).not.toMatch(/cookie/)
  })

  it('paths that failed to load show an error with a retry, not "Loading paths…" for good (#168)', async () => {
    vi.mocked(api.paths).mockRejectedValueOnce(new HttpError(500, 'boom'))
    visit('/conversions/goals/1?site=demo')
    render(<Conversions />)
    const paths = within(await screen.findByRole('region', { name: 'Paths that lead here' }))
    await paths.findByRole('alert')
    fireEvent.click(paths.getByRole('button', { name: 'Try again' }))
    expect(await paths.findByText('/pricing')).toBeTruthy()
  })

  it('an unknown goal id shows a calm stale state with a way back', async () => {
    visit('/conversions/goals/999?site=demo')
    render(<Conversions />)
    expect(await screen.findByText('This goal no longer exists')).toBeTruthy()
    expect(screen.getByRole('link', { name: /Back to all goals/ })).toBeTruthy()
  })

  it('the goal dialog says what the server would say, in the same words', async () => {
    visit('/conversions/goals?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: /Add a goal/ }))
    const dlg = await screen.findByRole('dialog')
    fireEvent.click(within(dlg).getByRole('button', { name: 'Add goal' }))
    expect(within(dlg).getByText(GOAL_MSG.name)).toBeTruthy()
    fireEvent.change(within(dlg).getByLabelText('Name'), { target: { value: 'Signup' } })
    fireEvent.change(within(dlg).getByLabelText('Path'), { target: { value: '/signup' } })
    m.createGoalErr = new HttpError(400, 'bad goal: a goal named "Signup" already exists')
    fireEvent.click(within(dlg).getByRole('button', { name: 'Add goal' }))
    expect(await within(dlg).findByText('A goal named "Signup" already exists.')).toBeTruthy()
  })
})

describe('Funnels', () => {
  it('the biggest drop-off tile and the step use the same number and words', async () => {
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    const tile = await screen.findByTestId('biggest-drop')
    expect(tile.textContent).toContain('left after step 1')
    expect(tile.textContent).toContain('289 people reached Any /docs page, never /pricing')
    const step = document.querySelector('[data-left-step="1"]')!
    expect(step.textContent).toContain('289 left after step 1')
    expect(step.textContent).toContain('reached Any /docs page, never /pricing')
    expect(within(step as HTMLElement).getByRole('button', { name: /See all 289/ })).toBeTruthy()
  })

  it('a funnel over several days says how many starters can be followed for one day only', async () => {
    report.privateStarted = 300
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    await screen.findByTestId('biggest-drop')
    expect(screen.getByText(/300 of the 364 who started were counted without a cookie/).textContent).toMatch(/a later step they took on another day is not counted/)
  })

  it('a funnel without such starters says nothing about cookies', async () => {
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    await screen.findByTestId('biggest-drop')
    expect(screen.queryByText(/counted without a cookie/)).toBeNull()
  })

  it('step bars follow the one bar rule: reached / max reached', async () => {
    visit('/conversions/funnels/7?site=demo')
    render(<Conversions />)
    await screen.findByTestId('biggest-drop')
    const bars = [...document.querySelectorAll<HTMLElement>('[data-funnel-bar]')].map((b) => b.style.transform)
    expect(bars).toEqual(['scaleX(1)', `scaleX(${Number((75 / 364).toFixed(4))})`, `scaleX(${Number((20 / 364).toFixed(4))})`])
  })

  it('the funnel dialog blocks a one-step funnel', async () => {
    visit('/conversions/funnels?site=demo')
    render(<Conversions />)
    fireEvent.click(await screen.findByRole('button', { name: /New funnel/ }))
    const dlg = await screen.findByRole('dialog')
    fireEvent.change(within(dlg).getByLabelText('Name'), { target: { value: 'One' } })
    fireEvent.change(within(dlg).getByLabelText('Step 1 path'), { target: { value: '/docs' } })
    fireEvent.click(within(dlg).getByRole('button', { name: 'Remove step 2' }))
    fireEvent.click(within(dlg).getByRole('button', { name: 'Create funnel' }))
    expect(within(dlg).getByText('A funnel needs at least 2 steps.')).toBeTruthy()
    await flush()
    expect(m.createFunnel).toBe(0)
  })

  it('a drop-off link to a deleted funnel says so in the page, with a way back', async () => {
    visit('/conversions/funnels?site=demo&fd=999:1')
    render(<Conversions />)
    expect(await screen.findByText('The funnel in this link no longer exists')).toBeTruthy()
    expect(screen.getAllByRole('link', { name: /Back to all funnels/ }).length).toBeGreaterThan(0)
  })

  it('an unknown funnel id shows a calm stale state', async () => {
    visit('/conversions/funnels/999?site=demo')
    render(<Conversions />)
    expect(await screen.findByText('This funnel no longer exists')).toBeTruthy()
    expect(screen.getByRole('link', { name: /Back to all funnels/ })).toBeTruthy()
  })
})
