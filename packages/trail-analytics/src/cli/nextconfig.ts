import { boundNames, findAll, parse, stringValue, unwrapTs, type Node } from './ast';
import type { PlanFs } from './plan';

export interface NextConfigInfo {
  output?: string;
  basePath?: string;
  trailingSlash?: boolean;
  file?: string;
  /** Settings that shape Trail's paths and could not be read (computed, spread, imported). */
  unknown: ('output' | 'basePath')[];
}

const FILES = ['next.config.ts', 'next.config.mjs', 'next.config.js', 'next.config.cjs', 'next.config.mts'];
const KEYS = ['output', 'basePath', 'trailingSlash'] as const;
type Key = (typeof KEYS)[number];
const FN = ['ArrowFunctionExpression', 'FunctionExpression', 'FunctionDeclaration'];
/** The name of a key or member, undefined when it is computed from anything but a plain string. */
const keyName = (p: Node) => (p.computed ? stringValue(p.key) : (p.key.name ?? p.key.value));
const memberName = (m: Node) => (m.computed ? stringValue(m.property) : m.property.name);

type Scope = Map<string, Node>;
/** What each key can be; `open` when something unreadable (a spread, an import) could still set any of them. */
interface Shape { props: Map<Key, Node>; open: boolean }

const UNREADABLE: Node = { type: 'Unreadable' };
const EXPORTS = 'module.exports';
/** An expression with the names as they were where it is written. */
const bound = (node: Node, scope: Scope): Node => ({ type: 'Bound', node, scope });
/** One of several expressions, which one is not known here. */
const oneOf = (...nodes: Node[]): Node => ({ type: 'OneOf', nodes });

/** The name an expression refers to: a variable, or `module.exports`, which is assigned and read like one. */
const refName = (n: Node): string | undefined =>
  n?.type === 'Identifier' ? n.name : n?.type === 'MemberExpression' && !n.computed && n.object.name === 'module' && n.property.name === 'exports' ? EXPORTS : undefined;
const isCallOf = (n: Node, object: string, property?: string) =>
  n.callee.type === 'MemberExpression' && n.callee.object.name === object && (!property || n.callee.property.name === property);
const without = (scope: Scope, names?: Set<string>): Scope => new Map([...scope].filter(([k]) => !names?.has(k)));
const paramNames = (fn: Node) => boundNames({ program: { body: [{ type: 'VariableDeclaration', declarations: fn.params.map((id: Node) => ({ id })) }] }, tokens: [] });

interface Around {
  /** Names declared by the code around a node (below the root of the walk), parameters included. */
  own: Set<string>;
  params: Set<string>;
  inFn: boolean;
}

/** Calls `visit` for every node below `root`, but not in a webpack hook: the config there is webpack's, which has an `output` too. */
function walk(root: Node, visit: (n: Node, around: Around) => void, around: Around = { own: new Set(), params: new Set(), inFn: false }): void {
  if (!root || typeof root !== 'object') return;
  if (Array.isArray(root)) {
    for (const x of root) walk(x, visit, around);
    return;
  }
  if (typeof root.type !== 'string' || (root.key && keyName(root) === 'webpack')) return;
  visit(root, around);
  if (FN.includes(root.type) || root.type === 'ObjectMethod' || root.type === 'ClassMethod') around = { own: new Set([...around.own, ...paramNames(root)]), params: new Set([...around.params, ...paramNames(root)]), inFn: true };
  if (root.type === 'BlockStatement') around = { ...around, own: new Set([...around.own, ...boundNames({ program: root, tokens: [] })]) };
  for (const k of Object.keys(root)) if (k !== 'loc' && k !== 'extra' && !k.endsWith('Comments')) walk(root[k], visit, around);
}

