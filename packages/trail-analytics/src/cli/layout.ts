import { applyEdits, boundNames, findAll, importEdit, parse, stringValue, eolOf, withoutComments, type Ast, type Edit, type Node } from './ast';
import type { PlanFs } from './plan';

const LAYOUT_FILES = ['tsx', 'jsx', 'ts', 'js'].map((e) => `layout.${e}`);
const SEGMENT = /^(?:\(.+\)|\[.+\])$/;
const TRAIL_IMPORT = 'trail-analytics/next';

export type LayoutEdit = { after: string; local: string } | { manual: string } | null;
export interface TagAttrs { site: string; src: string; api: string }

const jsxName = (el: Node): string | undefined => (el.openingElement.name.type === 'JSXIdentifier' ? el.openingElement.name.name : undefined);

function hasHtml(src: string, file: string): boolean {
  const ast = parse(src, file);
  if (!ast) return /<html[\s>]/.test(src);
  return findAll(ast.program, 'JSXElement').some((e) => jsxName(e) === 'html');
}

/** layout.* in appDir, then one or two levels down through (group) and [param] dirs; only files whose JSX has an <html> element. */
export function findRootLayouts(fs: PlanFs, appDir: string): string[] {
  const dirs = [appDir];
  const segs = (d: string) => fs.list(d).filter((n) => SEGMENT.test(n) && fs.isDir(`${d}/${n}`)).sort().map((n) => `${d}/${n}`);
  const l1 = segs(appDir);
  dirs.push(...l1);
  for (const d of l1) dirs.push(...segs(d));
  const out: string[] = [];
  for (const d of dirs) {
    const file = LAYOUT_FILES.map((f) => `${d}/${f}`).find((f) => fs.read(f) !== null);
    if (file && hasHtml(fs.read(file)!, file)) out.push(file);
  }
  return out;
}

/** A path of the Trail script. */
const TRAIL_JS = /\/_?t\/t\.js/;

/** The JSX script elements that load the Trail script, their src written out or in an expression. */
const trailScripts = (src: string, ast: Ast): Node[] =>
  findAll(ast.program, 'JSXElement').filter((e) => {
    const v = /^[sS]cript$/.test(jsxName(e) ?? '') && attrOf(e, 'src')?.value;
    return v && TRAIL_JS.test(src.slice(v.start, v.end));
  });

/** The line number (1-based) of every hand-written <script> that loads the Trail script, in JSX or in a string of HTML. */
export function handScriptLines(src: string, file: string): number[] {
  const ast = parse(src, file);
  const lines = new Set<number>(ast ? trailScripts(src, ast).map((e) => e.loc.start.line) : []);
  const text = ast ? withoutComments(src, ast) : src;
  const re = /<script\b[^>]*?\/_?t\/t\.js/g;
  for (let m; (m = re.exec(text)); ) lines.add(text.slice(0, m.index).split('\n').length);
  return [...lines].sort((a, b) => a - b);
}

const attrOf = (el: Node, name: string): Node => el.openingElement.attributes.find((x: Node) => x.type === 'JSXAttribute' && x.name.name === name);
/** The local names `name` has in imports from the given modules. */
const localsOf = (ast: Ast, from: RegExp, name: string): string[] =>
  ast.program.body
    .filter((n: Node) => n.type === 'ImportDeclaration' && from.test(n.source.value))
    .flatMap((n: Node) => n.specifiers.filter((s: Node) => s.type === 'ImportSpecifier' && (s.imported.name ?? s.imported.value) === name).map((s: Node) => s.local.name));

/** The text of an attribute; `''` for an expression, undefined when it is not there. */
const attrText = (el: Node, name: string): string | undefined => {
  const a = attrOf(el, name);
  return a && (stringValue(a.value?.type === 'JSXExpressionContainer' ? a.value.expression : a.value) ?? '');
};

/** The <Analytics> tag of either component, the Next.js or the React one. */
const trailTag = (ast: Ast): Node | undefined => {
  const locals = localsOf(ast, /^trail-analytics\/(?:next|react)$/, 'Analytics');
  return findAll(ast.program, 'JSXElement').find((e) => locals.includes(jsxName(e) ?? ''));
};

/** The Trail tag that editLayout would update, its src as attrText gives it; undefined when it would add one. */
export function findTag(src: string, file: string): { src: string | undefined } | undefined {
  const ast = parse(src, file);
  const el = ast && trailTag(ast);
  return el ? { src: attrText(el, 'src') } : undefined;
}

const SDK = /^trail-analytics(?:\/(?:react|next))?$/;

/** Whether a file takes what loads Trail in the browser from the package. */
export function importsTag(src: string, file: string): boolean {
  const ast = src.includes('trail-analytics') ? parse(src, file) : null;
  return ast !== null && ['Analytics', 'inject'].some((n) => localsOf(ast, SDK, n).length > 0);
}

/**
 * Whether `src` (pages/_app) loads Trail for `site`. `served` tells whether a script path works on this site.
 * `serverOnly` is for pages/_document, which never runs in the browser: only a script in its HTML loads anything.
 */
