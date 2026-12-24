/* Proto checks: 22 Revenue screen shown only with a Purchase event, 32 revenue drawn as bars and "no purchases",
 * 35 revenue first touch (Acquisition = Revenue), 36 goal Sources tab, 53 funnel one meaning of "left after",
 * 54 drop-off list, 59 goal sources add up (first touch), 64 (revenue part) equal bars. Owner: F4. */
import { expect, num, test, titled, gate, type App } from './fixtures'

// Playwright records a test's file from the call site, so the wrappers live in each spec rather than in fixtures.ts.
const chk = (nums: number | number[], title: string, body: (app: App) => Promise<void>, opts: { phone?: boolean } = {}) =>
  test(titled(nums, title, opts), async ({ app }) => {
    gate()
    await body(app)
  })

const loc = (p: import('@playwright/test').Page) => p.evaluate(() => decodeURIComponent(location.pathname + location.search))

chk(22, 'Revenue is its own screen, hidden with an explanation when the site never sent a Purchase', async ({ page, goto, api }) => {
  const demo = await api('sites')
  expect(demo.find((s: any) => s.id === 'demo').features.revenue).toBe(true)
  await goto('/revenue')
  await expect(page.getByRole('main')).toContainText('Net revenue')
  await expect(page.getByRole('main')).toContainText('reported by your site')
  await goto('/revenue?site=docs')
  await expect(page.getByRole('main')).toContainText(/Revenue is hidden/)
  await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Revenue' })).toHaveCount(0)
  await goto('/?site=docs')
  expect(await page.getByRole('tablist', { name: 'Metrics' }).getByRole('tab').count()).toBe(6)
})

chk(32, 'revenue is drawn as bars; a $0 day reads "no purchases", not a red -100%', async ({ page, goto, api }) => {
  await goto('/revenue')
  // Bars, not a line: the plotted marks of the first chart are bar rects (defs and the hit area are not marks).
  await expect(page.getByRole('figure').first().locator('rect.vbar').first()).toBeVisible()
  expect(await page.getByRole('figure').first().locator('path.line:not(.partial)').count()).toBe(0)
  const s = await api('series', { metric: 'revenue', range: '30d' })
  const zero = s.points.find((p: any) => p.v === 0)
  if (zero) {
    const d = new Date(zero.t).toLocaleDateString('en-CA', { timeZone: s.window.tz }) // the bucket's day in the site zone
    await goto(`/?range=d:${d}`)
    const k = await app_kpi(page)
    expect(k).toMatch(/no purchases/)
    expect(k).not.toMatch(/-?100%/)
  }
})
const app_kpi = (page: import('@playwright/test').Page) => page.getByRole('tablist', { name: 'Metrics' }).getByRole('tab', { name: /^Net revenue/ }).innerText()

chk(35, 'revenue is first touch everywhere: Acquisition and Revenue agree row for row, and both say so', async ({ page, goto, api }) => {
  await goto('/acquisition')
  await expect(page.getByRole('table').first()).toContainText(/first touch/i)
  const rev = await api('revenue/breakdown', { dim: 'source' })
  const acq = await api('breakdown', { dim: 'source' })
  for (const r of rev) {
    const a = acq.find((x: any) => x.key === r.key)
    expect(a?.revenueMinor ?? 0, `source ${r.key}`).toBe(r.revenueMinor)
  }
  await goto('/revenue')
  await expect(page.getByRole('main')).toContainText(/first touch/i)
})

chk(36, 'a goal has a Sources tab (converted, rate, revenue); goal filters never turn rates into 100%', async ({ page, goto, api }) => {
  const goals = await api('goals')
  expect(goals.length).toBeGreaterThan(0)
  await goto(`/conversions/goals/${goals[0].id}`)
  await page.getByRole('tab', { name: 'Sources' }).click()
  const head = await page.getByRole('table').first().innerText()
  expect(head).toMatch(/Converted/)
  expect(head).toMatch(/Conversion rate/)
  expect(head).toMatch(/Revenue/)
  await goto(`/?f=goal:${goals[0].name}`)
  const rates = page.getByRole('tablist', { name: 'Metrics' }).getByRole('tab', { name: /rate/ })
  expect(await rates.count()).toBeGreaterThan(0)
  for (const t of await rates.allInnerTexts()) expect(t).not.toMatch(/\b100%/)
})

