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
