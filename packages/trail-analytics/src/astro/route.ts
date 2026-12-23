import { onRequest } from './middleware';

/**
 * The endpoint behind /t/*. Without a `base`, the middleware answers before it runs. It is there because a server that finds no route
 * for a path sends a prerendered 404 page without calling the middleware.
 */
export const prerender = false;
export const ALL = (ctx: Parameters<typeof onRequest>[0]): Promise<Response> => {
  // With a `base` the path here is /docs/t/e, which the middleware does not know: name it as Next does, without the base.
  const pathname = /\/t\/[^/]+\/?$/.exec(new URL(ctx.request.url).pathname)?.[0];
  if (pathname) Object.assign(ctx.request, { nextUrl: { pathname } });
  return onRequest(ctx, async () => new Response(null, { status: 404 }));
};
