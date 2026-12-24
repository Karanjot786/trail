import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, Gone, HttpError, NotTrail, Unauthorized } from './client'

function respond(status: number, body: unknown, headers: Record<string, string> = {}) {
  const fn = vi.fn(async (_url: string, _init?: RequestInit) =>
    new Response(typeof body === 'string' ? body : JSON.stringify(body), { status, headers: { 'content-type': typeof body === 'string' ? 'text/plain' : 'application/json', ...headers } }),
  )
  vi.stubGlobal('fetch', fn)
  return fn
}
const q = new URLSearchParams({ site: 'demo', range: '7d' })

describe('client', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('builds the request from the base and query', async () => {
    const fetch = respond(200, { visitors: 1 })
    await api.stats(q)
    expect(fetch.mock.calls[0][0]).toBe('/api/stats?site=demo&range=7d')
  })
  it('adds route params without touching the caller query', async () => {
    const fetch = respond(200, { points: [] })
    await api.series(q, 'sessions', true)
    expect(fetch.mock.calls[0][0]).toBe('/api/series?site=demo&range=7d&metric=sessions&extras=1')
    expect(q.has('metric')).toBe(false)
  })
  it('maps 401 to Unauthorized', async () => {
    respond(401, 'no')
    await expect(api.stats(q)).rejects.toBeInstanceOf(Unauthorized)
  })
  it('maps 410 to Gone', async () => {
    respond(410, 'expired')
    await expect(api.stats(q)).rejects.toBeInstanceOf(Gone)
  })
  it('maps other errors to HttpError with the server text', async () => {
    respond(400, { error: 'pick a site' })
    await expect(api.funnels('all')).rejects.toMatchObject({ status: 400, message: 'pick a site' })
    await expect(api.funnels('all')).rejects.toBeInstanceOf(HttpError)
  })
  it('keeps Retry-After, which tells a conflict that ends by itself from a taken id', async () => {
    respond(409, 'still being removed', { 'Retry-After': '60' })
    await expect(api.createSite({ id: 'a', domain: 'a.com', origins: [] })).rejects.toMatchObject({ status: 409, retryAfter: '60' })
  })
  it('reads X-Total-Count for lists', async () => {
    respond(200, [{ person: 'a' }], { 'X-Total-Count': '42' })
    expect(await api.visitors(q, { limit: 1 })).toEqual({ rows: [{ person: 'a' }], total: 42 })
  })
  it('falls back to the row count and never returns a null list', async () => {
    respond(200, null)
    expect(await api.sessions(q, {})).toEqual({ rows: [], total: 0 })
  })
  // The server reads the site of a PATCH from the body and the site of a DELETE from the query (internal/api/meta.go).
  it('names the site where each goal and funnel write route reads it (#163)', async () => {
    const fetch = respond(200, { id: 7 })
    const last = () => {
      const [url, init] = fetch.mock.calls.at(-1)!
      return { url, method: init?.method, body: init?.body == null ? undefined : JSON.parse(String(init.body)) }
    }
    const goal = { name: 'Docs', kind: 'page' as const, match: '/docs' }
    const funnel = { name: 'F', windowMs: 1000, steps: [] }
    await api.updateGoal('demo', 7, goal)
    expect(last()).toEqual({ url: '/api/goals/7', method: 'PATCH', body: { site: 'demo', ...goal } })
    await api.updateFunnel('demo', 7, funnel)
    expect(last()).toEqual({ url: '/api/funnels/7', method: 'PATCH', body: { site: 'demo', ...funnel } })
    await api.deleteGoal('demo', 7)
    expect(last()).toEqual({ url: '/api/goals/7?site=demo', method: 'DELETE', body: undefined })
    await api.deleteFunnel('demo', 7)
    expect(last()).toEqual({ url: '/api/funnels/7?site=demo', method: 'DELETE', body: undefined })
  })
  it('a 200 that Trail did not write is an error, not data (#180)', async () => {
    const page = '<!doctype html><title>Sign in to the Wi-Fi</title>'
    for (const body of [page, '', '{"visitors": 1']) {
      respond(200, body)
      await expect(api.stats(q)).rejects.toBeInstanceOf(NotTrail)
      await expect(api.sites()).rejects.toBeInstanceOf(NotTrail)
      await expect(api.breakdown(q, 'path')).rejects.toBeInstanceOf(NotTrail)
    }
    respond(200, page)
    await expect(api.login('pw')).rejects.toBeInstanceOf(NotTrail)
    respond(200, {})
    await expect(api.visitors(q)).rejects.toBeInstanceOf(NotTrail) // an object where a list belongs is not "no visitors"
    await expect(api.sites()).rejects.toBeInstanceOf(NotTrail)
    for (const f of [api.goals, api.funnels, api.views]) await expect(f('demo')).rejects.toBeInstanceOf(NotTrail) // the shell reads goals and views, outside every panel
    await expect(api.shareMeta()).rejects.toBeInstanceOf(NotTrail)
  })
  it('an empty answer to a write is fine', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
    await expect(api.deleteView(3)).resolves.toBeUndefined()
    await expect(api.login('pw')).resolves.toBe(true)
  })
  it('builds export urls', () => {
    expect(api.exportUrl('/breakdown', q, 'csv')).toBe('/api/breakdown?site=demo&range=7d&format=csv')
  })
})
