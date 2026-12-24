import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { noteServerDate, serverNow } from './clock'
import { httpTransport } from '../api/transport'
import { rel } from './journey'

const T = Date.UTC(2026, 11, 23, 12)
beforeEach(() => vi.useFakeTimers({ now: T }))
afterEach(() => {
  noteServerDate(new Date().toUTCString()) // back in step
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('the server’s clock (#503)', () => {
  it('counts "ago" from the server when the clock of the device is wrong', async () => {
    // This device is 10 minutes slow: the server says 12:10.
    vi.stubGlobal('fetch', async () => new Response('[]', { headers: { 'content-type': 'application/json', date: new Date(T + 600_000).toUTCString() } }))
    await httpTransport.get('/visitors', new URLSearchParams())
    expect(serverNow()).toBe(T + 600_000)
    expect(rel(T + 60_000)).toBe('9 min ago') // a visit at 12:01
  })
  it('leaves small differences and unreadable dates alone', () => {
    noteServerDate(new Date(T + 5_000).toUTCString())
    expect(serverNow()).toBe(T)
    noteServerDate('soon')
    noteServerDate(undefined)
    expect(serverNow()).toBe(T)
  })
})
