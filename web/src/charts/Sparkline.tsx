// A sparkline: one thin line (optionally a soft area) with no axes, breaking at null buckets.
// Decorative: the number beside it carries the meaning, so it is hidden from screen readers.
import { areaFor, lonePoints, pathFor } from './geometry'

export interface SparklineProps {
  values: (number | null)[]
  width?: number
  height?: number
  color?: string
  area?: boolean
  className?: string
}

export function Sparkline({ values, width = 64, height = 22, color = 'var(--chart-1)', area = false, className }: SparklineProps) {
  const pad = 2
  const nums = values.filter((v): v is number => v != null && Number.isFinite(v))
  const max = Math.max(1, ...nums)
  const min = Math.min(0, ...nums) // more refunds than sales is below zero
  const n = values.length
  const x = (i: number) => (n <= 1 ? width / 2 : (i / (n - 1)) * width)
  const y = (v: number) => height - pad - ((v - min) / (max - min)) * (height - pad * 2)
  // A value without neighbours is a zero-length line, which the round cap draws as a dot.
  const d = pathFor(values, x, y) + lonePoints(values).map((i) => ` M${x(i).toFixed(1)} ${y(values[i]!).toFixed(1)} h0`).join('')
  const fill = area ? areaFor(values, x, y, height) : ''
  return (
    <svg className={className ?? 'spark'} viewBox={`0 0 ${width} ${height}`} width={width} height={height} preserveAspectRatio="none" aria-hidden="true" focusable="false">
      {fill && <path d={fill} fill="var(--accent-soft)" stroke="none" />}
      <path className="spark-line" d={d} fill="none" stroke={color} strokeWidth={1.5} vectorEffect="non-scaling-stroke" strokeLinejoin="round" strokeLinecap="round" />
    </svg>
  )
}
