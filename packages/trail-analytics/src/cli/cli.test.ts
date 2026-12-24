// @vitest-environment node
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { detect } from './detect';
import { renderDiff } from './diff';
import { main, type Io } from './index';
import { spawnOptions } from './apply';
import { nodeFs, plan } from './plan';

const FIX = resolve(__dirname, '../../test/fixtures');
const TOKEN = 'tk_live_0123456789abcdefWXYZ';
const ARGS = ['init', '--url', 'https://trail.example.com', '--site', 'shop', '--token', TOKEN];
const dirs: string[] = [];

function fixture(name: string): string {
  const d = mkdtempSync(join(tmpdir(), `trail-init-${name}-`));
  cpSync(join(FIX, name), d, { recursive: true });
  dirs.push(d);
  return d;
}
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

const okFetch = (async (u: any) => new Response('', { status: String(u).includes('/_t/t.js') ? 200 : 202 })) as unknown as typeof fetch;

function io(over: Partial<Io> = {}) {
  const out: string[] = [];
  const err: string[] = [];
  const spawn = vi.fn(async () => 0);
  const base: Io = {
    stdout: (s) => out.push(s),
    stderr: (s) => err.push(s),
    isTTY: false,
    ask: async () => false,
    spawn,
    gitIgnored: () => undefined,
    gitTracked: () => false,
    env: {},
    readStdin: async () => '',
    askSecret: async () => '',
    pmVersion: () => undefined,
    fetch: okFetch,
  };
  return { io: { ...base, ...over }, out, err, spawn, text: () => out.join('') + err.join('') };
}

const read = (d: string, p: string) => readFileSync(join(d, p), 'utf8');
const run = (d: string, extra: string[] = [], o = io()) => main([...ARGS, '--cwd', d, ...extra], o.io).then((code) => ({ code, ...o }));

const URL_FLAGS = ['init', '--url', 'https://trail.example.com', '--site', 'shop'];
const runNoToken = (d: string, extra: string[] = [], o = io()) => main([...URL_FLAGS, '--cwd', d, ...extra], o.io).then((code) => ({ code, ...o }));

const hook = (name: 'proxy' | 'middleware', ts: boolean) =>
  [
    ...(ts ? ["import type { NextFetchEvent, NextRequest } from 'next/server';"] : []),
    "import trail from 'trail-analytics/next/proxy';",
    '',
    "// Reports AI crawlers to Trail and serves /t/t.js and /t/e first-party (signed, with your host's edge geo).",
    `export ${name === 'proxy' ? 'default ' : ''}function ${name}(${ts ? 'req: NextRequest, event: NextFetchEvent' : 'req, event'}) {`,
    '  return trail(req, event);',
    '}',
    '',
    "export const config = { matcher: ['/((?!_next/static|_next/image).*)'] };",
    '',
  ].join('\n');

