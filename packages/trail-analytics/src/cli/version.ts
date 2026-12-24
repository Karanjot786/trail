declare const __TRAIL_VERSION__: string;

/** The running package version, inlined by tsup/vitest `define` at build time. */
export const VERSION: string = typeof __TRAIL_VERSION__ === 'string' ? __TRAIL_VERSION__ : '0.0.0-dev';

export const installSpec = (): string => `trail-analytics@^${VERSION}`;

/** True when there is no range, or the range starts below `version`. A range without a patch counts as the newest one; a range with a protocol or a path (workspace:, file:, github:, npm:, owner/repo) is a copy the user chose and left alone. */
export function needsInstall(range: string | undefined, version: string = VERSION): boolean {
  if (!range) return true;
  if (/[:/]/.test(range)) return false;
  const parse = (s: string) => /(\d+)\.(\d+)(?:\.(\d+))?/.exec(s)?.slice(1).map((x) => (x === undefined ? Infinity : Number(x)));
  const have = parse(range);
  const want = parse(version);
  if (!have || !want) return false;
  const i = have.findIndex((x, k) => x !== want[k]);
  return i >= 0 && have[i] < want[i];
}
