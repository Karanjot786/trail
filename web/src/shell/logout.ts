// Log out: the server takes the session cookie back, then the login screen covers the dashboard. The URL goes
// back to a plain Overview, so it no longer names a visitor or a filter to the next person at this computer.
import { api, SignedOut, Unauthorized } from '../api/client'
import { reportError } from '../api/useQuery'
import { navigate } from '../state/useUrlState'
import { toast } from '../ui/toast'

export async function logOut(): Promise<void> {
  try {
    await api.logout()
  } catch (e) {
    // Without a session there is nothing left to end; on any other failure the cookie is still there, so say so.
    if (!(e instanceof Unauthorized)) return toast('You are still signed in: Trail did not answer. Try again.', { tone: 'bad' })
  }
  navigate({ screen: 'overview', tab: '', id: null, filters: [], sheet: null }, { replace: true })
  reportError(new SignedOut())
}
