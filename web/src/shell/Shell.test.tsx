import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { apiMock, mockState, site, stats as baseStats } from './testkit'

vi.mock('../api/client', async (orig) => {
  const real = await orig<typeof import('../api/client')>()
  const { apiMock: mk } = await import('./testkit')
  return { ...real, api: mk() }
})

import { App } from '../App'
import { startRouter, current, go, navigate } from './router'
import { invalidate, reportError, STALE_AFTER_MS } from '../api/useQuery'
import { resetGone } from './Banners'
import { getUi, resetUi, setUi } from './uiStore'
import { Gone, HttpError, Unauthorized, api } from '../api/client'

void apiMock

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 20)))

beforeEach(() => {
  invalidate()
  resetGone()
  resetUi()
  mockState.sites = [site('demo', false), site('docs', true)]
  mockState.views = []
  mockState.shareMeta = null
})
afterEach(cleanup)

describe('Shell', () => {
  it('lists the nav in IA order and hides Revenue for a site without revenue', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    const nav = await screen.findByRole('navigation', { name: 'Main' })
    const labels = within(nav).getAllByRole('link').map((a) => a.textContent?.replace(/\d+ online$/, '').trim())
    expect(labels).toEqual(['Overview', 'Live', 'Acquisition', 'Activity', 'Conversions', 'AI visibility'])
    cleanup()
    invalidate()
    visit('/?site=docs')
    render(<App />)
    await flush()
    const nav2 = await screen.findByRole('navigation', { name: 'Main' })
    expect(within(nav2).getByRole('link', { name: /Revenue/ })).toBeTruthy()
  })

  it('names the first site in the URL when none is given', async () => {
    visit('/')
    render(<App />)
    await flush()
    expect(current().site).toBe('demo')
  })

  it('Log out ends the session, shows the login screen and leaves no visitor in the URL (#64)', async () => {
    visit('/activity/visitors?site=demo&f=country:IN')
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Log out' }))
    expect(await screen.findByRole('heading', { name: 'Sign in to Trail' })).toBeTruthy()
    expect(api.logout).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull()
    expect(location.pathname + location.search).toBe('/?site=demo')
  })

  it('stays signed in and says so when the server cannot be reached to log out', async () => {
    vi.mocked(api.logout).mockRejectedValueOnce(new TypeError('Failed to fetch'))
    visit('/?site=demo')
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: 'Log out' }))
    expect(await screen.findByText(/You are still signed in/)).toBeTruthy()
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeTruthy()
  })

  it('share mode hides Share, the switcher menu, Settings and Views; chips have no remove', async () => {
    mockState.shareMeta = { site: site('demo'), state: 'f=country:IN', hideRevenue: false, expires: null }
    visit('/share/shr_abc/?site=demo&f=country:IN')
    render(<App />)
    await flush()
    await screen.findByRole('navigation', { name: 'Main' })
    expect(screen.queryByRole('button', { name: 'Share link' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Settings' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Log out' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Views' })).toBeNull()
    expect(screen.queryByRole('button', { name: /Switch site/ })).toBeNull()
    const bar = screen.getByRole('region', { name: 'Filters' })
    expect(within(bar).queryByRole('button', { name: /Remove filter/ })).toBeNull()
    expect(within(bar).queryByRole('button', { name: 'Clear all' })).toBeNull()
    expect(screen.getAllByRole('status').some((el) => el.textContent?.includes('Read-only link'))).toBe(true)
  })

  it('an unknown share link says so (#166)', async () => {
    mockState.shareMeta = new HttpError(404, '404 page not found')
    visit('/share/not-a-real-token')
    render(<App />)
    expect(await screen.findByText('This link does not exist')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
  })

  it.each([new HttpError(500, 'internal error'), new HttpError(429, 'rate limited'), new TypeError('Failed to fetch')])('a share link whose first request fails (%s) says so and offers a retry (#166)', async (e) => {
    mockState.shareMeta = e
    visit('/share/shr_ok/')
    render(<App />)
    await screen.findByText('Couldn’t reach Trail')
    mockState.shareMeta = { site: site('demo'), state: '', hideRevenue: false, expires: null }
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('navigation', { name: 'Main' })).toBeTruthy()
  })

  it('Gone from the API renders the expired message', async () => {
    mockState.shareMeta = new Gone()
    visit('/share/shr_old/')
    render(<App />)
    await flush()
    await flush()
    expect(screen.getAllByText(/This link has expired or was revoked/).length).toBeGreaterThan(0)
  })

  it('Esc on an open sheet closes it and keeps the filters', async () => {
    visit('/activity/visitors?site=demo&f=country:IN&v=p_1')
    render(<App />)
    await flush()
    await screen.findByRole('dialog', { name: 'Journey' })
    fireEvent.keyDown(window, { key: 'Escape' })
    await flush()
    expect(current().sheet).toBeNull()
    expect(current().filters).toEqual([{ dim: 'country', value: 'IN' }])
  })

  it('removing a chip focuses the next chip', async () => {
    visit('/?site=demo&f=country:IN&f=device:mobile')
    render(<App />)
    await flush()
    fireEvent.click(screen.getByRole('button', { name: 'Remove filter Country is India' }))
    await flush()
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Remove filter Device is mobile')
  })

  it('shows the freshness line with the basis', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    const f = await screen.findByTestId('freshness')
    expect(f.textContent).toContain('India time')
    expect(f.textContent).toContain('8,006 bot requests left out')
    expect(f.textContent).toContain('Changes are vs Sep 22 – Oct 21')
  })

  it('the freshness line names the environment and changes it for every report (#325)', async () => {
    visit('/?site=demo&f=country:IN')
    render(<App />)
    await flush()
    const button = within(await screen.findByTestId('freshness')).getByRole('button', { name: /^Production\b.*environment/ })
    fireEvent.keyDown(button, { key: 'Enter' })
    const items = await screen.findAllByRole('menuitemradio')
    expect(items.map((i) => i.textContent)).toEqual(['Productionyour own domain', 'Previewother hosts', 'Developmentlocalhost', 'All environments'])
    fireEvent.click(items[3])
    await flush()
    expect(location.search).toBe('?site=demo&env=all&f=country%3AIN')
    expect(vi.mocked(api.stats).mock.calls.at(-1)![0].get('env')).toBe('all')
    expect(within(screen.getByTestId('freshness')).getByRole('button', { name: /^All environments\b.*environment$/ })).toBeTruthy()
  })

  it('a search typed for one website does not hide the visitors of the next (#196)', async () => {
    const p = { person: 'p1', label: 'Visitor K7QD', source: '', city: '', country: '', device: '', browser: '', os: '', visits: 1, visitsTotal: 1, pages: 1, durationMs: 0, firstSeen: 1, lastSeen: 1, identified: false, region: '' }
    vi.mocked(api.visitors).mockResolvedValue({ rows: [p], total: 1 })
    visit('/activity/visitors?site=demo')
    render(<App />)
    const box = () => screen.findByRole('searchbox') as Promise<HTMLInputElement>
    fireEvent.change(await box(), { target: { value: 'zzz' } })
    act(() => go('/activity/visitors?site=docs'))
    await flush()
    expect((await box()).value).toBe('')
    vi.mocked(api.visitors).mockResolvedValue({ rows: [], total: 0 })
  })

  it('marks the old numbers while a new range loads (#188)', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    const main = document.getElementById('main')!
    expect(main.hasAttribute('aria-busy')).toBe(false)
    let answer = () => {}
    vi.mocked(api.stats).mockImplementationOnce(() => new Promise((r) => (answer = () => r(baseStats()))))
    act(() => go('/?site=demo&range=today'))
    await flush()
    expect(main.getAttribute('aria-busy')).toBe('true')
    await act(async () => answer())
    await flush()
    expect(main.hasAttribute('aria-busy')).toBe(false)
  })

  it('a website that was deleted elsewhere is reported as gone, without a claim about its events (#191)', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    mockState.sites = [site('docs', true)]
    vi.mocked(api.stats).mockRejectedValue(new HttpError(400, 'unknown site'))
    act(() => invalidate('stats|'))
    expect(await screen.findByText('This website no longer exists')).toBeTruthy()
    expect(document.body.textContent).not.toMatch(/events are still being recorded|Refresh failed/)
    vi.mocked(api.stats).mockImplementation(async () => baseStats())
  })

  it('keeps a half-written form when the session ends, and goes on after signing in (#193)', async () => {
    visit('/settings/sites?site=demo')
    render(<App />)
    await flush()
    fireEvent.click((await screen.findAllByRole('button', { name: /Add website/ }))[0])
    fireEvent.change(await screen.findByLabelText('Domain'), { target: { value: 'half-typed.com' } })
    act(() => reportError(new Unauthorized()))
    const login = await screen.findByRole('dialog', { name: 'Your session has ended' })
    expect(within(login).getByText(/go on where you were/)).toBeTruthy()
    fireEvent.keyDown(window, { key: 'Escape' })
    await flush()
    expect(screen.getByRole('dialog', { name: 'Your session has ended' })).toBeTruthy()
    fireEvent.change(within(login).getByLabelText('Password'), { target: { value: 'pw' } })
    fireEvent.submit(login.querySelector('form')!)
    await flush()
    await flush()
    expect(screen.queryByRole('dialog', { name: 'Your session has ended' })).toBeNull()
    expect((screen.getByLabelText('Domain') as HTMLInputElement).value).toBe('half-typed.com')
  })

  it('keeps the name of a view that was being saved when the session ended (#193)', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    act(() => setUi({ saveView: true }))
    fireEvent.change(await screen.findByLabelText('View name'), { target: { value: 'My view' } })
    act(() => reportError(new Unauthorized()))
    const login = await screen.findByRole('dialog', { name: 'Your session has ended' })
    act(() => within(login).getByLabelText('Password').focus())
    await flush()
    fireEvent.change(within(login).getByLabelText('Password'), { target: { value: 'pw' } })
    fireEvent.submit(login.querySelector('form')!)
    await flush()
    await flush()
    expect((screen.getByLabelText('View name') as HTMLInputElement).value).toBe('My view')
    act(() => setUi({ saveView: false }))
  })

  it('a session that ended before anything was loaded shows only the sign-in', async () => {
    vi.mocked(api.sites).mockRejectedValueOnce(new Unauthorized())
    visit('/?site=demo')
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Sign in to Trail' })).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('single-key shortcuts can be turned off; ⌘K stays (#223)', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    act(() => setUi({ keys: false }))
    const theme = document.documentElement.dataset.theme
    for (const k of ['t', 'f', '?', 'g', 'l']) fireEvent.keyDown(window, { key: k })
    await flush()
    expect(document.documentElement.dataset.theme).toBe(theme)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(current().screen).toBe('overview')
    fireEvent.keyDown(window, { key: 'k', metaKey: true })
    expect(await screen.findByRole('dialog', { name: 'Command palette' })).toBeTruthy()
    resetUi() // as a reload reads it
    expect(getUi().keys).toBe(false)
    act(() => setUi({ keys: true }))
  })

  it('formats the freshness zone from the server, not the browser, and sends no tz', async () => {
    visit('/?site=demo')
    render(<App />)
    await flush()
    const f = await screen.findByTestId('freshness')
    expect(f.textContent).toContain('India time')
    const calls = vi.mocked(api.stats).mock.calls as unknown[][]
    expect(calls.length).toBeGreaterThan(0)
    for (const c of calls) expect((c[0] as URLSearchParams).has('tz')).toBe(false)
  })

  it('a share link opens on the screen, metric and tabs it was made on; the viewer can change them (#171)', async () => {
    mockState.shareMeta = { site: site('demo', true), state: 'range=7d&metric=sessions&p.pages=exit', hideRevenue: false, expires: null }
    visit('/share/shr_abc/acquisition/campaigns')
    render(<App />)
    await flush()
    await flush()
    expect(location.pathname + location.search).toBe('/share/shr_abc/acquisition/campaigns?site=demo&range=7d&metric=sessions&p.pages=exit')
    act(() => navigate({ metric: 'visitors', panels: {} }))
    await flush()
    expect(location.search).toBe('?site=demo&range=7d')
  })

  it('a share link opens on its saved range and filters', async () => {
    mockState.shareMeta = { site: site('demo'), state: 'range=7d&f=country:IN', hideRevenue: false, expires: null }
    visit('/share/shr_abc/')
    render(<App />)
    await flush()
    await screen.findByRole('navigation', { name: 'Main' })
    await flush()
    expect(location.search).toContain('range=7d')
    expect(location.search).toContain('f=country%3AIN')
    const bar = screen.getByRole('region', { name: 'Filters' })
    expect(bar.querySelector('[data-fixed]')).toBeTruthy()
    expect(screen.getByLabelText(/Date range: Last 7 days/)).toBeTruthy()
  })

  it('re-pins range, env, actor and filters a viewer edits', async () => {
    mockState.shareMeta = { site: site('demo'), state: 'range=7d', hideRevenue: false, expires: null }
    visit('/share/shr_abc/?range=12mo&env=all&actor=all&f=device:mobile')
    render(<App />)
    await flush()
    await screen.findByRole('navigation', { name: 'Main' })
    await flush()
    expect(location.search).toBe('?site=demo&range=7d')
  })

  it('share mode shows no range or compare menu, only the label', async () => {
    mockState.shareMeta = { site: site('demo'), state: 'range=7d', hideRevenue: false, expires: null }
    visit('/share/shr_abc/')
    render(<App />)
    await flush()
    await screen.findByRole('navigation', { name: 'Main' })
    await flush()
    expect(screen.queryByRole('button', { name: /date range/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /compare/i })).toBeNull()
    expect(screen.getByLabelText(/Date range: /)).toBeTruthy()
  })

  it('Settings shows no range note and fetches no stats', async () => {
    vi.mocked(api.stats).mockClear()
    vi.mocked(api.stats).mockImplementation(async () => ({ ...baseStats(), window: { ...baseStats().window, clamped: true } }))
    visit('/settings/sites?site=demo')
    render(<App />)
    await flush()
    await screen.findByRole('navigation', { name: 'Main' })
    expect(document.querySelector('[role=note]')).toBeNull()
    expect(api.stats).not.toHaveBeenCalled()
  })

  it('the stale banner appears without a rerender after 10 minutes', async () => {
    vi.mocked(api.stats).mockReset()
    vi.mocked(api.stats).mockImplementationOnce(async () => baseStats())
    vi.mocked(api.stats).mockImplementation(() => new Promise(() => {}))
    // A hidden tab pauses the stats poll, so only the banner's own tick can bring the notice in.
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    try {
      visit('/?site=demo')
      render(<App />)
      await flush()
      expect(screen.queryByText(/more than 10 minutes old/)).toBeNull()
      act(() => {
        vi.advanceTimersByTime(STALE_AFTER_MS + 31_000)
      })
      expect(screen.getByText(/more than 10 minutes old/)).toBeTruthy()
    } finally {
      hidden.mockRestore()
      vi.useRealTimers()
    }
  })

  it('Settings shows no stale banner and fires no stats request after 10 minutes', async () => {
    vi.mocked(api.stats).mockReset()
    vi.mocked(api.stats).mockImplementationOnce(async () => baseStats())
    vi.mocked(api.stats).mockImplementation(() => new Promise(() => {}))
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    try {
      visit('/?site=demo')
      render(<App />)
      await flush()
      expect(api.stats).toHaveBeenCalledTimes(1)
      act(() => go('/settings/sites?site=demo'))
      await flush()
      act(() => {
        vi.advanceTimersByTime(STALE_AFTER_MS + 61_000)
      })
      expect(screen.queryByText(/more than 10 minutes old/)).toBeNull()
      expect(screen.queryByText(/Refresh failed/)).toBeNull()
      expect(api.stats).toHaveBeenCalledTimes(1)
    } finally {
      hidden.mockRestore()
      vi.useRealTimers()
    }
  })
})
