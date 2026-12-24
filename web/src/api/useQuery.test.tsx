import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, render } from '@testing-library/react'
import { CACHE_MAX, invalidate, onGone, onUnauthorized, onUpdate, POLL_TIMEOUT_MS, refreshReports, reportsAsOf, reportsBehind, retryDelay, useQuery, type QueryOpts, type QueryResult } from './useQuery'
import { navigate } from '../state/useUrlState'
import { Gone, HttpError, Unauthorized } from './client'

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})
beforeEach(() => invalidate())

const flush = () => act(() => new Promise((r) => setTimeout(r, 0)))

function Probe<T>({ k, fn, poll, out, opts }: { k: string; fn: (s: AbortSignal) => Promise<T>; poll?: number; out: { r?: QueryResult<T> }; opts?: QueryOpts }) {
  out.r = useQuery(k, fn, { pollMs: poll, ...opts })
  return null
}

function setHidden(h: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => h })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('useQuery', () => {
  it('a second mount within staleMs makes no fetch', async () => {
    const fn = vi.fn(async () => 42)
    const out: { r?: QueryResult<number> } = {}
    const a = render(<Probe k="stats" fn={fn} out={out} />)
    await flush()
    expect(out.r!.data).toBe(42)
    a.unmount()
    render(<Probe k="stats" fn={fn} out={out} />)
    await flush()
    expect(fn).toHaveBeenCalledTimes(1)
    expect(out.r!.data).toBe(42)
  })

  it('polling stops while hidden and resumes on visible', async () => {
    vi.useFakeTimers()
    setHidden(false)
    const fn = vi.fn(async () => 1)
    render(<Probe k="live" fn={fn} poll={5000} out={{}} />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(fn).toHaveBeenCalledTimes(1)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(fn).toHaveBeenCalledTimes(2)
    act(() => setHidden(true))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(20000)
    })
    expect(fn).toHaveBeenCalledTimes(2)
    act(() => setHidden(false))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(fn).toHaveBeenCalledTimes(3) // refetch on return
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(fn).toHaveBeenCalledTimes(4)
  })

  it('an error keeps the last data with error set', async () => {
    let fail = false
    const fn = vi.fn(async () => {
      if (fail) throw new Error('boom')
      return 'ok'
    })
    const out: { r?: QueryResult<string> } = {}
    render(<Probe k="series" fn={fn} out={out} />)
    await flush()
    expect(out.r!.data).toBe('ok')
    fail = true
    act(() => out.r!.refetch())
    await flush()
    expect(out.r!.data).toBe('ok')
    expect(out.r!.error?.message).toBe('boom')
  })

  it('keeps the previous data while a new key loads', async () => {
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="a" fn={async () => 'A'} out={out} />)
    await flush()
    let resolve: (v: string) => void = () => {}
    r.rerender(<Probe k="b" fn={() => new Promise<string>((res) => (resolve = res))} out={out} />)
    expect(out.r!.data).toBe('A')
    expect(out.r!.loading).toBe(true)
    await act(async () => resolve('B'))
    expect(out.r!.data).toBe('B')
  })

  it('emits Unauthorized and Gone to their listeners', async () => {
    const u = vi.fn()
    const g = vi.fn()
    const off1 = onUnauthorized(u)
    const off2 = onGone(g)
    render(
      <>
        <Probe k="x1" fn={async () => Promise.reject(new Unauthorized())} out={{}} />
        <Probe k="x2" fn={async () => Promise.reject(new Gone())} out={{}} />
      </>,
    )
    await flush()
    expect(u).toHaveBeenCalled()
    expect(g).toHaveBeenCalled()
    off1()
    off2()
  })

  it("does not show the previous site's data after a site switch", async () => {
    history.replaceState(null, '', '/?site=a')
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="k|a" fn={async () => 'A'} out={out} />)
    await flush()
    expect(out.r!.data).toBe('A')
    act(() => {
      navigate({ site: 'b' })
      r.rerender(<Probe k="k|b" fn={() => new Promise<string>(() => {})} out={out} />)
    })
    expect(out.r!.data).toBeUndefined()
    expect(out.r!.loading).toBe(true)
  })

  it("an error on a new key in another site does not fall back to the previous site's data", async () => {
    history.replaceState(null, '', '/?site=a')
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="x|a" fn={async () => 'X'} out={out} />)
    await flush()
    act(() => {
      navigate({ site: 'b' })
      r.rerender(<Probe k="x|b" fn={async () => Promise.reject(new Error('boom'))} out={out} />)
    })
    await flush()
    expect(out.r!.data).toBeUndefined()
    expect(out.r!.error?.message).toBe('boom')
  })

  it("an error on a new key does not fall back to the previous key's data", async () => {
    history.replaceState(null, '', '/?site=a')
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="x" fn={async () => 'X'} out={out} />)
    await flush()
    r.rerender(<Probe k="y" fn={async () => Promise.reject(new Error('boom'))} out={out} />)
    await flush()
    expect(out.r!.data).toBeUndefined()
    expect(out.r!.error?.message).toBe('boom')
  })

  it('keepOnError keeps the previous numbers in the same site and still sets error', async () => {
    history.replaceState(null, '', '/?site=a')
    const out: { r?: QueryResult<string> } = {}
    const o = { keepOnError: true }
    const r = render(<Probe k="x" fn={async () => 'X'} out={out} opts={o} />)
    await flush()
    r.rerender(<Probe k="y" fn={async () => Promise.reject(new Error('boom'))} out={out} opts={o} />)
    await flush()
    expect(out.r!.data).toBe('X')
    expect(out.r!.error?.message).toBe('boom')
    expect(out.r!.updatedAt).not.toBeNull()
  })

  it("keepPrevious:false drops the previous key's data while loading", async () => {
    history.replaceState(null, '', '/?site=a')
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="a" fn={async () => 'A'} out={out} opts={{ keepPrevious: false }} />)
    await flush()
    r.rerender(<Probe k="b" fn={() => new Promise<string>(() => {})} out={out} opts={{ keepPrevious: false }} />)
    expect(out.r!.data).toBeUndefined()
    expect(out.r!.loading).toBe(true)
  })

  it('evicts the oldest entries beyond CACHE_MAX', async () => {
    const fn = vi.fn(async () => 1)
    for (let i = 0; i <= CACHE_MAX; i++) {
      const u = render(<Probe k={`ev${i}`} fn={fn} out={{}} />)
      await flush()
      u.unmount()
    }
    expect(fn).toHaveBeenCalledTimes(CACHE_MAX + 1)
    render(<Probe k="ev0" fn={fn} out={{}} />)
    await flush()
    expect(fn).toHaveBeenCalledTimes(CACHE_MAX + 2)
    render(<Probe k={`ev${CACHE_MAX}`} fn={fn} out={{}} />)
    await flush()
    expect(fn).toHaveBeenCalledTimes(CACHE_MAX + 2)
  })

  it('a poll does not abort its own request in flight', async () => {
    vi.useFakeTimers()
    setHidden(false)
    const fn = vi.fn(() => new Promise<number>((res) => setTimeout(() => res(7), 8000)))
    const out: { r?: QueryResult<number> } = {}
    render(<Probe k="slow-live" fn={fn} poll={5000} out={out} />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8000)
    })
    expect(out.r!.data).toBe(7)
    expect(fn).toHaveBeenCalledTimes(1)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000)
    })
    expect(fn).toHaveBeenCalledTimes(2)
  })

  it('loading clears when the key changes to a fresh cached key', async () => {
    const prime = render(<Probe k="fresh-b" fn={async () => 'B'} out={{}} />)
    await flush()
    prime.unmount()
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="fresh-a" fn={() => new Promise<string>(() => {})} out={out} />)
    await flush()
    expect(out.r!.loading).toBe(true)
    r.rerender(<Probe k="fresh-b" fn={async () => 'B'} out={out} />)
    await flush()
    expect(out.r!.loading).toBe(false)
    expect(out.r!.data).toBe('B')
  })

  it('loading clears when enabled turns false mid-request', async () => {
    const out: { r?: QueryResult<string> } = {}
    const r = render(<Probe k="dis" fn={() => new Promise<string>(() => {})} out={out} />)
    await flush()
    expect(out.r!.loading).toBe(true)
    r.rerender(<Probe k="dis" fn={() => new Promise<string>(() => {})} out={out} opts={{ enabled: false }} />)
    await flush()
    expect(out.r!.loading).toBe(false)
  })

  it('two hooks sharing a key both see loading false after it resolves, and a later run of one does not abort the other', async () => {
    let n = 0
    let release: (v: string) => void = () => {}
    const fn = vi.fn(() => {
      n++
      return n === 1 ? Promise.resolve('one') : new Promise<string>((res) => (release = res))
    })
    const a: { r?: QueryResult<string> } = {}
    const b: { r?: QueryResult<string> } = {}
    render(
      <>
        <Probe k="shared" fn={fn} out={a} />
        <Probe k="shared" fn={fn} out={b} />
      </>,
    )
    await flush()
    expect(fn).toHaveBeenCalledTimes(1)
    expect(a.r!.loading).toBe(false)
    expect(b.r!.loading).toBe(false)
    // B refetches and is in flight; A refetching joins it and must not abort it for B.
    act(() => b.r!.refetch())
    act(() => a.r!.refetch())
    expect(fn).toHaveBeenCalledTimes(2)
    await act(async () => release('two'))
    expect(a.r!.loading).toBe(false)
    expect(b.r!.loading).toBe(false)
    expect(b.r!.data).toBe('two')
  })

  const tick = (ms: number) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms)
    })

  it('a failed query without a poll tries again by itself, with growing pauses, and recovers (#169)', async () => {
    vi.useFakeTimers()
    setHidden(false)
    let down = true
    const fn = vi.fn(async () => {
      if (down) throw new HttpError(502, 'bad gateway')
      return 'back'
    })
    const out: { r?: QueryResult<string> } = {}
    render(<Probe k="retry" fn={fn} out={out} />)
    await tick(0)
    expect(out.r!.error).not.toBeNull()
    await tick(5_000)
    expect(fn).toHaveBeenCalledTimes(2)
    await tick(5_000)
    expect(fn).toHaveBeenCalledTimes(2) // the second pause is longer
    await tick(5_000)
    expect(fn).toHaveBeenCalledTimes(3)
    down = false
    await tick(20_000)
    expect(out.r!.data).toBe('back')
    expect(out.r!.error).toBeNull()
    await tick(300_000)
    expect(fn).toHaveBeenCalledTimes(4) // no retry after a success
  })

  it('does not retry while hidden, asks at once when the page is looked at again, and stops on unmount', async () => {
    vi.useFakeTimers()
    setHidden(false)
    const fn = vi.fn(async () => Promise.reject(new TypeError('Failed to fetch')))
    const r = render(<Probe k="retry-hidden" fn={fn} out={{}} />)
    await tick(0)
    act(() => setHidden(true))
    await tick(60_000)
    expect(fn).toHaveBeenCalledTimes(1)
    act(() => setHidden(false))
    await tick(0)
    expect(fn).toHaveBeenCalledTimes(2)
    r.unmount()
    await tick(300_000)
    expect(fn).toHaveBeenCalledTimes(2)
  })

  it.each([new Unauthorized(), new Gone(), new HttpError(404, 'not found'), new HttpError(403, 'no')])('does not retry an answer that cannot change: %s', async (e) => {
    vi.useFakeTimers()
    setHidden(false)
    const fn = vi.fn(async () => Promise.reject(e))
    render(<Probe k="final" fn={fn} out={{}} />)
    await tick(300_000)
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('gives up on a poll that nobody answers, and polls again (#179)', async () => {
    vi.useFakeTimers()
    setHidden(false)
    let stuck = true
    const signals: AbortSignal[] = []
    const fn = vi.fn((s: AbortSignal) => (signals.push(s), stuck ? new Promise<string>(() => {}) : Promise.resolve('back')))
    const out: { r?: QueryResult<string> } = {}
    render(<Probe k="stalled" fn={fn} poll={5000} out={out} />)
    await tick(60_000)
    expect(fn).toHaveBeenCalledTimes(1) // a slow answer may still come
    stuck = false
    await tick(POLL_TIMEOUT_MS - 60_000)
    expect(signals[0].aborted).toBe(true)
    await tick(5_000)
    expect(out.r!.data).toBe('back')
    expect(out.r!.error).toBeNull()
  })

  it('hooks that poll the same key share one request per interval, whenever they mounted (#170)', async () => {
    vi.useFakeTimers()
    setHidden(false)
    let n = 0
    const fn = vi.fn(async () => ++n)
    const a: { r?: QueryResult<number> } = {}
    const b: { r?: QueryResult<number> } = {}
    const view = render(<Probe k="poll2" fn={fn} poll={60_000} out={a} />)
    await tick(20_000)
    view.rerender(
      <>
        <Probe k="poll2" fn={fn} poll={60_000} out={a} />
        <Probe k="poll2" fn={fn} poll={60_000} out={b} />
      </>,
    )
    const before = fn.mock.calls.length
    await tick(240_000)
    expect(fn.mock.calls.length - before).toBe(4)
    expect(a.r!.data).toBe(b.r!.data) // the hook that did not ask still shows the new answer
  })

  it('refreshReports fetches the mounted reports again, and only those (#170)', async () => {
    let n = 0
    const report = vi.fn(async () => {
      if (++n === 3) throw new Error('boom')
      return n
    })
    const other = vi.fn(async () => 'goals')
    const gone = vi.fn(async () => 0)
    const seen = vi.fn()
    const off = onUpdate(seen)
    render(<Probe k="left" fn={gone} out={{}} opts={{ report: true }} />).unmount()
    const out: { r?: QueryResult<number> } = {}
    render(
      <>
        <Probe k="panel" fn={report} out={out} opts={{ report: true }} />
        <Probe k="names" fn={other} out={{}} />
      </>,
    )
    await flush()
    gone.mockClear()
    // Another day: no report can wait for that.
    const turn = async () => {
      await act(() => new Promise((r) => setTimeout(r, 2)))
      await act(() => refreshReports({ turned: true }))
    }
    await turn()
    expect(out.r!.data).toBe(2)
    expect(seen).toHaveBeenCalledWith('panel', 1, 2)
    expect(other).toHaveBeenCalledTimes(1)
    expect(gone).not.toHaveBeenCalled()
    expect(reportsBehind()).toBe(false)
    expect(reportsAsOf()).toBeNull()
    await turn()
    expect(out.r!.data).toBe(2)
    expect(reportsBehind()).toBe(true)
    off()
  })

  it('a report that is behind the totals says from when it is until its turn comes, and one on hold keeps its rows', async () => {
    vi.useFakeTimers()
    setHidden(false)
    const list = vi.fn(async () => 'rows')
    const long = vi.fn(async () => 'many rows')
    const view = render(<Probe k="age" fn={list} out={{}} opts={{ report: true }} />)
    await tick(0)
    const at = Date.now()
    await tick(60_000)
    await act(() => refreshReports({}))
    expect(reportsAsOf()).toBeNull() // nothing happened since, so the report is not old
    await act(() => refreshReports({ moved: true }))
    expect(list).toHaveBeenCalledTimes(1)
    expect(reportsAsOf()).toBe(at)
    await tick(240_000)
    await act(() => refreshReports({})) // no news now, but it still owes the last ones
    expect(list).toHaveBeenCalledTimes(2)
    expect(reportsAsOf()).toBeNull()

    view.rerender(<Probe k="age-long" fn={long} out={{}} opts={{ report: 'hold' }} />)
    await tick(0)
    const got = Date.now()
    await tick(3_600_000)
    await act(() => refreshReports({ moved: true, back: true }))
    expect(long).toHaveBeenCalledTimes(1)
    expect(reportsAsOf()).toBe(got)
  })

  it('a refresh that fails does not send the next ones to the same server', async () => {
    vi.useFakeTimers()
    setHidden(false)
    let down = false
    const fn = vi.fn(async () => {
      if (down) throw new HttpError(503, 'busy')
      return 1
    })
    render(
      <>
        {['f1', 'f2', 'f3'].map((k) => (
          <Probe key={k} k={k} fn={fn} out={{}} opts={{ report: true }} />
        ))}
      </>,
    )
    await tick(600_000)
    fn.mockClear()
    down = true
    await act(() => refreshReports({ moved: true }))
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('a request that failed after a long time is tried again later than one that failed at once', () => {
    expect([1, 2, 3, 4, 5, 9].map((n) => retryDelay(n, 20))).toEqual([5_000, 10_000, 20_000, 40_000, 60_000, 60_000])
    expect(retryDelay(1, 30_000)).toBe(300_000)
    expect(retryDelay(1, 3_600_000)).toBe(300_000)
  })
})
