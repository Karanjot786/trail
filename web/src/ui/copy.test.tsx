import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { CopyButton } from './code'
import { copyText } from './copy'
import { Toaster } from './toast'

const clipboard = (value: unknown) => Object.defineProperty(navigator, 'clipboard', { value, configurable: true })
const refused = { writeText: vi.fn(async () => Promise.reject(new Error('NotAllowedError'))) }

/** document.execCommand('copy') of a browser on plain HTTP: it fires a copy event, and the page may set the data. */
function legacy(works: boolean) {
  const got: string[] = []
  document.execCommand = vi.fn(() => {
    if (!works) return false
    const e = new Event('copy', { bubbles: true, cancelable: true })
    Object.assign(e, { clipboardData: { setData: (_: string, v: string) => got.push(v) } })
    document.dispatchEvent(e)
    return e.defaultPrevented
  })
  return got
}
afterEach(() => {
  cleanup()
  clipboard(undefined)
  Reflect.deleteProperty(document, 'execCommand')
})

describe('copying (#172)', () => {
  it('uses the clipboard where the browser has one', async () => {
    const writeText = vi.fn(async (_: string) => undefined)
    clipboard({ writeText })
    expect(await copyText('a')).toBe(true)
    expect(writeText).toHaveBeenCalledWith('a')
  })

  it('copies on plain HTTP too, exactly the text, and leaves nothing behind', async () => {
    clipboard(undefined)
    const got = legacy(true)
    const n = document.body.childNodes.length
    expect(await copyText('trail_abc\n  two')).toBe(true)
    expect(got).toEqual(['trail_abc\n  two'])
    expect(document.body.childNodes.length).toBe(n)
  })

  it('tries the old way when the clipboard refuses, and says no when both fail', async () => {
    clipboard(refused)
    const got = legacy(true)
    expect(await copyText('x')).toBe(true)
    expect(got).toEqual(['x'])
    legacy(false)
    expect(await copyText('x')).toBe(false)
    Reflect.deleteProperty(document, 'execCommand')
    expect(await copyText('x')).toBe(false)
  })

  it('a copy button says Copied only when the text was copied', async () => {
    clipboard(undefined)
    legacy(false)
    render(
      <>
        <CopyButton text="trail_secret" label="Copy token" />
        <Toaster />
      </>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Copy token' }))
    expect(await screen.findByText(/^Could not copy\. Select the text/)).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull()
    legacy(true)
    fireEvent.click(screen.getByRole('button', { name: 'Copy token' }))
    expect(await screen.findByRole('button', { name: 'Copied' })).toBeTruthy()
  })
})
