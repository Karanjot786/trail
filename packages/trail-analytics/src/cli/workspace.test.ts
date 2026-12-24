// @vitest-environment node
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { dirsToRoot, findWorkspace } from './workspace';

const FIX = resolve(__dirname, '../../test/fixtures');
const dirs: string[] = [];
const tmp = () => {
  const d = mkdtempSync(join(tmpdir(), 'trail-ws-'));
  dirs.push(d);
  return d;
};
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

describe('findWorkspace', () => {
  it('pnpm workspace app resolves root, pnpm and version', () => {
    const d = tmp();
    cpSync(join(FIX, 'report-crivello'), d, { recursive: true });
    const ws = findWorkspace(join(d, 'apps/web'));
    expect(ws).toEqual({ root: d, pm: 'pnpm', pmVersion: '9.15.9', lockfile: join(d, 'pnpm-lock.yaml'), isWorkspace: true });
  });

  it('npm with no lockfile', () => {
    const d = tmp();
    mkdirSync(join(d, '.git'));
    writeFileSync(join(d, 'package.json'), '{}');
    expect(findWorkspace(d)).toEqual({ root: d, pm: 'npm', pmVersion: undefined, lockfile: undefined, isWorkspace: false });
  });

  it('stops at .git', () => {
    const d = tmp();
    writeFileSync(join(d, 'pnpm-lock.yaml'), '');
    const app = join(d, 'app');
    mkdirSync(join(app, '.git'), { recursive: true });
    writeFileSync(join(app, 'package.json'), '{}');
    const ws = findWorkspace(app);
    expect(ws.lockfile).toBeUndefined();
    expect(ws.pm).toBe('npm');
    expect(ws.root).toBe(app);
  });

  it('packageManager beats lockfile', () => {
    const d = tmp();
    mkdirSync(join(d, '.git'));
    writeFileSync(join(d, 'package.json'), '{"packageManager":"yarn@4.5.0+sha224.abc"}');
    writeFileSync(join(d, 'package-lock.json'), '{}');
    expect(findWorkspace(d)).toMatchObject({ pm: 'yarn', pmVersion: '4.5.0', lockfile: join(d, 'package-lock.json') });
  });

  /** A repo with .git, the given files, and an app directory with a package.json. */
  const repo = (files: Record<string, string>, app: string) => {
    const d = tmp();
    mkdirSync(join(d, '.git'));
    mkdirSync(join(d, app), { recursive: true });
    writeFileSync(join(d, app, 'package.json'), '{}');
    for (const [f, body] of Object.entries(files)) writeFileSync(join(d, f), body);
    return { d, app: join(d, app) };
  };

  it('an app the workspace does not list is its own root, with its own lockfile', () => {
    const { app } = repo({ 'package.json': '{"workspaces":["packages/*"]}', 'package-lock.json': '{}'}, 'examples/web');
    writeFileSync(join(app, 'package-lock.json'), '{}');
    expect(findWorkspace(app)).toEqual({ root: app, pm: 'npm', pmVersion: undefined, lockfile: join(app, 'package-lock.json'), isWorkspace: false });
  });

  it('a lockfile above the app, without a workspace, only hints at the package manager', () => {
    for (const [lock, pm] of [['package-lock.json', 'npm'], ['bun.lock', 'bun']]) {
      const { app } = repo({ [lock]: '{}' }, 'web');
      expect(findWorkspace(app)).toEqual({ root: app, pm, pmVersion: undefined, lockfile: undefined, isWorkspace: false });
    }
  });

  it.each([
    ['packages:\n  - "apps/*"\n', true],
    ["packages:\n  # apps\n\n  - 'apps/**' # all\n  - '!apps/old'\n", true],
    ["packages:\n- packages/*\n- '{apps,sites}/web'\ncatalog:\n  next: 16\n", true],
    ["packages: ['apps/*']\n", true],
    // pnpm 10 takes only the root when the file has just settings, and pnpm 9 refuses it.
    ['onlyBuiltDependencies:\n  - esbuild\n', false],
    ['', false],
    ["'packages':\n  - apps/*\n", true],
    ["packages:\n  - 'packages/*'\n", false],
    ["packages:\n  - 'apps/*'\n  - '!apps/web'\n", false],
  ])('pnpm-workspace.yaml %j lists apps/web: %s', (yaml, listed) => {
    const { d, app } = repo({ 'pnpm-workspace.yaml': yaml, 'pnpm-lock.yaml': '' }, 'apps/web');
    const ws = findWorkspace(app);
    expect(ws.root).toBe(listed ? d : app);
    expect(ws.isWorkspace).toBe(listed);
    expect(ws.outside).toBe(listed ? undefined : true);
    expect(ws.pm).toBe('pnpm');
  });

  it('an app below a pnpm-workspace.yaml with only settings keeps its own npm lockfile', () => {
    const { app } = repo({ 'package.json': '{}', 'pnpm-workspace.yaml': 'onlyBuiltDependencies:\n  - esbuild\n', 'pnpm-lock.yaml': '' }, 'web');
    writeFileSync(join(app, 'package-lock.json'), '{}');
    expect(findWorkspace(app)).toEqual({ root: app, pm: 'npm', pmVersion: undefined, lockfile: join(app, 'package-lock.json'), isWorkspace: false });
  });

  it('a leftover pnpm-workspace.yaml does not hide the workspaces of another package manager', () => {
    const { d, app } = repo({ 'package.json': '{"workspaces":["apps/*"]}', 'pnpm-workspace.yaml': 'onlyBuiltDependencies: []\n', 'yarn.lock': '' }, 'apps/web');
    expect(findWorkspace(app)).toMatchObject({ root: d, pm: 'yarn', isWorkspace: true });
  });

  it('npm workspaces field counts', () => {
    const d = tmp();
    mkdirSync(join(d, '.git'));
    writeFileSync(join(d, 'package.json'), '{"workspaces":["apps/*"]}');
    writeFileSync(join(d, 'package-lock.json'), '{}');
    mkdirSync(join(d, 'apps/x'), { recursive: true });
    expect(findWorkspace(join(d, 'apps/x'))).toMatchObject({ root: d, pm: 'npm', isWorkspace: true });
  });
});

describe('dirsToRoot', () => {
  it('lists cwd up to the root', () => {
    expect(dirsToRoot('/a/b/c', '/a')).toEqual(['/a/b/c', '/a/b', '/a']);
    expect(dirsToRoot('/a', '/a')).toEqual(['/a']);
  });
});
