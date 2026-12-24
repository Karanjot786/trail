// Small helpers shared by the AI visibility tabs.

export { rel as ago } from '../../lib/journey'

/** "37 answer fetches per visit": a ratio between two steps of different units, never a percentage. */
export function perVisit(fetched: number | null, visited: number | null): string {
  if (fetched == null) return 'answer fetches per visit: not set up'
  if (!visited) return 'no visits yet'
  const r = fetched / visited
  const n = r >= 10 ? Math.round(r) : Math.round(r * 10) / 10
  return `${n.toLocaleString('en-US')} answer ${n === 1 ? 'fetch' : 'fetches'} per visit`
}

/** Two-letter monogram of a provider name. */
export const monogram = (s: string) =>
  s
    .split(/\s+/)
    .map((x) => x[0] ?? '')
    .join('')
    .slice(0, 2)
