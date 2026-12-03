import { act, render, screen } from '@testing-library/react'
import { useFitLevel } from './useFitLevel'

// content width per level: what the table needs at exact, whole and compact amounts
let needs = [500, 400, 300]
let width = 1000

function Probe({ floor = 0, contentKey = 'k' }: { floor?: number; contentKey?: string }) {
  const [level, ref] = useFitLevel(3, floor, contentKey)
  return (
    <div
      ref={(el) => {
        if (el) {
          Object.defineProperty(el, 'clientWidth', { configurable: true, get: () => width })
          Object.defineProperty(el, 'scrollWidth', { configurable: true, get: () => Math.max(width, needs[Number(el.dataset.level)]) })
        }
        ref(el)
      }}
      data-level={level}
    >
      level {level}
    </div>
  )
}

beforeEach(() => {
  needs = [500, 400, 300]
  width = 1000
})

it('keeps the exact amounts while they fit', () => {
  render(<Probe />)
  expect(screen.getByText('level 0')).toBeInTheDocument()
})

it('steps down until the content fits, and no further', () => {
  width = 450
  render(<Probe />)
  expect(screen.getByText('level 1')).toBeInTheDocument()
})

it('stops at the last level even when it still overflows', () => {
  width = 100
  render(<Probe />)
  expect(screen.getByText('level 2')).toBeInTheDocument()
})

it('starts from the floor', () => {
  render(<Probe floor={1} />)
  expect(screen.getByText('level 1')).toBeInTheDocument()
})

it('new content starts a new pass from the floor', () => {
  width = 450
  const { rerender } = render(<Probe contentKey="a" />)
  expect(screen.getByText('level 1')).toBeInTheDocument()
  needs = [420, 400, 300]
  width = 430
  act(() => rerender(<Probe contentKey="b" />))
  expect(screen.getByText('level 0')).toBeInTheDocument()
})

it('a width change as small as a scrollbar keeps the level; a real widening starts over', () => {
  const callbacks: ResizeObserverCallback[] = []
  const Original = globalThis.ResizeObserver
  globalThis.ResizeObserver = class {
    constructor(cb: ResizeObserverCallback) {
      callbacks.push(cb)
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
  try {
    width = 450
    render(<Probe />)
    expect(screen.getByText('level 1')).toBeInTheDocument()
    const resize = () => act(() => callbacks.forEach((cb) => cb([], {} as ResizeObserver)))
    width = 465
    resize()
    expect(screen.getByText('level 1')).toBeInTheDocument()
    width = 600
    resize()
    expect(screen.getByText('level 0')).toBeInTheDocument()
  } finally {
    globalThis.ResizeObserver = Original
  }
})
