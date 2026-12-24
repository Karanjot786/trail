import { test, expect, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'

// The host answers every unknown URL with dist/404.html and status 404 (Vercel does;
// `serve` does too, but the route below keeps the test independent of it).
async function open404(page: Page, path: string, base: string) {
  const loads: string[] = []
  page.on('request', (r) => {
    if (r.isNavigationRequest() && r.frame() === page.mainFrame()) loads.push(new URL(r.url()).pathname)
  })
  // Nothing may leave for another host: "//example.com" is a path here, not an address.
  await page.route((u) => u.host !== new URL(base).host, (route) => route.abort())
  await page.route(
    (u) => u.pathname === path,
    (route) => route.fulfill({ status: 404, contentType: 'text/html', body: readFileSync('dist/404.html', 'utf8') }),
  )
  await page.goto(base + path) // not goto(path): "//x" would resolve to the host x
  await expect(page.locator('.NotFound')).toBeVisible()
  await page.waitForTimeout(1500)
  return loads
}

for (const path of ['/nope', '/changelog', '/tracking/privacy', '/404', '/docs/nope', '//example.com']) {
  test(`unknown URL ${path} shows the 404 page and loads once`, async ({ page, baseURL }) => {
    const loads = await open404(page, path, baseURL!)
    expect(loads).toHaveLength(1)
    expect(new URL(page.url()).pathname).toBe(path)
  })
}

test('the 404 page outside /docs still leaves for the landing page and the docs', async ({ page, baseURL }) => {
  await open404(page, '/nope', baseURL!)
  await page.locator('.NotFound a').first().click()
  await expect(page).not.toHaveURL(/\/nope/)
  await expect(page.locator('h1')).toBeVisible()
})
