import { needsInstall, VERSION } from './version';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import type { Project } from './detect';
import type { Change } from './diff';
import { withoutComments } from './ast';
import { editAstroConfig, readAstroConfig } from './astroconfig';
import { wrapHook } from './hook';
import { CLOUDFLARE_DEPS, CLOUDFLARE_FILES } from './host';
import { editLayout, findRootLayouts, findTag, handScriptLines, importsTag, loadsTrail } from './layout';
import { readNextConfig } from './nextconfig';
import * as T from './templates';
import { parseJson } from './workspace';

export interface PlanFs {
  read(rel: string): string | null;
  isDir(rel: string): boolean;
  /** What git says about its ignore rules for `rel`; undefined when it cannot say. */
  gitIgnored(rel: string): boolean | undefined;
  /** `git ls-files --error-unmatch -- rel` exited 0. */
  gitTracked(rel: string): boolean;
  /** Entry names of a directory, [] on error. */
  list(rel: string): string[];
}

export interface PlanOptions { url: string; site: string; token: string }

export interface Plan {
  changes: Change[];
  manual: string[];
  warnings: string[];
  /** The env file, when the token is or will be in it. */
  envFile?: string;
  install?: { cmd: string; args: string[]; cwd: string };
}

export function nodeFs(cwd: string, gitIgnored: PlanFs['gitIgnored'], gitTracked: (rel: string) => boolean = () => false): PlanFs {
  return {
    read: (rel) => {
      try {
        return readFileSync(join(cwd, rel), 'utf8');
      } catch {
        return null;
      }
    },
    isDir: (rel) => {
      try {
        return statSync(join(cwd, rel)).isDirectory();
      } catch {
        return false;
      }
    },
    gitIgnored,
    gitTracked,
    list: (rel) => {
      try {
        return readdirSync(join(cwd, rel));
      } catch {
        return [];
      }
    },
  };
}

const eolOf = (s: string | null) => (s && /\r\n/.test(s) ? '\r\n' : '\n');
const firstExisting = (fs: PlanFs, names: string[]) => names.find((n) => fs.read(n) !== null);

interface TagPaths {
  src: string;
  api: string;
  /** Whether a tag keeps its src: next.config could not be read, and nothing init did read says the src is wrong. '' is an expression. */
  keep(src: string | undefined): boolean;
}

const dirOf = (s: string) => s.replace(/[^/]*$/, '');
const isUrl = (s: string) => /^https?:/.test(s);

/** Whether a script path that a tag names works on this site. */
const serves = (tp: TagPaths) => (s: string) => tp.keep(s) || isUrl(s) || s.includes('/_t/') || dirOf(s) === dirOf(tp.src);

const NOT_SOURCE = new Set(['node_modules', 'public', 'dist', 'build', 'out', 'coverage']);

/** The project's own files under `dir`, other than `skip`, that load Trail in the browser. */
function trailFiles(fs: PlanFs, dir: string, skip: string[], depth = 0): string[] {
  return fs.list(dir || '.').sort().flatMap((n) => {
    const rel = dir ? `${dir}/${n}` : n;
    if (n.startsWith('.') || NOT_SOURCE.has(n) || skip.includes(rel)) return [];
    if (/\.[jt]sx?$/.test(n)) return importsTag(fs.read(rel) ?? '', rel) ? [rel] : [];
    // A folder with a package.json of its own is another app or package. The depth stops a link that leads back up.
    return depth < 8 && fs.isDir(rel) && fs.read(`${rel}/package.json`) === null ? trailFiles(fs, rel, skip, depth + 1) : [];
  });
}

/** pages/_app or pages/_document, when it already loads Trail in a way that works here. */
function appWithTrail(fs: PlanFs, at: string, o: PlanOptions, tp: TagPaths): string | undefined {
  return ['_app', '_document']
    .map((n) => firstExisting(fs, ['tsx', 'jsx', 'ts', 'js'].map((e) => `${at}pages/${n}.${e}`)))
    .find((f) => f && loadsTrail(fs.read(f)!, f, o.site, serves(tp), f.includes('/_document.')));
}

/**
 * The root layouts whose tag init sets. A component of the user's own that loads Trail (`other`) takes the place of a new
 * tag: only the first tag on a page counts, so a second one would do nothing.
 */
function layoutTags(fs: PlanFs, at: string, files: string[], o: PlanOptions, tp: TagPaths): { other?: string; edit: string[] } {
  const tagged = files.filter((f) => findTag(fs.read(f)!, f));
  if (tagged.length === files.length) return { edit: files };
  const others = trailFiles(fs, '', [...files, `${at}pages`]);
  const other = others.find((f) => loadsTrail(fs.read(f)!, f, o.site, serves(tp))) ?? others[0];
  return { other, edit: other ? tagged : files };
}

