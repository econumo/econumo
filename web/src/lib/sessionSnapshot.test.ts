import { act, renderHook } from '@testing-library/react'
import { setToken } from '@/lib/storage'
import { useSessionChangedSinceMount, useSessionSnapshot } from './sessionSnapshot'

function storageEvent(key: string | null, storageArea: Storage = localStorage): void {
  window.dispatchEvent(new StorageEvent('storage', { key, storageArea }))
}

beforeEach(() => localStorage.clear())

test('useSessionSnapshot follows token and sessionUserId changes from another tab', () => {
  setToken('t1', 'u1')
  const { result } = renderHook(() => useSessionSnapshot())
  expect(result.current).toEqual({ token: 't1', userId: 'u1' })
  const first = result.current

  localStorage.setItem('token', 't2')
  act(() => storageEvent('token'))
  expect(result.current).toEqual({ token: 't2', userId: 'u1' })

  localStorage.setItem('sessionUserId', 'u2')
  act(() => storageEvent('sessionUserId'))
  expect(result.current).toEqual({ token: 't2', userId: 'u2' })

  localStorage.clear()
  act(() => storageEvent(null))
  expect(result.current).toEqual({ token: null, userId: null })
  expect(first).toEqual({ token: 't1', userId: 'u1' })
})

test('the snapshot keeps its identity while nothing changed', () => {
  setToken('t1', 'u1')
  const { result, rerender } = renderHook(() => useSessionSnapshot())
  const first = result.current
  act(() => storageEvent('other'))
  rerender()
  expect(result.current).toBe(first)
})

test('useSessionChangedSinceMount turns on for another session and stays on', () => {
  setToken('t1', 'u1')
  const { result } = renderHook(() => useSessionChangedSinceMount())
  expect(result.current).toBe(false)
  act(() => storageEvent('other'))
  expect(result.current).toBe(false)

  localStorage.setItem('token', 't2')
  act(() => storageEvent('token'))
  expect(result.current).toBe(true)

  localStorage.setItem('token', 't1')
  act(() => storageEvent('token'))
  expect(result.current).toBe(true)
})
