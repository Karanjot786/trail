import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import net from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

/** Runs lighthouse.mjs with a stand-in for npx: run n fails when `crash` (a shell test on $n) holds, else reports `score`. */
async function run(crash, score) {
  const dir = mkdtempSync(join(tmpdir(), 'trail-lh-'))
  writeFileSync(join(dir, 'npx'), `#!/bin/sh
n=$(($(cat "${dir}/n" 2>/dev/null || echo 0) + 1)); echo $n >"${dir}/n"
if ${crash}; then echo "Unable to connect to Chrome" >&2; exit 1; fi
echo '{"categories":{"performance":{"score":1},"accessibility":{"score":${score}},"best-practices":{"score":1},"seo":{"score":1}}}'
`, { mode: 0o755 })
  const site = net.createServer().listen(0, '127.0.0.1') // the port is taken, so the script starts no server of its own
  await new Promise((r) => site.once('listening', r))
  const p = spawn(process.execPath, [fileURLToPath(new URL('lighthouse.mjs', import.meta.url)), '--ci'], {
    env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, TRAIL_PORT: String(site.address().port) }, stdio: 'ignore',
  })
  const code = await new Promise((r) => p.once('exit', r))
  site.close()
  return { code, runs: Number(readFileSync(join(dir, 'n'), 'utf8')) }
}

test('a Chrome that fails to start once is tried again', async () => {
  assert.deepEqual(await run('[ $((n % 2)) = 1 ]', 1), { code: 0, runs: 12 })
})
test('a second failure in a row fails the run', async () => {
  assert.deepEqual(await run('true', 1), { code: 1, runs: 2 })
})
test('a low score is not tried again', async () => {
  assert.deepEqual(await run('false', 0.5), { code: 1, runs: 6 })
})
