// The zone the reports are written in, as the last stats response named it. The server decides it, so days are
// counted in it, not in the browser's zone.
let tz = 'UTC'
export const reportTz = (): string => tz
export function setReportTz(next: string): void {
  tz = next
}
