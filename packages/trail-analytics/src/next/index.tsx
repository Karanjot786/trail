'use client';
import { createElement, useEffect, useState, type ReactElement } from 'react';
import { useParams, usePathname } from 'next/navigation.js';
import { computeRoute, inject, setRoute, type InjectProps } from '../index';

export type { InjectProps };

/**
 * The Pages Router calls history.pushState before it renders the new page, so a route set in render would label each
 * navigation with the page being left. Only its HTML carries #__NEXT_DATA__. There the route stays unset and Trail
 * groups by path, as with trail-analytics/react.
 */
const pagesRouter = () => document.getElementById('__NEXT_DATA__') !== null;

type NextProps = Omit<InjectProps, 'route'>;

/**
 * Trail for the Next.js App Router. Add once to the root layout.
 *
 * t.js already records a pageview on every history.pushState/popstate that changes
 * the path, and reads data-route when it does. So this component never fires
 * pageview(): it only keeps data-route in sync with the route pattern, in render,
 * which runs before Next commits history.pushState. One navigation, one pageview.
 */
function Tracker(props: NextProps): null {
  const pathname = usePathname();
  const params = useParams();
  const route = computeRoute(pathname, params);
  if (!pagesRouter()) setRoute(route); // no-op until the script exists
  useEffect(() => {
    inject({ ...props, route: pagesRouter() ? undefined : (route ?? undefined) });
    // first mount only; later navigations are handled by setRoute above
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return null;
}

/**
 * The tracker is rendered in the browser only. With cacheComponents, Next refuses to build a dynamic route that reads
 * the URL while it renders on the server outside a <Suspense>. A boundary here would do for the build, but such a page
 * then got its script tag 0.2 s later, which loses visitors who leave at once.
 */
export function Analytics(props: NextProps): ReactElement | null {
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  return mounted ? createElement(Tracker, props) : null;
}
