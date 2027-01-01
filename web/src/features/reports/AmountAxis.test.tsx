import { render } from '@testing-library/react'
import { Bar, BarChart } from 'recharts'
import { AmountAxis } from './AmountAxis'

// jsdom has no canvas: every character is 7px wide here at the usual 12px
const WIDTH = 7
const canvas = { font: '', measureText: (text: string) => ({ width: text.length * WIDTH * (parseFloat(canvas.font) / 12) }) }
beforeAll(() => {
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext')
    .mockReturnValue(canvas as unknown as RenderingContext)
})
afterAll(() => vi.restoreAllMocks())

function axisOf(format: (value: number) => string, minWidth = 44) {
  const { container } = render(
    <BarChart width={400} height={240} margin={{ top: 0, right: 0, bottom: 0, left: 0 }} data={[{ v: 30000 }, { v: -30000 }]}>
      <AmountAxis minWidth={minWidth} format={format} />
      <Bar dataKey="v" isAnimationActive={false} />
    </BarChart>,
  )
  const labels = [...container.querySelectorAll('.recharts-yAxis-tick-labels text')]
  return {
    texts: labels.map((l) => l.textContent),
    // a label ends here and its text runs to the left: this is the room it has
    room: Math.max(...labels.map((l) => Number(l.getAttribute('x')))),
  }
}

it('keeps the minimum width while every label fits it', () => {
  expect(axisOf((v) => `${v / 1000}K`).room).toBe(44 - 8)
  expect(axisOf((v) => `${v / 1000}K`, 41).room).toBe(41 - 8)
})

it('grows to the widest label, a negative one included', () => {
  const { texts, room } = axisOf((v) => (v ? `${v / 1000}\u00a0тыс.` : '0'))
  expect(texts).toContain('-30\u00a0тыс.')
  expect(room).toBeGreaterThanOrEqual('-30 тыс.'.length * WIDTH)
})

it('makes room for labels that a larger browser font widens', () => {
  const format = (v: number) => (v ? `${v / 1000}\u00a0тыс.` : '0')
  document.documentElement.style.fontSize = '20px'
  try {
    expect(axisOf(format).room).toBeGreaterThanOrEqual('-30 тыс.'.length * WIDTH * (20 / 16))
  } finally {
    document.documentElement.style.fontSize = ''
  }
})
