// What the public site and the README say about the product, checked against the code that decides it.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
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
