import { findAll, parse, unwrapTs, type Node } from './ast';
import type { PlanFs } from './plan';

export interface NextConfigInfo {
  output?: string;
  basePath?: string;
  trailingSlash?: boolean;
  i18n?: boolean;
  file?: string;
  /** Settings that shape Trail's paths and could not be read (computed, spread, imported). */
  unknown: ('output' | 'basePath')[];
}

const FILES = ['next.config.ts', 'next.config.mjs', 'next.config.js', 'next.config.cjs', 'next.config.mts'];
const KEYS = ['output', 'basePath', 'trailingSlash', 'i18n'] as const;
type Key = (typeof KEYS)[number];
const FN = ['ArrowFunctionExpression', 'FunctionExpression', 'FunctionDeclaration'];
const keyName = (p: Node) => (p.computed ? undefined : (p.key.name ?? p.key.value));

type Scope = Map<string, Node>;
/** What each key can be; `open` when something unreadable (a spread, an import) could still set any of them. */
interface Shape { props: Map<Key, Node>; open: boolean }

function declare(stmts: Node[], scope: Scope): Scope {
  const out = new Map(scope);
  for (const n of stmts) {
    const d = n.type === 'ExportNamedDeclaration' ? n.declaration : n;
    if (d?.type === 'VariableDeclaration') for (const v of d.declarations) if (v.id.type === 'Identifier' && v.init) out.set(v.id.name, v.init);
    if (d?.type === 'FunctionDeclaration' && d.id) out.set(d.id.name, d);
  }
  return out;
}

/** Every value an expression can have, or null when one of them cannot be read. */
function values(n: Node, scope: Scope, depth = 0): unknown[] | null {
  n = unwrapTs(n);
  if (!n || depth > 5) return null;
  switch (n.type) {
    case 'StringLiteral':
    case 'BooleanLiteral':
      return [n.value];
    case 'NullLiteral':
      return [undefined];
    case 'TemplateLiteral':
      return n.expressions.length ? null : [n.quasis[0].value.cooked];
    case 'Identifier':
      if (n.name === 'undefined') return [undefined];
      return scope.has(n.name) ? values(scope.get(n.name), scope, depth + 1) : null;
    case 'ConditionalExpression': {
      const a = values(n.consequent, scope, depth + 1);
      const b = values(n.alternate, scope, depth + 1);
      return a && b && [...a, ...b];
    }
    default:
      return null;
  }
}

/** The return statements of a function, not those of functions inside it. */
function returns(body: Node, out: Node[] = []): Node[] {
  if (!body || typeof body !== 'object') return out;
  if (Array.isArray(body)) {
    for (const x of body) returns(x, out);
    return out;
  }
  if (FN.includes(body.type) || body.type === 'ObjectMethod' || body.type === 'ClassBody') return out;
  if (body.type === 'ReturnStatement') out.push(body);
  else for (const k of ['body', 'consequent', 'alternate', 'cases', 'block', 'handler', 'finalizer']) returns(body[k], out);
  return out;
}

