import { renderHook } from '@testing-library/react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { resetStrayWindowScroll, useWindowScrollGuard } from './useWindowScrollGuard'

const LAYOUT = 800

let vv: EventTarget & { height: number; offsetTop: number }
let scrollTo: ReturnType<typeof vi.fn>

function setScroll(y: number): void {
  Object.defineProperty(window, 'scrollY', { configurable: true, value: y })
}

beforeEach(() => {
  vv = Object.assign(new EventTarget(), { height: LAYOUT, offsetTop: 0 })
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: LAYOUT })
  Object.defineProperty(document.documentElement, 'clientHeight', { configurable: true, value: LAYOUT })
  setScroll(0)
  scrollTo = vi.fn(() => setScroll(0))
  window.scrollTo = scrollTo as unknown as typeof window.scrollTo
})

afterEach(() => {
  vi.useRealTimers()
})

test('a window left scrolled with no keyboard up goes back to the top', () => {
  setScroll(396)
  resetStrayWindowScroll()
  expect(scrollTo).toHaveBeenCalledWith(0, 0)
})

test('a visual viewport left panned with no keyboard up goes back to the top', () => {
  vv.offsetTop = 396
  resetStrayWindowScroll()
  expect(scrollTo).toHaveBeenCalledWith(0, 0)
})

test('the pan is kept while a keyboard is up', () => {
  vv.height = 416
  vv.offsetTop = 396
  setScroll(396)
  resetStrayWindowScroll()
  expect(scrollTo).not.toHaveBeenCalled()
})

test('nothing is scrolled when the window is already at the top', () => {
  resetStrayWindowScroll()
  expect(scrollTo).not.toHaveBeenCalled()
})

test('a route change resets a stray scroll, also once the keyboard has settled', () => {
  vi.useFakeTimers()
  const { rerender } = renderHook(({ path }) => useWindowScrollGuard(path), { initialProps: { path: '/app/x' } })
  vv.height = 416
  setScroll(396)
  rerender({ path: '/' })
  expect(scrollTo).not.toHaveBeenCalled()
  vv.height = LAYOUT
  vi.advanceTimersByTime(300)
  expect(scrollTo).toHaveBeenCalledWith(0, 0)
})

test('the keyboard closing resets a stray scroll', () => {
  renderHook(() => useWindowScrollGuard('/'))
  setScroll(396)
  vv.dispatchEvent(new Event('resize'))
  expect(scrollTo).toHaveBeenCalledWith(0, 0)
})
