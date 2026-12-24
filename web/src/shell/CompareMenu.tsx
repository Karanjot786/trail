// CompareMenu (plan F1-5): Previous period, Custom period…, No comparison. The basis text comes from the server window.
import { useRef, useState, type FormEvent } from 'react'
import { ChevronDown, GitCompareArrows } from 'lucide-react'
import { Popover as PP } from 'radix-ui'
import type { CmpKey } from '../api/types'
import { dayIndex } from '../lib/journey'
import { navigate, useUrlState } from '../state/useUrlState'
import { Menu, MenuLabel, MenuRadio, MenuRadioGroup, MenuSeparator } from '../ui/menu'
import { todayIso } from '../lib/format'
import { useLayer } from '../ui/layers'
import { Button } from '../ui/button'
import { rangeDays } from './router'
import { useReportTz } from './useReportTz'
import { useShownWindow } from './useShownWindow'

export function CompareMenu() {
  const s = useUrlState()
  const { window: w, daily } = useShownWindow()
  const [custom, setCustom] = useState(false)
  // The custom form opens only once the menu has closed: opening it from the item's onSelect lets the menu's
  // focus return and the popover's focus move fight each other, which locked the page.
  const wantCustom = useRef(false)
  const afterMenu = (e: Event) => {
    if (!wantCustom.current) return
    wantCustom.current = false
    e.preventDefault()
    setStart(s.cmp.startsWith('c:') ? s.cmp.slice(2) : '') // from the URL each time, not once at mount
    setCustom(true)
  }
  // The menu item that opened the form is gone, so the focus goes to the button of the menu.
  const buttonRef = useRef<HTMLButtonElement>(null)
  const toButton = (e: Event) => {
    e.preventDefault()
    buttonRef.current?.focus()
  }
  useLayer(custom, () => setCustom(false))
  const basis = w?.basis?.text ? w.basis : undefined
  const mode = s.cmp === 'none' ? 'none' : s.cmp.startsWith('c:') ? 'custom' : 'prev'
  const label = mode === 'none' ? 'Compare' : basis ? (basis.none ? 'No earlier data' : `vs ${basis.short.replace(/^vs /, '')}`) : 'vs previous period'
  // The server's window knows its zone and the first day of the data. The end is inclusive.
  const current = !!w && (daily || w.key === s.range)
  const days = current ? dayIndex(w.to, w.tz) - dayIndex(w.from, w.tz) + 1 : rangeDays(s.range)
  // The latest start whose comparison ends by today: the server cannot use a later one.
  const tz = useReportTz()
  const latest = new Date(Date.parse(`${todayIso(tz)}T12:00:00Z`) - (days - 1) * 86_400_000).toISOString().slice(0, 10)
  // Everything the site has, up to now: no other period of that length exists, so no date can be picked.
  const whole = current && w.clamped && w.elapsed
  const [start, setStart] = useState('')

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!start) return
    setCustom(false)
    navigate({ cmp: `c:${start}` as CmpKey })
  }

  const button = (
    <button ref={buttonRef} type="button" className="btn cmp-btn" aria-pressed={mode !== 'none'} title={basis && mode !== 'none' ? basis.text : undefined}>
      <GitCompareArrows size={14} aria-hidden="true" />
      {/* The name starts with the visible label; on phones the label is hidden and lbl-phone names the button. */}
      <span className="lbl-hide">{label}</span>
      <span className="sr-only lbl-phone">Compare</span>
      <span className="sr-only">{mode === 'none' ? ' with: off' : `, compare with${basis ? `: ${basis.text}` : ''}`}</span>
      <ChevronDown size={14} aria-hidden="true" />
    </button>
  )
  if (s.prefix.startsWith('/share/'))
    return (
      <span className="btn cmp-btn" data-static="" role="group" aria-label={mode === 'none' ? 'Compare with: off' : `Compare with: ${basis ? basis.text : 'previous period'}`} title={basis && mode !== 'none' ? basis.text : undefined}>
        <GitCompareArrows size={14} aria-hidden="true" />
        <span className="lbl-hide" aria-hidden="true">{label}</span>
      </span>
    )
  return (
    <PP.Root open={custom} onOpenChange={setCustom}>
      <PP.Anchor asChild>
        <span style={{ display: 'inline-flex' }}>
          <Menu trigger={button} label="Compare with" align="end" minWidth={300} onCloseAutoFocus={afterMenu}>
            <MenuLabel>Compare with</MenuLabel>
            <MenuRadioGroup value={mode} onValueChange={(v) => (v === 'custom' ? undefined : navigate({ cmp: v as CmpKey }))}>
              <MenuRadio value="prev" end={mode === 'prev' && basis && !basis.none ? basis.dates : undefined}>
                Previous period
              </MenuRadio>
              <MenuRadio value="custom" end={mode === 'custom' && basis ? basis.dates : undefined} disabled={whole} onSelect={() => (wantCustom.current = true)}>
                Custom period…
              </MenuRadio>
              <MenuRadio value="none">No comparison</MenuRadio>
            </MenuRadioGroup>
            <MenuSeparator />
            <MenuLabel>
              {whole
                ? 'This range holds all the data of the site, so there is no earlier period to compare it with.'
                : 'One day is always compared with the day before; today with the same hours of yesterday.'}
            </MenuLabel>
          </Menu>
        </span>
      </PP.Anchor>
      <PP.Portal>
        <PP.Content className="pop" role="dialog" aria-label="Custom comparison period" align="end" sideOffset={6} collisionPadding={8} onCloseAutoFocus={toButton}>
          <form className="pop-form" onSubmit={submit}>
            <label>
              Compare with the {days} {days === 1 ? 'day' : 'days'} starting
              <input className="input" type="date" required max={latest} value={start} onChange={(e) => setStart(e.target.value)} />
            </label>
            <Button type="submit" size="sm">
              Compare
            </Button>
          </form>
        </PP.Content>
      </PP.Portal>
    </PP.Root>
  )
}
