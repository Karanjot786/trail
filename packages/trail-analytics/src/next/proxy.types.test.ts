import { describe, expectTypeOf, it } from 'vitest';
import { withTrail } from './proxy';

class NextRequest extends Request { nextUrl!: URL; cookies!: Map<string, string> }
class NextResponse extends Response {
  cookies!: Map<string, string>;
  static next(): NextResponse { return new NextResponse(); }
}
class NextFetchEvent { waitUntil(_p: Promise<unknown>) {} sourcePage = ''; }

describe('withTrail types', () => {
  it('keeps a sync handler return type (agent-skills)', () => {
    const p = withTrail((_r: NextRequest) => new NextResponse());
    expectTypeOf(p).toBeCallableWith(new NextRequest('https://x'));
    expectTypeOf(p(new NextRequest('https://x'))).toEqualTypeOf<NextResponse>();
  });
  it('keeps an async named handler (genzcareer)', async () => {
    const proxy = withTrail(async (_r: NextRequest) => new NextResponse());
    expectTypeOf(proxy).toBeCallableWith(new NextRequest('https://x'));
    expectTypeOf(await proxy(new NextRequest('https://x'))).toEqualTypeOf<NextResponse>();
  });
  it('accepts a Clerk-style handler with a NextFetchEvent', () => {
    const p = withTrail((_r: NextRequest, _e: NextFetchEvent) => undefined);
    expectTypeOf(p).toBeCallableWith(new NextRequest('https://x'), new NextFetchEvent());
  });
  it('accepts reelcn style NextResponse.next()', () => {
    const p = withTrail((_request: NextRequest) => NextResponse.next());
    expectTypeOf(p).toBeCallableWith(new NextRequest('https://x'));
  });

  // The shape of `auth` in next-auth 5.0.0-beta.32: overloads for pages, the server and route handlers.
  interface AuthRequest extends NextRequest { auth: { user?: { id: string } } | null }
  type RouteContext = { params?: Record<string, string | string[]> };
  type RouteHandler = (req: NextRequest, ctx: RouteContext) => void | Response | Promise<void | Response>;
  type Auth = ((...args: [{ query: object }, { status(n: number): void }]) => Promise<object | null>) &
    ((...args: []) => Promise<object | null>) &
    ((...args: [(req: AuthRequest, ctx: RouteContext) => ReturnType<RouteHandler>]) => RouteHandler);
  const auth = ((h: unknown) => h) as unknown as Auth;

  it('accepts an Auth.js v5 auth() callback, as init writes it', () => {
    const p = withTrail(auth((req) => (req.auth ? undefined : NextResponse.next())));
    expectTypeOf(p).toBeCallableWith(new NextRequest('https://x'), {});
    expectTypeOf(p).returns.toEqualTypeOf<ReturnType<RouteHandler>>();
  });
  it('accepts auth itself and keeps its type', () => {
    expectTypeOf(withTrail(auth)).toEqualTypeOf<Auth>();
  });
  it('still accepts the cast that 0.2.0 needed (agent-skills)', () => {
    const middleware = (_r: NextRequest) => new NextResponse();
    const p = withTrail(middleware as unknown as Parameters<typeof withTrail>[0]);
    expectTypeOf(p).toBeCallableWith(new NextRequest('https://x'), new NextFetchEvent());
  });
  it('gives an untyped handler a Request and an event with waitUntil', () => {
    withTrail((req, event) => {
      expectTypeOf(req).toEqualTypeOf<Request>();
      expectTypeOf(event.waitUntil).toBeFunction();
    });
  });
});
