import { YAxis, useYAxisTicks } from 'recharts'
import { AXIS_TICK } from './chartTheme'

// what recharts puts between a label and the plot (tickSize + tickMargin), and a pixel for rounding
const TICK_GAP = 8 + 1

let canvas: CanvasRenderingContext2D | null | undefined

function labelWidth(text: string): number {
  if (canvas === undefined) canvas = document.createElement('canvas').getContext('2d')
  if (!canvas) return 0
  // the chart container's text-xs (0.75rem) in the app's font: it grows with the browser's font size
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
  canvas.font = `${0.75 * rem}px ${getComputedStyle(document.body).fontFamily}`
  return canvas.measureText(text).width
}

/**
 * A chart's axis of amounts: as wide as its widest label, and never narrower than
 * `minWidth`, so short labels do not move the plot. A fixed width cuts the first
 * digit of a longer label ("21 тыс." reads "1 тыс."), which is another number.
 */
export function AmountAxis({ minWidth, format, tickCount }: { minWidth: number; format: (value: number) => string; tickCount?: number }) {
  const ticks = useYAxisTicks() ?? []
  const width = Math.max(minWidth, ...ticks.map((tick) => Math.ceil(labelWidth(format(Number(tick.value)))) + TICK_GAP))
  return <YAxis width={width} tick={AXIS_TICK} tickLine={false} axisLine={false} tickCount={tickCount} tickFormatter={format} />
}
