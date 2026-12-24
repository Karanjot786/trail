import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { mockState, row, site } from './testkit'

vi.mock('../api/client', async (orig) => {
  const real = await orig<typeof import('../api/client')>()
  const { apiMock } = await import('./testkit')
  return { ...real, api: apiMock() }
})

import { App } from '../App'
import { current, startRouter } from './router'
import { invalidate } from '../api/useQuery'
import { resetGone } from './Banners'
import { resetUi } from './uiStore'
import { api } from '../api/client'

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 20)))
const key = (k: string, o: KeyboardEventInit = {}) => fireEvent.keyDown(window, { key: k, ...o })

beforeEach(() => {
  invalidate()
  resetGone()
  resetUi()
  mockState.sites = [site('demo'), site('docs')]
  mockState.views = []
  mockState.goals = []
  mockState.breakdown = { source: [row('', 169), row('Google', 163)], path: [row('/', 224)] }
})
afterEach(cleanup)

async function boot(url: string, sheet = false) {
  visit(url)
  render(<App />)
  await flush()
  if (sheet) await screen.findByRole('dialog', { name: 'Journey' })
  else await screen.findByRole('navigation', { name: 'Main' })
}

describe('CommandPalette', () => {
  it('lists "Came directly" for an empty source', async () => {
    await boot('/?site=demo')
    key('k', { metaKey: true })
    await flush()
    await screen.findByRole('dialog', { name: 'Command palette' })
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'came' } })
    await flush()
    expect(screen.getByRole('option', { name: /Came directly/ })).toBeTruthy()
  })

  it('picking a filter adds f= and closes the palette', async () => {
    await boot('/?site=demo')
    key('f')
    await flush()
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'google' } })
    await flush()
    fireEvent.click(screen.getByRole('option', { name: /Google/ }))
    await flush()
    expect(location.search).toContain('f=source%3AGoogle')
    expect(screen.queryByRole('dialog', { name: 'Command palette' })).toBeNull()
  })

  it('palette and ? sheet render with no transition when keyboard-opened', async () => {
    await boot('/?site=demo')
    key('k', { ctrlKey: true })
    await flush()
    expect((await screen.findByRole('dialog', { name: 'Command palette' })).hasAttribute('data-instant')).toBe(true)
    key('Escape')
    await flush()
    expect(screen.queryByRole('dialog', { name: 'Command palette' })).toBeNull()
    key('?')
    await flush()
    expect((await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })).hasAttribute('data-instant')).toBe(true)
  })
})

describe('what the palette can find', () => {
  const search = async (url: string, q: string) => {
    await boot(url)
    key('k', { metaKey: true })
    await flush()
    fireEvent.change(screen.getByRole('combobox'), { target: { value: q } })
    await flush()
    await flush()
    return screen.queryAllByRole('option').map((o) => o.querySelector('b')!.textContent)
  }
  it('a visitor by any part of the ID (#177)', async () => {
    const p = { person: 'k7qd9f3a21bc', label: 'Visitor K7QD', source: '', city: 'Pune', country: 'IN', visits: 1, visitsTotal: 1 }
    vi.mocked(api.visitors).mockResolvedValue({ rows: [p], total: 1 } as never)
    expect(await search('/?site=demo', 'k7qd9f3a')).toEqual(['Visitor K7QD'])
    vi.mocked(api.visitors).mockResolvedValue({ rows: [], total: 0 })
  })
  it('a country by its name, and filters by its code (#178)', async () => {
    mockState.breakdown = { country: [row('IN', 9), row('DE', 4)] }
    expect(await search('/?site=demo', 'india')).toEqual(['India'])
    fireEvent.click(screen.getByRole('option', { name: /India/ }))
    await flush()
    expect(current().filters).toEqual([{ dim: 'country', value: 'IN' }])
    expect(screen.getByRole('button', { name: 'Remove filter Country is India' })).toBeTruthy()
  })
  it('a goal, and opens it (#178)', async () => {
    mockState.goals = [{ id: 7, name: 'Pricing seen', kind: 'page', match: '/pricing' }]
    expect(await search('/?site=demo', 'pricing')).toEqual(['Pricing seen'])
    fireEvent.click(screen.getByRole('option', { name: /Pricing seen/ }))
    expect(location.pathname).toBe('/conversions/goals/7')
  })
  it('lists every screen and site before anything is typed (#225)', async () => {
    mockState.sites = Array.from({ length: 9 }, (_, i) => site(`s${i}`))
    const all = await search('/?site=s0', '')
    for (const x of ['AI visibility', 'Settings', 's8.trail.dev']) expect(all).toContain(x)
  })
  it('another website leaves the goal of this one (#184)', async () => {
    await search('/conversions/goals/1?site=demo', 'docs.trail')
    fireEvent.click(screen.getByRole('option', { name: /docs\.trail\.dev/ }))
    expect(location.pathname + location.search).toBe('/conversions/goals?site=docs')
  })
})

