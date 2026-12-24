// Error boundary. A part of the page that throws while it draws is replaced by a message, not by a white page,
// and heals by itself: it draws again with fresh data every minute, on Try again, and when the URL moves on.
// A lazy file that does not load is different. After a Trail upgrade the open tab asks for files the new
// version no longer has, and the browser remembers the failure, so only loading the page again can help.
import { Component, type ReactNode } from 'react'
import { invalidate } from '../api/useQuery'
import { Button } from './button'
import { EmptyState, ErrorState } from './states'

const HEAL_MS = 60_000
const ASK_MS = 5_000
const RELOADED = 'trail.reloaded'

// Vite names every lazy file that failed to load with this event, before React sees the same error object.
const missing = new WeakSet<object>()
if (typeof window !== 'undefined')
  window.addEventListener('vite:preloadError', (e) => {
    const err = (e as Event & { payload?: unknown }).payload
    if (err && typeof err === 'object') missing.add(err)
  })

/** True at most once a minute, and never when that cannot be remembered: a page that stays broken must not loop. */
function mayReload(): boolean {
  try {
    if (Date.now() - Number(sessionStorage.getItem(RELOADED) ?? 0) < 60_000) return false
    sessionStorage.setItem(RELOADED, String(Date.now()))
    return true
  } catch {
    return false
  }
}

export interface BoundaryProps {
  children: ReactNode
  /** A new value draws the children again, e.g. the URL. */
  resetKey?: string
  /** The boundary around the whole app, which also draws from the site list. */
  root?: boolean
  /** Puts the message into a frame, e.g. the page centre or a sheet. */
  frame?: (message: ReactNode) => ReactNode
}

/** The frame of a report that sits on the page as a card. */
export const inPanel = (message: ReactNode) => <div className="panel">{message}</div>

export class Boundary extends Component<BoundaryProps, { error: unknown; failed: boolean }> {
  state = { error: null as unknown, failed: false }
  private timer = 0

  static getDerivedStateFromError(error: unknown) {
    return { error, failed: true }
  }
  componentDidCatch(error: unknown) {
    window.clearTimeout(this.timer)
    if (this.isMissingFile(error)) void this.reloadOnce()
    else this.timer = window.setTimeout(this.retry, HEAL_MS)
  }
  componentDidUpdate(prev: BoundaryProps) {
    if (this.state.failed && prev.resetKey !== this.props.resetKey) this.reset()
  }
  componentWillUnmount() {
    window.clearTimeout(this.timer)
  }

  private isMissingFile = (e: unknown) => typeof e === 'object' && e != null && missing.has(e)
  private reset() {
    window.clearTimeout(this.timer)
    this.setState({ error: null, failed: false })
  }
  // The answer that broke the drawing is still in the cache, so drop it first. The site list stays: without it
  // the shell around this boundary would go too, should the server be away right now.
  private retry = () => {
    invalidate('', (key) => !this.props.root && (key === 'sites' || key.startsWith('share-meta|')))
    this.reset()
  }
  /** Reload once the server answers: reloading while it restarts would swap this page for the browser's own error. */
  private reloadOnce = async () => {
    const up = await fetch(import.meta.env.BASE_URL, { cache: 'no-store' }).then((r) => r.ok, () => false)
    if (!this.state.failed || !this.isMissingFile(this.state.error)) return
    if (!up) this.timer = window.setTimeout(this.reloadOnce, ASK_MS)
    else if (mayReload()) location.reload()
  }

  render() {
    if (!this.state.failed) return this.props.children
    const message = this.isMissingFile(this.state.error) ? (
      <div role="alert">
        <EmptyState
          title="This page needs a reload"
          body="Trail was updated, or a file did not arrive. Your place in the dashboard is kept."
          action={
            <Button size="sm" onClick={() => location.reload()}>
              Reload
            </Button>
          }
        />
      </div>
    ) : (
      <ErrorState message="Something went wrong here." onRetry={this.retry} />
    )
    return this.props.frame ? this.props.frame(message) : message
  }
}
