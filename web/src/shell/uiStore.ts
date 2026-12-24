// Shell overlay state: which shell overlay is open, and whether it was opened from the keyboard
// (keyboard-opened ⌘K and ? render with no animation).
import { useSyncExternalStore } from 'react'

export interface ShellUi {
  palette: null | { scope: '' | 'filter'; instant: boolean }
  shortcuts: null | { instant: boolean }
  saveView: boolean
  share: boolean
  addSite: boolean
  drawer: boolean
  collapsed: boolean
  /** Single-key shortcuts (WCAG 2.1.4: they can be turned off). ⌘K works either way. */
  keys: boolean
}

const STORED = { collapsed: 'trail.rail', keys: 'trail.keys' } as const
function read(k: keyof typeof STORED, fallback: boolean): boolean {
  try {
    const v = localStorage.getItem(STORED[k])
    return v == null ? fallback : v === '1'
  } catch {
    return fallback
  }
}
const initial = (): ShellUi => ({ palette: null, shortcuts: null, saveView: false, share: false, addSite: false, drawer: false, collapsed: read('collapsed', false), keys: read('keys', true) })

let ui: ShellUi = initial()
const listeners = new Set<() => void>()

export function setUi(patch: Partial<ShellUi>): void {
  ui = { ...ui, ...patch }
  for (const k of ['collapsed', 'keys'] as const) {
    if (!(k in patch)) continue
    try {
      localStorage.setItem(STORED[k], patch[k] ? '1' : '0')
    } catch {
      /* storage blocked: lasts for this page only */
    }
  }
  listeners.forEach((f) => f())
}
export function getUi(): ShellUi {
  return ui
}
export function useUi(): ShellUi {
  return useSyncExternalStore(
    (f) => (listeners.add(f), () => void listeners.delete(f)),
    () => ui,
    () => ui,
  )
}
export function resetUi(): void {
  ui = initial()
  listeners.forEach((f) => f())
}
