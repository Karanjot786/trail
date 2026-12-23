import { applyEdits, boundNames, eolOf, findAll, importEdit, parse, stringValue, unwrapTs, type Ast, type Edit, type Node } from './ast';

const TRAIL_IMPORT = 'trail-analytics/astro';

export interface AstroConfig {
  ast: Ast;
  /** The object given to defineConfig (or exported directly), when init can see it. */
  obj?: Node;
}

/** The value of a top-level `const name = …`. */
function topValue(ast: Ast, name: string): Node | undefined {
  for (const n of ast.program.body) {
    const d = n.type === 'ExportNamedDeclaration' ? n.declaration : n;
    if (d?.type === 'VariableDeclaration') for (const v of d.declarations) if (v.id.type === 'Identifier' && v.id.name === name) return v.init ?? undefined;
  }
  return undefined;
}

/** Parses astro.config.*; null on a syntax error. */
export function readAstroConfig(src: string, file: string): AstroConfig | null {
  const ast = parse(src, file);
  if (!ast) return null;
  const def = ast.program.body.find((n: Node) => n.type === 'ExportDefaultDeclaration');
  let n = unwrapTs(def?.declaration);
  if (n?.type === 'Identifier') n = unwrapTs(topValue(ast, n.name));
  if (n?.type === 'CallExpression') n = unwrapTs(n.arguments[0]);
  if (n?.type === 'Identifier') n = unwrapTs(topValue(ast, n.name));
  return { ast, obj: n?.type === 'ObjectExpression' ? n : undefined };
}

export const hasSpread = (obj: Node): boolean => obj.properties.some((p: Node) => p.type === 'SpreadElement');

const configProps = (obj: Node | undefined, key: string): Node[] =>
  obj?.properties.filter((p: Node) => p.type === 'ObjectProperty' && !p.computed && (p.key.name ?? p.key.value) === key) ?? [];

/** The property that counts: JavaScript takes the last one when a key is there twice. */
export const configProp = (obj: Node | undefined, key: string): Node | undefined => configProps(obj, key).pop();

/** Adds `trail({ site })` to the integrations. null: already there. 'manual': a shape init does not edit. */
export function editAstroConfig(src: string, cfg: AstroConfig, site: string): string | null | 'manual' {
  const { ast, obj } = cfg;
  let local: string | undefined;
  for (const n of ast.program.body) {
    if (n.type !== 'ImportDeclaration' || n.source.value !== TRAIL_IMPORT) continue;
    for (const s of n.specifiers) if (s.type === 'ImportDefaultSpecifier' || (s.type === 'ImportSpecifier' && s.imported.name === 'default')) local = s.local.name;
  }
  const prop = configProp(obj, 'integrations');
  const value = unwrapTs(prop?.value);
  const array = value?.type === 'ArrayExpression' ? value : undefined;
  // A spread could bring its own `integrations`, and any other value is not a list init can add to.
  const manual = !obj || (prop && !array) || (!prop && hasSpread(obj));
  const arg = JSON.stringify(site);
  // Already there, perhaps behind a condition or a name: a second one would load Trail twice. In a config init cannot
  // follow, any call counts, but not one in an earlier `integrations` key, which init 0.3.0 could leave without effect.
  const trailCall = (n: Node): Node => findAll(n, 'CallExpression').find((e) => e.callee.name === local);
  const named = findAll(value, 'Identifier').map((n) => topValue(ast, n.name));
  const call = local && (trailCall([value, ...named]) ?? (manual && configProps(obj, 'integrations').length < 2 ? trailCall(ast.program.body) : undefined));
  if (call) {
    const old = unwrapTs(configProp(unwrapTs(call.arguments[0]), 'site')?.value);
    const cur = stringValue(old);
    return cur === undefined || cur === site ? null : applyEdits(src, [{ start: old.start, end: old.end, text: arg }]);
  }
  if (manual) return 'manual';
  const edits: Edit[] = [];
  if (!local) {
    const bound = boundNames(ast);
    local = ['trail', 'trailAnalytics'].find((n) => !bound.has(n));
    if (!local) return 'manual';
    edits.push(importEdit(src, ast, `import ${local} from '${TRAIL_IMPORT}'`));
  }
  const add = `${local}({ site: ${arg} })`;
  // Only a list or object with nothing in it, not even a comment, is written anew.
  const blank = (n: Node) => src.slice(n.start + 1, n.end - 1).trim() === '';
  if (array) edits.push(blank(array) ? { start: array.start, end: array.end, text: `[${add}]` } : { start: array.start + 1, end: array.start + 1, text: `${add}, ` });
  else if (!blank(obj)) edits.push({ start: obj.start + 1, end: obj.start + 1, text: `${eolOf(src)}  integrations: [${add}],` });
  else edits.push({ start: obj.start, end: obj.end, text: `{ integrations: [${add}] }` });
  return applyEdits(src, edits);
}
