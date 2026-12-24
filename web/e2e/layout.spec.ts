/* Layout that only a real browser can check: nothing is cut off, covered or pushed out, at every width the bugs
 * were seen at (#203, #205, #206, #207, #208). Answers are changed on the way to the page, so the long values are
 * there without more seed data. */
import { expect, test } from './fixtures'
import type { Page } from '@playwright/test'

const patch = (page: Page, glob: string, f: (body: any) => any) =>
  page.route(glob, async (r) => {
    const response = await r.fetch()
    await r.fulfill({ response, json: f(await response.json()) })
  })

test('the KPI strip shows every digit of large amounts at every width (#203)', async ({ app }) => {
  test.slow()
  let minor = 0
  await patch(app.page, '**/api/stats?*', (s) => ({ ...s, revenueMinor: minor }))
  for (const [amount, text] of [[12_356_850, '$123,568.50'], [123_456_750, '$1,234,567.50']] as const) {
    minor = amount
    for (const width of [390, 768, 1181, 1280, 1281, 1440]) {
      await app.page.setViewportSize({ width, height: 900 })
      await app.goto('/?site=demo')
      const tile = app.kpi('Net revenue')
      await expect(tile.locator('[data-kpi-value]')).toHaveText(text)
      const room = await app.page.locator('.kpi').evaluateAll((tiles) =>
        Math.min(...tiles.map((t) => {
          const r = document.createRange()
          r.selectNodeContents(t.querySelector('[data-kpi-value]')!)
          return t.getBoundingClientRect().right - parseFloat(getComputedStyle(t).paddingRight) - r.getBoundingClientRect().right
        })),
      )
      expect(room, `${text} at ${width}px`).toBeGreaterThanOrEqual(0)
    }
  }
})

test('a tile of Revenue shows every digit on a phone (#203)', async ({ app }) => {
  await patch(app.page, '**/api/revenue?*', (r) => ({ ...r, currency: 'JPY', cur: { ...r.cur, netMinor: 1_234_555_000 } }))
  await app.page.setViewportSize({ width: 390, height: 844 })
  await app.goto('/revenue?site=demo')
  const v = app.page.locator('.stat-strip .v').first()
  await expect(v).toHaveText('¥12,345,550')
  expect(await v.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0)
})

test('the header controls stay inside the header (#205)', async ({ app }) => {
  await app.goto('/conversions/goals?site=docs&range=mtd')
  for (const width of [390, 641, 683, 720, 768, 961, 1024, 1440]) {
    await app.page.setViewportSize({ width, height: 800 })
    const share = await app.page.getByRole('button', { name: 'Share link' }).boundingBox()
    const range = await app.page.locator('.range-btn').boundingBox()
    expect(share!.x + share!.width, `at ${width}px`).toBeLessThanOrEqual(width - 11)
    expect(range!.x + range!.width, `at ${width}px`).toBeLessThan(share!.x)
    expect(await app.page.locator('.range-btn').evaluate((e) => e.scrollWidth <= e.clientWidth), `range label at ${width}px`).toBe(true)
  }
})

/** Pairs of cells that share pixels in any row, and cells that leave their row. */
const collisions = (page: Page, row: string, cells: string[]) =>
  page.locator(row).evaluateAll((rows, names) => {
    const bad = new Set<string>()
    for (const el of rows) {
      const box = el.getBoundingClientRect()
      const at = names
        .map((n) => [n, el.querySelector(n)] as const)
        .filter(([, e]) => e && getComputedStyle(e).display !== 'none')
        .map(([n, e]) => [n, e!.getBoundingClientRect()] as const)
      at.forEach(([n, a], i) => {
        if (a.right > box.right + 1 || a.width < 1) bad.add(`${n} leaves the row`)
        for (const [m, b] of at.slice(i + 1)) if (a.left < b.right - 1 && b.left < a.right - 1 && a.top < b.bottom - 1 && b.top < a.bottom - 1) bad.add(`${n} over ${m}`)
      })
    }
    return [...bad]
  }, cells)

test('live rows keep who, what and when apart (#206)', async ({ app }) => {
  const paths = ['/docs/guides/a-really-long-path-that-does-not-fit-on-a-phone/and-goes-on', '/']
  await patch(app.page, '**/api/live?*', (d) => ({
    ...d,
    stream: [0, 1, 2].map((i) => ({
      ts: d.asOf - i * 1000, person: `p${i}`, label: i ? `Visitor ${i}` : 'a.long.customer.address@some-company.example.com', sessionId: `s${i}`,
      type: i === 2 ? 'event' : 'pageview', path: paths[i % 2], name: i === 2 ? 'Signup' : '', country: 'IN', city: 'Pune', source: 'Google',
    })),
    streamTotal: 3,
  }))
  for (const width of [390, 720, 768, 1440]) {
    await app.page.setViewportSize({ width, height: 900 })
    await app.goto('/live?site=docs')
    await expect(app.page.locator('.ev-row')).toHaveCount(3)
    expect(await collisions(app.page, '.ev-row', ['.who2', '.what', '.ctx', '.when']), `at ${width}px`).toEqual([])
    // Who and when share the first line, beside the picture.
    const [who, when] = await Promise.all(['.who2', '.when'].map((c) => app.page.locator('.ev-row').first().locator(c).boundingBox()))
    expect(who!.x, `at ${width}px`).toBeLessThan(when!.x)
    if (width <= 720) expect(Math.abs(who!.y - when!.y), `at ${width}px`).toBeLessThan(6)
  }
})

