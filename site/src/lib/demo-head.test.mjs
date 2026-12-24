import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { withPreviewTags } from './demo-head.mjs'

test('a shared demo link has a preview (#353)', () => {
  const html = withPreviewTags(readFileSync(new URL('../../../web/index.html', import.meta.url), 'utf8'), 'https://example.test')
  assert.match(html, /<title>Trail demo: a dashboard with sample data<\/title>/)
  for (const tag of [
    '<meta name="description" content="',
    '<link rel="canonical" href="https://example.test/demo" />',
    '<meta property="og:title" content="Trail demo: a dashboard with sample data" />',
    '<meta property="og:description" content="',
    '<meta property="og:url" content="https://example.test/demo" />',
    '<meta property="og:image" content="https://example.test/og.png" />',
    '<meta name="twitter:card" content="summary_large_image" />',
  ]) {
    assert.ok(html.includes(tag), tag)
  }
  assert.equal(html.match(/<title>/g).length, 1)
})

test('a page that has lost its title stops the build', () => {
  assert.throws(() => withPreviewTags('<head></head>', 'https://example.test'), /title/)
})