function planLayout(fs: PlanFs, p: Project, o: PlanOptions, out: Plan, tp: TagPaths) {
  const at = p.srcDir ? 'src/' : '';
  if (p.router !== 'app') {
    if (!appWithTrail(fs, at, o, tp)) out.manual.push(T.pagesSnippet(o.site, at, tp.src, tp.api));
    return;
  }
  planMixedPages(fs, at, o, out, tp);
  const appDir = `${at}app`;
  const files = findRootLayouts(fs, appDir);
  if (!files.length) {
    out.manual.push(`No root layout (a layout with <html>) found in ${appDir}/layout.* or ${appDir}/[*]/layout.*.\n\n${T.layoutSnippet(o.site, `${appDir}/layout`, tp.src, tp.api)}`);
    return;
  }
  const { other, edit } = layoutTags(fs, at, files, o, tp);
  if (other) {
    if (loadsTrail(fs.read(other)!, other, o.site, serves(tp))) out.warnings.push(`${other} already loads Trail, so init did not add a tag to the root layout. Check that every page renders it.`);
    else out.manual.push(T.otherTag(other, o.site, tp.src, tp.api));
  }
  for (const file of edit) {
    const before = fs.read(file)!;
    const e = editLayout(before, file, { site: o.site, src: tp.src, api: tp.api }, tp.keep(findTag(before, file)?.src));
    if (e && 'manual' in e) out.manual.push(`${e.manual}\n\n${T.layoutSnippet(o.site, file, tp.src, tp.api)}`);
    else if (e) out.changes.push({ path: file, before, after: e.after });
    for (const n of handScriptLines(before, file)) out.warnings.push(`${file} also loads the Trail script by hand (line ${n}); remove it, the component replaces it.`);
  }
}

function planNext(fs: PlanFs, p: Project, o: PlanOptions, out: Plan) {
  const at = p.srcDir ? 'src/' : '';
  const cfg = readNextConfig(fs);
  const staticExport = cfg.output === 'export';
  const base = cfg.basePath ?? '';
  // A static export loads Trail from its server, whatever the basePath is.
  const unknown = staticExport ? [] : cfg.unknown;
  const src = staticExport ? `${o.url}/_t/t.js` : `${base}/t/t.js`;
  const tp: TagPaths = {
    src,
    api: staticExport ? `${o.url}/_t/e` : `${base}/t/e${cfg.trailingSlash ? '/' : ''}`,
    keep: (s) => s !== undefined && unknown.length > 0 && (s === '' || isUrl(s) || unknown.includes('basePath') || dirOf(s) === dirOf(src)),
  };
  if (unknown.length) {
    // The warning asks for a correction by hand, so a tag that has paths keeps them.
    const files = p.router === 'app' ? findRootLayouts(fs, `${at}app`) : [];
    const app = appWithTrail(fs, at, o, tp);
    const kept = [...files.filter((f) => tp.keep(findTag(fs.read(f)!, f)?.src)), ...(app ? [app] : [])];
    const wrote = p.router === 'app' ? layoutTags(fs, at, files, o, tp).edit.some((f) => !kept.includes(f)) || !files.length : !app;
    out.warnings.push(T.unreadConfig(cfg.file!, unknown, wrote ? tp : undefined, `${o.url}/_t`, kept));
  }
  if (staticExport) {
    out.warnings.push(T.STATIC_EXPORT_WARNING);
  } else if (p.hookFile) {
    const src = fs.read(p.hookFile) ?? '';
    const name = /(?:^|\/)middleware\.[a-z]+$/.test(p.hookFile) ? 'middleware' : 'proxy';
    const e = wrapHook(src, p.hookFile, name);
    if (e.kind === 'manual') {
      out.manual.push(`${e.reason}.\n\n${e.snippet}`);
    } else {
      if (e.after !== src) out.changes.push({ path: p.hookFile, before: src, after: e.after });
      if (e.matcher.status === 'dynamic') out.manual.push(T.matcherDynamicSnippet(p.hookFile));
      else if (e.matcher.status !== 'none' && e.matcher.narrow) out.manual.push(T.narrowMatcher(p.hookFile, (e.matcher.entries ?? []).join(', ')));
    }
  } else {
    const known = p.nextMajor !== undefined;
    const name: 'proxy' | 'middleware' = known && p.nextMajor! >= 16 ? 'proxy' : 'middleware';
    if (!known) out.warnings.push(T.UNKNOWN_NEXT_WARNING);
    out.changes.push({ path: `${at}${name}.${p.ext}`, before: null, after: T.nextHook(name, p.ext) });
  }
  planLayout(fs, p, o, out, tp);
  for (const d of ['app/t', 'src/app/t', 'pages/t', 'src/pages/t']) if (fs.isDir(d)) out.warnings.push(`${d} exists: requests to /t/t.js and /t/e are served by Trail; other /t/... paths still reach your routes.`);
}

