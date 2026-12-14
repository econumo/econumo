import { act, renderHook } from '@testing-library/react'
import { clearLauncherOverride, resetLauncherOverrides, setLauncherOverride, useLauncherText } from './launcherStore'

afterEach(() => resetLauncherOverrides())

test('useLauncherText prefers the override, and is empty for an unapproved app', () => {
  const approved = { id: 'a1', launcherText: '2 due', isApproved: true }
  const { result, rerender } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: approved } })
  expect(result.current).toBe('2 due')

  act(() => setLauncherOverride('a1', '5 due'))
  expect(result.current).toBe('5 due')

  act(() => setLauncherOverride('a1', ''))
  expect(result.current).toBe('')

  rerender({ app: { ...approved, isApproved: false } })
  expect(result.current).toBe('')

  rerender({ app: approved })
  act(() => clearLauncherOverride('a1'))
  expect(result.current).toBe('2 due')

  act(() => setLauncherOverride('a1', '7 due'))
  act(() => resetLauncherOverrides())
  expect(result.current).toBe('2 due')
})
