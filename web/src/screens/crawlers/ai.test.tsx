import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { AISetup, AIVisibility, Agents, Crawlers } from '../../api/types'
import { site, stats, win } from '../../shell/testkit'
import * as td from './testdata'

const m = vi.hoisted(() => ({
  cr: null as unknown as Crawlers,
  vis: null as unknown as AIVisibility,
  ag: null as unknown as Agents,
  setup: null as unknown as AISetup,
  tokenFails: 0,
}))

vi.mock('../../api/client', async (orig) => {
  const real = await orig<typeof import('../../api/client')>()
  return {
    ...real,
    api: {
      ...real.api,
      sites: vi.fn(async () => [site('demo'), site('docs')]),
      stats: vi.fn(async () => ({ ...stats(), botRequests: m.cr.configured ? m.cr.total : null, agentSessions: 42 })),
      crawlers: vi.fn(async () => m.cr),
      aiVisibility: vi.fn(async () => m.vis),
      agents: vi.fn(async () => m.ag),
      aiSetup: vi.fn(async () => m.setup),
      createToken: vi.fn(async (t: { name: string; scope: string; site: string | null }) => {
        if (m.tokenFails > 0) {
          m.tokenFails--
          throw new real.HttpError(409, 'a token with this name exists')
        }
        return { id: 't1', name: t.name, prefix: 'trl_abc', scope: t.scope, site: t.site, created: 0, lastUsed: null, fromEnv: false, token: 'trl_abcdef123456' }
      }),
    },
  }
})

import AIScreen from './index'
import { api } from '../../api/client'
import { current, startRouter } from '../../shell/router'
import { invalidate } from '../../api/useQuery'
import { AgentBadge } from './AgentBadge'
import { listsLine } from './Agents'
import { SETUP_POLL_MS, tokenName } from './UnlockCard'

function visit(url: string) {
  history.replaceState(null, '', url)
  startRouter()
}
const flush = () => act(() => new Promise((r) => setTimeout(r, 30)))

