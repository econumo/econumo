import { act, renderHook } from '@testing-library/react'
import { ARM_DELAY_MS, useInteractionArmed } from './useInteractionArmed'

function pointerMove(dx: number) {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: dx, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

function advance(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms)
  })
}

let focused: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  vi.useFakeTimers()
  focused = vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

test('arms after 500 ms visible and focused', () => {
  const { result } = renderHook(() => useInteractionArmed('a'))
  expect(result.current).toBe(false)
  advance(ARM_DELAY_MS - 1)
  expect(result.current).toBe(false)
  advance(1)
  expect(result.current).toBe(true)
})

test('arms at once on real pointer movement or a key; a motionless pointermove does not arm', () => {
  const pointer = renderHook(() => useInteractionArmed('a'))
  pointerMove(0)
  expect(pointer.result.current).toBe(false)
  pointerMove(3)
  expect(pointer.result.current).toBe(true)
  pointer.unmount()

  const key = renderHook(() => useInteractionArmed('a'))
  expect(key.result.current).toBe(false)
  act(() => {
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }))
  })
  expect(key.result.current).toBe(true)
})

test('blur disarms; returning restarts the wait', () => {
  const { result } = renderHook(() => useInteractionArmed('a'))
  pointerMove(4)
  expect(result.current).toBe(true)
  focused.mockReturnValue(false)
  act(() => {
    window.dispatchEvent(new Event('blur'))
  })
  expect(result.current).toBe(false)
  focused.mockReturnValue(true)
  act(() => {
    window.dispatchEvent(new Event('focus'))
  })
  advance(ARM_DELAY_MS - 1)
  expect(result.current).toBe(false)
  advance(1)
  expect(result.current).toBe(true)
})

test('a new identity is unarmed in the same render and re-arms after 500 ms', () => {
  const renders: [string, boolean][] = []
  const { result, rerender } = renderHook(
    ({ id }: { id: string }) => {
      const armed = useInteractionArmed(id)
      renders.push([id, armed])
      return armed
    },
    { initialProps: { id: 'a' } },
  )
  pointerMove(4)
  expect(result.current).toBe(true)
  rerender({ id: 'b' })
  expect(renders.filter(([id, armed]) => id === 'b' && armed)).toEqual([])
  expect(result.current).toBe(false)
  advance(ARM_DELAY_MS - 1)
  expect(result.current).toBe(false)
  advance(1)
  expect(result.current).toBe(true)
})

test('returning to an identity shown before waits again', () => {
  const { result, rerender } = renderHook(({ id }: { id: string }) => useInteractionArmed(id), { initialProps: { id: 'a' } })
  pointerMove(4)
  expect(result.current).toBe(true)
  rerender({ id: 'b' })
  rerender({ id: 'a' })
  expect(result.current).toBe(false)
  advance(ARM_DELAY_MS)
  expect(result.current).toBe(true)
})

test('without an identity it arms like the consent page', () => {
  const { result } = renderHook(() => useInteractionArmed())
  expect(result.current).toBe(false)
  pointerMove(2)
  expect(result.current).toBe(true)
})