/** The value of every name after `stmts` ran. A name is bound to what it was when a value used it; functions see the last value. */
function run(stmts: Node[], outer: Scope): Scope {
  const out = new Map(outer);
  const at = (n: Node, own?: Set<string>) => bound(n, FN.includes(unwrapTs(n).type) ? out : without(out, own));
  const late = new Set<string>(); // assigned in a function, so there is no telling when
  const assign = (a: Node, certain: boolean, around?: Around) => {
    const name = refName(a.left);
    const names = name ? [name] : a.left.type === 'MemberExpression' ? [] : [...boundNames({ program: { body: [{ type: 'VariableDeclaration', declarations: [{ id: a.left }] }] }, tokens: [] })];
    for (const n of names) {
      if (around?.own.has(n)) continue;
      if (around?.inFn) late.add(n);
      const v = !name ? UNREADABLE : /^(?:\|\||\?\?)?=$/.test(a.operator) ? at(a.right, around?.own) : UNREADABLE;
      out.set(n, certain && a.operator === '=' ? v : oneOf(out.get(n) ?? UNREADABLE, v));
    }
  };
  for (const n of stmts) if (n.type === 'FunctionDeclaration') out.set(n.id.name, bound(n, out));
  for (const n of stmts) {
    const d = n.type === 'ExportNamedDeclaration' ? n.declaration : n;
    if (d?.type === 'VariableDeclaration') {
      for (const v of d.declarations) {
        if (v.id.type === 'Identifier') out.set(v.id.name, v.init ? at(v.init) : { type: 'NullLiteral' });
        else for (const x of boundNames({ program: { body: [{ ...d, declarations: [v] }] }, tokens: [] })) out.set(x, UNREADABLE);
      }
    }
    // `a = b = {…}`: every target gets the last value.
    let e = n.type === 'ExpressionStatement' ? unwrapTs(n.expression) : undefined;
    const chain: Node[] = [];
    for (; e?.type === 'AssignmentExpression' && e.operator === '='; e = unwrapTs(e.right)) chain.push(e);
    for (const a of chain) assign({ ...a, right: e }, true);
    walk(n, (a, around) => {
      if (a.type === 'AssignmentExpression' && !chain.includes(a)) assign(a, false, around);
    });
  }
  for (const n of late) out.set(n, oneOf(out.get(n) ?? UNREADABLE, UNREADABLE));
  return out;
}

const MAX_DEPTH = 40;

