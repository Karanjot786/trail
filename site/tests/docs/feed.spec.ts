// The changelog feed, read from the build.
import { test, expect } from '@playwright/test'
import { existsSync, readFileSync } from 'node:fs'

const O = 'https://trail.karanjot.co.in'
const read = (f: string) => readFileSync(f, 'utf8')

test('every changelog feed item points at a heading that exists (#343)', () => {
  const xml = read('dist/changelog.xml')
  const links = [...xml.matchAll(/<item>[\s\S]*?<link>([^<]+)<\/link>/g)].map((m) => m[1])
  expect(links.length).toBeGreaterThanOrEqual(5)
  const page = read('dist/docs/changelog.html')
  for (const link of links) {
    const [url, id] = link.split('#')
    expect(url, link).toBe(`${O}/docs/changelog`)
    expect(page, link).toContain(`id="${id}"`)
    expect(xml, link).toContain(`<guid isPermaLink="true">${link}</guid>`)
  }
})