beforeEach(() => {
  invalidate()
  vi.clearAllMocks()
  m.cr = td.crawlers()
  m.vis = td.visibility()
  m.ag = td.agents()
  m.setup = td.setup('receiving')
  m.tokenFails = 0
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

describe('AI visibility tabs', () => {
  it('/ai shows Funnel, Crawlers and Agents with Funnel selected; Crawlers routes to /ai/crawlers', async () => {
    visit('/ai?site=demo')
    render(<AIScreen />)
    await flush()
    const tabs = screen.getAllByRole('tab').map((t) => t.textContent)
    expect(tabs).toEqual(['Funnel', 'Crawlers', 'Agents'])
    expect(screen.getByRole('tab', { name: 'Funnel' }).getAttribute('aria-selected')).toBe('true')
    fireEvent.click(screen.getByRole('tab', { name: 'Crawlers' }))
    expect(location.pathname).toBe('/ai/crawlers')
    expect(current().tab).toBe('crawlers')
  })

  it('site=all shows "Pick a website" on every tab', async () => {
    for (const tab of ['funnel', 'crawlers', 'agents']) {
      visit(`/ai/${tab}?site=all`)
      render(<AIScreen />)
      expect(screen.getByText('Pick a website')).toBeTruthy()
      cleanup()
    }
  })
})

describe('Crawlers tab', () => {
  it('not configured: the Unlock card, with the log importers under Other ways', async () => {
    m.cr = { ...td.crawlers(), configured: false, total: 0, pages: [], providers: [], categories: [], series: [] }
    m.setup = td.setup('none')
    visit('/ai/crawlers?site=demo')
    render(<AIScreen />)
    await flush()
    const card = screen.getByRole('region', { name: 'Unlock AI crawlers' })
    const other = within(card).getByText('Other ways (server logs, any proxy)')
    fireEvent.click(other)
    const code = () => [...card.querySelectorAll('pre code')].map((c) => c.textContent).join('\n')
    expect(code()).toContain(`trail crawlers import --site demo --url ${location.origin} --token TOKEN -`)
    fireEvent.click(within(card).getByRole('tab', { name: 'Caddy' }))
    expect(code()).toContain('--format caddy')
    fireEvent.click(within(card).getByRole('tab', { name: 'Any proxy' }))
    expect(code()).toContain(`${location.origin}/api/v1/crawls`)
    expect(within(card).getByRole('link', { name: 'Create a crawl token' }).getAttribute('href')).toMatch(/\/settings\/tokens/)
  })

  it('the top page row has a full bar, and the total matches the freshness line’s bot count', async () => {
    m.vis = { ...td.visibility(), verifiedShare: null }
    visit('/ai/crawlers?site=demo')
    render(<AIScreen />)
    const table = await screen.findByRole('table')
    await within(table).findByText('/docs')
    const bars = table.querySelectorAll<HTMLElement>('[data-bar]')
    expect(bars[0].style.transform).toBe('scaleX(1)')
    expect(bars[1].style.transform).toBe('scaleX(0.25)')
    const st = await api.stats(new URLSearchParams())
    expect(screen.getAllByText(st.botRequests!.toLocaleString('en-US')).length).toBeGreaterThan(0)
    expect(screen.getByText(/By user agent; not verified by IP/)).toBeTruthy()
  })

  // The share leaves out what Trail could not check, such as a log imported without --url, so the text must too.
  it('with a verified share, the method notes speak only of the requests that were checked', async () => {
    for (const url of ['/ai/crawlers?site=demo', '/ai?site=demo']) {
      visit(url)
      render(<AIScreen />)
      await flush()
      expect(screen.getByText(/82% of the requests Trail could check came from the operators’ listed addresses/)).toBeTruthy()
      cleanup()
    }
  })

  it('the list of agent sessions says that it holds only the latest (#500)', async () => {
    m.ag = { ...td.agents(), sessions: 131 }
    visit('/ai/agents?site=demo')
    render(<AIScreen />)
    const n = td.agents().latest.length
    expect((await screen.findAllByTestId('dt-count')).map((x) => x.textContent)).toContain(`Latest ${n} of 131 sessions`)
  })

  // The server names the window it used, so a day written as a custom range counts too (#499).
  it.each([['crawlers', 'today'], ['crawlers', 'c:2026-12-10~2026-12-10'], ['funnel', 'c:2026-12-10~2026-12-10']])('%s: a single day (%s) widens to the last 7 days, and says so', async (tab, range) => {
    const week = { ...win, key: '7d' as const, label: 'Last 7 days' }
    m.cr = { ...td.crawlers(), window: week }
    m.vis = { ...td.visibility(), window: week }
    visit(`/ai/${tab}?site=demo&range=${range}`)
    render(<AIScreen />)
    expect(await screen.findByText(/Showing the last 7 days: crawler data is daily/)).toBeTruthy()
  })

  it('counts every requested page, not only the 50 the table lists (#293)', async () => {
    m.cr = { ...m.cr, prevTotal: null, pagesTotal: 1234 }
    visit('/ai/crawlers?site=demo')
    render(<AIScreen />)
    expect(await screen.findByText('1,234 pages requested')).toBeTruthy()
  })

  it('a single day that is over names the days it shows, not the last 7 days (#280)', async () => {
    const window = { ...m.cr.window, key: 'c:2026-11-25~2026-12-01', label: 'Nov 25 – Dec 1' }
    m.cr = { ...m.cr, window }
    m.vis = { ...m.vis, window }
    for (const url of ['/ai/crawlers?site=demo&range=d:2026-12-01', '/ai?site=demo&range=d:2026-12-01']) {
      visit(url)
      render(<AIScreen />)
      expect(await screen.findByText(/from Nov 25 to Dec 1.*Showing the 7 days up to that day/)).toBeTruthy()
      expect(document.body.textContent).not.toMatch(/last 7 days/)
      cleanup()
    }
  })
})

it('says which filters the AI reports do not apply (#272)', async () => {
  m.cr = { ...m.cr, ignoredFilters: ['country'] }
  m.vis = { ...m.vis, ignoredFilters: ['country', 'device'] }
  m.ag = { ...m.ag, ignoredFilters: ['country', 'device', 'path'] }
  for (const [url, text] of [
    ['/ai/crawlers?site=demo&f=country:IN', /The Country filter does not apply to crawler requests/],
    ['/ai?site=demo&f=country:IN&f=device:mobile', /The Country and Device filters do not apply to the Crawled and Fetched steps/],
    ['/ai/agents?site=demo&f=country:IN&f=device:mobile&f=path:%2F', /The Country, Device and Page filters do not apply to this report/],
  ] as const) {
    visit(url)
    render(<AIScreen />)
    expect(await screen.findByText(text)).toBeTruthy()
    cleanup()
  }
})

describe('Funnel tab', () => {
  const funnel = () => screen.getByRole('region', { name: 'AI visibility funnel' })
  const step = (k: string) => funnel().querySelector<HTMLElement>(`[data-step="${k}"]`)!

  it('renders the 5 steps with their units; cited shows "No public source" and no number', async () => {
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    await flush()
    expect(within(funnel()).getAllByRole('listitem')).toHaveLength(5)
    expect(step('crawled').textContent).toContain('7,006')
    expect(step('fetched').textContent).toContain('370')
    expect(step('visited').textContent).toContain('sessions')
    expect(step('converted').textContent).toContain('people, first touch')
    const cited = step('cited')
    expect(cited.textContent).toContain('No public source')
    expect(cited.querySelector('.v')!.textContent).toBe('No public source')
    expect(cited.querySelector('.s')!.textContent).not.toMatch(/\d/)
    expect(within(cited).getByRole('button', { name: 'Cited' })).toBeTruthy()
    // No % conversion between steps: values and the ratio carry their own units (deltas compare a step with itself).
    for (const v of funnel().querySelectorAll('.v, .aif-ratio')) expect(v.textContent).not.toContain('%')
  })

  it('the ratio between fetched and visited reads "37 answer fetches per visit"', async () => {
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    await flush()
    expect(within(funnel()).getByText('37 answer fetches per visit')).toBeTruthy()
  })

  it('no visits: the ratio reads "no visits yet"', async () => {
    m.vis = { ...td.visibility(), steps: td.visibility().steps.map((s) => (s.key === 'visited' ? { ...s, value: 0 } : s)) }
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    await flush()
    expect(within(funnel()).getByText('no visits yet')).toBeTruthy()
  })

  it('not set up: crawler steps read "Not set up" and the Unlock card shows', async () => {
    m.vis = td.notSetUp()
    m.setup = td.setup('none')
    visit('/ai/funnel?site=docs')
    render(<AIScreen />)
    await flush()
    expect(step('crawled').textContent).toContain('Not set up')
    expect(step('fetched').textContent).toContain('Not set up')
    expect(step('visited').textContent).toContain('10')
    expect(screen.getByRole('region', { name: 'Unlock AI crawlers' })).toBeTruthy()
    expect(screen.getByText('Not receiving yet')).toBeTruthy()
  })

  it('set up: a one-line server hook status instead of the card', async () => {
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    await flush()
    expect(screen.queryByRole('region', { name: 'Unlock AI crawlers' })).toBeNull()
    expect(screen.getByText('Receiving')).toBeTruthy()
    expect(screen.getByText(/last crawler request/)).toBeTruthy()
  })

  it('no goal: converted links to Set up a goal', async () => {
    m.vis = { ...td.visibility(), conv: null, steps: td.visibility().steps.map((s) => (s.key === 'converted' ? { ...s, value: null, prev: null, status: 'no_goal' } : s)) }
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    await flush()
    const a = within(step('converted')).getByRole('link', { name: 'Set up a goal' })
    expect(a.getAttribute('href')).toMatch(/\/conversions\/goals/)
  })

  it('pages: the table is captioned, and an empty list shows the empty state', async () => {
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    const t = await screen.findByRole('table', { name: 'Pages AI systems requested' })
    await within(t).findByText('/docs')
    cleanup()
    invalidate()
    m.vis = { ...td.visibility(), pages: [] }
    visit('/ai/funnel?site=demo')
    render(<AIScreen />)
    expect(await screen.findByText(/No pages requested by AI systems/)).toBeTruthy()
  })
})

describe('Unlock AI crawlers card', () => {
  beforeEach(() => {
    m.vis = td.notSetUp()
    m.setup = td.setup('none')
  })

  it('creates one crawl token for the site and fills the command', async () => {
    const write = vi.fn(async (_t: string) => undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: write }, configurable: true })
    visit('/ai/funnel?site=docs')
    render(<AIScreen />)
    await flush()
    const card = screen.getByRole('region', { name: 'Unlock AI crawlers' })
    expect(card.querySelector('pre code')!.textContent).toBe(`npx trail-analytics@latest init --url ${location.origin} --site docs --token <token>`)
    fireEvent.click(within(card).getByRole('button', { name: 'Create token and copy command' }))
    await flush()
    expect(api.createToken).toHaveBeenCalledTimes(1)
    expect(vi.mocked(api.createToken).mock.calls[0][0]).toMatchObject({ scope: 'crawl', site: 'docs' })
    expect(vi.mocked(api.createToken).mock.calls[0][0].name).toMatch(/^crawl docs\.trail\.dev \d{4}-\d\d-\d\d \d\d:\d\d:\d\d$/)
    const cmd = `npx trail-analytics@latest init --url ${location.origin} --site docs --token trl_abcdef123456`
    expect(card.querySelector('pre code')!.textContent).toBe(cmd)
    expect(write).toHaveBeenCalledWith(cmd)
    expect(within(card).getByText('The token is shown once. Revoke it in Settings → API tokens.')).toBeTruthy()
  })

  it('a token name fits the server’s 60 characters, however long the domain (#190)', () => {
    const at = new Date(2026, 11, 23, 9, 5, 7)
    expect(tokenName('docs.trail.dev', at)).toBe('crawl docs.trail.dev 2026-12-23 09:05:07')
    const long = tokenName(`${'preview-of-a-branch.'.repeat(4)}example.com`, at)
    expect(long).toMatch(/^crawl preview-of-a-branch\..*\.\.\. 2026-12-23 09:05:07$/)
    expect(`${long} (2)`.length).toBeLessThanOrEqual(60)
  })

  it('a 409 retries once with a (2) suffix', async () => {
    m.tokenFails = 1
    visit('/ai/funnel?site=docs')
    render(<AIScreen />)
    await flush()
    fireEvent.click(screen.getByRole('button', { name: 'Create token and copy command' }))
    await flush()
    const calls = vi.mocked(api.createToken).mock.calls
    expect(calls).toHaveLength(2)
    expect(calls[1][0].name).toBe(`${calls[0][0].name} (2)`)
  })

  it('demo mode disables the button and keeps the placeholder', async () => {
    visit('/demo/ai/funnel?site=docs')
    render(<AIScreen />)
    await flush()
    const btn = screen.getByRole('button', { name: 'Create token and copy command' }) as HTMLButtonElement
    expect(btn.disabled).toBe(true)
    expect(screen.getByText(/The demo is read-only/)).toBeTruthy()
    expect(document.querySelector('.ai-unlock pre code')!.textContent).toContain('--token <token>')
  })

  it.each([
    ['receiving', 'Receiving'],
    ['quiet', 'Nothing in the last 24 hours'],
    ['none', 'Not receiving yet'],
  ] as const)('state %s reads "%s"', async (state, text) => {
    m.setup = td.setup(state)
    m.cr = { ...td.crawlers(), configured: false }
    visit('/ai/crawlers?site=docs')
    render(<AIScreen />)
    await flush()
    expect(screen.getByText(text)).toBeTruthy()
    if (state === 'none') expect(screen.getByText(/Crawlers visit irregularly; the first request can take hours/)).toBeTruthy()
  })

  it('polls every 10 s while nothing has arrived, and stops once receiving', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    visit('/ai/funnel?site=docs')
    render(<AIScreen />)
    await act(async () => void (await vi.advanceTimersByTimeAsync(50)))
    const n0 = vi.mocked(api.aiSetup).mock.calls.length
    await act(async () => void (await vi.advanceTimersByTimeAsync(SETUP_POLL_MS + 10)))
    expect(vi.mocked(api.aiSetup).mock.calls.length).toBe(n0 + 1)
    m.setup = td.setup('receiving')
    await act(async () => void (await vi.advanceTimersByTimeAsync(SETUP_POLL_MS + 10)))
    const n1 = vi.mocked(api.aiSetup).mock.calls.length
    expect(screen.getByText('Receiving')).toBeTruthy()
    await act(async () => void (await vi.advanceTimersByTimeAsync(3 * SETUP_POLL_MS)))
    expect(vi.mocked(api.aiSetup).mock.calls.length).toBe(n1)
  })
})

