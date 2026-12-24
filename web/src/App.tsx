// Boot (plan F1-7): the login gate, the share-link and demo modes, the first-site redirect, first-run onboarding
// (no sites, or the Overview of a site that never received an event), then the shell.
import { lazy, Suspense, useEffect, useState } from 'react'
import { HttpError, SignedOut } from './api/client'
import { invalidate, onUnauthorized } from './api/useQuery'
import { go, invalidRange, linkTo, navigate, useUrlState } from './state/useUrlState'
import { shareView } from './state/url'
import { Shell } from './shell/Shell'
import { Login, LoginAgain } from './shell/Login'
import { useSitesQuery } from './shell/useSite'
import { useGone } from './shell/Banners'
import { useDataMode } from './shell/useDataMode'
import { Button } from './ui/button'
import { isSkipped, onboardingRedirect } from './lib/onboarding'

const Onboarding = lazy(() => import('./screens/onboarding/Onboarding'))

/** The whole page when there is no dashboard to show. */
function Notice({ title, body, retry }: { title: string; body: string; retry?: () => void }) {
  return (
    <main className="center-screen">
      <div className="empty" role="alert" style={{ alignItems: 'center' }}>
        <b>{title}</b>
        <p>{body}</p>
        {retry && (
          <Button size="sm" onClick={retry}>
            Try again
          </Button>
        )}
      </div>
    </main>
  )
}

export function App() {
  const s = useUrlState()
  // 'ended': the session is over and the page is still there. 'out': somebody logged out, or there is no page yet.
  const [session, setSession] = useState<'on' | 'ended' | 'out'>('on')
  const { mode } = useDataMode()
  const isShare = s.prefix.startsWith('/share/')
  const open = isShare || s.prefix === '/demo' || mode === 'fixtures'
  useEffect(() => (open ? undefined : onUnauthorized((e) => setSession((was) => (was === 'out' || e instanceof SignedOut ? 'out' : 'ended')))), [open])
  const { sites, meta } = useSitesQuery()
  const gone = useGone()

  // Keep the URL complete and honest: a site is always named, a share link pins its own site.
  // A share link opens on, and keeps, the view it was saved with; a viewer cannot edit their way out of it.
  const pin = isShare && meta.data ? shareView(s, meta.data.site.id, meta.data.state) : null
  const pinKey = pin ? JSON.stringify(pin) : ''
  const firstSite = sites.data?.[0]?.id
  const noSites = !isShare && sites.data != null && sites.data.length === 0
  const target = onboardingRedirect({ prefix: s.prefix, screen: s.screen, site: s.site, fixtures: mode === 'fixtures' }, sites.data, isSkipped)
  // A stable value for the effect below: the redirect only changes when its tab or site does.
  const welcome = target ? `${target.tab}|${target.site}` : ''
  useEffect(() => {
    if (isShare) {
      if (pin) navigate(pin, { replace: true })
      else if (s.screen === 'settings' || s.screen === 'welcome') navigate({ screen: 'overview', tab: '', id: null }, { replace: true })
    } else if (open && s.screen === 'welcome') {
      navigate({ screen: 'overview', tab: '', id: null, sheet: null }, { replace: true }) // the demo never onboards
    } else if (welcome) {
      const [tab, site] = welcome.split('|')
      navigate({ screen: 'welcome', tab, site, id: null, filters: [], sheet: null }, { replace: true })
    } else if (noSites) {
      if (s.screen !== 'settings' && s.screen !== 'welcome') navigate({ screen: 'settings', tab: 'sites', id: null, sheet: null }, { replace: true })
    } else if (firstSite && !s.site && s.screen !== 'welcome') {
      // Keep an unknown range= as typed, so the page can still say it is not a range Trail knows.
      const bad = invalidRange()
      const url = linkTo({ site: firstSite })
      go(bad == null ? url : `${url}${url.includes('?') ? '&' : '?'}range=${encodeURIComponent(bad)}`, { replace: true })
    }
  }, [isShare, pinKey, firstSite, noSites, s.site, s.screen, open, welcome])

  const signedIn = () => {
    invalidate()
    setSession('on')
  }
  if (session === 'out' || (session === 'ended' && !sites.data)) return <Login onDone={signedIn} />
  if (isShare) {
    if (meta.data || gone) return <Shell />
    if (!meta.error) return null
    if (meta.error instanceof HttpError && meta.error.status === 404)
      return <Notice title="This link does not exist" body="Check that you have the whole link, or ask the person who shared it for a new one." />
    return <Notice title="Couldn’t reach Trail" body="Trail tries again by itself." retry={meta.refetch} />
  }
  if (sites.error && !sites.data)
    return <Notice title="Couldn’t reach the Trail server." body="Check that it is running. Trail tries again by itself." retry={sites.refetch} />
  if (!sites.data) return null
  if (s.screen === 'welcome' && open) return null
  return (
    <>
      {s.screen === 'welcome' ? (
        <Suspense fallback={null}>
          <Onboarding />
        </Suspense>
      ) : (
        <Shell />
      )}
      {session === 'ended' && <LoginAgain onDone={signedIn} />}
    </>
  )
}
