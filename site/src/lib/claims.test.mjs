// What the public site and the README say about the product, checked against the code that decides it.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { gzipSync } from 'node:zlib'
import { cta, selfhost } from '../copy/landing.ts'

const read = (path) => readFileSync(new URL('../../../' + path, import.meta.url), 'utf8')

test('every docker run on the landing page uses the published image (#326)', () => {
  // .github/workflows/docker.yml pushes ghcr.io/<repository>. A bare `trail` exists only after a local build.
  assert.match(read('.github/workflows/docker.yml'), /images: ghcr\.io\/\$\{\{ github\.repository \}\}/)
  for (const cmd of [cta.term, selfhost.deploy.docker, selfhost.term.slice(0, 2).join('\n')]) {
    assert.match(cmd, /ghcr\.io\/karanjot786\/trail(\s|$)/, cmd)
  }
})

test('the tokens page lists every route that refuses API tokens (#339)', () => {
  const api = new URL('../../../internal/api/', import.meta.url)
  const routes = readdirSync(api)
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .flatMap((f) => [...read('internal/api/' + f).matchAll(/"[A-Z]+ (\/api\/[^"]+)",\s*s\.cookieOnly\(/g)].map((m) => m[1]))
  assert.ok(routes.length >= 7, routes.join())
  const doc = read('site/docs/api/tokens.md')
  for (const route of routes) {
    // "/api/shares/{id}" is documented as "/api/v1/shares".
    const path = route.replace('/api/', '/api/v1/').replace(/\/\{id\}$/, '')
    assert.ok(doc.includes('`' + path + '`'), `tokens.md does not name ${path}`)
  }
})

test('tracker sizes typed by hand match the built files (#341)', () => {
  const built = (file) => gzipSync(readFileSync(new URL('../../../internal/ingest/' + file, import.meta.url)), { level: 9 }).length
  const rows = [...read('README.md').matchAll(/^\| `(t(?:\.p|\.x)?\.js)`[^|]*\| ([\d,]+) B \|/gm)]
  assert.equal(rows.length, 3, 'the README table has one size per tracker file')
  for (const [, file, typed] of rows) {
    // zlib builds differ by a few bytes.
    assert.ok(Math.abs(Number(typed.replace(',', '')) - built(file)) <= 20, `README says ${file} is ${typed} B, it is ${built(file)} B`)
  }
  // The cost page shows the sizes measured at build time, so its prose must not carry a second set.
  assert.doesNotMatch(read('packages/trail-analytics/README.md'), /\b\d[\d,]{2,} B\b/)
  assert.deepEqual(read('site/docs/tracking/cost.md').match(/\b\d[\d,]{2,}(?= bytes| B\b)/g), ['2,048'])
})

test('a missing demo file is not answered with the demo page (#335)', () => {
  // The host serves a file that exists before it looks at rewrites. Whatever a rewrite catches is a miss,
  // and a miss under /demo/assets/ must stay a 404: the year-long cache header there matches by address.
  const { rewrites } = JSON.parse(read('site/vercel.json'))
  const toDemo = rewrites.filter((r) => r.destination === '/demo').map((r) => new RegExp(`^${r.source.replaceAll(':path*', '.*')}$`))
  const rewritten = (path) => toDemo.some((re) => re.test(path))
  for (const path of ['/demo/ai', '/demo/activity/visitors', '/demo/settings/install', '/demo/assets-guide']) {
    assert.ok(rewritten(path), `${path} must open the demo`)
  }
  for (const path of ['/demo/assets/nope.js', '/demo/assets/nope.css', '/demo/demo-data/nope.json']) {
    assert.ok(!rewritten(path), `${path} must be a 404`)
  }
})

test('the structured data names the systems a release is built for (#345)', () => {
  const targets = /TARGETS=\$\{TARGETS:-"([^"]+)"/.exec(read('scripts/build-release.sh'))[1]
  const names = { linux: 'Linux', darwin: 'macOS', freebsd: 'FreeBSD', windows: 'Windows' }
  const built = [...new Set(targets.split(' ').map((t) => names[t.split('/')[0]]))]
  assert.equal(/operatingSystem: '([^']+)'/.exec(read('site/src/pages/index.astro'))[1], built.join(', '))
})

test('the Fly.io page gives the time zone the example sets (#351)', () => {
  const tz = /TRAIL_TZ = "([^"]+)"/.exec(read('fly.toml.example'))[1]
  assert.match(read('site/docs/install/fly.md'), new RegExp(`\\| \`\\[env\\] TRAIL_TZ\` \\| \`${tz}\` \\|`))
})

test('every release tag has its changelog entry (#353)', () => {
  const headings = [...read('site/docs/changelog.md').matchAll(/^## (v\d+\.\d+\.\d+)\b/gm)].map((m) => m[1])
  assert.deepEqual(headings, ['v0.3.0', 'v0.2.0', 'v0.1.1', 'v0.1.0'])
})
