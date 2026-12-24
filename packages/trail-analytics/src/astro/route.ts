import { onRequest } from './middleware';

/**
 * The endpoint behind /t/*. The middleware answers before it runs. It is there because a server that finds no route
 * for a path sends a prerendered 404 page without calling the middleware.
 */
export const prerender = false;
export const ALL = (ctx: Parameters<typeof onRequest>[0]): Promise<Response> => onRequest(ctx, async () => new Response(null, { status: 404 }));
