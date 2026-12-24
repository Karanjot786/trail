// Plan F-5: the "Count AI agents as visitors" toggle (a scope, not a filter) and the Overview KPI note.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'

const m = vi.hoisted(() => ({ agentSessions: 7 }))
vi.mock('../api/client', async (orig) => {
  const real = await orig<typeof import('../api/client')>()
  const { apiMock, stats } = await import('./testkit')
  return { ...real, api: { ...real.api, ...apiMock(), stats: vi.fn(async () => ({ ...stats(), agentSessions: m.agentSessions })) } }
})

import { api } from '../api/client'
import { Banners } from './Banners'
import { FilterBar, clearFilters } from './FilterBar'
import { AgentNote, PrivateNote } from '../screens/overview/KpiStrip'
import { current, startRouter } from './router'
import { win } from './testkit'
import { invalidate } from '../api/useQuery'

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 30)))
const toggle = () => screen.getByRole('button', { name: 'Count AI agents as visitors' })

beforeEach(() => {
  invalidate()
  m.agentSessions = 7
})
afterEach(cleanup)

describe('Count AI agents as visitors', () => {
  it('flips actor in the URL, and Back undoes it', async () => {
    visit('/?site=demo')
    render(<FilterBar />)
    await flush()
    expect(toggle().getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(toggle())
    expect(current().actor).toBe('all')
    expect(location.search).toContain('actor=all')
    expect(toggle().getAttribute('aria-pressed')).toBe('true')
    await act(async () => {
      history.back()
      await new Promise((r) => setTimeout(r, 30))
    })
    expect(current().actor).toBe('human')
    expect(location.search).not.toContain('actor=')
  })

  it('Clear all keeps actor=all', async () => {
    visit('/?site=demo&actor=all&f=country:IN')
    render(<FilterBar />)
    await flush()
    fireEvent.click(screen.getByRole('button', { name: 'Clear all' }))
    expect(current().filters).toEqual([])
    expect(current().actor).toBe('all')
    act(() => clearFilters())
    expect(current().actor).toBe('all')
  })

  it('hidden when the site has no agent sessions and the toggle is off; shown while on', async () => {
    m.agentSessions = 0
    visit('/?site=demo')
    const { container } = render(<FilterBar />)
    await flush()
    expect(container.textContent).toBe('')
    cleanup()
    visit('/?site=demo&actor=all')
    render(<FilterBar />)
    await flush()
    expect(toggle().getAttribute('aria-pressed')).toBe('true')
  })

  it('not on Live, Settings or a share link', async () => {
    for (const url of ['/live?site=demo', '/settings/config?site=demo', '/share/shr_x/?site=demo']) {
      visit(url)
      render(<FilterBar />)
      await flush()
      expect(screen.queryByRole('button', { name: 'Count AI agents as visitors' })).toBeNull()
      cleanup()
    }
  })
})

// A page filter applies to crawler requests and other filters do not (#272). The server says which it left out, and
// each tab of AI visibility names them (crawlers/ai.test.tsx), so the bar must not say something else beside it.
describe('filters on AI visibility (#194)', () => {
  it.each(['/ai/funnel?site=demo&f=path:/docs', '/ai/crawlers?site=demo&f=country:IN', '/ai/agents?site=demo&f=country:IN'])('the bar leaves it to the tab to say what a filter does not change: %s', (url) => {
    visit(url)
    render(<FilterBar />)
    expect(screen.getByRole('region', { name: 'Filters' })).toBeTruthy()
    expect(screen.queryByText(/not (apply )?to (crawler requests|agent sessions)/)).toBeNull()
  })
})

describe('a filter by a goal that is gone', () => {
  const goals = [{ id: 7, name: 'Signup2', kind: 'event', match: 'Signup' }]
  const open = async (url: string) => {
    const spy = vi.spyOn(api, 'goals').mockResolvedValue(goals as never)
    visit(url)
    render(<Banners />)
    await flush()
    return spy
  }
  const notice = () => screen.queryByText(/This site has no goal/)?.closest('.notice')

  it('says so, and removes the filter on request', async () => {
    await open('/?site=demo&f=country:IN&f=goal:Signup')
    expect(notice()!.textContent).toMatch(/no goal named “Signup”.*renamed or deleted/)
    fireEvent.click(screen.getByRole('button', { name: 'Remove filter' }))
    expect(current().filters).toEqual([{ dim: 'country', value: 'IN' }])
    expect(notice()).toBeFalsy()
  })

  it('says so on a share link, where the filter is part of the link', async () => {
    await open('/share/shr_abc/?site=demo&f=goal:Signup')
    expect(notice()).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Remove filter' })).toBeNull()
  })

  it.each(['Signup2', '7'])('is silent for a goal that exists, by name or id: %s', async (v) => {
    await open(`/?site=demo&f=goal:${v}`)
    expect(notice()).toBeFalsy()
  })

  it('is silent when the goals cannot be read, and asks for them only when a goal filter is on', async () => {
    const spy = await open('/?site=demo&f=country:IN')
    expect(spy).not.toHaveBeenCalled()
    cleanup()
    spy.mockRejectedValue(new Error('500'))
    visit('/?site=demo&f=goal:Signup')
    render(<Banners />)
    await flush()
    expect(notice()).toBeFalsy()
  })
})

describe('KPI note', () => {
  it('people only: "{n} AI agent sessions left out" with a link that sets actor=all', () => {
    visit('/?site=demo')
    render(<AgentNote n={7} />)
    expect(screen.getByText('7 AI agent sessions left out')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Count them as visitors' }))
    expect(current().actor).toBe('all')
  })

  it('actor=all: "Includes {n} AI agent sessions" with a link back', () => {
    visit('/?site=demo&actor=all')
    render(<AgentNote n={1} />)
    expect(screen.getByText('Includes 1 AI agent session')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Leave them out' }))
    expect(current().actor).toBe('human')
  })

  it('says how many visitors were counted without a cookie when the range adds up days', () => {
    const { container, rerender } = render(<PrivateNote stats={{ visitors: 1200, privateVisitors: 900, window: win }} />)
    expect(container.textContent).toMatch(/^900 of 1,200 visitors were counted without a cookie\. Each is one person on one day/)
    rerender(<PrivateNote stats={{ visitors: 1200, privateVisitors: 900, window: { ...win, bucket: 'hour' } }} />)
    expect(container.textContent).toBe('') // one day: nothing is added up
    rerender(<PrivateNote stats={{ visitors: 1200, privateVisitors: 0, window: win }} />)
    expect(container.textContent).toBe('')
    rerender(<PrivateNote stats={{ visitors: 1200, window: win }} />)
    expect(container.textContent).toBe('') // a server from before the field
  })

  it('nothing when there are no agent sessions', () => {
    visit('/?site=demo')
    const { container } = render(<AgentNote n={0} />)
    expect(container.textContent).toBe('')
  })
})