test('a long property value leaves the visitor and the time readable (#207)', async ({ app }) => {
  await patch(app.page, '**/api/events/detail?*', (d) => ({
    ...d,
    latest: d.latest.map((o: object) => ({ ...o, props: { url: `https://docs.trail.dev/${'a-long-address/'.repeat(9)}`, plan: 'pro' } })),
  }))
  for (const width of [390, 768, 1440]) {
    await app.page.setViewportSize({ width, height: 900 })
    await app.goto('/activity/events?site=demo&evn=Signup')
    await expect(app.page.locator('.occ').first()).toBeVisible()
    expect(await collisions(app.page, '.occ', ['.who', '.prop-chips', '.when']), `at ${width}px`).toEqual([])
    expect((await app.page.locator('.occ .who').first().boundingBox())!.width, `at ${width}px`).toBeGreaterThanOrEqual(100)
  }
})

test('funnel names are whole on a phone; the switcher scrolls (#208)', async ({ app }) => {
  const names = ['Docs to signup', 'Pricing to signup', 'Landing to pricing', 'Blog to docs', 'Install to first event']
  await patch(app.page, '**/api/funnels?*', (l) => names.map((name, i) => ({ ...l[0], id: l[0].id + i, name })))
  await app.page.setViewportSize({ width: 390, height: 844 })
  await app.goto('/conversions/funnels?site=demo')
  const links = app.page.getByRole('navigation', { name: 'Funnels' }).getByRole('link')
  await expect(links).toHaveCount(names.length)
  for (const l of await links.all()) {
    const h = await l.evaluate((e) => ({ cut: e.scrollWidth - e.clientWidth, lines: e.getClientRects().length, tall: e.scrollHeight - e.clientHeight }))
    expect(h).toEqual({ cut: 0, lines: 1, tall: 0 })
  }
})

// On a phone or tablet a page wider than the window makes the browser lay out everything at that width.
test('no screen is wider than the window (#205)', async ({ app }) => {
  test.slow()
  const wide: string[] = []
  for (const path of ['/', '/live', '/acquisition', '/acquisition/campaigns', '/activity/visitors', '/activity/sessions', '/activity/events', '/activity/paths', '/conversions/goals', '/conversions/goals/1', '/conversions/funnels', '/revenue', '/ai', '/settings/sites']) {
    await app.goto(`${path}?site=demo`)
    await app.page.waitForLoadState('networkidle')
    for (const width of [390, 768, 1024, 1440]) {
      await app.page.setViewportSize({ width, height: 900 })
      const over = await app.page.evaluate(() => document.documentElement.scrollWidth - innerWidth)
      if (over > 0) wide.push(`${path} at ${width}px: ${over}px`)
    }
  }
  expect(wide).toEqual([])
})

test('phone and tablet: the open drawer fits the screen, so its last row can be tapped (#64) @phone', async ({ app }) => {
  for (const [width, height] of [[390, 844], [768, 1024]]) {
    await app.page.setViewportSize({ width, height })
    await app.goto('/?site=demo')
    await expect(app.page.locator('.wc-list li')).not.toHaveCount(0)
    await app.page.locator('#menu-btn').click()
    const side = app.page.locator('#side')
    await expect.poll(async () => (await side.boundingBox())!.x).toBe(0)
    expect(await app.page.evaluate(() => [innerWidth, innerHeight])).toEqual([width, height])
    const out = (await side.getByRole('button', { name: 'Log out' }).boundingBox())!
    expect(out.y + out.height).toBeLessThanOrEqual(height)
    // A tap that lands: it reaches the button at its place on the screen. (Logging out would end the session of the other tests.)
    expect(await app.page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.closest('button')?.getAttribute('aria-label'), [out.x + out.width / 2, out.y + out.height / 2])).toBe('Log out')
  }
})

test('phone: the environment button can be tapped above the link of the bot count (#r2-28) @phone', async ({ app }) => {
  for (const width of [360, 390]) {
    await app.page.setViewportSize({ width, height: 844 })
    await app.goto('/?site=demo&range=7d')
    await expect(app.page.getByTestId('freshness')).toContainText('bot requests left out')
    await app.page.getByRole('button', { name: /, environment$/ }).tap({ timeout: 5000 })
    await expect(app.page.getByRole('menuitemradio', { name: /^Preview/ })).toBeVisible()
  }
})
