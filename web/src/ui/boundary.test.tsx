import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { lazy, Suspense } from 'react'
import { Boundary } from './boundary'

const reload = vi.fn()
beforeEach(() => {
  reload.mockReset()
  sessionStorage.clear()
  vi.spyOn(console, 'error').mockImplementation(() => {}) // React logs every caught error
  vi.spyOn(window.location, 'reload').mockImplementation(reload)
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

let bad = true
function Part() {
  if (bad) throw new TypeError("Cannot read properties of undefined (reading 'basis')")
  return <p>numbers</p>
}
/** A lazy screen whose file is gone, reported the way Vite's preload helper reports it. */
function goneScreen() {
  return lazy(() => {
    const err = new TypeError('Failed to fetch dynamically imported module: /assets/live-old.js')
    const e = new Event('vite:preloadError', { cancelable: true }) as Event & { payload?: unknown }
    e.payload = err
    window.dispatchEvent(e)
    return Promise.reject(err)
  })
}

describe('Boundary', () => {
  it('keeps the rest of the page when one part throws, and draws it again on Try again (#180)', () => {
    bad = true
    render(
      <>
        <nav>menu</nav>
        <Boundary>
          <Part />
        </Boundary>
      </>,
    )
    expect(screen.getByText('menu')).toBeTruthy()
    expect(screen.getByRole('alert').textContent).toContain('Something went wrong here.')
    bad = false
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(screen.getByText('numbers')).toBeTruthy()
  })

  it('heals by itself after a minute, or at once when the URL moves on', () => {
    vi.useFakeTimers()
    bad = true
    const view = render(<Boundary resetKey="/a"><Part /></Boundary>)
    bad = false
    act(() => void vi.advanceTimersByTime(60_000))
    expect(screen.getByText('numbers')).toBeTruthy()
    bad = true
    view.rerender(<Boundary resetKey="/a"><Part /></Boundary>)
    expect(screen.getByRole('alert')).toBeTruthy()
    bad = false
    view.rerender(<Boundary resetKey="/b"><Part /></Boundary>)
    expect(screen.getByText('numbers')).toBeTruthy()
  })

  it('reloads once when a file of the old build is gone, and never in a loop (#164)', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>')))
    const show = () => {
      const Gone = goneScreen()
      render(<Boundary><Suspense fallback={null}><Gone /></Suspense></Boundary>)
    }
    show()
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
    cleanup()
    show() // the page came back and the file is still missing
    await screen.findByText('This page needs a reload')
    await act(() => new Promise((r) => setTimeout(r, 50)))
    expect(reload).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }))
    expect(reload).toHaveBeenCalledTimes(2)
  })

  it('waits for the server before it reloads, so a restart does not end on the browser’s error page', async () => {
    vi.useFakeTimers()
    let up = false
    vi.stubGlobal('fetch', vi.fn(async () => (up ? new Response('<html>') : Promise.reject(new TypeError('Failed to fetch')))))
    const Gone = goneScreen()
    render(<Boundary><Suspense fallback={null}><Gone /></Suspense></Boundary>)
    await act(async () => void (await vi.advanceTimersByTimeAsync(20_000)))
    expect(screen.getByText('This page needs a reload')).toBeTruthy()
    expect(reload).not.toHaveBeenCalled()
    up = true
    await act(async () => void (await vi.advanceTimersByTimeAsync(5_000)))
    expect(reload).toHaveBeenCalledTimes(1)
  })
})