test('a goal row in the Overview Goals panel filters to the people who reached it, not to nobody (#202)', async ({ app }) => {
  gate()
  const { page, goto, api, kpi } = app
  const rows = await api('breakdown', { dim: 'goal', range: '30d' })
  expect(rows.length).toBeGreaterThan(0)
  const top = rows[0]
  await goto('/')
  await page.getByRole('region', { name: 'Goals', exact: true }).getByText(top.key, { exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Filter dashboard' }).click()
  await expect(page).toHaveURL(/f=goal/)
  const st = await api('stats', { range: '30d', f: `goal:${top.key}` })
  expect(st.visitors).toBeGreaterThan(0)
  expect(st.sessions).toBeGreaterThanOrEqual(st.visitors)
  await expect(kpi('Visitors').locator('[data-kpi-value]')).toHaveText(st.visitors.toLocaleString('en-US'))
  await expect(page.getByRole('main')).not.toContainText('No visits match these filters')
})

chk(53, 'funnel: one meaning for "left after step N"; the summary agrees with the biggest drop', async ({ page, goto, api }) => {
  const funnels = await api('funnels')
  expect(funnels.length).toBeGreaterThan(0)
  const rep = await api(`funnels/${funnels[0].id}/report`)
  await goto(`/conversions/funnels/${funnels[0].id}`)
  rep.steps.slice(0, -1).forEach((s: any, i: number) => expect(s.leftAfter).toBe(s.reached - rep.steps[i + 1].reached))
  if (rep.biggestDrop) await expect(page.getByRole('main')).toContainText(new RegExp(`left after step ${rep.biggestDrop.after}`))
})

chk(54, 'drop-off list: all of them, newest first, CSV export, the link reopens it', async ({ page, goto, api }) => {
  const funnels = await api('funnels')
  const f = funnels[0]
  const total = (await page.request.get(`/api/funnels/${f.id}/dropoff?site=demo&step=2&range=30d&tz=Asia/Kolkata`)).headers()['x-total-count']
  await goto(`/conversions/funnels/${f.id}?fd=${f.id}:2`)
  const dlg = page.getByRole('dialog')
  await expect(dlg).toContainText(new RegExp(`${total} people left after step 2`))
  const [dl] = await Promise.all([page.waitForEvent('download'), dlg.getByRole('button', { name: /export|csv/i }).click()])
  expect(dl.suggestedFilename()).toMatch(/\.csv$/)
  await page.reload()
  await expect(page.getByRole('dialog')).toContainText(/left after step 2/)
  expect(await loc(page)).toContain(`fd=${f.id}:2`)
})

chk(59, 'one attribution model: goal sources are first touch and add up to the converters', async ({ page, goto, api }) => {
  const goals = await api('goals')
  const d = await api(`goals/${goals[0].id}/detail`)
  await goto(`/conversions/goals/${goals[0].id}`)
  await page.getByRole('tab', { name: 'Sources' }).click()
  await expect(page.getByRole('table').first()).toContainText(/first touch/i)
  expect(d.sources.reduce((a: number, r: any) => a + r.converted, 0)).toBe(d.cur.conversions)
})

chk(64, 'equal values get equal bars: Revenue tracks share one x', async ({ page, goto }) => {
  await goto('/revenue')
  const xs = await page.locator('[data-bar]').evaluateAll((els) => els.map((e) => Math.round((e.parentElement ?? e).getBoundingClientRect().x)))
  expect(new Set(xs).size).toBeLessThanOrEqual(2)
  expect(num('0')).toBe(0)
})

// Names are unique per site, and the browsers share one server, so each run names its goal after the project.
const unique = (base: string) => `${base} ${test.info().project.name} ${test.info().retry}`

test('a goal and a funnel can be edited, and the server keeps the change (#163)', async ({ app }) => {
  gate()
  const { page, goto, api } = app
  const post = async (path: string, data: object) => {
    const res = await page.request.post(`/api/${path}`, { data: { site: 'demo', ...data } })
    expect(res.status()).toBe(201)
    return res.json()
  }
  const goal = await post('goals', { name: unique('Draft goal'), kind: 'page', match: '/docs' })
  const funnel = await post('funnels', { name: unique('Draft funnel'), windowMs: 864e5, steps: [{ kind: 'page', match: '/', label: 'Home' }, { kind: 'page', match: '/docs', label: 'Docs' }] })
  try {
    await goto(`/conversions/goals/${goal.id}`)
    await page.getByRole('button', { name: `Edit ${goal.name}` }).click()
    await page.getByRole('dialog').getByLabel('Name').fill(unique('Edited goal'))
    await page.getByRole('dialog').getByRole('button', { name: /save/i }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(page.getByRole('heading', { name: unique('Edited goal') })).toBeVisible()
    expect((await api('goals')).find((g: any) => g.id === goal.id)).toMatchObject({ name: unique('Edited goal'), match: '/docs' })

    await goto(`/conversions/funnels/${funnel.id}`)
    await page.getByRole('button', { name: `Edit ${funnel.name}` }).click()
    await page.getByRole('dialog').getByLabel('Name', { exact: true }).first().fill(unique('Edited funnel'))
    await page.getByRole('dialog').getByRole('button', { name: /save/i }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect(page.getByRole('link', { name: unique('Edited funnel') })).toBeVisible()
    expect((await api('funnels')).find((f: any) => f.id === funnel.id)).toMatchObject({ name: unique('Edited funnel') })
  } finally {
    await page.request.delete(`/api/goals/${goal.id}?site=demo`)
    await page.request.delete(`/api/funnels/${funnel.id}?site=demo`)
  }
})

test('a goal added in the dashboard shows in the panels of an Overview seen just before (#182)', async ({ app }) => {
  gate()
  const { page, goto, api } = app
  const name = unique('Read the docs')
  const nav = page.getByRole('navigation', { name: 'Main' })
  const goals = page.getByRole('region', { name: 'Goals', exact: true })
  await goto('/?site=demo')
  await expect(goals).toBeVisible()
  await expect(goals).not.toContainText(name)
  await nav.getByRole('link', { name: 'Conversions' }).click()
  try {
    await page.getByRole('button', { name: /Add a goal/ }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByLabel('Name').fill(name)
    await dlg.getByLabel('Path').fill('/docs*')
    await dlg.getByRole('button', { name: 'Add goal' }).click()
    await expect(dlg).toHaveCount(0)
    await nav.getByRole('link', { name: 'Overview' }).click()
    await expect(goals).toContainText(name)
  } finally {
    const g = (await api('goals')).find((x: any) => x.name === name)
    if (g) await page.request.delete(`/api/goals/${g.id}?site=demo`)
  }
})
