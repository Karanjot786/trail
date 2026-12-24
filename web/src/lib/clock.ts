// The server's clock. "4 min ago" is counted from it, because the times come from the server and the clock of the
// device can be wrong. Every answer carries the server's time in its Date header.
let offset = 0
/** Under this the difference is the travel time of the answer and the whole seconds of the header, not a wrong clock. */
const TOLERANCE_MS = 30_000

export function noteServerDate(header: string | undefined): void {
  const at = header ? Date.parse(header) : NaN
  if (!Number.isFinite(at)) return
  const d = at - Date.now()
  offset = Math.abs(d) < TOLERANCE_MS ? 0 : d
}
export const serverNow = (): number => Date.now() + offset
