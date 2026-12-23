// The environment the numbers are from (env= in the URL, production by default). It sits in the freshness line,
// where the page says what is counted. A share link's environment is part of the link: named, not offered.
import { ChevronDown } from 'lucide-react'
import type { Env } from '../api/types'
import { navigate, useUrlState } from '../state/useUrlState'
import { Menu, MenuLabel, MenuRadio, MenuRadioGroup } from '../ui/menu'
import { announce } from './announce'

const LABEL: Record<Env, string> = { production: 'Production', preview: 'Preview', development: 'Development', all: 'All environments' }
const HINT: Partial<Record<Env, string>> = { production: 'your own domain', preview: 'other hosts', development: 'localhost' }

export function EnvMenu() {
  const s = useUrlState()
  if (s.prefix.startsWith('/share/')) return <span>{LABEL[s.env]}</span>
  return (
    <Menu
      label="Environment"
      minWidth={230}
      trigger={
        <button type="button" className="env-btn" data-on={s.env !== 'production' || undefined}>
          {LABEL[s.env]}
          <span className="sr-only">, environment</span>
          <ChevronDown size={12} aria-hidden="true" />
        </button>
      }
    >
      <MenuLabel>Count visits from</MenuLabel>
      <MenuRadioGroup
        value={s.env}
        onValueChange={(v) => {
          navigate({ env: v as Env })
          announce(`Environment: ${LABEL[v as Env]}. Press Back to undo.`)
        }}
      >
        {(Object.keys(LABEL) as Env[]).map((e) => (
          <MenuRadio key={e} value={e} end={HINT[e]}>
            {LABEL[e]}
          </MenuRadio>
        ))}
      </MenuRadioGroup>
    </Menu>
  )
}
