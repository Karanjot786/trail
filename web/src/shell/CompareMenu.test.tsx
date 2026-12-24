import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'

vi.mock('../api/client', async (orig) => {
  const real = await orig<typeof import('../api/client')>()
  const { apiMock } = await import('./testkit')
  return { ...real, api: apiMock() }
})

import { CompareMenu } from './CompareMenu'
import { dayIso } from '../lib/format'
import { startRouter } from './router'
import { invalidate } from '../api/useQuery'

const flush = () => act(() => new Promise((r) => setTimeout(r, 20)))

beforeEach(() => invalidate())
afterEach(cleanup)

// The server cannot use a later start: the comparison would end after today (#271).
it('a custom comparison cannot start so late that it ends after today', async () => {
  history.replaceState(null, '', '/?site=demo&range=7d')
  startRouter()
  render(<CompareMenu />)
  await flush()
  const btn = screen.getByRole('button', { name: /compare/i })
  btn.focus()
  fireEvent.keyDown(btn, { key: 'Enter' })
  await flush()
  fireEvent.click(await screen.findByRole('menuitemradio', { name: /Custom period/ }))
  await flush()
  const dlg = await screen.findByRole('dialog', { name: 'Custom comparison period' })
  const tz = 'Asia/Kolkata'
  expect(dlg.querySelector<HTMLInputElement>('input[type=date]')!.max).toBe(dayIso(Date.now() - 6 * 86_400_000, tz))
})
