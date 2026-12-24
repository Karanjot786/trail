import { readFileSync } from 'node:fs';
import { env } from '../crawl/env';

/** `astro dev` and `astro build` do not put .env values in process.env, where the integration and middleware read them. Load the TRAIL_ ones (never over an existing value). */
export function loadDevEnv(root: string | URL | undefined, mode: 'development' | 'production' = 'development'): void {
  const pe = (globalThis as { process?: { env: Record<string, string | undefined> } }).process?.env;
  if (!pe) return;
  const files = mode === 'production' ? ['.env.production.local', '.env.local', '.env.production', '.env'] : ['.env.development.local', '.env.local', '.env.development', '.env'];
  for (const f of files) {
    let text = '';
    try {
      text = readFileSync(new URL(f, root ?? `file://${process.cwd()}/`), 'utf8');
    } catch {
      continue;
    }
    for (const line of text.split(/\r?\n/)) {
      const m = /^\s*(?:export\s+)?(TRAIL_[A-Z_]+)\s*=\s*(.*?)\s*$/.exec(line);
      if (m && !pe[m[1]]) pe[m[1]] = m[2].replace(/^(['"])(.*)\1$/, '$2');
    }
  }
}

/** The parts of Astro's integration API this module uses (no runtime import of `astro`). */
export interface AstroIntegration {
  name: string;
  hooks: {
    'astro:config:setup'?: (o: {
      config: { output?: string; root?: URL; site?: string; base?: string; trailingSlash?: 'always' | 'never' | 'ignore'; adapter?: { name?: string }; security?: { checkOrigin?: boolean; allowedDomains?: unknown[] } };
      updateConfig?: (c: Record<string, unknown>) => unknown;
      command?: 'dev' | 'build' | 'preview' | 'sync';
      addMiddleware: (m: { entrypoint: string; order: 'pre' | 'post' }) => void;
      injectRoute?: (r: { pattern: string; entrypoint: string; prerender?: boolean }) => void;
      injectScript: (stage: 'head-inline', code: string) => void;
      logger: { warn(msg: string): void; info?(msg: string): void };
    }) => void;
  };
}

export const ORIGIN_WARNING =
  "Astro's node adapter reads every request as http://localhost unless `site` or `security.allowedDomains` is set, so its origin check rejects the /t/e beacons with 403. Set `site` in astro.config.";

/**
 * Astro's origin check compares a POST's Origin with the request URL, and the node adapter trusts
 * the Host header only for `security.allowedDomains`. Trust the site's own declared `site` host so
 * same-origin beacons to /t/e pass; without one, say what to set.
 */
function trustSite(config: { site?: string; adapter?: { name?: string }; security?: { checkOrigin?: boolean; allowedDomains?: unknown[] } }, updateConfig: ((c: Record<string, unknown>) => unknown) | undefined, logger: { warn(m: string): void }) {
  if (config.security?.checkOrigin === false || (config.security?.allowedDomains?.length ?? 0) > 0) return;
  if (config.site && updateConfig) {
    try {
      const u = new URL(config.site);
      updateConfig({ security: { allowedDomains: [{ protocol: u.protocol.slice(0, -1), hostname: u.hostname, ...(u.port ? { port: u.port } : {}) }] } });
      return;
    } catch {
      /* fall through to the warning */
    }
  }
  if (config.adapter?.name === '@astrojs/node') logger.warn(ORIGIN_WARNING);
}

export const STATIC_WARNING =
  "Static Astro sites never run middleware at request time: AI crawlers are not captured. Use server output or Trail's log import.";

export const MIXED_WARNING =
  "Static output with an adapter: AI crawlers are captured only on pages with `prerender = false`, and the script loads straight from your Trail server. For the first-party /t/* path, set output: 'server' and `prerender = true` on the pages you build ahead of time.";

/**
 * Trail for Astro: `integrations: [trail({ site: "ID" })]`.
 * Server output: adds request-time crawler reporting and serves the tracker first-party at /t/t.js.
 * Static output with an adapter: reports crawlers on the on-demand routes. Whether there are any is not known yet
 * here, and without one no server answers /t/*, so the tracker still loads straight from TRAIL_URL.
 * Static output: loads the tracker straight from TRAIL_URL.
 */
export default function trail(opts: { site?: string; url?: string; hash?: boolean } = {}): AstroIntegration {
  return {
    name: 'trail-analytics',
    hooks: {
      'astro:config:setup': ({ config, command, addMiddleware, injectRoute, injectScript, logger, updateConfig }) => {
        if (command === 'dev') loadDevEnv(config.root);
        else if (command === 'build') loadDevEnv(config.root, 'production');
        const site = opts.site ?? env('TRAIL_SITE') ?? '';
        const url = (opts.url ?? env('TRAIL_URL') ?? '').replace(/\/+$/, '');
        const isStatic = (config.output ?? 'static') === 'static';
        const base = (config.base ?? '').replace(/^\/*(.*?)\/*$/, (_, b: string) => b && `/${b}`);
        let src = `${base}/t/t.js`;
        // With trailingSlash 'always' the node adapter redirects /t/e with a 301, which turns the POST into a GET.
        let api = `${base}/t/e${config.trailingSlash === 'always' ? '/' : ''}`;
        if (isStatic) {
          const mixed = Boolean(config.adapter);
          logger.warn(mixed ? MIXED_WARNING : STATIC_WARNING);
          if (mixed) addMiddleware({ entrypoint: 'trail-analytics/astro/middleware', order: 'pre' });
          if (!url) logger.warn('Set TRAIL_URL (or trail({ url })) for the Trail script on a static site; crawler capture also needs server output.');
          src = `${url}/_t/t.js`;
          api = `${url}/_t/e`;
        } else {
          addMiddleware({ entrypoint: 'trail-analytics/astro/middleware', order: 'pre' });
          for (const f of ['t.js', 't.x.js', 't.p.js', 'e']) injectRoute?.({ pattern: `/t/${f}`, entrypoint: 'trail-analytics/astro/route', prerender: false });
          trustSite(config, updateConfig, logger);
        }
        injectScript(
          'head-inline',
          `(function(){if(document.querySelector('script[data-trail]'))return;var s=document.createElement('script');s.defer=true;s.src=${JSON.stringify(src)};s.setAttribute('data-trail','');s.dataset.site=${JSON.stringify(site)};s.dataset.api=${JSON.stringify(api)};${opts.hash ? "s.dataset.hash='';" : ''}document.head.appendChild(s)})();`,
        );
      },
    },
  };
}