function planAstro(fs: PlanFs, p: Project, o: PlanOptions, out: Plan) {
  if (p.astroOutput === 'static') out.warnings.push(p.astroAdapter ? T.MIXED_WARNING : T.STATIC_WARNING);
  else if (!p.astroOutput) out.warnings.push(T.UNKNOWN_OUTPUT_WARNING);
  for (const d of ['src/pages/t']) if (fs.isDir(d)) out.warnings.push(`${d} exists: requests to /t/t.js and /t/e are served by Trail; other /t/... paths still reach your pages.`);
  const file = firstExisting(fs, ['astro.config.mjs', 'astro.config.ts', 'astro.config.js', 'astro.config.mts']);
  const before = file ? fs.read(file)! : null;
  if (!file || before == null) {
    out.manual.push(T.astroSnippet(o.site));
    return;
  }
  const cfg = readAstroConfig(before, file);
  const text = cfg ? withoutComments(before, cfg.ast) : before;
  if (p.astroOutput !== 'static' && /@astrojs\/node/.test(text) && !/\bsite\s*:/.test(text) && !/allowedDomains/.test(text)) out.warnings.push(T.ORIGIN_WARNING);
  const after = cfg ? editAstroConfig(before, cfg, o.site) : 'manual';
  if (after === 'manual') out.manual.push(`Init could not edit ${file} safely, so it left the file alone. ${T.astroSnippet(o.site)}`);
  else if (after !== null) out.changes.push({ path: file, before, after });
}