describe('Agents tab', () => {
  it('renders the counts, the cards and both tables', async () => {
    visit('/ai/agents?site=demo')
    render(<AIScreen />)
    await flush()
    expect(screen.getByText('Agent sessions')).toBeTruthy()
    expect(screen.getAllByText('42').length).toBeGreaterThan(0)
    expect(screen.getByText('71%')).toBeTruthy() // 30 of 42 verified
    expect(screen.getByText('30 of 42 sessions')).toBeTruthy()
    expect(screen.getByText(/They are left out of visitor numbers/)).toBeTruthy()
    expect(await screen.findByRole('table', { name: 'Latest agent sessions' })).toBeTruthy()
    expect(await screen.findByRole('table', { name: 'Pages agents viewed' })).toBeTruthy()
    expect(screen.getByText(/Lists updated 3 h ago/)).toBeTruthy()
    expect(screen.getByText(/Perplexity Comet or Claude in Chrome/)).toBeTruthy()
  })

  it('actor=all says agents are counted as visitors', async () => {
    visit('/ai/agents?site=demo&actor=all')
    render(<AIScreen />)
    await flush()
    expect(screen.getByText(/They are counted as visitors right now/)).toBeTruthy()
  })

  it('the lists line is about the lists that recognise agents, and names the missing ones', () => {
    const at = Date.now() - 1000
    const list = (name: string, ok: boolean, fetchedAt: number | null = ok ? at : null) => ({ name, kind: name.endsWith('-keys') ? 'keys' : 'ip', fetchedAt, entries: ok ? 9 : 0, ok }) as const
    const line = (...lists: ReturnType<typeof list>[]) => listsLine({ ...td.setup('receiving'), lists })
    const crawlers = [list('openai-gptbot', true), list('perplexity-bot', true)]
    const all = ['anthropic-sail', 'google-agents', 'openai-keys', 'google-keys']
    // A firewall that lets openai.com and perplexity.ai through, but none of the agents' operators.
    expect(line(...crawlers, ...all.map((n) => list(n, false)))).toBe('Lists unavailable: agents are identified by user agent only.')
    expect(line(...crawlers, list('google-agents', true), list('anthropic-sail', false), list('openai-keys', false), list('google-keys', true))).toBe(
      'Lists updated just now. Not available: Claude agent’s IP list, ChatGPT agent’s signing keys.',
    )
    // A copy too old to use carries its date but is not ok.
    expect(line(list('google-agents', true), list('anthropic-sail', false, at - 9 * 86_400_000))).toBe('Lists updated just now. Not available: Claude agent’s IP list.')
    // The crawler lists do not matter here.
    expect(line(list('openai-gptbot', false), ...all.map((n) => list(n, true)))).toBe('Lists updated just now.')
    expect(line(...all.map((n) => list(n, true)), list('google-agents', true, at - 3 * 86_400_000))).toBe('Lists updated 3 days ago.')
  })

  it('lists unavailable: identified by user agent only', async () => {
    m.setup = { ...td.setup('receiving'), lists: [{ name: 'google-agents', kind: 'ip', fetchedAt: null, entries: 0, ok: false }] }
    visit('/ai/agents?site=demo')
    render(<AIScreen />)
    await flush()
    expect(screen.getByText(/Lists unavailable: agents are identified by user agent only/)).toBeTruthy()
  })

  it('a latest row opens the journey at that session', async () => {
    visit('/ai/agents?site=demo')
    render(<AIScreen />)
    const t = await screen.findByRole('table', { name: 'Latest agent sessions' })
    const row = await within(t).findByRole('button', { description: /^Claude agent, .*Open the journey$/ })
    fireEvent.click(row)
    expect(current().sheet).toEqual({ kind: 'journey', person: 'pa1', session: 's-a1' })
    expect(decodeURIComponent(location.search)).toContain('v=pa1~s-a1')
  })

  it('empty: "No AI agents" with the explanation', async () => {
    m.ag = td.emptyAgents()
    visit('/ai/agents?site=demo')
    render(<AIScreen />)
    await flush()
    expect(screen.getByText('No AI agents in the last 30 days')).toBeTruthy()
    expect(screen.getByText(/Nothing to set up/)).toBeTruthy()
    expect(document.body.textContent).not.toMatch(/NaN|Infinity/)
  })
})

describe('AgentBadge', () => {
  it.each([
    ['sig', 'Verified', 'Signed request (Web Bot Auth)'],
    ['relay', 'Verified', 'Signed request seen by your server hook'],
    ['ip', 'Verified', 'IP in Anthropic’s published list'],
    ['ua', 'Claimed', 'User agent only; not verified'],
  ] as const)('%s → %s', (via, name, tip) => {
    render(<AgentBadge via={via} provider="Anthropic" />)
    expect(screen.getByText(name)).toBeTruthy()
    expect(document.querySelector('[data-tip]')!.getAttribute('data-tip')).toBe(tip)
    expect(document.querySelector('.sr-only')!.textContent).toBe(`: ${tip}`)
  })
})
