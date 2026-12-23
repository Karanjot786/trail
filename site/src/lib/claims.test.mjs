// What the public site and the README say about the product, checked against the code that decides it.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { cta, selfhost } from '../copy/landing.ts'

const read = (path) => readFileSync(new URL('../../../' + path, import.meta.url), 'utf8')

test('every docker run on the landing page uses the published image (#326)', () => {
  // .github/workflows/docker.yml pushes ghcr.io/<repository>. A bare `trail` exists only after a local build.
  assert.match(read('.github/workflows/docker.yml'), /images: ghcr\.io\/\$\{\{ github\.repository \}\}/)
  for (const cmd of [cta.term, selfhost.deploy.docker, selfhost.term.slice(0, 2).join('\n')]) {
    assert.match(cmd, /ghcr\.io\/karanjot786\/trail(\s|$)/, cmd)
  }
})