/** Whether a .gitignore ignores `name`, by its text (simple globs; the last line that matches decides, a `!` line includes again). */
function ignoredByText(gitignore: string | null, name: string): boolean {
  let ignored = false;
  for (const raw of (gitignore ?? '').split(/\r?\n/)) {
    const [, not, l] = /^(!?)\/?(.*)$/.exec(raw.trim())!;
    if (!l || l.startsWith('#')) continue;
    const re = new RegExp('^' + l.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.') + '$');
    if (re.test(name)) ignored = !not;
  }
  return ignored;
}

export const envFileFor = (p: Pick<Project, 'framework'>) => (p.framework === 'next' ? '.env.local' : '.env');

/** A dotenv line: a quoted value, or everything up to a `#`; then spaces and a comment. */
const ENV_LINE = /^(\s*(?:export\s+)?)([A-Z0-9_]+)(\s*=\s*)("[^"]*"|'[^']*'|`[^`]*`|[^#]*?)(\s*(?:#.*)?)$/;
const unquote = (v: string) => (/^(["'`]).*\1$/.test(v) ? v.slice(1, -1) : v);

/** The value of `key` in a dotenv text, quotes removed, or undefined. */
export function readEnvValue(text: string | null, key: string): string | undefined {
  for (const l of (text ?? '').split(/\r?\n/)) {
    const m = ENV_LINE.exec(l);
    if (m && m[2] === key) return unquote(m[4]);
  }
  return undefined;
}

function planEnv(fs: PlanFs, p: Project, o: PlanOptions, out: Plan) {
  const file = envFileFor(p);
  const before = fs.read(file);
  const eol = eolOf(before);
  const wanted = [['TRAIL_URL', o.url], ['TRAIL_SITE', o.site], ['TRAIL_CRAWL_TOKEN', o.token]] as const;
  const tracked = before !== null && fs.gitTracked(file);
  if (tracked) {
    out.manual.push(`${file} is tracked by git, so init will not write the token into it. Run: git rm --cached ${file} && echo ${file} >> .gitignore, then rerun init. Or set the three variables only in your host (see below).`);
  } else {
    out.envFile = file;
    const lines = (before ?? '').split(/\r?\n/);
    const seen = new Set<string>();
    for (let i = 0; i < lines.length; i++) {
      const m = ENV_LINE.exec(lines[i]);
      const want = m && wanted.find(([k]) => k === m[2]);
      if (!m || !want) continue;
      seen.add(m[2]);
      if (unquote(m[4]) !== want[1]) lines[i] = `${m[1]}${m[2]}${m[3]}${want[1]}${m[5]}`;
    }
    const add = wanted.filter(([k]) => !seen.has(k)).map(([k, v]) => `${k}=${v}`);
    let after = lines.join(eol);
    if (add.length) after += (after === '' || after.endsWith('\n') ? '' : eol) + add.join(eol) + eol;
    if (after !== (before ?? '') || before === null) out.changes.push({ path: file, before, after });
  }
  const names = tracked ? [] : [file];
  const pkg = fs.read('package.json') ?? '';
  if (firstExisting(fs, CLOUDFLARE_FILES) || CLOUDFLARE_DEPS.some((d) => pkg.includes(`"${d}"`))) names.push('.dev.vars');
  const gi = fs.read('.gitignore');
  const ge = eolOf(gi);
  const todo = names.filter((n) => !(fs.gitIgnored(n) ?? ignoredByText(gi, n)));
  if (todo.length) {
    const base = gi ?? '';
    out.changes.push({ path: '.gitignore', before: gi, after: base + (base === '' || base.endsWith('\n') ? '' : ge) + todo.join(ge) + ge });
  }
}

const SECTIONS = ['dependencies', 'devDependencies'] as const;

/** package.json with trail-analytics set to ^VERSION, keeping indentation, EOL and the trailing newline; null when nothing changes. */
function withTrailDep(raw: string): string | null {
  let pkg: any;
  try {
    pkg = parseJson(raw);
  } catch {
    return null;
  }
  if (!pkg || typeof pkg !== 'object') return null;
  const where = SECTIONS.find((k) => pkg[k] && typeof pkg[k] === 'object' && 'trail-analytics' in pkg[k]);
  if (where) pkg[where]['trail-analytics'] = `^${VERSION}`;
  else {
    const deps: Record<string, string> = pkg.dependencies && typeof pkg.dependencies === 'object' ? pkg.dependencies : {};
    const keys = Object.keys(deps);
    const sorted = keys.every((k, i) => i === 0 || keys[i - 1] <= k);
    deps['trail-analytics'] = `^${VERSION}`;
    pkg.dependencies = sorted ? Object.fromEntries(Object.entries(deps).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) : deps;
  }
  const indent = /^([ \t]+)"/m.exec(raw)?.[1] ?? '  ';
  const eol = eolOf(raw);
  const out = (raw.startsWith('\uFEFF') ? '\uFEFF' : '') + JSON.stringify(pkg, null, indent).replace(/\n/g, eol) + (/\n$/.test(raw) ? eol : '');
  return out === raw ? null : out;
}

function planInstall(fs: PlanFs, p: Project, out: Plan) {
  if (!needsInstall(p.trailDep, VERSION)) return;
  const raw = fs.read('package.json');
  const after = raw === null ? null : withTrailDep(raw);
  if (raw !== null && after !== null) out.changes.push({ path: 'package.json', before: raw, after });
  if (p.ws.lockfile) out.install = { cmd: p.ws.pm, args: ['install', ...(p.ws.outside ? ['--ignore-workspace'] : [])], cwd: p.ws.root };
  else out.warnings.push('No lockfile found, so init did not install (that would create one). Run your usual install.');
}

const PAGE = /\.(?:tsx|ts|jsx|js|mdx|md)$/;

/** The first real page under pages/: not the API routes, nor the special files that are no page of their own. */
function firstPage(fs: PlanFs, dir: string, top = true): string | undefined {
  for (const n of fs.list(dir).sort()) {
    const rel = `${dir}/${n}`;
    if (fs.isDir(rel)) {
      const f = top && n === 'api' ? undefined : firstPage(fs, rel, false);
      if (f) return f;
    } else if (PAGE.test(n) && !/\.d\.ts$/.test(n) && !(top && /^(?:_app|_document|_error|404|500)\./.test(n))) return rel;
  }
  return undefined;
}

/** app/ and pages/ side by side: the root layout does not cover pages/, so its own _app needs the tag. */
function planMixedPages(fs: PlanFs, at: string, o: PlanOptions, out: Plan, tp: TagPaths) {
  const page = firstPage(fs, `${at}pages`);
  if (!page) return;
  if (appWithTrail(fs, at, o, tp)) return;
  out.manual.push(`This project also has Pages Router pages (${page}), which the root layout does not cover: without the script in _app, their visits are not recorded.\n\n${T.pagesSnippet(o.site, at, tp.src, tp.api)}`);
}

/** Everything init would do, without touching the disk. */
export function plan(p: Project, o: PlanOptions, fs: PlanFs): Plan {
  const out: Plan = { changes: [], manual: [], warnings: [] };
  if (p.framework === 'unknown') {
    out.manual.push(T.genericSnippet(o.url, o.site));
    return out;
  }
  if (p.framework === 'next') planNext(fs, p, o, out);
  else planAstro(fs, p, o, out);
  planEnv(fs, p, o, out);
  planInstall(fs, p, out);
  return out;
}
