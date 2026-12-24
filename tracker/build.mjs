// Builds the tracker into ../internal/ingest/ (embedded by Go):
//   t.ts -> t.js (MODE full: private until consent, or data-mode)
//   t.ts -> t.p.js (MODE private: no storage code)   x.ts -> t.x.js (opt-in vitals + rage clicks)
// Fails if any file is over 2048 bytes gzipped, measured as gzip(level 9) and as
// deflateRaw(level 9) + 18 (gzip header + trailer): zlib builds differ by a few bytes,
// so the budget has to hold under both or CI on another Node version can fail.
// The size that counts is the one from the Node that CI, the release and the Dockerfile use:
// 22 from nodejs.org, which carries its own zlib. A Node that links the system zlib (Homebrew's
// does) has packed t.js 5 bytes smaller, so a file that passed there at 2047 failed in CI at 2052.
// Measure with the nodejs.org build before a size is final, and leave some bytes free.
import { build } from 'esbuild';
import { deflateRawSync, gzipSync } from 'node:zlib';
import { writeFileSync } from 'node:fs';

const LIMIT = 2048;
let fail = 0;
for (const [src, out, MODE] of [['t.ts', 't.js', 'full'], ['t.ts', 't.p.js', 'private'], ['x.ts', 't.x.js']]) {
  const [f] = (
    await build({
      entryPoints: [new URL(src, import.meta.url).pathname],
      minify: true,
      target: 'es2020',
      write: false,
      legalComments: 'none',
      define: { MODE: JSON.stringify(MODE ?? '') },
    })
  ).outputFiles;
  writeFileSync(new URL('../internal/ingest/' + out, import.meta.url), f.contents);
  const gz = Math.max(gzipSync(f.contents, { level: 9 }).length, deflateRawSync(f.contents, { level: 9 }).length + 18);
  console.log(`${out} ${f.contents.length} bytes raw, ${gz} bytes gz (limit ${LIMIT})`);
  if (gz > LIMIT) fail = console.error(`FAIL: ${out} is over the ${LIMIT} byte budget`) || 1;
}
// the zlib inside Node is named with its commit ("1.4-02826db"), a system zlib is not ("1.2.12")
if (!process.versions.zlib.includes('-')) console.warn(`note: this Node links the system zlib ${process.versions.zlib}; CI's Node 22 can pack a few bytes larger`);
process.exit(fail);
