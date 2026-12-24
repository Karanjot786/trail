import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import type { PluginOption } from 'vite'
import llmstxt from 'vitepress-plugin-llms'
import { SITE_URL } from './site'
import { sizes } from '../../src/lib/numbers'

export function llms(): PluginOption[] {
  return [
    llmstxt({
      domain: SITE_URL,
      title: 'Trail',
      description: 'Self-hosted web analytics: a tracker under 2 KB, one Go binary, SQLite, private until the visitor says yes.',
      injectLLMHint: false,
    }),
  ] as PluginOption[]
}

/**
 * The plugin copies page bodies as written, where "/install/docker" means a page under /docs and images are
 * paths inside the repository. Makes both full addresses, and writes the tracker sizes where the page has a
 * Vue table (the cost page marks the place with TRAILCOSTTABLE). Run after the build.
 */
export function finishLlmsFiles(outDir: string): void {
  const all = readdirSync(outDir, { recursive: true }) as string[]
  const assets = all.filter((f) => f.startsWith('assets/'))
  const isPage = (path: string) => !!path && (existsSync(join(outDir, `${path}.html`)) || existsSync(join(outDir, path, 'index.html')))
  const bytes = (n?: number) => (n ? `${n.toLocaleString('en-US')} B` : 'not built')
  const table = [
    '| File | Gzipped |',
    '| --- | --- |',
    `| \`t.p.js\` | ${bytes(sizes.private)} |`,
    `| \`t.js\` | ${bytes(sizes.full)} |`,
    `| \`t.x.js\` | ${bytes(sizes.extras)} |`,
  ].join('\n')

  for (const f of all.filter((f) => f.endsWith('.md') || f === 'llms-full.txt')) {
    const file = join(outDir, f)
    const text = readFileSync(file, 'utf8')
    const out = text
      .replace(/\]\((?:\.\.\/)+src\/assets\/([^)\s]+)\.(\w+)\)/g, (link, name, ext) => {
        const built = assets.find((a) => a.startsWith(`assets/${name}.`) && a.endsWith(`.${ext}`))
        return built ? `](${SITE_URL}/docs/${built})` : link
      })
      // A docs page gets the /docs prefix; "/changelog.xml" is a file at the root of the site.
      .replace(/\]\(\/([^)\s#?]*)([^)\s]*)\)/g, (_, path: string, rest: string) => {
        const page = path.replace(/\/$/, '')
        return `](${SITE_URL}${isPage(page) ? '/docs' : ''}/${isPage(page) ? page : path}${rest})`
      })
      .replace('TRAILCOSTTABLE', table)
    if (out !== text) writeFileSync(file, out)
  }
}