describe('init', () => {
  it('TestInitNext16Fresh', async () => {
    const d = fixture('next16-app');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    expect(read(d, 'proxy.ts')).toBe(hook('proxy', true));
    expect(existsSync(join(d, 'middleware.ts'))).toBe(false);
    const layout = read(d, 'app/layout.tsx');
    expect(layout).toContain("import { Analytics } from 'trail-analytics/next';\n\nexport const metadata");
    expect(layout).toContain('        {children}\n        <Analytics site="shop" src="/t/t.js" api="/t/e" />\n      </body>');
    expect(read(d, '.env.local')).toBe(`TRAIL_URL=https://trail.example.com\nTRAIL_SITE=shop\nTRAIL_CRAWL_TOKEN=${TOKEN}\n`);
    expect(r.text()).toContain('+++ b/proxy.ts');
    expect(r.text()).toContain('Done.');
  });

  it('TestInitNext15Middleware', async () => {
    const d = fixture('next15-app');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    expect(read(d, 'middleware.ts')).toBe(hook('middleware', true));
    expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
  });

  it('TestInitNext16SrcJs', async () => {
    const d = fixture('next16-src-js');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    expect(read(d, 'src/proxy.js')).toBe(hook('proxy', false));
    const layout = read(d, 'src/app/layout.jsx');
    expect(layout).toContain("import './globals.css'\nimport { Analytics } from 'trail-analytics/next'\n");
    expect(layout).toContain('<body>{children}<Analytics site="shop" src="/t/t.js" api="/t/e" /></body>');
    expect(r.spawn).not.toHaveBeenCalled();
  });

  it('TestInitWrapsExistingProxy', async () => {
    const d = fixture('next16-existing-proxy');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    const after = read(d, 'proxy.ts');
    expect(after).toContain('export default withTrail(proxy);');
    expect(after).toContain("import { withTrail } from 'trail-analytics/next/proxy';");
    expect(after).toContain('function proxy(req: NextRequest) {');
    expect(after).not.toContain('config');
  });

  it('TestInitPagesRouterManual', async () => {
    const d = fixture('next15-pages');
    const before = read(d, 'pages/_app.tsx');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(2);
    expect(read(d, 'pages/_app.tsx')).toBe(before);
    expect(read(d, 'middleware.ts')).toBe(hook('middleware', true));
    expect(r.text()).toContain('pages/_app');
    expect(r.text()).toContain('<Analytics site="shop" src="/t/t.js" api="/t/e" />');
  });

  it('accepts a Pages Router project whose _app renders the tag', async () => {
    const app = (tag: string, from = 'react') => `import { Analytics } from 'trail-analytics/${from}';\nexport default function App({ Component, pageProps }) { return <><Component {...pageProps} />${tag}</>; }\n`;
    const d = fixture('next15-pages');
    writeFileSync(join(d, 'pages/_app.tsx'), app('<Analytics site="shop" src="/t/t.js" api="/t/e" />'));
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    expect(r.text()).not.toContain('Manual step');
    expect((await run(d, ['--yes', '--no-install'])).text()).toContain('already set up here');
    // Imported but not rendered, or without the proxy's path: nothing is recorded, so the step stays.
    for (const tag of ['', '<Analytics site="shop" />', '<Analytics site="other" src="/t/t.js" />']) {
      writeFileSync(join(d, 'pages/_app.tsx'), app(tag));
      const open = await run(d, ['--yes', '--no-install']);
      expect(open.code).toBe(2);
      expect(open.text()).toContain('Manual step');
    }
  });

  // `ok`: the page really loads Trail.
  const APP = (imports: string, tag: string) => `${imports}export default function App({ Component, pageProps }) { return <><Component {...pageProps} />${tag}</>; }\n`;
  const REACT = "import { Analytics } from 'trail-analytics/react';\n";
  const APPS: [string, boolean, string][] = [
    ['a commented-out import and tag', false, APP(`// ${REACT}`, "{/* <Analytics site='shop' src='/t/t.js' api='/t/e' /> */}")],
    ['an import with a commented-out tag', false, APP(REACT, '{/* <Analytics site="shop" src="/t/t.js" /> */}')],
    ['a commented-out script', false, APP('', "{/* <script defer src='/t/t.js' data-site='shop'></script> */}")],
    ['a commented-out script next to another component', false, APP(REACT, '{/* <script defer src="/t/t.js" data-site="shop" /> */}')],
    ['a commented-out dynamic import', false, APP("// const { Analytics } = require('trail-analytics/react');\n", '')],
    ['the package name in a string', false, APP("const Analytics = 'trail-analytics/react';\n", '')],
    ['a dynamic import of something else', false, APP("import('trail-analytics').then((m) => m.track('x'));\n", '')],
    ['a script for another site', false, APP('', '<script defer src="/t/t.js" data-site="other" />')],
    ['a script at a path the proxy does not serve', false, APP('', '<script defer src="/docs/t/t.js" data-site="shop" />')],
    ['a file that does not parse', false, `${APP('', '{/* <script defer src="/t/t.js" data-site="shop" /> */}')}}`],
    ['a script', true, APP('', '<script defer src="/t/t.js" data-site="shop" data-api="/t/e" />')],
    ['a script with expressions', true, APP("import Script from 'next/script';\n", '<Script src={`${process.env.BASE}/t/t.js`} data-site={process.env.SITE} />')],
    ['a script from Trail itself', true, APP('', '<script defer src="https://trail.example.com/_t/t.js" data-site="shop" data-api="https://trail.example.com/_t/e" />')],
    ['next/dynamic', true, APP("import dynamic from 'next/dynamic';\nconst Trail = dynamic(() => import('trail-analytics/react').then((m) => m.Analytics), { ssr: false });\n", '<Trail site="shop" src="/t/t.js" />')],
    ['require', true, APP("const { Analytics } = require('trail-analytics/react');\n", '<Analytics site="shop" src="/t/t.js" />')],
    ['a dynamic import next to a type import', true, APP("import type { InjectProps } from 'trail-analytics';\nif (typeof window !== 'undefined') import('trail-analytics').then(({ inject }) => inject({ site: 'shop', src: '/t/t.js' } as InjectProps));\n", '')],
  ];
  it.each(APPS)('asks for the _app step unless _app loads Trail: %s', async (_n, ok, app) => {
    const pages = fixture('next15-pages');
    writeFileSync(join(pages, 'pages/_app.tsx'), app);
    const mixed = fixture('next16-app');
    mkdirSync(join(mixed, 'pages'));
    writeFileSync(join(mixed, 'pages/_app.tsx'), app);
    writeFileSync(join(mixed, 'pages/old.tsx'), 'export default function P() { return null; }\n');
    for (const d of [pages, mixed]) {
      for (const _run of ['first', 'again']) {
        const r = await run(d, ['--yes', '--no-install']);
        expect(r.text().includes('Manual step')).toBe(!ok);
        expect(r.code).toBe(ok ? 0 : 2);
        if (!ok) expect(r.text()).not.toMatch(/^Done|already set up/m);
      }
    }
  });

  // pages/_document renders on the server only: a script tag works there, the component's effect never runs.
  it.each([
    ['a script', true, '', '<script defer src="/t/t.js" data-site="shop" data-api="/t/e" />'],
    ['next/script before hydration', true, "import Script from 'next/script';\n", '<Script src="/t/t.js" data-site="shop" strategy="beforeInteractive" />'],
    ['next/script with its default strategy', false, "import Script from 'next/script';\n", '<Script src="/t/t.js" data-site="shop" />'],
    ['the component', false, REACT, '<Analytics site="shop" src="/t/t.js" />'],
    ['a script for another site', false, '', '<script defer src="/t/t.js" data-site="other" />'],
  ])('knows what loads Trail in pages/_document: %s', async (_n, ok, imports, tag) => {
    const d = fixture('next15-pages');
    writeFileSync(join(d, 'pages/_document.tsx'), `import { Head, Html, Main, NextScript } from 'next/document';\n${imports}export default function Document() { return <Html><Head>${tag}</Head><body><Main /><NextScript /></body></Html>; }\n`);
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.text().includes('Manual step')).toBe(!ok);
    expect(r.code).toBe(ok ? 0 : 2);
  });

  it('names the Pages Router pages of a mixed project as a manual step', async () => {
    const put = (d: string, f: string, body: string) => {
      mkdirSync(dirname(join(d, f)), { recursive: true });
      writeFileSync(join(d, f), body);
    };
    const PAGE = 'export default function P() { return null; }\n';
    const d = fixture('next16-app');
    put(d, 'pages/_app.tsx', 'export default function App({ Component, pageProps }) { return <Component {...pageProps} />; }\n');
    put(d, 'pages/api/hello.ts', PAGE);
    put(d, 'pages/404.tsx', PAGE);
    expect((await run(d, ['--dry-run'])).code).toBe(0); // no page of its own
    put(d, 'pages/shop/old.tsx', PAGE);
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(2);
    expect(r.text()).toContain('also has Pages Router pages (pages/shop/old.tsx)');
    expect(r.text()).toContain("import { Analytics } from 'trail-analytics/react';");
    expect(read(d, 'app/layout.tsx')).toContain('<Analytics site="shop"');
    put(d, 'pages/_app.tsx', "import { Analytics } from 'trail-analytics/react';\nexport default function App({ Component, pageProps }) { return <><Component {...pageProps} /><Analytics site=\"shop\" src=\"/t/t.js\" /></>; }\n");
    expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
  });

  it('TestInitAstroSSR', async () => {
    const d = fixture('astro-ssr');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    const cfg = read(d, 'astro.config.mjs');
    expect(cfg).toContain("import node from '@astrojs/node';\nimport trail from 'trail-analytics/astro';\n");
    expect(cfg).toContain('integrations: [trail({ site: "shop" })],');
    expect(read(d, '.env')).toContain(`TRAIL_CRAWL_TOKEN=${TOKEN}`);
    expect(r.text()).not.toContain('Static Astro');
  });

  it('warns when the node adapter has no site (origin check)', async () => {
    const d = fixture('astro-ssr');
    writeFileSync(join(d, 'astro.config.mjs'), read(d, 'astro.config.mjs').replace(/  site: .*\n/, ''));
    const r = await run(d, ['--dry-run']);
    expect(r.text()).toContain('allowedDomains');
    const ok = await run(fixture('astro-ssr'), ['--dry-run']);
    expect(ok.text()).not.toContain('allowedDomains');
  });

  it('TestInitAstroStaticWarns', async () => {
    const d = fixture('astro-static');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(0);
    expect(read(d, 'astro.config.mjs')).toContain('export default defineConfig({ integrations: [trail({ site: "shop" })] });');
    expect(r.text()).toContain('Static Astro sites never run middleware at request time');
  });

  it('adds to an existing integrations list', () => {
    const p = { ...detect(fixture('astro-ssr')) };
    const fs = { ...nodeFs(p.cwd, () => true), read: (f: string) => (f.startsWith('astro.config') ? "import { defineConfig } from 'astro/config';\nimport mdx from '@astrojs/mdx';\nexport default defineConfig({\n  integrations: [mdx()],\n});\n" : null) };
    const out = plan(p, { url: 'https://t', site: 'shop', token: TOKEN }, fs);
    const cfg = out.changes.find((c) => c.path === 'astro.config.mjs')!;
    expect(cfg.after).toContain('integrations: [trail({ site: "shop" }), mdx()],');
  });

  it('does not take a comment in astro.config for a setting', async () => {
    const d = fixture('astro-ssr');
    writeFileSync(join(d, 'astro.config.mjs'), read(d, 'astro.config.mjs').replace(/  site: (.*)\n/, "  // site: $1 or security.allowedDomains\n"));
    expect((await run(d, ['--dry-run'])).text()).toContain('origin check would reject');
    const s = fixture('astro-static');
    writeFileSync(join(s, 'astro.config.mjs'), "import base from './base.mjs';\n// output: 'server',\nexport default { ...base };\n");
    expect((await run(s, ['--dry-run'])).text()).toContain('Astro (unknown output)');
  });

  it('does not call an Astro site static when it cannot read the output', async () => {
    const d = fixture('astro-ssr');
    writeFileSync(join(d, 'astro.config.mjs'), read(d, 'astro.config.mjs').replace("'server'", "process.env.OUT || 'server'"));
    const text = (await run(d, ['--dry-run'])).text();
    expect(text).toContain('Astro (unknown output)');
    expect(text).toContain('Init could not read `output` in astro.config');
    expect(text).not.toContain('Static Astro sites never');
  });

  describe('astro.config shapes', () => {
    const HEAD = "import { defineConfig } from 'astro/config';\n";
    const withConfig = async (config: string, name = 'astro-static') => {
      const d = fixture(name);
      writeFileSync(join(d, 'astro.config.mjs'), config);
      const r = await run(d, ['--yes', '--no-install']);
      return { ...r, d, after: read(d, 'astro.config.mjs') };
    };

    it.each([
      ['a commented-out list above the real one', "defineConfig({\n  // integrations: [mdx()],\n  integrations: [mdx()],\n});\n", "defineConfig({\n  // integrations: [mdx()],\n  integrations: [trail({ site: \"shop\" }), mdx()],\n});\n"],
      ['only a commented-out list', "defineConfig({\n  // integrations: [mdx()],\n});\n", "defineConfig({\n  integrations: [trail({ site: \"shop\" })],\n  // integrations: [mdx()],\n});\n"],
      ['a nested integrations key', "defineConfig({\n  vite: { foo: { integrations: [] } },\n});\n", "defineConfig({\n  integrations: [trail({ site: \"shop\" })],\n  vite: { foo: { integrations: [] } },\n});\n"],
      ['a list that holds only a comment', "defineConfig({ integrations: [/* none yet */] });\n", "defineConfig({ integrations: [trail({ site: \"shop\" }), /* none yet */] });\n"],
    ])('adds the integration with %s', async (_n, body, want) => {
      const r = await withConfig(`${HEAD}export default ${body}`);
      expect(r.code).toBe(0);
      expect(r.after).toBe(`${HEAD}import trail from 'trail-analytics/astro';\nexport default ${want}`);
    });

    it('finds the object behind a const and a type annotation', async () => {
      const r = await withConfig(`${HEAD}const config = { integrations: [] };\nexport default defineConfig(config);\n`);
      expect(r.after).toContain('const config = { integrations: [trail({ site: "shop" })] };');
    });

    it.each([
      ['a variable', 'const list = [];\nexport default defineConfig({ integrations: list });\n'],
      ['shorthand', '// integrations: []\nconst integrations = [];\nexport default defineConfig({ integrations });\n'],
      ['a spread', 'const base = {};\nexport default defineConfig({ ...base });\n'],
      ['no object', 'export default makeConfig();\n'],
      ['a wrapper that is not defineConfig', "import { withFoo } from 'foo';\nexport default withFoo({ integrations: [] }, { integrations: [mdx()] });\n"],
      ['a merge', "import { mergeConfig } from 'vite';\nexport default defineConfig(mergeConfig({ integrations: [] }, {}));\n"],
      ['a list set later', 'const cfg = { integrations: [] };\ncfg.integrations = [sitemap()];\nexport default defineConfig(cfg);\n'],
      ['a list set later by a computed name', "const cfg = defineConfig({ integrations: [] });\ncfg['integrations'] = [sitemap()];\nexport default cfg;\n"],
      ['a config assigned again', 'let cfg = { integrations: [] };\ncfg = { integrations: [sitemap()] };\nexport default cfg;\n'],
      ['Object.assign on the config', 'const cfg = { integrations: [] };\nObject.assign(cfg, { integrations: [sitemap()] });\nexport default cfg;\n'],
      ['a deleted list', 'const cfg = { integrations: [] };\ndelete cfg.integrations;\nexport default cfg;\n'],
      ['a computed key', "export default defineConfig({ ['integrations']: [mdx()] });\n"],
      ['a spread after the list', 'import base from "./base.mjs";\nexport default defineConfig({ integrations: [], ...base });\n'],
    ])('leaves the file alone and exits 2 with integrations from %s', async (_n, body) => {
      const r = await withConfig(HEAD + body);
      expect(r.code).toBe(2);
      expect(r.after).toBe(HEAD + body);
      expect(r.text()).toContain('Init could not edit astro.config.mjs safely');
      expect(r.text()).not.toContain('updated astro.config.mjs');
    });

    it.each([
      ['a defineConfig under another name', "import { defineConfig as dc } from 'astro/config';\nexport default dc({ integrations: [] });\n"],
      ['an unrelated later assignment', "const cfg = { integrations: [], vite: {} };\ncfg.site = 'https://a.example';\nObject.assign(cfg, { base: '/x' });\ncfg.integrations.push(mdx());\nexport default defineConfig(cfg);\n"],
      ['a spread that brings no integrations', "const extra = { site: 'https://a.example' };\nexport default defineConfig({ integrations: [], ...extra, ...(prod && { base: '/x' }), ...(prod ? { base: '/y' } : {}) });\n"],
    ])('still edits a config with %s', async (_n, body) => {
      const r = await withConfig(body);
      expect(r.code).toBe(0);
      expect(r.after).toContain('integrations: [trail({ site: "shop" })]');
    });

    it('still reads the output and the adapter of a config it does not edit', async () => {
      const r = await withConfig(`${HEAD}const cfg = { output: 'server', adapter: node(), integrations: [] };\ncfg.integrations = [];\nexport default defineConfig(cfg);\n`);
      expect(r.code).toBe(2);
      expect(r.text()).toContain('Astro (server output)');
    });

    it('is satisfied by the integration in the list that is set later, not by one that is replaced', async () => {
      const cfg = (first: string, later: string) => `${HEAD}import t from 'trail-analytics/astro';\nconst cfg = { integrations: [${first}] };\ncfg.integrations = [${later}];\nexport default defineConfig(cfg);\n`;
      const TRAIL = "t({ site: 'shop' })";
      expect((await withConfig(cfg('', TRAIL))).code).toBe(0);
      expect((await withConfig(cfg(TRAIL, '...cfg.integrations, mdx()'))).code).toBe(0);
      expect((await withConfig(cfg(TRAIL, 'mdx()').replace('cfg.integrations = ', 'if (process.env.X) cfg.integrations = '))).code).toBe(0);
      const lost = await withConfig(cfg(TRAIL, 'mdx()'));
      expect(lost.code).toBe(2);
      expect(lost.text()).toContain('Init could not edit astro.config.mjs safely');
    });

    it('a comment that names the package does not count as installed', async () => {
      const r = await withConfig(`${HEAD}// TODO: 'trail-analytics/astro'\nexport default defineConfig({ integrations: [] });\n`);
      expect(r.after).toContain('integrations: [trail({ site: "shop" })]');
    });

    it('does not redeclare a name the config already uses, and updates its own site id', async () => {
      const r = await withConfig(`${HEAD}const trail = 1;\nexport default defineConfig({ integrations: [] });\n`);
      expect(r.after).toContain("import trailAnalytics from 'trail-analytics/astro';");
      expect(r.after).toContain('integrations: [trailAnalytics({ site: "shop" })]');
      const other = await withConfig(`${HEAD}import t from 'trail-analytics/astro';\nexport default defineConfig({ integrations: [t({ site: 'old' })] });\n`);
      expect(other.after).toContain('integrations: [t({ site: "shop" })]');
    });

    it.each([
      ['a condition', "defineConfig({ integrations: [prod && t({ site: 'shop' })] })"],
      ['a conditional spread', "defineConfig({ integrations: [...(prod ? [t({ site: 'shop' })] : [])] })"],
      ['a variable', "defineConfig({ integrations: list })"],
      ['a variable in the list', "defineConfig({ integrations: [...list] })"],
    ])('does not add a second integration when it is there behind %s', async (_n, body) => {
      const src = `${HEAD}import t from 'trail-analytics/astro';\nconst prod = true;\nconst list = [t({ site: 'shop' })];\nexport default ${body};\n`;
      const r = await withConfig(src);
      expect(r.after).toBe(src);
      expect(r.code).toBe(0);
    });

    it.each([
      ['a config function', "defineConfig(() => ({ integrations: [t({ site: 'shop' })] }))"],
      ['a spread', 'defineConfig({ ...base })'],
    ])('is satisfied once the manual step is done in %s', async (_n, body) => {
      const src = `${HEAD}import t from 'trail-analytics/astro';\nconst base = { integrations: [t({ site: 'shop' })] };\nexport default ${body};\n`;
      const r = await withConfig(src);
      expect(r.after).toBe(src);
      expect(r.text()).not.toContain('Manual step');
      expect(r.code).toBe(0);
      const importOnly = await withConfig(`${HEAD}import t from 'trail-analytics/astro';\nexport default makeConfig();\n`);
      expect(importOnly.code).toBe(2);
    });

    it('asks for the step again when init 0.3.0 left a second integrations key', async () => {
      const src = `${HEAD}import trail from 'trail-analytics/astro';\nconst list = [];\nexport default defineConfig({\n  integrations: [trail({ site: "shop" })],\n  integrations: list,\n});\n`;
      const r = await withConfig(src);
      expect(r.after).toBe(src);
      expect(r.code).toBe(2);
      expect(r.text()).toContain('Manual step: Init could not edit astro.config.mjs safely');
    });

    it('says what static output with an adapter captures', async () => {
      const cfg = (extra: string) => `${HEAD}import node from '@astrojs/node';\nexport default defineConfig({ site: 'https://a.example',${extra} integrations: [] });\n`;
      const mixed = await withConfig(cfg(" adapter: node({ mode: 'standalone' }),"));
      expect(mixed.text()).toContain('captured only on pages with `prerender = false`');
      expect(mixed.text()).not.toContain('never run middleware');
      const commented = await withConfig(cfg(" /* output: 'server', */"));
      expect(commented.text()).toContain('Static Astro sites never run middleware at request time');
    });
  });

  it('does not claim success while a manual step is open', async () => {
    const src = 'const list = [];\nexport default { integrations: list };\n';
    const d = fixture('astro-static');
    writeFileSync(join(d, 'astro.config.mjs'), src);
    const first = await run(d, ['--yes', '--no-install']);
    expect(first.code).toBe(2);
    expect(first.text()).not.toContain('Done.');
    expect(first.text()).toContain('Not finished: do the manual step above');
    const again = await run(d, ['--yes', '--no-install']);
    expect(again.code).toBe(2);
    expect(again.text()).not.toContain('already set up');
    expect(again.text()).toContain('Not finished: do the manual step above');
  });

  it('TestInitUnknownExits2', async () => {
    const d = fixture('plain-vite');
    const r = await run(d, ['--yes']);
    expect(r.code).toBe(2);
    expect(r.text()).toContain("trail-analytics/crawl");
    expect(r.text()).toContain('<script defer src="https://trail.example.com/_t/t.js" data-site="shop" data-api="https://trail.example.com/_t/e"></script>');
    expect(r.text()).not.toContain('SITE_ID');
  });

  it('detects Astro hybrid output as server', () => {
    const d = fixture('astro-ssr');
    const cfg = read(d, 'astro.config.mjs');
    writeFileSync(join(d, 'astro.config.mjs'), cfg.replace(/output\s*:\s*['"]server['"]/, "output: 'hybrid'"));
    expect(read(d, 'astro.config.mjs')).toContain('hybrid');
    expect(detect(d).astroOutput).toBe('server');
    const p = plan(detect(d), { url: 'https://t', site: 'shop', token: TOKEN }, nodeFs(d, () => true));
    expect(p.warnings.join('\n')).not.toContain('Static Astro');
  });

  it('TestInitIdempotent', async () => {
    for (const name of ['next16-app', 'next15-app', 'next16-src-js', 'astro-ssr', 'astro-static']) {
      const d = fixture(name);
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      const p = plan(detect(d), { url: 'https://trail.example.com', site: 'shop', token: TOKEN }, nodeFs(d, () => undefined));
      expect(p.changes, name).toEqual([]);
      const again = await run(d, ['--yes', '--no-install']);
      expect(again.code).toBe(0);
      expect(again.text()).toContain('Nothing to change');
    }
  });

  it('adds src and api to an existing Analytics without them', () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'app/layout.tsx'), read(d, 'app/layout.tsx').replace("import type", "import { Analytics } from 'trail-analytics/next';\nimport type").replace('{children}', '{children}\n        <Analytics site="shop" />'));
    const p = plan(detect(d), { url: 'u', site: 'shop', token: TOKEN }, nodeFs(d, () => true));
    const l = p.changes.find((c) => c.path === 'app/layout.tsx')!;
    expect(l.after).toContain('<Analytics site="shop" src="/t/t.js" api="/t/e" />');
    expect(l.after.match(/trail-analytics\/next/g)).toHaveLength(1);
  });

  it('a commented </body> no longer blocks the edit, two <body> elements do', () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'app/layout.tsx'), read(d, 'app/layout.tsx') + '\n// </body>\n');
    const p = plan(detect(d), { url: 'u', site: 'shop', token: TOKEN }, nodeFs(d, () => true));
    expect(p.changes.some((c) => c.path === 'app/layout.tsx')).toBe(true);
    writeFileSync(join(d, 'app/layout.tsx'), read(d, 'app/layout.tsx').replace('</html>', '<body>b</body></html>'));
    const q = plan(detect(d), { url: 'u', site: 'shop', token: TOKEN }, nodeFs(d, () => true));
    expect(q.changes.some((c) => c.path === 'app/layout.tsx')).toBe(false);
    expect(q.manual.join('\n')).toContain('Found 2 <body> elements in app/layout.tsx');
    expect(q.manual.join('\n')).toContain('<Analytics');
  });

  it('TestInitWarnsOnTRoute', () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'app/page.tsx'), read(d, 'app/page.tsx'));
    cpSync(join(d, 'app/page.tsx'), join(d, 'app/t/page.tsx'));
    const p = plan(detect(d), { url: 'u', site: 'shop', token: TOKEN }, nodeFs(d, () => true));
    expect(p.warnings.join('\n')).toContain('/t/t.js and /t/e');
  });

  it('TestInitKeepsCRLF', async () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'app/layout.tsx'), read(d, 'app/layout.tsx').replace(/\n/g, '\r\n'));
    writeFileSync(join(d, '.env.local'), 'OTHER=1\r\nTRAIL_URL=https://trail.example.com');
    expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
    const layout = read(d, 'app/layout.tsx');
    expect(layout.replace(/\r\n/g, '')).not.toContain('\n');
    expect(layout).toContain('<Analytics site="shop"');
    expect(read(d, '.env.local')).toBe(`OTHER=1\r\nTRAIL_URL=https://trail.example.com\r\nTRAIL_SITE=shop\r\nTRAIL_CRAWL_TOKEN=${TOKEN}\r\n`);
  });

  it('TestDiffMasksToken', async () => {
    const d = fixture('next16-app');
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.text()).not.toContain(TOKEN);
    expect(r.text()).toContain('TRAIL_CRAWL_TOKEN=••••WXYZ');
    expect(renderDiff([{ path: 'a', before: null, after: `x ${TOKEN} y\n` }], [TOKEN])).toContain('+x ••••WXYZ y');
  });

  it('TestInitNonTTYNeedsYes', async () => {
    const d = fixture('next16-app');
    const r = await run(d, ['--no-install']);
    expect(r.code).toBe(1);
    expect(r.text()).toContain('--yes');
    expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
  });

  it('asks on a TTY and writes nothing on no', async () => {
    const d = fixture('next16-app');
    const ask = vi.fn(async () => false);
    const r = await run(d, ['--no-install'], io({ isTTY: true, ask }));
    expect(ask).toHaveBeenCalledWith('Apply these changes? [y/N] ');
    expect(r.code).toBe(1);
    expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
    const yes = await run(d, ['--no-install'], io({ isTTY: true, ask: async () => true }));
    expect(yes.code).toBe(0);
    expect(existsSync(join(d, 'proxy.ts'))).toBe(true);
  });

  it('TestInitInstallUsesLockfilePM', async () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'pnpm-lock.yaml'), 'lockfileVersion: 9.0\n');
    const r = await run(d, ['--yes']);
    expect(r.code).toBe(0);
    expect(r.spawn).toHaveBeenCalledWith('pnpm', ['install'], { cwd: d, shell: process.platform === 'win32' });
    expect(JSON.parse(read(d, 'package.json')).dependencies['trail-analytics']).toBe('^0.3.1');
  });

  it('TestInitDryRunWritesNothing', async () => {
    const d = fixture('astro-ssr');
    const before = read(d, 'astro.config.mjs');
    const r = await run(d, ['--dry-run']);
    expect(r.code).toBe(0);
    expect(read(d, 'astro.config.mjs')).toBe(before);
    expect(existsSync(join(d, '.env'))).toBe(false);
    expect(r.spawn).not.toHaveBeenCalled();
    expect(r.text()).toContain('+import trail from');
  });

  it('adds .env to .gitignore when it is not ignored, once', async () => {
    const d = fixture('astro-ssr');
    await run(d, ['--yes', '--no-install']);
    expect(read(d, '.gitignore')).toContain('\n.env\n');
    const p = plan(detect(d), { url: 'https://trail.example.com', site: 'shop', token: TOKEN }, nodeFs(d, () => undefined));
    expect(p.changes).toEqual([]);
  });

  it('ignores the env file again when .gitignore includes it after its pattern', async () => {
    const git = (d: string, ...a: string[]) => spawnSync('git', a, { cwd: d, encoding: 'utf8' });
    for (const repo of [true, false]) {
      const d = fixture('next16-app');
      writeFileSync(join(d, '.gitignore'), '.env*\n!.env.local\n');
      if (repo) git(d, 'init', '-q');
      const o = () => io(repo ? { gitIgnored: undefined, gitTracked: undefined } : {});
      await run(d, ['--yes', '--no-install'], o());
      expect(read(d, '.gitignore')).toBe('.env*\n!.env.local\n.env.local\n');
      if (repo) git(d, 'add', '-f', '.env.local'); // a tracked file is still covered by the rule
      expect((await run(d, ['--yes', '--no-install'], o())).text()).not.toContain('b/.gitignore');
    }
  });

  it('rejects missing flags and prints help', async () => {
    const o = io();
    expect(await main(['init', '--url', 'https://x'], o.io)).toBe(1);
    expect(o.text()).toContain('--token');
    const h = io();
    expect(await main(['init', '--help'], h.io)).toBe(0);
    for (const f of ['--url', '--site', '--token', '--yes', '--dry-run', '--cwd', '--no-install']) expect(h.text()).toContain(f);
  });

  it('reads a package.json with a byte order mark, and says when one is not JSON', async () => {
    const d = fixture('next16-app');
    writeFileSync(join(d, 'package.json'), '\uFEFF' + read(d, 'package.json'));
    expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
    expect(read(d, 'package.json')).toMatch(/^\uFEFF\{[^]*"trail-analytics": "\^/);
    writeFileSync(join(d, 'package.json'), '{ "dependencies": ');
    const bad = await run(d, ['--yes', '--no-install']);
    expect(bad.code).toBe(1);
    expect(bad.text()).toContain('package.json is not valid JSON');
  });

  it('names a file it cannot write, and finishes on the next run', async () => {
    const d = fixture('next16-app');
    chmodSync(join(d, 'app/layout.tsx'), 0o444);
    const r = await run(d, ['--yes', '--no-install']);
    expect(r.code).toBe(1);
    expect(r.out.join('')).toContain('created proxy.ts\n');
    expect(r.err.join('')).toContain('cannot write app/layout.tsx (EACCES)');
    expect(r.err.join('')).toContain('Not written: app/layout.tsx, .env.local, package.json.');
    chmodSync(join(d, 'app/layout.tsx'), 0o644);
    expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
    expect(read(d, 'app/layout.tsx')).toContain('<Analytics site="shop"');
  });

  it('refuses an option as the value of another one, and a value for a switch', async () => {
    const d = fixture('next16-app');
    for (const [args, message] of [
      [['--yes', '--token', '--dry-run'], '--token needs a value'],
      [['--yes', '--site', '-y'], '--site needs a value'],
      [['--yes=false'], '--yes takes no value'],
    ] as const) {
      const o = io();
      expect(await main([...URL_FLAGS, '--cwd', d, '--offline', '--no-install', '--token', TOKEN, ...args], o.io)).toBe(1);
      expect(o.text()).toContain(message);
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
    }
  });

  it('detect reads the Next major from node_modules first', () => {
    const d = fixture('next16-app');
    cpSync(join(d, 'package.json'), join(d, 'node_modules/next/package.json'));
    writeFileSync(join(d, 'node_modules/next/package.json'), '{"version":"15.5.4"}');
    expect(detect(d)).toMatchObject({ framework: 'next', nextMajor: 15, router: 'app', srcDir: false, ext: 'ts', pm: 'npm' });
  });

  describe('token, url and env file safety', () => {
    it('reads the token from TRAIL_CRAWL_TOKEN', async () => {
      const d = fixture('next16-app');
      const r = await runNoToken(d, ['--yes', '--no-install'], io({ env: { TRAIL_CRAWL_TOKEN: TOKEN } }));
      expect(r.code).toBe(0);
      expect(read(d, '.env.local')).toContain(`TRAIL_CRAWL_TOKEN=${TOKEN}`);
      expect(r.text()).not.toContain(TOKEN);
      expect(r.text()).not.toContain('shell history');
    });

    it('reads the token from stdin with --token -', async () => {
      const d = fixture('next16-app');
      const r = await runNoToken(d, ['--yes', '--no-install', '--token', '-'], io({ readStdin: async () => `${TOKEN}\n` }));
      expect(r.code).toBe(0);
      expect(read(d, '.env.local')).toContain(`TRAIL_CRAWL_TOKEN=${TOKEN}\n`);
      expect(r.text()).not.toContain('shell history');
    });

    it('tells the user a literal --token is in shell history', async () => {
      const d = fixture('next16-app');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.text()).toContain('shell history');
      expect(r.text()).toContain('--token -');
    });

    it('asks for the token on a TTY when nothing else gives one', async () => {
      const d = fixture('next16-app');
      const askSecret = vi.fn(async () => TOKEN);
      const r = await runNoToken(d, ['--yes', '--no-install'], io({ isTTY: true, askSecret }));
      expect(askSecret).toHaveBeenCalled();
      expect(r.code).toBe(0);
      expect(read(d, '.env.local')).toContain(`TRAIL_CRAWL_TOKEN=${TOKEN}`);
    });

    it('exits 1 with a clear message when no token is available', async () => {
      const d = fixture('next16-app');
      const r = await runNoToken(d, ['--yes', '--no-install']);
      expect(r.code).toBe(1);
      expect(r.text()).toContain('missing --token (or set TRAIL_CRAWL_TOKEN)');
    });

    it('keeps the token on rerun from .env.local without --token', async () => {
      const d = fixture('next16-app');
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      const before = read(d, '.env.local');
      const again = await runNoToken(d, ['--yes', '--no-install']);
      expect(again.code).toBe(0);
      expect(read(d, '.env.local')).toBe(before);
      expect(again.text()).toContain('Nothing to change');
    });

    it('reads a saved token without the comment behind it, and keeps the comment', async () => {
      for (const quote of ['', '"']) {
        const d = fixture('next16-app');
        const line = (site: string) => `TRAIL_CRAWL_TOKEN=${quote}${TOKEN}${quote} # crawl token\nTRAIL_SITE=${site} # the shop\n`;
        writeFileSync(join(d, '.env.local'), line('old'));
        const sent: unknown[] = [];
        const fetch = (async (u: any, init: any) => (sent.push(init?.headers?.authorization), okFetch(u, init))) as unknown as typeof globalThis.fetch;
        expect((await runNoToken(d, ['--yes', '--no-install'], io({ fetch }))).code).toBe(0);
        expect(sent).toContain(`Bearer ${TOKEN}`);
        expect(read(d, '.env.local')).toBe(line('shop') + 'TRAIL_URL=https://trail.example.com\n');
      }
    });

    it('rejects http for a public host, allows http://localhost:8080', async () => {
      const d = fixture('next16-app');
      const bad = io();
      const r = await main(['init', '--url', 'http://trail.example.com', '--site', 'shop', '--token', TOKEN, '--cwd', d, '--yes', '--no-install'], bad.io);
      expect(r).toBe(1);
      expect(bad.text()).toContain('--url must be https (the crawl token would travel in clear text)');
      expect(existsSync(join(d, '.env.local'))).toBe(false);
      for (const ok of ['http://localhost:8080', 'http://127.0.0.1:8080', 'http://[::1]:8080', 'http://10.1.2.3', 'http://192.168.0.5', 'http://172.20.0.1']) {
        const g = io();
        expect(await main(['init', '--url', ok, '--site', 'shop', '--token', TOKEN, '--cwd', d, '--dry-run'], g.io), ok).toBe(0);
      }
      for (const no of ['http://172.32.0.1', 'http://11.0.0.1', 'http://localhost.evil.com']) {
        const g = io();
        expect(await main(['init', '--url', no, '--site', 'shop', '--token', TOKEN, '--cwd', d, '--dry-run'], g.io), no).toBe(1);
      }
    });

    it('refuses to write a git-tracked .env.local', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, '.env.local'), 'OTHER=1\n');
      const r = await run(d, ['--yes', '--no-install'], io({ gitTracked: (f) => f === '.env.local' }));
      expect(r.code).toBe(2);
      expect(read(d, '.env.local')).toBe('OTHER=1\n');
      expect(r.text()).toContain('tracked by git');
      expect(r.text()).toContain('git rm --cached .env.local');
      // The token is not in that file, so no step may read it there.
      for (const [host, step] of [
        ['vercel.json', '\nnpx vercel env add TRAIL_CRAWL_TOKEN'],
        ['netlify.toml', "env:set TRAIL_CRAWL_TOKEN '<your crawl token>'"],
        ['wrangler.toml', '\nnpx wrangler secret put TRAIL_CRAWL_TOKEN'],
        ['none', 'TRAIL_CRAWL_TOKEN=<your crawl token>'],
      ]) {
        const h = fixture('next16-app');
        writeFileSync(join(h, '.env.local'), 'OTHER=1\n');
        writeFileSync(join(h, host), '');
        const text = (await run(h, ['--yes', '--no-install'], io({ gitTracked: (f) => f === '.env.local' }))).text();
        expect(text).toContain(step);
        expect(text.slice(text.indexOf('Environment (set'))).not.toContain('.env.local');
      }
    });

    it('updates a changed TRAIL_URL and token on rerun', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, '.env.local'), 'A=1\nTRAIL_URL=https://old.example.com\nTRAIL_SITE=shop\nTRAIL_CRAWL_TOKEN=tk_old_000000000000AAAA\nB=2\n');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      expect(read(d, '.env.local')).toBe(`A=1\nTRAIL_URL=https://trail.example.com\nTRAIL_SITE=shop\nTRAIL_CRAWL_TOKEN=${TOKEN}\nB=2\n`);
      expect(r.text()).toContain('••••WXYZ');
      expect(r.text()).toContain('••••AAAA');
      expect(r.text()).not.toContain(TOKEN);
      expect(r.text()).not.toContain('tk_old_000000000000AAAA');
    });

    it('gitignores .dev.vars when wrangler config exists', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'wrangler.jsonc'), '{}');
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      const gi = read(d, '.gitignore');
      expect(gi).toContain('.dev.vars');
      for (const [name, dep] of [['next16-app', '@opennextjs/cloudflare'], ['astro-ssr', '@astrojs/cloudflare']]) {
        const c = fixture(name);
        const pkg = JSON.parse(read(c, 'package.json'));
        writeFileSync(join(c, 'package.json'), JSON.stringify({ ...pkg, dependencies: { ...pkg.dependencies, [dep]: '^15.0.0' } }));
        expect((await run(c, ['--yes', '--no-install'])).text()).toContain('npx wrangler secret put TRAIL_URL');
        expect(read(c, '.gitignore')).toContain('.dev.vars');
      }
      const plain = fixture('next16-app');
      await run(plain, ['--yes', '--no-install']);
      expect(read(plain, '.gitignore')).not.toContain('.dev.vars');
    });
  });

  describe('install report shapes', () => {
    it('TestInitReportAgentSkills wraps the next-intl middleware and widens its matcher', async () => {
      const d = fixture('report-agent-skills');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      const mw = read(d, 'src/middleware.ts');
      expect(mw).toContain('export default withTrail(middleware);');
      expect(mw).toContain("'/t/t.js', '/t/t.x.js', '/t/t.p.js', '/t/e']");
      expect(existsSync(join(d, 'src/proxy.ts'))).toBe(false);
    });

    it('TestInitReportGenzcareer wraps the async named proxy', async () => {
      const d = fixture('report-genzcareer');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      const px = read(d, 'proxy.ts');
      expect(px).toContain('async function proxyHandler(');
      expect(px).toContain('export const proxy = withTrail(proxyHandler);');
      expect(read(d, '__tests__/proxy.test.ts')).toContain('await proxy(new NextRequest');
    });

    it('TestInitReportReelcn wraps the proxy, then says the matcher is narrow', async () => {
      const d = fixture('report-reelcn');
      const app = join(d, 'apps/www');
      const r = await run(app, ['--yes', '--no-install']);
      expect(r.code).toBe(2);
      expect(read(app, 'proxy.ts')).toContain('export const proxy = withTrail(proxyHandler);');
      expect(read(app, 'proxy.ts')).toContain("matcher: ['/docs/:path*', '/t/t.js'");
      expect(r.text()).toContain('matcher only runs on /docs/:path*');
      expect(r.text()).toContain("startsWith('/docs')");
    });

    it('writes middleware.ts when the Next version is unknown', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package.json'), JSON.stringify({ name: 'x', dependencies: { next: 'latest', react: '*' } }));
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      expect(existsSync(join(d, 'middleware.ts'))).toBe(true);
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
      expect(r.text()).toContain('Could not tell the Next.js version; wrote middleware.ts (works on 15 and 16)');
    });

    it('reads the Next version from pnpm-lock.yaml', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package.json'), JSON.stringify({ name: 'x', dependencies: { next: 'latest', react: '*' } }));
      writeFileSync(join(d, 'pnpm-lock.yaml'), "lockfileVersion: '9.0'\npackages:\n  next@16.2.6:\n    resolution: {}\n");
      expect(detect(d).nextMajor).toBe(16);
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      expect(existsSync(join(d, 'proxy.ts'))).toBe(true);
      expect(r.text()).not.toContain('Could not tell');
    });

    it('reads the Next version from package-lock.json and yarn.lock', () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package.json'), JSON.stringify({ name: 'x', dependencies: { next: 'latest' } }));
      writeFileSync(join(d, 'package-lock.json'), JSON.stringify({ packages: { 'node_modules/next': { version: '15.5.4' } } }));
      expect(detect(d).nextMajor).toBe(15);
      rmSync(join(d, 'package-lock.json'));
      writeFileSync(join(d, 'yarn.lock'), '"next@^14.0.0":\n  version "14.2.3"\n');
      expect(detect(d).nextMajor).toBe(14);
    });

    it('output export uses the direct Trail URL and no proxy', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'next.config.mjs'), "export default { output: 'export' };\n");
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
      expect(read(d, 'app/layout.tsx')).toContain('<Analytics site="shop" src="https://trail.example.com/_t/t.js" api="https://trail.example.com/_t/e" />');
      expect(r.text()).toContain('Static export: no proxy runs');
    });

    it('basePath prefixes the tag paths', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'next.config.ts'), "import type { NextConfig } from 'next';\nconst nextConfig: NextConfig = { basePath: '/docs' };\nexport default nextConfig;\n");
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      expect(read(d, 'app/layout.tsx')).toContain('<Analytics site="shop" src="/docs/t/t.js" api="/docs/t/e" />');
      expect(existsSync(join(d, 'proxy.ts'))).toBe(true);
    });

    it('trailingSlash uses /t/e/', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'next.config.js'), "const withX = (c) => c;\nmodule.exports = withX({ trailingSlash: true });\n");
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      expect(read(d, 'app/layout.tsx')).toContain('src="/t/t.js" api="/t/e/"');
    });

    describe('next.config shapes', () => {
      const withNext = async (config: string, file = 'next.config.mjs') => {
        const d = fixture('next16-app');
        writeFileSync(join(d, file), config);
        const r = await run(d, ['--yes', '--no-install']);
        return { ...r, layout: read(d, 'app/layout.tsx'), hook: existsSync(join(d, 'proxy.ts')) };
      };
      it.each([
        ['an arrow function', "export default (phase) => ({ basePath: '/docs' });\n"],
        ['an async function with a body', "export default async function config() {\n  const c = { basePath: '/docs' };\n  return c;\n}\n"],
        ['shorthand', "const basePath = '/docs';\nexport default { basePath };\n"],
        ['a local const', "export default () => {\n  const basePath = '/docs';\n  return { basePath };\n};\n"],
        ['a named value', "const bp = '/docs';\nexport default { basePath: bp };\n"],
        ['a spread', "const base = { basePath: '/docs' };\nexport default { ...base, reactStrictMode: true };\n"],
        ['a mutation', "const c = {};\nc.basePath = '/docs';\nexport default c;\n"],
        ['a plugin around the variable itself', "import { withX } from 'x';\nlet c = { basePath: '/docs' };\nc = withX(c);\nexport default c;\n"],
        ['a chain of plugins', "const w = require('w');\nlet c = { basePath: '/docs' };\nc = w.a(c);\nc = w.b(c);\nc = w.c(c);\nc = w.d(c);\nmodule.exports = c;\n"],
        ['a mutation of module.exports', "module.exports = {};\nmodule.exports.basePath = '/docs';\n"],
        ['a mutation of exports', "exports.basePath = '/docs';\nexports.output = undefined;\n"],
        ['a mutation with a cast', "const c = {} as { basePath?: string };\n(c as any).basePath = '/docs';\nexport default c;\n", 'next.config.ts'],
        ['a mutation of what both branches use', "import { withX } from 'x';\nconst c = {};\nc.basePath = '/docs';\nexport default process.env.X ? withX(c) : c;\n"],
        ['a mutation with a variable that changes later', "let bp = '/docs';\nconst c = {};\nc.basePath = bp;\nbp = '/other';\nexport default c;\n"],
        ['a mutation that replaces a value', "const c = { basePath: '/a' };\nc.basePath = '/docs';\nmodule.exports = c;\n"],
        ['a mutation before a plugin', "const { withX } = require('x');\nlet c = {};\nc.basePath = '/docs';\nc = withX(c);\nmodule.exports = c;\n"],
        ['a mutation of an object that is spread later', "const base = {};\nbase.basePath = '/docs';\nexport default { ...base, reactStrictMode: true };\n"],
        ['a variable set later', "let basePath;\nbasePath = '/docs';\nexport default { basePath };\n"],
        ['Object.assign on the config', "const c = {};\nObject.assign(c, { basePath: '/docs' });\nexport default c;\n"],
        ['Object.assign after module.exports', "const c = {};\nmodule.exports = c;\nObject.assign(c, { basePath: '/docs' });\n"],
        ['a config rebuilt in an if', "let c = { basePath: '/docs' };\nif (process.env.X) c = { ...c, images: {} };\nexport default c;\n"],
        ['a webpack hook with names of its own', "let config = { basePath: '/docs', webpack: (config) => { config.output = { ...config.output }; config = wrap(config); patch(config); return config; } };\nexport default config;\n"],
        ['a value read before it changes', "let basePath = '/docs';\nconst c = { basePath };\nbasePath = '/other';\nexport default c;\n"],
        ['a config picked by a condition', "let c = { basePath: '/docs' };\nc = process.env.X ? { ...c, images: {} } : c;\nexport default c;\n"],
        ['a webpack hook that copies its own config', "const config = { basePath: '/docs', webpack: (config) => Object.assign({}, config, { cache: false }) };\nexport default config;\n"],
        ['both phases', "export default (phase) => {\n  if (phase === 'x') return { basePath: '/docs', distDir: 'a' };\n  return { basePath: '/docs' };\n};\n"],
      ] as [string, string, string?][])('reads basePath from %s', async (_n, config, file) => {
        const r = await withNext(config, file);
        expect(r.layout).toContain('src="/docs/t/t.js" api="/docs/t/e"');
        expect(r.text()).not.toContain('Init could not read');
      });

      it('reads a basePath that is deleted, and a key written as [\'basePath\']', async () => {
        const gone = await withNext("const c = { basePath: '/docs' };\ndelete c.basePath;\nexport default c;\n");
        expect(gone.layout).toContain('src="/t/t.js" api="/t/e"');
        expect(gone.text()).not.toContain('Init could not read');
        expect((await withNext("const c = { basePath: '/docs' };\nconst other = {};\ndelete other.x;\nexport default c;\n")).layout).toContain('src="/docs/t/t.js"');
        expect((await withNext("export default { ['basePath']: '/docs' };\n")).layout).toContain('src="/docs/t/t.js"');
      });

      it.each([
        ['a key inside the config', "const c = { env: {} };\nc.env.basePath = '/api/v2';\nc.env.output = 'export';\nmodule.exports = c;\n"],
        ['a key inside module.exports', "module.exports = { env: {} };\nmodule.exports.env.basePath = '/api/v2';\n"],
        ['a key inside the config, set in a function', "export default () => {\n  const c = { env: {} };\n  c.env.basePath = '/api/v2';\n  return c;\n};\n"],
        ['another object', "const site = {};\nsite.basePath = '/x';\nmodule.exports = { reactStrictMode: true };\n"],
        ['the output of another object', "const pwa = {};\npwa.output = 'export';\nmodule.exports = {};\n"],
        ['another object in an if', "const site = {};\nif (process.env.X) site.basePath = '/x';\nmodule.exports = {};\n"],
        ['Object.assign on another object', "const site = {};\nObject.assign(site, { basePath: '/x', output: 'export' });\nmodule.exports = {};\n"],
        ['Object.assign on a key inside the config', "const c = { env: {} };\nObject.assign(c.env, { basePath: '/x' });\nmodule.exports = c;\n"],
        ['a delete on another object', "const site = { basePath: '/x' };\ndelete site.basePath;\nmodule.exports = {};\n"],
        ['process.env', "process.env.basePath = '/x';\nmodule.exports = {};\n"],
        ['the options of a plugin', "const withPWA = require('pwa');\nconst pwa = {};\npwa.basePath = '/x';\nmodule.exports = withPWA(pwa)({ reactStrictMode: true });\n"],
      ])('does not take %s for the config', async (_n, config) => {
        const d = fixture('next16-app');
        writeFileSync(join(d, 'next.config.js'), config);
        const r = await run(d, ['--yes', '--no-install']);
        expect(r.code).toBe(0);
        expect(read(d, 'app/layout.tsx')).toContain('src="/t/t.js" api="/t/e"');
        expect(existsSync(join(d, 'proxy.ts'))).toBe(true);
        expect(r.text()).not.toContain('Init could not read');
        const before = read(d, 'app/layout.tsx');
        expect((await run(d, ['--yes', '--no-install'])).text()).toContain('Nothing to change');
        expect(read(d, 'app/layout.tsx')).toBe(before);
      });

      it('reads a static export from a function', async () => {
        const r = await withNext("export default () => ({ output: 'export' });\n");
        expect(r.hook).toBe(false);
        expect(r.layout).toContain('src="https://trail.example.com/_t/t.js"');
      });

      it.each([
        ['process.env', 'export default { basePath: process.env.BASE_PATH };\n', 'basePath'],
        ['an imported spread', "import base from './base.mjs';\nexport default { ...base };\n", 'output and basePath'],
        ['an imported config inside a plugin', "import cfg from './c.mjs';\nimport { withX } from 'x';\nexport default withX(cfg, { silent: true });\n", 'output and basePath'],
        ['a merge of two objects', "export default Object.assign({}, { basePath: '/docs' });\n", 'basePath'],
        ['one phase only', "export default (phase) => {\n  if (phase === 'x') return { output: 'export' };\n  return {};\n};\n", 'output'],
        ['a mutation in an if', "const c = {};\nif (process.env.X) c.output = 'export';\nexport default c;\n", 'output'],
        ['a reassigned variable', "const isGithubActions = process.env.GITHUB_ACTIONS || false;\nlet assetPrefix = '';\nlet basePath = '';\nif (isGithubActions) {\n  const repo = process.env.GITHUB_REPOSITORY.replace(/.*?\\//, '');\n  assetPrefix = `/${repo}/`;\n  basePath = `/${repo}`;\n}\nmodule.exports = { assetPrefix, basePath };\n", 'basePath'],
        ['a reassigned config', "let config = { reactStrictMode: true };\nif (process.env.STATIC) config = { ...config, output: 'export' };\nexport default config;\n", 'output'],
        ['a reassigned module.exports', "module.exports = { reactStrictMode: true };\nif (process.env.STATIC) module.exports = { ...module.exports, output: 'export' };\n", 'output'],
        ['Object.assign with another value', "const config = {};\nObject.assign(config, { basePath: process.env.BASE });\nexport default config;\n", 'basePath'],
        ['Object.assign in an if', "const config = {};\nif (process.env.X) Object.assign(config, { basePath: '/docs' });\nexport default config;\n", 'basePath'],
        ['Object.assign with an import', "import extra from './extra.mjs';\nconst config = {};\nObject.assign(config, extra);\nexport default config;\n", 'output and basePath'],
        ['a function that takes the config', "import { setUp } from './setup.mjs';\nconst config = {};\nsetUp(config);\nexport default config;\n", 'output and basePath'],
        ['a function that takes a config made in a function', "import { setUp } from './setup.mjs';\nexport default () => {\n  const c = {};\n  setUp(c);\n  return c;\n};\n", 'output and basePath'],
        ['a function that assigns the variable', "let basePath = '';\nfunction set() {\n  basePath = '/docs';\n}\nset();\nexport default { basePath };\n", 'basePath'],
        ['a destructuring assignment', "let basePath = '';\n({ basePath } = process.env);\nexport default { basePath };\n", 'basePath'],
        ['an appended value', "let basePath = '/a';\nbasePath += process.env.X;\nexport default { basePath };\n", 'basePath'],
        ['an appended member', "const c = { basePath: '/a' };\nc.basePath += '/b';\nexport default c;\n", 'basePath'],
        ['a plugin of its own that sets basePath', "const withDocs = (c) => ({ ...c, basePath: '/docs' });\nexport default withDocs({});\n", 'basePath'],
        ['a reassignment in a config function', "export default (phase) => {\n  let c = {};\n  if (phase === 'x') c = { basePath: '/docs' };\n  return c;\n};\n", 'basePath'],
        ['a computed key', "const k = 'basePath';\nexport default { [k]: '/docs' };\n", 'output and basePath'],
        ['a computed key over a plain one', "const k = 'basePath';\nexport default { basePath: '/a', [k]: '/docs' };\n", 'output and basePath'],
        ['a computed member', "const c = {};\nconst k = 'basePath';\nc[k] = '/docs';\nexport default c;\n", 'output and basePath'],
        ['a computed member in a loop', "const c = {};\nfor (const k of ['basePath']) c[k] = '/docs';\nexport default c;\n", 'output and basePath'],
        ['a computed member in a config function', "export default () => {\n  const c = {};\n  c[process.env.K] = '/docs';\n  return c;\n};\n", 'output and basePath'],
        ['a plugin of its own that takes options first', "const withX = (o) => (c) => ({ ...c, basePath: o.p });\nexport default withX({ p: '/docs' })({});\n", 'basePath'],
        ['the same plugin under a name', "const withX = (o) => (c) => ({ ...c, basePath: o.p });\nconst w = withX({ p: '/docs' });\nexport default w({});\n", 'basePath'],
        ['a plugin of its own that spreads its options', "const withX = (o) => (c) => ({ ...c, ...o });\nexport default withX({ basePath: '/docs' })({});\n", 'basePath'],
        ['a plugin of its own with a computed key', "const withX = (k, v) => (c) => ({ ...c, [k]: v });\nexport default withX('basePath', '/docs')({});\n", 'output and basePath'],
        ['a plugin of its own that sets a computed member', "const withX = (c) => {\n  c[process.env.K] = '/docs';\n  return c;\n};\nexport default withX({});\n", 'output and basePath'],
        ['a delete in an if', "const c = { basePath: '/docs' };\nif (process.env.X) delete c.basePath;\nexport default c;\n", 'basePath'],
        ['a mutation through another name', "const c = {};\nconst d = c;\nd.basePath = '/docs';\nexport default c;\n", 'basePath'],
        ['a mutation of an imported object', "import { c } from './c.mjs';\nc.basePath = '/docs';\nexport default { a: c };\n", 'basePath'],
        ['a mutation of one of two configs', "const a = {};\nconst b = {};\na.basePath = '/docs';\nexport default process.env.X ? a : b;\n", 'basePath'],
        ['a mutation of what one phase returns', "const c = {};\nc.basePath = '/docs';\nexport default (phase) => {\n  if (phase === 'x') return {};\n  return c;\n};\n", 'basePath'],
        ['a mutation after a plugin got the object', "import { withX } from 'x';\nconst c = {};\nconst out = withX(c);\nc.basePath = '/docs';\nexport default out;\n", 'basePath'],
        ['a mutation before a plugin makes the config from another object', "import { withX } from 'x';\nconst other = {};\nlet c = {};\nc.basePath = '/docs';\nc = withX(other);\nexport default c;\n", 'basePath'],
        ['a mutation of a config function', "const c = () => ({});\nc.basePath = '/docs';\nexport default c;\n", 'basePath'],
        ['a mutation of what Object.assign copies', "const extra = {};\nextra.basePath = '/docs';\nconst c = {};\nObject.assign(c, extra);\nexport default c;\n", 'basePath'],
        ['a delete on an object that is copied', "const a = {};\nconst b = { basePath: '/b' };\na.basePath = process.env.X;\ndelete b.basePath;\nexport default { ...a, ...b };\n", 'basePath'],
        ['a spread that may have the key', "let extra = {};\nif (process.env.X) extra = { basePath: '/docs' };\nexport default { basePath: '/a', ...extra };\n", 'basePath'],
        ['a mutation after the object was spread', "const base = {};\nconst c = { ...base };\nbase.basePath = '/docs';\nexport default c;\n", 'basePath'],
        ['a mutation that a later key may replace', "const base = {};\nbase.basePath = '/x';\nexport default { ...base, basePath: '/docs' };\n", 'basePath'],
        ['a mutation before the config is made again', "let c = {};\nc.basePath = '/x';\nc = { basePath: '/docs' };\nexport default c;\n", 'basePath'],
        ['a mutation before the config is made empty again', "let c = {};\nc.basePath = '/x';\nc = {};\nexport default c;\n", 'basePath'],
        ['a mutation before Object.assign', "const c = {};\nc.basePath = '/x';\nexport default Object.assign(c, { basePath: '/docs' });\n", 'basePath'],
        ['a mutation of the second argument of a plugin', "import { withX } from 'x';\nconst c = {};\nconst more = {};\nmore.basePath = '/docs';\nexport default withX(c, more);\n", 'basePath'],
        ['a plugin of its own that changes a copy', "const withX = (c) => {\n  const next = { ...c };\n  next.basePath = '/docs';\n  return next;\n};\nexport default withX({});\n", 'basePath'],
        ['a plugin of its own that adds a shared object', "const shared = {};\nshared.basePath = '/docs';\nconst withX = (c) => ({ ...c, ...shared });\nexport default withX({});\n", 'basePath'],
        ['a plugin of its own that assigns a shared object', "const shared = { basePath: '/docs' };\nconst withX = (c) => Object.assign({}, c, shared);\nexport default withX({});\n", 'basePath'],
        ['a syntax error', 'export default {\n', 'output and basePath'],
      ])('warns that the tag paths need a check with %s', async (_n, config, keys) => {
        const r = await withNext(config);
        expect(r.text()).toContain(`Warning: Init could not read ${keys} from next.config.mjs`);
      });

      const LAYOUT = (tag: string) => `import { Analytics } from 'trail-analytics/next';\nexport default function L({ children }) {\n  return <html><body>{children}${tag}</body></html>;\n}\n`;
      it.each([
        ['corrected paths', '<Analytics site="demo" src="/docs/t/t.js" api="/docs/t/e" />', '<Analytics site="shop" src="/docs/t/t.js" api="/docs/t/e" />'],
        ['a corrected src only', '<Analytics site="shop" src="/docs/t/t.js" />', '<Analytics site="shop" src="/docs/t/t.js" />'],
        ['an expression', '<Analytics site="shop" src={src} />', '<Analytics site="shop" src={src} />'],
      ])('keeps %s on a rerun while next.config cannot be read', async (_n, tag, want) => {
        const d = fixture('next16-app');
        writeFileSync(join(d, 'next.config.mjs'), 'export default { basePath: process.env.BASE_PATH };\n');
        writeFileSync(join(d, 'app/layout.tsx'), LAYOUT(tag));
        const r = await run(d, ['--yes', '--no-install']);
        expect(r.code).toBe(0);
        expect(read(d, 'app/layout.tsx')).toBe(LAYOUT(want));
        expect(r.text()).toContain('Init could not read basePath from next.config.mjs');
        expect(r.text()).toContain('left src and api in app/layout.tsx as they are');
        expect(r.text()).not.toContain('the tag it wrote');
      });

      it('keeps the paths its own warning asked for, and sets them once the config can be read', async () => {
        const d = fixture('next16-app');
        writeFileSync(join(d, 'next.config.mjs'), 'export default { basePath: process.env.BASE_PATH };\n');
        expect((await run(d, ['--yes', '--no-install'])).text()).toContain('check the tag it wrote: src="/t/t.js" api="/t/e"');
        const fixed = read(d, 'app/layout.tsx').replace('src="/t/t.js" api="/t/e"', 'src="/docs/t/t.js" api="/docs/t/e"');
        writeFileSync(join(d, 'app/layout.tsx'), fixed);
        const again = await run(d, ['--yes', '--no-install']);
        expect(read(d, 'app/layout.tsx')).toBe(fixed);
        expect(again.text()).toContain('Nothing to change');
        writeFileSync(join(d, 'next.config.mjs'), "export default { basePath: '/shop' };\n");
        await run(d, ['--yes', '--no-install']);
        expect(read(d, 'app/layout.tsx')).toContain('src="/shop/t/t.js" api="/shop/t/e"');
      });

      it.each([
        ['paths without the basePath that can be read', "export default { basePath: '/docs', output: process.env.OUT };\n", 'src="/t/t.js" api="/t/e"', 'src="/docs/t/t.js" api="/docs/t/e"'],
        ['the proxy paths of a static export', "export default { basePath: process.env.BASE, output: 'export' };\n", 'src="/t/t.js" api="/t/e"', 'src="https://trail.example.com/_t/t.js" api="https://trail.example.com/_t/e"'],
        ['the direct paths of what may be an export', "export default { basePath: '/docs', output: process.env.OUT };\n", 'src="https://trail.example.com/_t/t.js" api="https://trail.example.com/_t/e"', undefined],
      ])('corrects only %s', async (_n, config, tag, want) => {
        const d = fixture('next16-app');
        writeFileSync(join(d, 'next.config.mjs'), config);
        writeFileSync(join(d, 'app/layout.tsx'), LAYOUT(`<Analytics site="shop" ${tag} />`));
        const r = await run(d, ['--yes', '--no-install']);
        expect(read(d, 'app/layout.tsx')).toContain(`<Analytics site="shop" ${want ?? tag} />`);
        expect(r.text().includes('as they are')).toBe(want === undefined);
        expect(r.text().includes('Init could not read')).toBe(!config.includes("'export'")); // an export does not use the basePath
      });

      it('keeps the corrected paths of pages/_app too', async () => {
        const d = fixture('next15-pages');
        writeFileSync(join(d, 'next.config.mjs'), 'export default { basePath: process.env.BASE_PATH };\n');
        writeFileSync(join(d, 'pages/_app.tsx'), "import { Analytics } from 'trail-analytics/react';\nexport default function App({ Component, pageProps }) { return <><Component {...pageProps} /><Analytics site=\"shop\" src=\"/docs/t/t.js\" /></>; }\n");
        const r = await run(d, ['--yes', '--no-install']);
        expect(r.code).toBe(0);
        expect(r.text()).toContain('left src and api in pages/_app.tsx as they are');
        writeFileSync(join(d, 'next.config.mjs'), "export default { basePath: '/shop' };\n"); // now it is known to be wrong
        expect((await run(d, ['--yes', '--no-install'])).code).toBe(2);
      });

      it('stays quiet for a config with nothing to miss', async () => {
        for (const c of ["const c = { images: {} };\nconst withX = (c) => ({ ...c, images: { ...c.images } });\nexport default withX(c);\n", 'export default {};\n', "const seen = {};\nfor (const k of ['a']) seen[k] = 1;\nconst withX = (o) => (c) => ({ ...c, env: o });\nexport default withX({ a: 1 })({ async headers() { const h = {}; h[seen.a] = 1; return []; } });\n", "export default { output: process.env.CI ? 'standalone' : undefined };\n", "const withX = (c) => c;\nexport default withX([], { images: {} });\n", "let c = {};\nif (process.env.X) c = { ...c, images: {} };\nconsole.log(c);\nexport default c;\n", "let output;\nif (process.env.DOCKER) output = 'standalone';\nmodule.exports = { output };\n"]) expect((await withNext(c)).text()).not.toContain('Init could not read');
      });
    });

    it('i18n (Pages Router) keeps the tag at /t/e', async () => {
      const d = fixture('next15-pages');
      writeFileSync(join(d, 'next.config.js'), "module.exports = { i18n: { locales: ['en', 'de'], defaultLocale: 'en' } };\n");
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.text()).toContain('api="/t/e"');
      expect(r.text()).not.toContain('/de/t/e');
    });
  });

  describe('root layouts', () => {
    it('TestInitReportAgentSkillsLayout edits src/app/[locale]/layout.tsx', async () => {
      const d = fixture('report-agent-skills');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      expect(read(d, 'src/app/[locale]/layout.tsx')).toContain('<Analytics site="shop" src="/t/t.js" api="/t/e" />');
      expect(existsSync(join(d, 'src/app/layout.tsx'))).toBe(false);
    });

    it('TestInitReportPlumb aliases next to the Vercel tag in a .jsx layout', async () => {
      const d = fixture('report-plumb');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      const l = read(d, 'app/layout.jsx');
      expect(l).toContain('import { Analytics } from "@vercel/analytics/next";');
      expect(l).toContain("import { Analytics as TrailAnalytics } from 'trail-analytics/next';");
      expect(l).toContain('        <Analytics />\n        <TrailAnalytics site="shop" src="/t/t.js" api="/t/e" />\n      </body>');
    });

    it('TestInitReportTermui keeps the body attributes and aliases', async () => {
      const d = fixture('report-termui');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.code).toBe(0);
      const l = read(d, 'src/app/layout.tsx');
      expect(l).toContain('<body className="dark">');
      expect(l).toContain('<TrailAnalytics site="shop"');
      expect(read(d, 'src/proxy.ts')).toContain('export default function proxy');
    });

    it('TestInitReportGenzcareer aliases next to the local Analytics component', async () => {
      const d = fixture('report-genzcareer');
      await run(d, ['--yes', '--no-install']);
      const l = read(d, 'app/layout.tsx');
      expect(l).toContain('import { Analytics } from "@/components/analytics";');
      expect(l).toContain("import { Analytics as TrailAnalytics } from 'trail-analytics/next';");
    });

    it('warns about a hand-added Trail script', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'app/layout.tsx'), read(d, 'app/layout.tsx').replace('{children}', '{children}\n<script defer src="https://t.example.com/_t/t.js" data-site="shop" />'));
      const r = await run(d, ['--dry-run']);
      expect(r.text()).toContain('also loads the Trail script by hand (line 10); remove it, the component replaces it.');
    });

    it('does not add a second tag when one is there from trail-analytics/react or in a component', async () => {
      const d = fixture('next16-app');
      const layout = (from: string, tag: string) => `import { ${tag} } from '${from}';\nexport default ({ children }) => <html><body>{children}<${tag} site="shop" /></body></html>;\n`;
      writeFileSync(join(d, 'app/layout.tsx'), layout('trail-analytics/react', 'Analytics'));
      expect((await run(d, ['--yes', '--no-install'])).code).toBe(0);
      expect(read(d, 'app/layout.tsx')).toBe(layout('trail-analytics/react', 'Analytics').replace('site="shop"', 'site="shop" src="/t/t.js" api="/t/e"'));

      writeFileSync(join(d, 'app/layout.tsx'), layout('../components/stats', 'Stats'));
      mkdirSync(join(d, 'components'));
      const stats = (paths: string) => writeFileSync(join(d, 'components/stats.tsx'), `import { Analytics } from 'trail-analytics/react';\nexport const Stats = () => <Analytics site="shop"${paths} />;\n`);
      stats('');
      const old = await run(d, ['--yes', '--no-install']);
      expect(old.code).toBe(2);
      expect(old.text()).toContain('components/stats.tsx already loads Trail, but not from the paths your site serves');
      stats(' src="/t/t.js" api="/t/e"');
      const good = await run(d, ['--yes', '--no-install']);
      expect(good.code).toBe(0);
      expect(good.text()).toContain('components/stats.tsx already loads Trail, so init did not add a tag');
      expect(read(d, 'app/layout.tsx')).toBe(layout('../components/stats', 'Stats'));
    });

    it('TestInitIdempotent on every report fixture: a second plan has no changes', async () => {
      for (const name of ['report-agent-skills', 'report-genzcareer', 'report-reelcn', 'report-plumb', 'report-termui']) {
        const d = fixture(name);
        const cwd = name === 'report-reelcn' ? join(d, 'apps/www') : d;
        await run(cwd, ['--yes', '--no-install']);
        const p = plan(detect(cwd), { url: 'https://trail.example.com', site: 'shop', token: TOKEN }, nodeFs(cwd, () => undefined));
        expect(p.changes, name).toEqual([]);
      }
    });
  });

  describe('package manager, workspaces and lockfiles', () => {
    it('TestInitReportCrivello writes the dependency and installs at the workspace root', async () => {
      const d = fixture('report-crivello');
      const app = join(d, 'apps/web');
      const r = await run(app, ['--yes']);
      expect(r.code).toBe(0);
      const pkg = JSON.parse(read(app, 'package.json'));
      expect(pkg.dependencies['trail-analytics']).toBe('^0.3.1');
      expect(Object.keys(pkg.dependencies)).toEqual(['@vercel/analytics', 'next', 'react', 'react-dom', 'trail-analytics']);
      expect(r.spawn).toHaveBeenCalledWith('pnpm', ['install'], { cwd: d, shell: false });
      expect(existsSync(join(app, 'pnpm-lock.yaml'))).toBe(false);
      expect(read(app, 'src/app/layout.tsx')).toContain('<TrailAnalytics site="shop"');
      expect(r.text()).toContain('+    "trail-analytics": "^0.3.1"');
    });

    it('TestInitReportTermuiNoLockfile updates package.json and does not install', async () => {
      const d = fixture('report-termui');
      const r = await run(d, ['--yes']);
      expect(r.code).toBe(0);
      expect(r.spawn).not.toHaveBeenCalled();
      expect(JSON.parse(read(d, 'package.json')).dependencies['trail-analytics']).toBe('^0.3.1');
      expect(r.text()).toContain('No lockfile found, so init did not install (that would create one). Run your usual install.');
      expect(existsSync(join(d, 'package-lock.json'))).toBe(false);
    });

    it('--no-install still writes the dependency and says what to run', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package-lock.json'), '{}');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.spawn).not.toHaveBeenCalled();
      expect(JSON.parse(read(d, 'package.json')).dependencies['trail-analytics']).toBe('^0.3.1');
      expect(r.text()).toContain('Not installing (--no-install). Run: npm install');
    });

    it('keeps tab indentation and the trailing newline, and edits devDependencies in place', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package.json'), '{\n\t"dependencies": {\n\t\t"next": "^16.0.0"\n\t},\n\t"devDependencies": {\n\t\t"trail-analytics": "^0.2.0"\n\t}\n}\n');
      await run(d, ['--yes', '--no-install']);
      const txt = read(d, 'package.json');
      expect(txt).toBe('{\n\t"dependencies": {\n\t\t"next": "^16.0.0"\n\t},\n\t"devDependencies": {\n\t\t"trail-analytics": "^0.3.1"\n\t}\n}\n');
    });

    it('leaves workspace: and current ranges alone', async () => {
      for (const range of ['workspace:*', '^0.3.2']) {
        const d = fixture('next16-app');
        writeFileSync(join(d, 'package.json'), JSON.stringify({ dependencies: { next: '^16.0.0', 'trail-analytics': range } }));
        const before = read(d, 'package.json');
        const r = await run(d, ['--yes']);
        expect(read(d, 'package.json'), range).toBe(before);
        expect(r.spawn).not.toHaveBeenCalled();
      }
    });

    it('warns when the repo pins a different package manager version', async () => {
      const d = fixture('report-crivello');
      const r = await run(join(d, 'apps/web'), ['--yes'], io({ pmVersion: () => '8.0.0' }));
      expect(r.text()).toContain('Your repo pins pnpm@9.15.9; you have 8.0.0. Init ran pnpm install anyway; if the lockfile changes more than the trail-analytics lines, run it with npx pnpm@9.15.9 install.');
    });

    it('a failed install exits 1 with the exact command and says the rest was written', async () => {
      const d = fixture('next16-app');
      writeFileSync(join(d, 'package-lock.json'), '{}');
      const r = await run(d, ['--yes'], io({ spawn: vi.fn(async () => 1) }));
      expect(r.code).toBe(1);
      expect(r.text()).toContain('npm install');
      expect(r.text()).toContain('All other changes were written.');
      expect(existsSync(join(d, 'proxy.ts'))).toBe(true);
      expect(JSON.parse(read(d, 'package.json')).dependencies['trail-analytics']).toBe('^0.3.1');
    });

    it('uses shell on win32', () => {
      expect(spawnOptions('win32')).toEqual({ shell: true });
      expect(spawnOptions('darwin')).toEqual({ shell: false });
      expect(spawnOptions('linux')).toEqual({ shell: false });
    });

    it('reads the Next version from the lockfile at the workspace root', () => {
      const d = fixture('report-crivello');
      writeFileSync(join(d, 'apps/web/package.json'), JSON.stringify({ name: 'w', dependencies: { next: 'latest' } }));
      expect(detect(join(d, 'apps/web')).nextMajor).toBe(16);
    });
  });

  describe('output (task 10)', () => {
    it('non-TTY prints DRY RUN first and last', async () => {
      const d = fixture('next16-app');
      const r = await run(d, ['--no-install']);
      expect(r.code).toBe(1);
      const banner = 'DRY RUN: nothing will be written. Add --yes to apply.';
      expect(r.out[0]).toContain(banner);
      expect(r.out[r.out.length - 1]).toContain(banner);
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
    });

    it('--dry-run also gets the banner and writes nothing', async () => {
      const d = fixture('next16-app');
      const r = await run(d, ['--dry-run', '--no-install'], io({ isTTY: true }));
      expect(r.out[0]).toContain('DRY RUN');
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
    });

    it('applying prints the plain banner first', async () => {
      const d = fixture('next16-app');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.out[0]).toContain('trail-analytics init');
      expect(r.text()).not.toContain('DRY RUN');
    });

    it('prints sections in order', async () => {
      const d = fixture('report-agent-skills');
      const r = await run(d, ['--no-install', '--dry-run']);
      const t = r.text();
      const at = (s: string) => {
        const i = t.indexOf(s);
        expect(i, s).toBeGreaterThan(-1);
        return i;
      };
      const order = [at('DRY RUN'), at('Next.js'), at('accepts the crawl token'), at('+++ b/'), at('Environment (set before you deploy):'), at('Testing: Trail ignores localhost'), at('If Cloudflare sits in front')];
      expect([...order].sort((a, b) => a - b)).toEqual(order);
    });

    it('stops before writing when the token is rejected (401)', async () => {
      const d = fixture('next16-app');
      const fetch = (async (u: any) => new Response('', { status: String(u).includes('/_t/t.js') ? 200 : 401 })) as unknown as typeof globalThis.fetch;
      const r = await run(d, ['--yes', '--no-install'], io({ fetch }));
      expect(r.code).toBe(1);
      expect(r.text()).toContain('Error:');
      expect(r.text()).toContain('token rejected');
      expect(existsSync(join(d, 'proxy.ts'))).toBe(false);
      expect(existsSync(join(d, '.env.local'))).toBe(false);
    });

    it('--offline skips the check', async () => {
      const d = fixture('next16-app');
      const fetch = vi.fn(async () => new Response('', { status: 500 })) as unknown as typeof globalThis.fetch;
      const r = await run(d, ['--yes', '--no-install', '--offline'], io({ fetch }));
      expect(r.code).toBe(0);
      expect(fetch).not.toHaveBeenCalled();
    });

    it('prints wrangler commands for the agent-skills fixture', async () => {
      const d = fixture('report-agent-skills');
      const r = await run(d, ['--no-install', '--dry-run']);
      expect(r.text()).toContain('npx wrangler secret put TRAIL_CRAWL_TOKEN');
      expect(r.text()).toContain('.dev.vars');
    });

    it('prints the localhost note', async () => {
      const d = fixture('next16-app');
      const r = await run(d, ['--yes', '--no-install']);
      expect(r.text()).toContain('Trail ignores localhost and automated browsers. To see events locally add dev to the tag (<Analytics … dev />)');
      expect(r.text()).toContain('npx trail-analytics verify --url https://<your-site>');
    });

    it('never prints the token in envSteps', async () => {
      const d = fixture('report-agent-skills');
      const r = await run(d, ['--no-install', '--dry-run']);
      expect(r.text()).not.toContain(TOKEN);
      expect(r.text()).toMatch(/TRAIL_CRAWL_TOKEN.* \.env\.local\)"/);
    });
  });
});