export function loadsTrail(src: string, file: string, site: string, served: (path: string) => boolean, serverOnly = false): boolean {
  const ast = parse(src, file);
  if (!ast) return false; // a text match would also find what is commented out
  // An expression gets the benefit of the doubt.
  const works = (el: Node, siteAttr: string, path: string | undefined) => {
    if (el.openingElement.attributes.some((x: Node) => x.type === 'JSXSpreadAttribute')) return true;
    const id = attrText(el, siteAttr);
    return (id === '' || id === site) && path !== undefined && (path === '' || served(path));
  };
  const inHtml = (el: Node) => !serverOnly || jsxName(el) === 'script' || attrText(el, 'strategy') === 'beforeInteractive';
  if (trailScripts(src, ast).some((el) => inHtml(el) && works(el, 'data-site', attrText(el, 'src')))) return true;
  if (serverOnly) return false;
  const calls = findAll(ast.program, 'CallExpression');
  // import('trail-analytics/react') or require, for the component or inject: how it is used is not followed.
  const dynamic = calls.some((c) => (c.callee.type === 'Import' || c.callee.name === 'require') && SDK.test(stringValue(c.arguments[0]) ?? ''));
  if (dynamic && ['Analytics', 'inject'].some((n) => [...findAll(ast.program, 'Identifier'), ...findAll(ast.program, 'JSXIdentifier')].some((x) => x.name === n))) return true;
  const inject = localsOf(ast, SDK, 'inject');
  if (calls.some((c) => inject.includes(c.callee.name))) return true;
  const tags = localsOf(ast, SDK, 'Analytics');
  // Without src the component asks for /_t/t.js, which the proxy does not serve.
  return findAll(ast.program, 'JSXElement').some((el) => tags.includes(jsxName(el) ?? '') && works(el, 'site', attrText(el, 'src')));
}

/** Adds, aliases or updates the Trail tag. null means the file is already correct. With `keepPaths`, src and api stay as they are. */
export function editLayout(src: string, file: string, tag: TagAttrs, keepPaths = false): LayoutEdit {
  const ast = parse(src, file);
  if (!ast) return { manual: `${file} could not be parsed; add <Analytics site="${tag.site}" src="${tag.src}" api="${tag.api}" /> inside the <body> yourself.` };
  const el = trailTag(ast);
  if (el) {
    const op = el.openingElement;
    const edits: Edit[] = [];
    const missing: string[] = [];
    // The private and the full build stay what they are: t.js would store data once the visitor consents.
    const build = /[^/]*$/.exec(attrText(el, 'src') || (attrText(el, 'mode') === 'private' ? 't.p.js' : ''))![0];
    const js = /^t\.[px]\.js$/.test(build) ? tag.src.replace(/[^/]*$/, build) : tag.src;
    const want: [string, string][] = [['site', tag.site], ['src', js], ['api', tag.api]];
    for (const [k, v] of want) {
      if (keepPaths && k !== 'site') continue;
      const a = attrOf(el, k);
      if (!a) missing.push(` ${k}="${v}"`);
      else if (a.value?.type === 'StringLiteral' && a.value.value !== v) edits.push({ start: a.value.start, end: a.value.end, text: `"${v}"` });
      else if (!a.value) edits.push({ start: a.end, end: a.end, text: `="${v}"` });
    }
    if (missing.length) {
      const last = op.attributes[op.attributes.length - 1];
      const at = last ? last.end : op.name.end;
      edits.push({ start: at, end: at, text: missing.join('') });
    }
    return edits.length ? { after: applyEdits(src, edits), local: jsxName(el)! } : null;
  }
  const elements = findAll(ast.program, 'JSXElement');
  const local = localsOf(ast, /^trail-analytics\/next$/, 'Analytics').pop();
  const bound = boundNames(ast);
  const name = local ?? (!bound.has('Analytics') ? 'Analytics' : !bound.has('TrailAnalytics') ? 'TrailAnalytics' : undefined);
  if (!name) return { manual: `${file} already uses the names Analytics and TrailAnalytics; import Analytics from '${TRAIL_IMPORT}' under another name and add <… site="${tag.site}" src="${tag.src}" api="${tag.api}" /> inside the <body>.` };
  const bodies = elements.filter((e) => jsxName(e) === 'body');
  if (bodies.length !== 1 || !bodies[0].closingElement) return { manual: `Found ${bodies.length} <body> elements in ${file}; add <${name} …/> inside the one that wraps your pages.` };
  const b = bodies[0];
  const eol = eolOf(src);
  const text = `<${name} site="${tag.site}" src="${tag.src}" api="${tag.api}" />`;
  const kids = b.children.filter((c: Node) => !(c.type === 'JSXText' && c.value.trim() === ''));
  const edits: Edit[] = [];
  const last = kids[kids.length - 1];
  if (last) {
    // JSXText children start at the text, which may include leading whitespace: find the first real character.
    const first = last.type === 'JSXText' ? last.start + (last.value.length - last.value.trimStart().length) : last.start;
    const lineStart = src.lastIndexOf('\n', first - 1) + 1;
    const lead = src.slice(lineStart, first);
    const end = last.type === 'JSXText' ? last.end - (last.value.length - last.value.trimEnd().length) : last.end;
    edits.push(/^[ \t]*$/.test(lead) ? { start: end, end, text: eol + lead + text } : { start: b.closingElement.start, end: b.closingElement.start, text });
  } else {
    edits.push({ start: b.closingElement.start, end: b.closingElement.start, text });
  }
  if (!local) edits.push(importEdit(src, ast, name === 'Analytics' ? `import { Analytics } from '${TRAIL_IMPORT}'` : `import { Analytics as ${name} } from '${TRAIL_IMPORT}'`));
  return { after: applyEdits(src, edits), local: name };
}