/** Every value an expression can have, or null when one of them cannot be read. */
function values(n: Node, scope: Scope, depth = 0): unknown[] | null {
  n = unwrapTs(n);
  if (!n || depth > MAX_DEPTH) return null;
  switch (n.type) {
    case 'Bound':
      return values(n.node, n.scope, depth);
    case 'OneOf': {
      const all = n.nodes.map((x: Node) => values(x, scope, depth + 1));
      return all.every(Boolean) ? all.flat() : null;
    }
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

/** The function in this file that a call runs, `withX` in both `withX(config)` and `withX(options)(config)`, and the options. */
function localPlugin(n: Node, scope: Scope): { fn: Node; options: Node[] } | undefined {
  const options: Node[] = [];
  for (let i = 0; n && i < MAX_DEPTH; i++) {
    n = unwrapTs(n);
    if (FN.includes(n.type)) return { fn: n, options };
    if (n.type === 'Bound') {
      scope = n.scope;
      n = n.node;
    } else if (n.type === 'CallExpression') {
      for (const a of n.arguments) options.push(bound(a, scope));
      n = n.callee;
    } else n = scope.get(refName(n) ?? '');
  }
  return undefined;
}

/** Whether a function sets a key whose name is not known here, on an object it gets or in one it makes. */
function setsAnyKey(fn: Node): boolean {
  let any = false;
  walk({ type: 'ExpressionStatement', expression: fn }, (n, { params }) => {
    if (n.type === 'ObjectProperty' && n.computed && keyName(n) === undefined) any = true;
    if (n.type === 'AssignmentExpression' && n.left.type === 'MemberExpression' && memberName(n.left) === undefined && params.has(refName(n.left.object) ?? '')) any = true;
  });
  return any;
}

/** What a function spreads or gives to Object.assign, but not its own parameters and variables. */
function copiedIn(fn: Node): Node[] {
  const out: Node[] = [];
  walk({ type: 'ExpressionStatement', expression: fn }, (n, { own }) => {
    const from = n.type === 'SpreadElement' ? [n.argument] : n.type === 'CallExpression' && isCallOf(n, 'Object', 'assign') ? n.arguments : [];
    out.push(...from.filter((x: Node) => x.type === 'Identifier' && !own.has(x.name)));
  });
  return out;
}

/** The keys whose value is the same in every shape stay readable. */
function merge(all: (Shape | undefined)[]): Shape | undefined {
  if (all.length < 2) return all[0];
  const s: Shape = { props: new Map(), open: all.some((x) => !x || x.open) };
  for (const k of KEYS) {
    const each = all.map((x) => x?.props.get(k));
    if (each.every((v) => !v)) continue;
    const vals = each.map((v, i) => (v ? values(v, new Map()) : all[i] ? [undefined] : null));
    if (vals.every(Boolean)) s.props.set(k, new Set(vals.flat()).size === 1 ? each.find(Boolean) : oneOf(...each.map((v) => v ?? { type: 'NullLiteral' })));
    else s.props.set(k, UNREADABLE);
  }
  return s;
}

/**
 * The variables the config is made of, each with the place in the file up to which a change to its object is surely one to
 * the config: Infinity for the config itself, the spread or the plugin call for an object that is copied into it, MAYBE when there is no telling.
 */
type Names = Map<string, number>;
const MAYBE = -1;

/**
 * The config object behind an expression: a literal, a name, a function that returns one, or a plugin call around one.
 * `names` collects the variables that hold it or a part of it.
 */
function shape(n: Node, scope: Scope, names: Names, depth = 0, until = Infinity): Shape | undefined {
  n = unwrapTs(n);
  if (!n || depth > MAX_DEPTH) return undefined;
  const at = (x: Node, sc = scope, to = until) => shape(x, sc, names, depth + 1, to);
  /** One of several configs, which one is not known here: only what is part of each is surely part of the config. */
  const anyOf = (xs: Node[], sc = scope) => {
    const each = xs.map((): Names => new Map());
    const s = merge(xs.map((x, i) => shape(x, sc, each[i], depth + 1, until)));
    for (const k of each.flatMap((m) => [...m.keys()])) names.set(k, Math.max(names.get(k) ?? MAYBE, Math.min(...each.map((m) => m.get(k) ?? MAYBE))));
    return s;
  };
  if (n.type === 'Bound') return shape(n.node, n.scope, names, depth, until);
  if (n.type === 'OneOf') return anyOf(n.nodes);
  if (n.type === 'ConditionalExpression') return anyOf([n.consequent, n.alternate]);
  if (n.type === 'ObjectExpression') {
    const s: Shape = { props: new Map(), open: false };
    for (const p of n.properties) {
      if (p.type === 'SpreadElement') {
        const inner = at(p.argument, scope, Math.min(until, p.start));
        // Where the spread object may lack the key, the value written before it stays.
        if (inner) for (const [k, v] of inner.props) s.props.set(k, s.props.has(k) && values(v, scope)?.includes(undefined) ? UNREADABLE : v);
        if (!inner || inner.open) s.open = true;
        continue;
      }
      const k = keyName(p) as Key;
      if (k === undefined) for (const x of KEYS) s.props.set(x, UNREADABLE);
      if (KEYS.includes(k)) s.props.set(k, bound(p.type === 'ObjectProperty' ? p.value : p, scope));
    }
    return s;
  }
  const name = refName(n);
  if (name) {
    // A key set on a function that returns the config is not one of the config.
    if (localPlugin(n, scope)?.options.length !== 0) names.set(name, Math.max(names.get(name) ?? MAYBE, until));
    return scope.has(name) ? at(scope.get(name)) : undefined;
  }
  if (n.type === 'AwaitExpression') return at(n.argument);
  if (FN.includes(n.type)) {
    const own = without(scope, paramNames(n));
    if (n.body.type !== 'BlockStatement') return at(n.body, own);
    const inner = run(n.body.body, own);
    // Several returns (one per phase): a setting is certain only when every return gives it the same value.
    return anyOf(returns(n.body.body).map((r) => r.argument), inner);
  }
  if (n.type === 'CallExpression') {
    let skipped = false; // withPlugin(importedConfig, { pluginOptions }): the config itself stayed unread
    for (const [i, a] of n.arguments.entries()) {
      const r = at(a, scope, Math.min(until, n.start)); // most plugins return a copy
      if (!r) {
        if (unwrapTs(a).type !== 'ArrayExpression') skipped = true;
        continue;
      }
      // Object.assign(base, { basePath }): how the call merges its arguments is not known.
      for (const b of n.arguments.slice(i + 1)) for (const k of at(b, scope, MAYBE)?.props.keys() ?? []) r.props.set(k, UNREADABLE);
      // A plugin written in this file: it may set the keys it names.
      const own = localPlugin(n.callee, scope);
      if (own) {
        for (const p of findAll(own.fn, 'ObjectProperty')) if (KEYS.includes(keyName(p) as Key)) r.props.set(keyName(p) as Key, UNREADABLE);
        // It may also copy its options into the config.
        for (const o of own.options) {
          const more = shape(o, scope, new Map(), depth + 1);
          for (const k of more?.props.keys() ?? []) r.props.set(k, UNREADABLE);
          if (more ? more.open : !values(o, scope)) skipped = true;
        }
        // Or an object of this file.
        for (const o of copiedIn(own.fn)) for (const k of at(o, scope, MAYBE)?.props.keys() ?? []) r.props.set(k, UNREADABLE);
        if (setsAnyKey(own.fn)) for (const k of KEYS) r.props.set(k, UNREADABLE);
      }
      return skipped ? { ...r, open: true } : r;
    }
  }
  return undefined;
}

/** Reads output, basePath and trailingSlash from next.config.*, and names what it could not read. */
export function readNextConfig(fs: PlanFs): NextConfigInfo {
  const file = FILES.find((f) => fs.read(f) !== null);
  if (!file) return { unknown: [] };
  const src = fs.read(file)!;
  const ast = parse(src, file);
  const info: NextConfigInfo = { file, unknown: [] };
  if (!ast) return { ...info, unknown: ['output', 'basePath'] };
  const body: Node[] = ast.program.body;
  const top = run(body, new Map());
  const names: Names = new Map();
  const def = body.find((n) => n.type === 'ExportDefaultDeclaration');
  const root = def ? shape(def.declaration, top, names) : shape({ type: 'Identifier', name: EXPORTS }, top, names);
  if (!def && !top.has(EXPORTS)) names.set('exports', Infinity); // exports.basePath = '/docs', with no module.exports
  const s: Shape = root ?? { props: new Map(), open: true };
  const written = new Map(s.props); // what the config has before the changes below
  const assigned = findAll(ast.program, 'AssignmentExpression').filter((a) => refName(a.left));
  const holders = [...findAll(ast.program, 'VariableDeclarator').map((v) => [v.id, v.init]), ...assigned.map((a) => [a.left, a.right])];
  // What changes the object after it is made, `config.basePath = '/docs'` and Object.assign(config, { basePath: '/docs' }):
  // certain at the top level and on the config itself, only possible anywhere else (an if, a function, another name).
  const unsure = new Set<Key>();
  const atTop = (e: Node) => body.some((n) => n.type === 'ExpressionStatement' && n.expression === e);
  /** The names as they are at the top-level statement `e`, so not what a later one makes of them. */
  const before = (e: Node) => {
    const i = body.findIndex((n) => n.type === 'ExpressionStatement' && n.expression === e);
    return i < 0 ? top : run(body.filter((n, j) => j < i || n.type === 'FunctionDeclaration'), new Map());
  };
  const namesIn = (n: Node, scope = top): Names => {
    const m: Names = new Map();
    shape(n, scope, m);
    return m;
  };
  /** Whether the change `e` of key `k` on the object `o` is what the config has in the end. */
  const lasts = (e: Node, o: Node, k: Key) => {
    const name = refName(o) ?? '';
    const until = names.get(name) ?? MAYBE;
    if (!atTop(e) || e.start > until) return false;
    const later = assigned.filter((a) => a.start > e.start && refName(a.left) === name);
    // `c = {}` after it drops the change, `c = withX(c)` does not.
    if (later.some((a) => e.start > (namesIn(a.right, before(a)).get(name) ?? MAYBE))) return false;
    // The config has the key from elsewhere too: this one is the last only when nothing is made of the object after it.
    return !written.has(k) || (until === Infinity && written.get(k) !== UNREADABLE && !later.length);
  };
  /** Whether `o` is surely not the config: something inside it, process.env, or an object literal of this file with no part in the config. */
  const isOther = (o: Node, { own, params }: Around): boolean => {
    let base = o;
    while (refName(base) === undefined && base?.type === 'MemberExpression') base = unwrapTs(base.object);
    const name = refName(base);
    if (!name || params.has(name)) return false;
    if (base !== o) return names.has(name) || name === 'process';
    const all = holders.filter(([id]) => refName(id) === name);
    return !names.has(name) && !own.has(name) && all.length > 0 && all.every(([, v]) => unwrapTs(v)?.type === 'ObjectExpression');
  };
  // What Object.assign copies into the config is a part of it too, and so is what was copied into that.
  for (let size = -1; size !== names.size; ) {
    size = names.size;
    walk(ast.program, (n, around) => {
      if (n.type !== 'CallExpression' || !isCallOf(n, 'Object', 'assign') || isOther(n.arguments[0], around)) return;
      for (const a of n.arguments.slice(1)) for (const k of namesIn(a).keys()) if (!names.has(k)) names.set(k, MAYBE);
    });
  }
  walk(ast.program, (n, around) => {
    const { own, params } = around;
    if (n.type === 'AssignmentExpression' && n.left.type === 'MemberExpression') {
      const k = memberName(n.left) as Key;
      const o = unwrapTs(n.left.object);
      if (k === undefined && names.has(refName(o) ?? '')) for (const x of KEYS) unsure.add(x);
      if (!KEYS.includes(k)) return;
      if (n.operator === '=' && lasts(n, o, k)) s.props.set(k, bound(n.right, before(n)));
      else if (!isOther(o, around)) unsure.add(k);
    } else if (n.type === 'UnaryExpression' && n.operator === 'delete' && n.argument.type === 'MemberExpression') {
      const k = memberName(n.argument) as Key;
      const o = unwrapTs(n.argument.object);
      if (!KEYS.includes(k)) return;
      // An object that is copied into the config may not be the only one with the key.
      if (lasts(n, o, k) && names.get(refName(o)!) === Infinity) s.props.set(k, { type: 'NullLiteral' });
      else if (!isOther(o, around)) unsure.add(k);
    } else if (n.type === 'CallExpression' && isCallOf(n, 'Object', 'assign')) {
      const target = refName(n.arguments[0]);
      const config = target !== undefined && names.has(target);
      if (isOther(n.arguments[0], around)) return;
      for (const a of n.arguments.slice(1)) {
        const more = shape(a, without(before(n), own), new Map());
        for (const [k, v] of more?.props ?? []) if (lasts(n, n.arguments[0], k)) s.props.set(k, v);
          else unsure.add(k);
        if (config && !params.has(target) && (!more || more.open)) s.open = true;
      }
    } else if (n.type === 'ExpressionStatement') {
      // setUp(config): it may change the object it gets.
      const e = unwrapTs(n.expression.type === 'AwaitExpression' ? n.expression.argument : n.expression);
      if (e.type !== 'CallExpression' || isCallOf(e, 'console') || isCallOf(e, 'Object', 'assign')) return;
      if (e.arguments.some((a: Node) => names.has(refName(a) ?? '') && !params.has(refName(a)!))) s.open = true;
    }
  });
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
  return info;
}
