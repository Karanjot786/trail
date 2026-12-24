import { test, expect } from '@playwright/test'
import { existsSync, readdirSync, readFileSync } from 'node:fs'

const O = 'https://trail.karanjot.co.in'
const files = (readdirSync('dist/docs', { recursive: true }) as string[])
  .filter((f) => f.endsWith('.md') || f === 'llms.txt' || f === 'llms-full.txt')
  .map((f) => `dist/docs/${f}`)

/** The built file a URL under the site origin is served from (cleanUrls), or undefined. */
const served = (path: string) =>
  path === '/demo' || // built by scripts/demo.mjs, which build:site leaves out
  [`dist${path}`, `dist${path}.html`, `dist${path}/index.html`].find((f) => /\.\w+$/.test(f) && existsSync(f))

test('every link in the AI-readable docs resolves', () => {
  expect(files.length).toBeGreaterThan(40)
  const broken: string[] = []
  let docsLinks = 0
  for (const f of files) {
    const text = readFileSync(f, 'utf8').replace(/^```[\s\S]*?^```/gm, '') // code samples are not links
    for (const [, url] of text.matchAll(/\]\(([^)\s]+)\)/g)) {
      if (url.startsWith('#')) continue
      if (/^https?:/.test(url) && !url.startsWith(O)) continue
      if (url.startsWith(O) && served(new URL(url).pathname)) {
        docsLinks++
        continue
      }
      broken.push(`${f}: ${url}`)
    }
  }
  expect(broken).toEqual([])
  expect(docsLinks).toBeGreaterThan(200)
})

test('the markdown twin of the cost page has the sizes the page shows', async ({ page }) => {
  await page.goto('/docs/tracking/cost')
  const sizes = await page.locator('.vp-doc table').first().locator('tbody td:last-child').allInnerTexts()
  expect(sizes).toHaveLength(3)
  for (const f of ['dist/docs/tracking/cost.md', 'dist/docs/llms-full.txt']) {
    const md = readFileSync(f, 'utf8')
    for (const s of sizes) expect(md, f).toContain(s)
    expect(md, f).not.toContain('TRAILCOSTTABLE')
  }
  await expect(page.locator('.vp-doc')).not.toContainText('TRAILCOSTTABLE')
})
