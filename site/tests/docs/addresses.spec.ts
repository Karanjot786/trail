// The addresses the public site hands to search engines, readers and assistants. Read from the build.
import { test, expect } from '@playwright/test'
import { existsSync, readdirSync, readFileSync } from 'node:fs'

const O = 'https://trail.karanjot.co.in'
const read = (f: string) => readFileSync(f, 'utf8')
const pages = (readdirSync('dist/docs', { recursive: true }) as string[])
  .filter((f) => f.endsWith('.html') && f !== '404.html')
  .map((f) => `dist/docs/${f}`)
/** vercel.json has trailingSlash: false, so every address but "/" that ends in a slash redirects. */
const redirects = (address: string) => {
  const path = address.split(/[?#]/)[0]
  return path.length > 1 && path.endsWith('/')
}

test('no sitemap entry or in-site link redirects (#344)', () => {
  const bad: string[] = []
  for (const [, url] of read('dist/docs/sitemap.xml').matchAll(/<loc>([^<]+)<\/loc>/g)) {
    if (redirects(url.replace(O, '') || '/')) bad.push(`sitemap: ${url}`)
  }
  for (const f of [...pages, 'dist/index.html']) {
    for (const [, href] of read(f).matchAll(/<a\s[^>]*href="([^"]*)"/g)) {
      if ((href.startsWith('/') || href.startsWith(O)) && redirects(href.replace(O, ''))) bad.push(`${f}: ${href}`)
    }
  }
  for (const [, url] of read('../README.md').matchAll(/\]\((https:\/\/trail\.karanjot\.co\.in[^)]*)\)/g)) {
    if (redirects(url.replace(O, ''))) bad.push(`README.md: ${url}`)
  }
  expect([...new Set(bad)]).toEqual([])
})

test('every page offers one markdown copy, and it exists (#332)', () => {
  const bad: string[] = []
  for (const f of pages) {
    const hrefs = [...read(f).matchAll(/<link[^>]*>/g)]
      .map((m) => m[0])
      .filter((l) => l.includes('type="text/markdown"'))
      .map((l) => /href="([^"]*)"/.exec(l)![1])
    // The docs home is a set of cards, with no markdown copy.
    const want = f === 'dist/docs/index.html' ? 0 : 1
    if (hrefs.length !== want) bad.push(`${f}: ${hrefs.join(' ') || 'none'}`)
    for (const h of hrefs) if (!existsSync(`dist${h}`)) bad.push(`${f}: ${h} is missing`)
  }
  expect(bad).toEqual([])
})

test('Copy page and the assistant links work on the Self-hosting page (#332)', async ({ page, context, browserName }) => {
  test.skip(browserName !== 'chromium', 'reads the clipboard')
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.goto('/docs/install')
  await expect(page.locator('h1')).toHaveText('Self-hosting')
  await page.getByRole('button', { name: 'Copy page' }).click()
  await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('# Self-hosting')
  await page.getByRole('button', { name: 'More copy options' }).click()
  const ask = await page.getByRole('menuitem', { name: 'Open in Claude' }).getAttribute('href')
  expect(decodeURIComponent(ask!)).toContain(`${O}/docs/install.md `)
  await expect(page.locator('.PageHeader .crumbs li').first()).toHaveText('Install')
})

test('the Self-hosting page keeps its place in the sidebar and its source link', async ({ page }) => {
  await page.goto('/docs/quickstart')
  await page.locator('.VPSidebar a', { hasText: 'Self-hosting' }).click()
  await expect(page).toHaveURL(/\/docs\/install$/)
  await expect(page.locator('h1')).toHaveText('Self-hosting')
  await page.reload()
  await expect(page.locator('h1')).toHaveText('Self-hosting')
  await expect(page.locator('.VPSidebarItem.is-active .VPLink').filter({ hasText: 'Self-hosting' })).toHaveCount(1)
  await expect(page.getByRole('link', { name: 'Edit this page on GitHub' })).toHaveAttribute('href', /\/site\/docs\/install\/index\.md$/)
})
