import { existsSync, readFileSync } from 'node:fs';
import { dirname, join, relative, sep } from 'node:path';

export type PM = 'pnpm' | 'npm' | 'yarn' | 'bun';
export interface Workspace {
  root: string;
  pm: PM;
  pmVersion?: string;
  lockfile?: string;
  isWorkspace: boolean;
  /** `cwd` lies below a pnpm-workspace.yaml that does not list it: a plain `pnpm install` would act on that workspace. */
  outside?: boolean;
}

const LOCKS: [string, PM][] = [['pnpm-lock.yaml', 'pnpm'], ['yarn.lock', 'yarn'], ['bun.lock', 'bun'], ['bun.lockb', 'bun'], ['package-lock.json', 'npm']];

/** JSON.parse for a file that a Windows editor may have saved with a byte order mark. */
export const parseJson = (text: string): any => JSON.parse(text.replace(/^\uFEFF/, ''));

export const readJson = (p: string): any => {
  try {
    return parseJson(readFileSync(p, 'utf8'));
  } catch {
    return undefined;
  }
};

/** `pnpm@9.15.9+sha512.abc` gives { pm: 'pnpm', version: '9.15.9' }. */
function parsePackageManager(v: unknown): { pm: PM; version?: string } | undefined {
  const m = /^(pnpm|npm|yarn|bun)(?:@([^+\s]+))?/.exec(typeof v === 'string' ? v : '');
  return m ? { pm: m[1] as PM, version: m[2] } : undefined;
}

/** The package globs of a workspace root, or undefined when `dir` is none. */
function workspaceGlobs(dir: string): string[] | undefined {
  let yaml: string | undefined;
  try {
    yaml = readFileSync(join(dir, 'pnpm-workspace.yaml'), 'utf8');
  } catch {
    /* not a pnpm workspace */
  }
  if (yaml !== undefined) {
    const block = /^["']?packages["']?\s*:[ \t]*(?:#.*)?\r?\n((?:[ \t]*(?:-.*|#.*)?(?:\r?\n|$))*)/m.exec(yaml)?.[1];
    const inline = /^["']?packages["']?\s*:[ \t]*\[([^\]]*)\]/m.exec(yaml)?.[1];
    const items = block !== undefined ? block.split(/\r?\n/).map((l) => /^\s*-\s*(.*)$/.exec(l)?.[1] ?? '') : inline?.split(',');
    if (items) return items.map((x) => x.replace(/\s+#.*$/, '').trim().replace(/^(['"])(.*)\1$/, '$2')).filter(Boolean);
    // Only settings, no list: pnpm 10 takes the root alone, and pnpm 9 refuses the file.
    if (existsSync(join(dir, 'pnpm-lock.yaml'))) return [];
  }
  const w = readJson(join(dir, 'package.json'))?.workspaces;
  const globs = Array.isArray(w) ? w : w?.packages;
  return Array.isArray(globs) ? globs.filter((x) => typeof x === 'string') : w || yaml !== undefined ? [] : undefined;
}

function globRegex(glob: string): RegExp {
  const src = glob
    .replace(/^\.\//, '')
    .replace(/\/+$/, '')
    .split(/(\*\*\/|\*\*|\*|\{[^}]*\})/)
    .map((t) => {
      if (t === '**/') return '(?:.*/)?';
      if (t === '**') return '.*';
      if (t === '*') return '[^/]*';
      const esc = (x: string) => x.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      return /^\{.*\}$/.test(t) ? `(?:${t.slice(1, -1).split(',').map(esc).join('|')})` : esc(t);
    })
    .join('');
  return new RegExp(`^${src}$`);
}

/** True when the workspace at `root` lists `cwd` as a package. */
function includes(globs: string[], root: string, cwd: string): boolean {
  if (root === cwd) return true;
  const rel = relative(root, cwd).split(sep).join('/');
  let hit = false;
  for (const g of globs) {
    if (g.startsWith('!')) hit &&= !globRegex(g.slice(1)).test(rel);
    else hit ||= globRegex(g).test(rel);
  }
  return hit;
}

/**
 * Walks up from `cwd` (stopping at the first directory with a .git entry, or the filesystem root) to find the
 * workspace that lists `cwd`, the lockfile and the package manager the repo really uses. A project that no workspace
 * lists is its own root: a lockfile higher up belongs to something else and only hints at the package manager.
 */
export function findWorkspace(cwd: string): Workspace {
  const dirs: string[] = [];
  for (let d = cwd; ; d = dirname(d)) {
    dirs.push(d);
    if (existsSync(join(d, '.git')) || dirname(d) === d) break;
  }
  const lockIn = (d: string) => LOCKS.find(([f]) => existsSync(join(d, f)));
  const wsDir = dirs.find((d) => {
    const globs = workspaceGlobs(d);
    return globs !== undefined && includes(globs, d, cwd);
  });
  const root = wsDir ?? cwd;
  const lockDir = [root, cwd].find(lockIn);
  const lock = lockDir ? lockIn(lockDir) : undefined;
  const above = dirs.map(lockIn).find(Boolean);
  const declared = parsePackageManager(readJson(join(cwd, 'package.json'))?.packageManager) ?? parsePackageManager(readJson(join(root, 'package.json'))?.packageManager);
  const pm = declared?.pm ?? lock?.[1] ?? above?.[1] ?? 'npm';
  return {
    root,
    pm,
    pmVersion: declared?.version,
    lockfile: lock && lockDir ? join(lockDir, lock[0]) : undefined,
    isWorkspace: Boolean(wsDir),
    ...(!wsDir && pm === 'pnpm' && dirs.some((d) => existsSync(join(d, 'pnpm-workspace.yaml'))) ? { outside: true } : {}),
  };
}

/** The directories from `cwd` up to the workspace root, nearest first. */
export function dirsToRoot(cwd: string, root: string): string[] {
  const out = [cwd];
  for (let d = cwd; d !== root && dirname(d) !== d; ) {
    d = dirname(d);
    out.push(d);
  }
  return out;
}
