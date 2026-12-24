import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../api/client', async (orig) => {
  const real = await orig<typeof import('../../api/client')>()
  const { activityApi } = await import('./testdata')
  return { ...real, api: activityApi() }
})

import { api } from '../../api/client'
import { invalidate } from '../../api/useQuery'
import { current, navigate, startRouter } from '../../shell/router'
import ActivityScreen from './index'
import { activityApi, goals, person, state } from './testdata'
import { pathSteps } from './Sessions'
import { bannerText } from './Banner'
import { goalsChanged } from '../conversions/kit'

const A = api as unknown as Record<string, ReturnType<typeof vi.fn>>
function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 30)))

// The table is a chunk of its own (LazyTable). The first test that waits for a table also waited for that module to
// be read and compiled, inside its 2 s: on a machine busy with other suites that took longer, and "/people/visits
// lands on Sessions" failed with the table still loading. Read it before the clock of any test runs.
beforeAll(async () => void (await import('../../data/DataTable')))

beforeEach(() => {
  invalidate()
  state.goals = goals
  for (const f of Object.values(A)) f.mockClear?.()
  A.visitors.mockImplementation(activityApi().visitors)
})
afterEach(cleanup)

describe('Activity', () => {
  it('site=all sends no report request', async () => {
    for (const tab of ['visitors', 'sessions', 'events']) {
      visit(`/activity/${tab}?site=all`)
      const { unmount } = render(<ActivityScreen />)
      await flush()
      unmount()
    }
    for (const name of ['visitors', 'sessions', 'events']) expect(A[name]).not.toHaveBeenCalled()
  })

  it('has exactly the four tabs', async () => {
    visit('/activity?site=demo')
    render(<ActivityScreen />)
    const tabs = within(screen.getByRole('tablist', { name: 'Activity views' })).getAllByRole('tab')
    expect(tabs.map((t) => t.textContent)).toEqual(['Visitors', 'Sessions', 'Events', 'Paths'])
    fireEvent.click(tabs[2])
    expect(current().tab).toBe('events')
  })

  it('/people/visits lands on Sessions', async () => {
    visit('/people/visits?site=demo')
    expect(location.pathname).toBe('/activity/sessions')
    render(<ActivityScreen />)
    expect(screen.getByRole('tab', { name: 'Sessions' }).getAttribute('aria-selected')).toBe('true')
    expect(await screen.findByRole('table', {}, { timeout: 2000 })).toBeTruthy()
  })

  it('Visitors: server-paged count, and a row opens v=', async () => {
    visit('/activity/visitors?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('table', {}, { timeout: 2000 })
    await flush()
    expect(screen.getByTestId('dt-count').textContent).toBe('120 people · 50 loaded')
    expect(A.visitors.mock.calls[0][1]).toMatchObject({ limit: 50, sort: '-last' })
    const row = screen.getByRole('button', { description: 'Open the journey of Visitor 3' })
    fireEvent.click(row)
    expect(location.search).toContain('v=p3')
    fireEvent.click(screen.getByRole('button', { name: 'Load 50 more' }))
    await flush()
    expect(A.visitors.mock.calls.at(-1)![1]).toMatchObject({ limit: 100 })
  })

  it('the CSV has the order of the table (#504)', async () => {
    A.exportUrl.mockImplementation((p: string, q: URLSearchParams) => `/api${p}?${q}`)
    for (const [tab, head, first, then] of [['visitors', 'Pages', '-last', '-pages'], ['sessions', 'Duration', '-start', '-duration']]) {
      visit(`/activity/${tab}?site=demo&f=country:SG`)
      render(<ActivityScreen />)
      await screen.findByRole('table', {}, { timeout: 2000 })
      await flush()
      const sort = () => new URL(screen.getByRole('link', { name: 'Export CSV' }).getAttribute('href')!, 'http://x').searchParams.get('sort')
      expect(sort()).toBe(first)
      fireEvent.click(screen.getByRole('button', { name: head }))
      await flush()
      expect(sort()).toBe(then)
      cleanup()
    }
  })

  it('a new goal shows in Paths at once (#182)', async () => {
    visit('/activity/paths?site=demo')
    const { unmount } = render(<ActivityScreen />)
    await screen.findByRole('radio', { name: 'Signup' })
    unmount()
    state.goals = [...goals, { id: 9, name: 'Newsletter', kind: 'event', match: 'Newsletter' }]
    act(() => goalsChanged())
    render(<ActivityScreen />)
    expect(await screen.findByRole('radio', { name: 'Newsletter' })).toBeTruthy()
  })

  it('Events on a share link knows the goals, as the owner’s does (#480)', async () => {
    visit('/share/shr_x/activity/events?site=demo')
    render(<ActivityScreen />)
    await flush()
    expect(screen.getByText('Goals among them').parentElement!.textContent).toContain('1')
  })

  it('never says that more than all visitors sent an event (#484)', async () => {
    const st = await activityApi().stats()
    A.stats.mockResolvedValueOnce({ ...st, visitors: 8, eventPeople: 12 })
    visit('/activity/events?site=demo')
    render(<ActivityScreen />)
    await flush()
    const box = screen.getByTestId('event-people').parentElement!
    expect(box.textContent).toContain('some without a page view; 8 visitors had one')
    expect(box.textContent).not.toContain('%')
  })

  /** 2,130 people behind a server that returns at most 1,000 rows per request and searches the whole list. */
  function bigList() {
    const all = Array.from({ length: 2130 }, (_, i) => person(i))
    return async (_q: URLSearchParams, o: { limit?: number; offset?: number; search?: string } = {}) => {
      const hit = o.search ? all.filter((p) => p.label.toLowerCase().includes(o.search!.toLowerCase())) : all
      const at = o.offset ?? 0
      return { rows: hit.slice(at, at + Math.min(o.limit ?? 100, 1000)), total: hit.length }
    }
  }
  async function openBig(url: string) {
    A.visitors.mockImplementation(bigList())
    visit(url)
    render(<ActivityScreen />)
    await screen.findByRole('table', {}, { timeout: 2000 })
    await flush()
  }

  it('Load more reaches the end of a list over 1,000 rows (#175)', async () => {
    await openBig('/activity/visitors?site=demo')
    for (let i = 0; i < 12; i++) {
      const more = screen.queryByRole('button', { name: /^Load [\d,]+ more$/ })
      if (!more) break
      fireEvent.click(more)
      await flush()
    }
    expect(screen.getByTestId('dt-count').textContent).toBe('2,130 people · 2,130 loaded')
    expect(Math.max(...A.visitors.mock.calls.map((c) => c[1].limit))).toBeLessThanOrEqual(1000)
    expect(screen.queryByRole('button', { name: /^Load/ })).toBeNull()
  })

  it('each Load more is one request, and a long list is not read again from the top', async () => {
    await openBig('/activity/visitors?site=demo')
    for (let i = 0; i < 6; i++) {
      const before = A.visitors.mock.calls.length
      fireEvent.click(screen.getByRole('button', { name: /^Load [\d,]+ more$/ }))
      await flush()
      expect(A.visitors.mock.calls.length - before).toBe(1)
    }
    expect(A.visitors.mock.calls.map((c) => [c[1].offset ?? 0, c[1].limit])).toEqual([[0, 50], [0, 100], [0, 200], [0, 400], [0, 800], [800, 800], [1600, 1000]])
    expect(screen.getByTestId('dt-count').textContent).toBe('2,130 people · 2,130 loaded')

    // New totals never read the long list again, not even for somebody who comes back an hour later.
    const n = A.visitors.mock.calls.length
    vi.useFakeTimers()
    try {
      vi.setSystemTime(Date.now() + 3_600_000)
      const now = await activityApi().stats()
      A.stats.mockResolvedValue({ ...now, visitors: 9_999 })
      await act(async () => {
        document.dispatchEvent(new Event('visibilitychange'))
        await vi.advanceTimersByTimeAsync(5_000)
      })
      expect(A.visitors.mock.calls.length).toBe(n)
    } finally {
      vi.useRealTimers()
      A.stats.mockImplementation(activityApi().stats)
    }
  })

  it('says when a long list changed while it was loading, and loads it again on request', async () => {
    const people = bigList()
    let came = 0 // new visitors at the top of the list push everybody else down
    await openBig('/activity/visitors?site=demo')
    A.visitors.mockImplementation(async (q: URLSearchParams, o: { limit?: number; offset?: number } = {}) => {
      const all = [...Array.from({ length: came }, (_, i) => person(9000 + i)), ...(await people(q, { limit: 1000 })).rows, ...(await people(q, { offset: 1000, limit: 1000 })).rows, ...(await people(q, { offset: 2000, limit: 1000 })).rows]
      return { rows: all.slice(o.offset ?? 0, (o.offset ?? 0) + Math.min(o.limit ?? 100, 1000)), total: all.length }
    })
    for (let i = 0; i < 6; i++) {
      if (i === 5) came = 2
      fireEvent.click(screen.getByRole('button', { name: /^Load [\d,]+ more$/ }))
      await flush()
    }
    expect(screen.getByTestId('dt-count').textContent).toBe('2,132 people · 2,130 loaded')
    expect(screen.getByText(/The list changed while it was loading: 2 rows are missing/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Load it again' }))
    await flush()
    expect(screen.getByTestId('dt-count').textContent).toBe('2,132 people · 2,132 loaded')
    expect(screen.queryByRole('button', { name: /^Load/ })).toBeNull()
  })

  it('the search finds a visitor who is not loaded yet (#176)', async () => {
    await openBig('/activity/visitors?site=demo')
    const banner = screen.getByTestId('activity-banner').textContent
    const box = screen.getByRole('searchbox', { name: 'Search visitors' })
    fireEvent.change(box, { target: { value: 'Visitor 2077' } })
    expect(screen.getByTestId('dt-count').textContent).toBe('Searching…')
    expect(await screen.findByRole('button', { description: 'Open the journey of Visitor 2077' })).toBeTruthy()
    expect(screen.getByTestId('dt-count').textContent).toBe('1 visitor match')
    expect(screen.getByTestId('activity-banner').textContent).not.toMatch(/^1 visitors/)
    expect(banner).toMatch(/^2,130 visitors/)
    fireEvent.change(box, { target: { value: 'nobody' } })
    expect(await screen.findByText('No visitors match “nobody”')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Clear search' }))
    await flush()
    expect(screen.getByTestId('dt-count').textContent).toBe('2,130 people · 50 loaded')
  })

  it('on a share link the search says that it only sees the loaded rows (#176)', async () => {
    await openBig('/share/shr_ok/activity/visitors?site=demo')
    const calls = A.visitors.mock.calls.length
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search visitors' }), { target: { value: 'Visitor 2077' } })
    expect(screen.getByTestId('dt-count').textContent).toBe('0 of the 50 loaded visitors match')
    expect(screen.getByText(/Only the 50 loaded rows were searched/)).toBeTruthy()
    await act(() => new Promise((r) => setTimeout(r, 350)))
    expect(A.visitors.mock.calls.length).toBe(calls)
  })

  it('Load more resets after a filter change', async () => {
    visit('/activity/visitors?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('table', {}, { timeout: 2000 })
    await flush()
    fireEvent.click(screen.getByRole('button', { name: 'Load 50 more' }))
    await flush()
    expect(A.visitors.mock.calls.at(-1)![1]).toMatchObject({ limit: 100 })
    const before = A.visitors.mock.calls.length
    act(() => navigate({ filters: [{ dim: 'country', value: 'IN' }] }))
    await flush()
    const after = A.visitors.mock.calls.slice(before).map((c) => c[1].limit)
    expect(after.length).toBeGreaterThan(0)
    expect(after).not.toContain(100)
    expect(after.at(-1)).toBe(50)
  })

  it('Sessions: sorting sends sort=-duration, and a row opens v=person~session', async () => {
    visit('/activity/sessions?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('table', {}, { timeout: 2000 })
    await flush()
    fireEvent.click(within(screen.getByRole('columnheader', { name: /Duration/ })).getByRole('button'))
    await flush()
    expect(A.sessions.mock.calls.at(-1)![1]).toMatchObject({ sort: '-duration' })
    fireEvent.click(within(screen.getByRole('columnheader', { name: /Duration/ })).getByRole('button'))
    await flush()
    expect(A.sessions.mock.calls.at(-1)![1]).toMatchObject({ sort: 'duration' })
    fireEvent.click(screen.getAllByRole('button', { description: /Open this session/ })[0])
    expect(decodeURIComponent(location.search)).toMatch(/v=p\d~s\d/)
  })

  it('Events: the columns, property chips, Outbound link, and a row opens evn=', async () => {
    visit('/activity/events?site=demo')
    render(<ActivityScreen />)
    const table = await screen.findByRole('table', {}, { timeout: 2000 })
    await flush()
    const heads = within(table).getAllByRole('columnheader').map((h) => h.textContent)
    expect(heads).toEqual(['Event', 'Count', 'People', 'Last seen', 'Properties'])
    expect(within(table).getByText('Outbound link')).toBeTruthy()
    expect(within(table).getByText('plan')).toBeTruthy()
    expect(screen.getByTestId('events-n').textContent).toBe('2')
    fireEvent.click(screen.getByRole('button', { description: /^Signup: 54 times/ }))
    expect(current().sheet).toEqual({ kind: 'event', name: 'Signup' })
  })

  it('Paths: rows in server order, the ellipsis step, and the visit split', async () => {
    visit('/activity/paths?site=demo')
    render(<ActivityScreen />)
    await flush()
    await flush()
    const rows = await screen.findAllByTestId('path-row', {}, { timeout: 2000 })
    expect(rows.map((r) => within(r).getByText(/^\d+$/).textContent)).toEqual(['20', '9'])
    expect(within(rows[1]).getByText('…')).toBeTruthy()
    expect(A.paths.mock.calls[0][1]).toBe(7) // the stats conv goal
    expect(screen.getByText('Converted on visit 1')).toBeTruthy()
    expect(screen.getByText('56%')).toBeTruthy()
  })

  it('Paths: the no-goal empty state links to Conversions', async () => {
    state.goals = []
    visit('/activity/paths?site=demo')
    render(<ActivityScreen />)
    expect(await screen.findByText('Paths need a goal', {}, { timeout: 2000 })).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Go to Conversions' }).getAttribute('href')).toContain('/conversions/goals')
  })
})

describe('a report that failed never reads as zero (#167)', () => {
  it('Events: the tiles show a dash', async () => {
    A.events.mockRejectedValueOnce(new Error('500'))
    visit('/activity/events?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('alert')
    const tile = (label: string) => screen.getByText(label).parentElement!.querySelector('.v')!.textContent
    expect(['Events tracked', 'Occurrences', 'Goals among them'].map(tile)).toEqual(['–', '–', '–'])
  })

  it('Visitors: no "0 visitors" banner above the error', async () => {
    A.visitors.mockRejectedValueOnce(new Error('500'))
    visit('/activity/visitors?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('alert')
    expect(screen.queryByTestId('activity-banner')).toBeNull()
  })

  it('Paths: a dash, not "0 people reached"', async () => {
    A.paths.mockRejectedValueOnce(new Error('500'))
    visit('/activity/paths?site=demo')
    render(<ActivityScreen />)
    await screen.findByRole('alert')
    expect(document.querySelector('.paths-top')!.textContent).toContain('– people reached Signup')
  })
})

describe('Paths after a website switch (#183)', () => {
  it("asks for the new website's own goal, not the one picked on the last", async () => {
    A.goals.mockImplementation(async (id: string) => (id === 'docs' ? [{ id: 9, name: 'Docs signup', kind: 'event', match: 'Signup' }] : goals))
    try {
      visit('/activity/paths?site=demo')
      render(<ActivityScreen />)
      fireEvent.click(await screen.findByRole('radio', { name: goals[1].name }))
      await flush()
      expect(A.paths.mock.calls.at(-1)![1]).toBe(goals[1].id)
      A.paths.mockClear()
      act(() => navigate({ site: 'docs' }))
      await screen.findByRole('heading', { name: 'Paths that lead to Docs signup' })
      await flush()
      expect(A.paths.mock.calls.map((c) => c[1])).toEqual([9])
    } finally {
      A.goals.mockImplementation(async () => state.goals)
    }
  })
})

describe('helpers', () => {
  it('builds the session path from entry, count and exit', () => {
    expect(pathSteps({ entry: '/', exit: '/pricing', pages: 5 })).toEqual(['/', '+3', '/pricing'])
    expect(pathSteps({ entry: '/', exit: '/a', pages: 2 })).toEqual(['/', '/a'])
    expect(pathSteps({ entry: '/', exit: '/', pages: 1 })).toEqual(['/'])
  })
  it('writes people over people', () => {
    expect(bannerText(129, 525, 'visitors')).toBe('129 · 25% of 525 visitors')
  })
})
