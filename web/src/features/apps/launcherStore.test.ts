import { act, renderHook } from '@testing-library/react'
import type { AppDto } from '@/api/dto/apps'
import { clearLauncherOverride, resetLauncherOverrides, setLauncherOverride, useLauncherText } from './launcherStore'

afterEach(() => {
  resetLauncherOverrides()
  localStorage.clear()
})

function putStop(id: string): void {
  localStorage.setItem('econumo-app-stop:a1', JSON.stringify({
    id, approval: 'X', origin: 'https://app.test', permissions: ['notifications'], granted: ['notifications'], offline: true, allowed: true, revoked: false,
  }))
  // another tab's write reaches this one as a storage event
  window.dispatchEvent(new StorageEvent('storage', { key: 'econumo-app-stop:a1', storageArea: localStorage }))
}

type LauncherApp = Pick<AppDto, 'id' | 'launcherText' | 'isApproved' | 'granted' | 'notificationSettings'>

const approved: LauncherApp = {
  id: 'a1', launcherText: '2 due', isApproved: true,
  granted: ['read', 'notifications'], notificationSettings: { send: true, dot: true, status: true },
}

test('useLauncherText prefers the override, and is empty for an unapproved app', () => {
  const { result, rerender } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: approved } })
  expect(result.current).toBe('2 due')

  act(() => setLauncherOverride('a1', '5 due', null))
  expect(result.current).toBe('5 due')

  act(() => setLauncherOverride('a1', '', null))
  expect(result.current).toBe('')

  rerender({ app: { ...approved, isApproved: false } })
  expect(result.current).toBe('')

  rerender({ app: approved })
  act(() => clearLauncherOverride('a1'))
  expect(result.current).toBe('2 due')

  act(() => setLauncherOverride('a1', '7 due', null))
  act(() => resetLauncherOverrides())
  expect(result.current).toBe('2 due')
})

test('useLauncherText is empty without the notifications grant, stored text and override alike', () => {
  const ungranted: LauncherApp = { ...approved, granted: ['read'] }
  const { result, rerender } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: ungranted } })
  expect(result.current).toBe('')

  act(() => setLauncherOverride('a1', '5 due', null))
  expect(result.current).toBe('')

  rerender({ app: approved })
  expect(result.current).toBe('5 due')
})

test('useLauncherText is empty with Status text off, and the kept override shows again when it returns', () => {
  const quiet: LauncherApp = { ...approved, notificationSettings: { send: true, dot: true, status: false } }
  const { result, rerender } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: quiet } })
  expect(result.current).toBe('')

  act(() => setLauncherOverride('a1', '5 due', null))
  expect(result.current).toBe('')

  rerender({ app: approved })
  expect(result.current).toBe('5 due')

  act(() => clearLauncherOverride('a1'))
  expect(result.current).toBe('2 due')
})

test('useLauncherText reads a list an earlier build wrote: no grant field shows nothing, no settings field shows the text', () => {
  const { id, launcherText, isApproved } = approved
  const noFields = { id, launcherText, isApproved } as LauncherApp
  const { result, rerender } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: noFields } })
  expect(result.current).toBe('')

  rerender({ app: { ...noFields, granted: ['notifications'] } as LauncherApp })
  expect(result.current).toBe('2 due')
})

test('an override from a frame pinned to an older stop id is not shown', () => {
  putStop('s1')
  const { result } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: approved } })
  act(() => setLauncherOverride('a1', '5 due', 's1'))
  expect(result.current).toBe('5 due')
  act(() => putStop('s2'))
  expect(result.current).toBe('2 due')
  act(() => setLauncherOverride('a1', '6 due', 's1'))
  expect(result.current).toBe('2 due')
  act(() => setLauncherOverride('a1', '7 due', 's2'))
  expect(result.current).toBe('7 due')
})

test('a store-off override (no stop id) stays until it is cleared', () => {
  const { result } = renderHook(({ app }) => useLauncherText(app), { initialProps: { app: approved } })
  act(() => setLauncherOverride('a1', '5 due', null))
  act(() => putStop('s3'))
  expect(result.current).toBe('5 due')
  act(() => clearLauncherOverride('a1'))
  expect(result.current).toBe('2 due')
})
