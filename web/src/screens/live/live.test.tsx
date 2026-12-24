import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../api/client', async (orig) => {
  const real = await orig<typeof import('../../api/client')>()
  const { activityApi } = await import('../activity/testdata')
  return { ...real, api: activityApi() }
})

import { api } from '../../api/client'
import { invalidate } from '../../api/useQuery'
import { current, navigate, startRouter } from '../../shell/router'
import { live, state } from '../activity/testdata'
import LiveScreen, { POLL_MS, streamCopy } from './index'

const liveFn = (api as unknown as { live: ReturnType<typeof vi.fn> }).live
function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const setHidden = (v: boolean) => {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => v })
  document.dispatchEvent(new Event('visibilitychange'))
}
const setOnline = (v: boolean) => {
  Object.defineProperty(navigator, 'onLine', { configurable: true, get: () => v })
  window.dispatchEvent(new Event(v ? 'online' : 'offline'))
}

beforeEach(() => {
  invalidate()
  liveFn.mockReset()
  liveFn.mockImplementation(async () => state.live)
  state.live = live()
  setHidden(false)
  setOnline(true)
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

const flush = () => act(() => new Promise((r) => setTimeout(r, 30)))

describe('Live', () => {
  it('sends no request for site=all', async () => {
    visit('/live?site=all')
    render(<LiveScreen />)
    await flush()
    expect(liveFn).not.toHaveBeenCalled()
  })

  it('lists people without a known country, and does not say that nobody is there', async () => {
    state.live = { ...live(), active: 3, countries: [] }
    visit('/live?site=demo')
    render(<LiveScreen />)
    expect(await screen.findByText('Unknown')).toBeTruthy()
    expect(screen.queryByText('No one on the site right now')).toBeNull()
  })

  it('polls every 5 s and stops while the tab is hidden', async () => {
    vi.useFakeTimers()
    visit('/live?site=demo')
    render(<LiveScreen />)
    await act(async () => void (await vi.advanceTimersByTimeAsync(10)))
    expect(liveFn).toHaveBeenCalledTimes(1)
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS)))
    expect(liveFn).toHaveBeenCalledTimes(2)
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS)))
    expect(liveFn).toHaveBeenCalledTimes(3)
    act(() => setHidden(true))
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS * 3)))
    expect(liveFn).toHaveBeenCalledTimes(3)
    expect(screen.getByTestId('live-active').textContent).toBe('6')
  })

  it('counts every open page although only the top ones are listed', async () => {
    state.live = live({ pagesTotal: 1234 })
    visit('/live?site=demo')
    render(<LiveScreen />)
    await flush()
    expect(screen.getByText('Pages open now').nextElementSibling?.textContent).toBe('1,234')
    expect(screen.queryByText(/with the most visitors/)).toBeNull() // countries are complete
    fireEvent.click(screen.getByRole('radio', { name: 'Page' }))
    expect(screen.getByText('The 1 pages with the most visitors, of 1,234.')).toBeTruthy()
  })

  it('Pause stops polling', async () => {
    vi.useFakeTimers()
    visit('/live?site=demo')
    render(<LiveScreen />)
    await act(async () => void (await vi.advanceTimersByTimeAsync(10)))
    fireEvent.click(screen.getByRole('button', { name: 'Pause updates' }))
    const n = liveFn.mock.calls.length
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS * 3)))
    expect(liveFn.mock.calls.length).toBe(n)
    expect(screen.getByRole('button', { name: 'Resume' })).toBeTruthy()
  })

  it('pause button has no aria-pressed', async () => {
    visit('/live?site=demo')
    render(<LiveScreen />)
    await screen.findByTestId('live-active')
    expect(screen.getByRole('button', { name: 'Pause updates' }).hasAttribute('aria-pressed')).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: 'Pause updates' }))
    expect(screen.getByRole('button', { name: 'Resume' }).hasAttribute('aria-pressed')).toBe(false)
  })

  it('no row is marked new right after a site switch', async () => {
    visit('/live?site=demo')
    render(<LiveScreen />)
    await screen.findByTestId('live-active')
    const ev = state.live.stream[0]
    state.live = live({ stream: [{ ...ev, sessionId: 's9', path: '/other', ts: ev.ts + 1 }] })
    act(() => navigate({ site: 'docs' }))
    await flush()
    expect(screen.getByText('/other')).toBeTruthy()
    expect(document.querySelectorAll('.ev-row.new').length).toBe(0)
  })

  it('a failed refresh says so instead of updated just now', async () => {
    vi.useFakeTimers()
    visit('/live?site=demo')
    render(<LiveScreen />)
    await act(async () => void (await vi.advanceTimersByTimeAsync(10)))
    expect(screen.getByTestId('live-updated').textContent).toContain('updated just now')
    liveFn.mockRejectedValue(new Error('boom'))
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS + 10)))
    expect(screen.getByTestId('live-updated').textContent).toMatch(/update failed, as of \d\d:\d\d/)
    expect(screen.getByTestId('live-updated').textContent).not.toContain('updated just now')
  })

  it('a refresh that never answers is not "updated just now" (#179)', async () => {
    vi.useFakeTimers()
    visit('/live?site=demo')
    render(<LiveScreen />)
    await act(async () => void (await vi.advanceTimersByTimeAsync(10)))
    liveFn.mockImplementation(() => new Promise(() => {}))
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS)))
    expect(screen.getByTestId('live-updated').textContent).toContain('updated just now')
    await act(async () => void (await vi.advanceTimersByTimeAsync(POLL_MS * 4)))
    expect(screen.getByTestId('live-updated').textContent).toMatch(/as of 10:05, not updating/)
    expect(screen.getByText(/not updating, as of 10:05/)).toBeTruthy()
    document.querySelectorAll('.sdot').forEach((d) => expect(d.getAttribute('data-tone')).toBe('off'))
    // It comes back by itself, without a click or a reload.
    liveFn.mockImplementation(async () => state.live)
    await act(async () => void (await vi.advanceTimersByTimeAsync(60_000)))
    expect(screen.getByTestId('live-updated').textContent).toContain('updated just now')
  })

  it('the tile and the list count the same events (#485)', async () => {
    state.live = live({ events5m: 8, streamTotal: 4 })
    visit('/live?site=demo')
    render(<LiveScreen />)
    await screen.findByTestId('live-active')
    expect(screen.getByText('Events, last 5 min').parentElement!.textContent).toBe('Events, last 5 min4')
  })

  it('an empty list has nothing to select (#232)', async () => {
    state.live = live({ stream: [], streamTotal: 0, events5m: 0 })
    visit('/live?site=demo')
    render(<LiveScreen />)
    expect(await screen.findByText('Nothing in the last 5 minutes')).toBeTruthy()
    expect(screen.queryByText(/Select one to open/)).toBeNull()
  })

  it('offline: "as of", "paused while offline", Pause disabled, grey dots', async () => {
    visit('/live?site=demo')
    render(<LiveScreen />)
    await screen.findByTestId('live-active')
    act(() => setOnline(false))
    expect(screen.getByTestId('live-updated').textContent).toMatch(/as of \d\d:\d\d, not updating/)
    expect(screen.getByText(/paused while offline, as of \d\d:\d\d/)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Pause updates' }) as HTMLButtonElement).disabled).toBe(true)
    const dots = document.querySelectorAll('.sdot')
    expect(dots.length).toBeGreaterThan(0)
    dots.forEach((d) => expect(d.getAttribute('data-tone')).toBe('off'))
  })

  it('equal counts give identical bars, all in one grid column', async () => {
    visit('/live?site=demo')
    render(<LiveScreen />)
    const region = await screen.findByRole('region', { name: 'Countries' })
    const bars = Array.from(region.querySelectorAll<HTMLElement>('[data-bar]'))
    expect(bars.map((b) => b.style.transform)).toEqual(['scaleX(1)', 'scaleX(1)', `scaleX(${1 / 3})`])
    expect(new Set(bars.map((b) => b.parentElement!.className)).size).toBe(1)
  })

  it('labels and the stream copy; a stream row opens the journey', async () => {
    visit('/live?site=demo')
    render(<LiveScreen />)
    await screen.findByTestId('live-active')
    for (const l of ['Active visitors', 'Events, last 5 min', 'Countries now', 'Pages open now']) expect(screen.getAllByText(l).length).toBeGreaterThan(0)
    expect(screen.getByTestId('live-stream-copy').textContent).toMatch(/^All 1 event from the last 5 minutes/)
    fireEvent.click(within(screen.getByRole('region', { name: 'Live events' })).getByRole('button', { name: /e2e-test-visit/ }))
    expect(current().sheet).toEqual({ kind: 'journey', person: 'p1', session: 's1' })
  })

  it('stream copy says "The latest 50" past the cap', () => {
    expect(streamCopy(50, 212)).toBe('The latest 50')
    expect(streamCopy(3, 3)).toBe('All 3 events')
  })
})
