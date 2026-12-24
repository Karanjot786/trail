// The zone reports are written in: the server's, named by `window.tz` in every stats response.
// Used for formatting only; API calls send no `tz` and the server picks its own zone.
import { reportTz, setReportTz } from '../lib/reportTz'
import { useStats } from './useStats'

export function useReportTz(): string {
  const tz = useStats().data?.window?.tz
  if (tz) setReportTz(tz)
  return tz || reportTz() // Settings and the first paint keep the last zone without a request
}