/** The config object behind an expression: a literal, a name, a function that returns one, or a plugin call around one. */
function shape(n: Node, scope: Scope, depth = 0): Shape | undefined {
  n = unwrapTs(n);
  if (!n || depth > 6) return undefined;
  if (n.type === 'ObjectExpression') {
    const s: Shape = { props: new Map(), open: false };
    for (const p of n.properties) {
      if (p.type === 'SpreadElement') {
        const inner = shape(p.argument, scope, depth + 1);
        if (inner) for (const [k, v] of inner.props) s.props.set(k, v);
        if (!inner || inner.open) s.open = true;
        continue;
      }
      const k = keyName(p) as Key;
      if (!KEYS.includes(k)) continue;
      // Resolve names where they are written: a local const inside a config function is not visible later.
      const v = p.type === 'ObjectProperty' ? unwrapTs(p.value) : p;
      const local = v.type === 'Identifier' ? scope.get(v.name) : undefined;
      s.props.set(k, local ?? v);
    }
    return s;
  }
  if (n.type === 'Identifier') return scope.has(n.name) ? shape(scope.get(n.name), scope, depth + 1) : undefined;
  if (n.type === 'AwaitExpression') return shape(n.argument, scope, depth + 1);
  if (FN.includes(n.type)) {
    if (n.body.type !== 'BlockStatement') return shape(n.body, scope, depth + 1);
    const inner = declare(n.body.body, scope);
    const all = returns(n.body.body).map((r) => shape(r.argument, inner, depth + 1));
    if (all.length === 1) return all[0];
    if (!all.length) return undefined;
    // Several returns (one per phase): a setting is certain only when every return gives it the same value.
    const s: Shape = { props: new Map(), open: all.some((x) => !x || x.open) };
    for (const k of KEYS) {
      const each = all.map((x) => x?.props.get(k));
      if (each.every((v) => !v)) continue;
      const vals = each.map((v) => (v ? values(v, inner) : null));
      const same = vals.every((v) => v?.length === 1 && v[0] === vals[0]?.[0]);
      s.props.set(k, same ? each[0] : { type: 'Unreadable' });
    }
    return s;
  }
  if (n.type === 'CallExpression') {
    let skipped = false; // withPlugin(importedConfig, { pluginOptions }): the config itself stayed unread
    for (const [i, a] of n.arguments.entries()) {
      const r = shape(a, scope, depth + 1);
      if (!r) {
        if (unwrapTs(a).type !== 'ArrayExpression') skipped = true;
        continue;
      }
      // Object.assign(base, { basePath }): how the call merges its arguments is not known.
      for (const b of n.arguments.slice(i + 1)) for (const k of shape(b, scope, depth + 1)?.props.keys() ?? []) r.props.set(k, { type: 'Unreadable' });
      return skipped ? { ...r, open: true } : r;
    }
  }
  return undefined;
}

/** Reads output, basePath, trailingSlash and i18n from next.config.*, and names what it could not read. */
export function readNextConfig(fs: PlanFs): NextConfigInfo {
  const file = FILES.find((f) => fs.read(f) !== null);
  if (!file) return { unknown: [] };
  const src = fs.read(file)!;
  const ast = parse(src, file);
  const info: NextConfigInfo = { file, unknown: [] };
  if (!ast) return { ...info, unknown: ['output', 'basePath'] };
  const body: Node[] = ast.program.body;
  const top = declare(body, new Map());
  let root: Shape | undefined;
  for (const n of body) {
    const e = n.type === 'ExpressionStatement' ? n.expression : undefined;
    if (n.type === 'ExportDefaultDeclaration') root = shape(n.declaration, top);
    else if (e?.type === 'AssignmentExpression' && /^module\s*\.\s*exports$/.test(src.slice(e.left.start, e.left.end))) root = shape(e.right, top);
  }
  const s: Shape = root ?? { props: new Map(), open: true };
  // `config.basePath = '/docs'`: certain at the top level, only possible anywhere else (an if, a function).
  const unsure = new Set<Key>();
  for (const a of findAll(ast.program, 'AssignmentExpression')) {
    const k = a.left.type === 'MemberExpression' ? ((a.left.computed ? a.left.property.value : a.left.property.name) as Key) : undefined;
    if (!k || !KEYS.includes(k)) continue;
    if (body.some((n) => n.type === 'ExpressionStatement' && n.expression === a)) s.props.set(k, a.right);
    else unsure.add(k);
  }
  const one = (k: Key): { value?: unknown; known: boolean } => {
    if (unsure.has(k)) return { known: false };
    const v = s.props.get(k);
    if (!v) return { known: !s.open };
    const all = values(v, top);
    // "standalone in CI, else nothing" is as good as known: neither is a static export.
    if (all && k === 'output' && !all.includes('export')) return { value: all[0], known: true };
    return all && new Set(all).size === 1 ? { value: all[0], known: !s.open || all[0] !== undefined } : { known: false };
  };
  for (const k of ['output', 'basePath'] as const) {
    const r = one(k);
    if (typeof r.value === 'string') info[k] = r.value;
    if (!r.known) info.unknown.push(k);
  }
  const slash = one('trailingSlash').value;
  if (typeof slash === 'boolean') info.trailingSlash = slash;
  if (unwrapTs(s.props.get('i18n'))?.type === 'ObjectExpression') info.i18n = true;
  return info;
}