describe('SavedViews', () => {
  const views = [
    { id: 1, name: 'Docs week', site: 'docs', state: 'site=docs&range=7d', created: 0 },
    { id: 2, name: 'Demo week', site: 'demo', state: 'site=demo&range=7d', created: 0 },
  ]
  const open = async (url: string, name: string) => {
    mockState.views = views
    await boot(url)
    fireEvent.click(await screen.findByRole('link', { name }))
    await flush()
    return location.pathname + location.search
  }
  it('a view of another website leaves the open goal, one of the same website keeps it (#184)', async () => {
    expect(await open('/conversions/goals/1?site=demo', 'Docs week')).toBe('/conversions/goals?site=docs&range=7d')
    cleanup()
    expect(await open('/conversions/goals/1?site=demo', 'Demo week')).toBe('/conversions/goals/1?site=demo&range=7d')
  })
  it('a view opened from Settings shows on the Overview (#185)', async () => {
    expect(await open('/settings/tokens?site=demo', 'Demo week')).toBe('/?site=demo&range=7d')
  })
  it('asks before a view is removed, then moves on to the next one (#212)', async () => {
    mockState.views = views
    await boot('/?site=demo')
    fireEvent.click(await screen.findByRole('button', { name: 'Remove the view Docs week' }))
    const dlg = await screen.findByRole('dialog', { name: /Remove “Docs week”/ })
    expect(api.deleteView).not.toHaveBeenCalled()
    fireEvent.click(within(dlg).getByRole('button', { name: 'Remove view' }))
    await flush()
    await flush()
    expect(api.deleteView).toHaveBeenCalledWith(1)
    expect(screen.queryByRole('link', { name: 'Docs week' })).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'Demo week' }))
  })
  it('S with an open sheet saves viewState without the sheet', async () => {
    await boot('/activity/visitors?site=demo&f=country:IN&v=p_1', true)
    key('s')
    await flush()
    await flush()
    expect(current().sheet).toBeNull()
    const form = await screen.findByRole('dialog', { name: 'Save view' })
    expect(form.textContent).toContain('Country is India')
    fireEvent.click(screen.getByRole('button', { name: 'Pin to sidebar' }))
    await flush()
    expect(api.createView).toHaveBeenCalledWith({ name: 'India', site: 'demo', state: 'site=demo&f=country%3AIN' })
  })

  it('with no filters, says the view saves only the range and site', async () => {
    await boot('/?site=demo')
    fireEvent.click(screen.getByRole('button', { name: 'Save the current view' }))
    await flush()
    expect((await screen.findByRole('dialog', { name: 'Save view' })).textContent).toContain('No filters are on, so this saves only the range and site')
  })

  it('a saved view restores its filters after a reload', async () => {
    mockState.views = [{ id: 1, name: 'India mobile', site: 'demo', state: 'site=demo&f=country%3AIN&f=device%3Amobile', created: 0 }]
    await boot('/?site=demo')
    const link = await screen.findByRole('link', { name: 'India mobile' })
    expect(link.getAttribute('aria-current')).toBeNull()
    fireEvent.click(link)
    await flush()
    expect(current().filters).toEqual([
      { dim: 'country', value: 'IN' },
      { dim: 'device', value: 'mobile' },
    ])
    // Reload: a fresh parse of the same URL keeps the view and marks it current.
    cleanup()
    invalidate()
    await boot(location.pathname + location.search)
    expect((await screen.findByRole('link', { name: 'India mobile' })).getAttribute('aria-current')).toBe('page')
    expect(current().filters).toHaveLength(2)
  })
})
