import type { ReactNode } from 'react'
import { renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { appLockAttemptsKey, appLockConfigKey } from '@/features/appLock/keys'
import { writeConfig } from '@/features/appLock/config'
import { useLockStore } from '@/features/appLock/lockStore'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { useRemovePassword } from './queries'

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop' }
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
  useLockStore.setState({ locked: false, obscured: false })
})

afterEach(() => {
  window.econumoConfig = {}
  useLockStore.setState({ locked: false, obscured: false })
})

it("clears the lock of the user who removed the password, not of the profile switched to meanwhile", async () => {
  signIn('u1')
  writeConfig(testConfig({ userId: 'u1' }))
  writeConfig(testConfig({ userId: 'u2' }))
  const u2Attempts = JSON.stringify({ failedAttempts: 3, lockedUntil: null })
  localStorage.setItem(appLockAttemptsKey('u2'), u2Attempts)
  server.use(
    http.post('*/api/v1/desktop/remove-password', () => {
      signIn('u2')
      useLockStore.setState({ locked: true })
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )

  const { result } = renderHook(() => useRemovePassword(), { wrapper })
  const outcome = await result.current.mutateAsync('secret-123')

  expect(outcome).toEqual({ lockCleared: true })
  expect(localStorage.getItem(appLockConfigKey('u1'))).toBeNull()
  expect(localStorage.getItem(appLockConfigKey('u2'))).not.toBeNull()
  expect(localStorage.getItem(appLockAttemptsKey('u2'))).toBe(u2Attempts)
  expect(useLockStore.getState().locked).toBe(true)
})

it('unlocks when the same profile is still signed in', async () => {
  signIn('u1')
  writeConfig(testConfig({ userId: 'u1' }))
  useLockStore.setState({ locked: true })
  server.use(http.post('*/api/v1/desktop/remove-password', () => HttpResponse.json({ success: true, message: '', data: {} })))

  const { result } = renderHook(() => useRemovePassword(), { wrapper })
  expect(await result.current.mutateAsync('secret-123')).toEqual({ lockCleared: true })
  expect(localStorage.getItem(appLockConfigKey('u1'))).toBeNull()
  expect(useLockStore.getState().locked).toBe(false)
})

it('reports no lock cleared when the user had none, even if the profile switched to has one', async () => {
  signIn('u1')
  writeConfig(testConfig({ userId: 'u2' }))
  server.use(
    http.post('*/api/v1/desktop/remove-password', () => {
      signIn('u2')
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )

  const { result } = renderHook(() => useRemovePassword(), { wrapper })
  expect(await result.current.mutateAsync('secret-123')).toEqual({ lockCleared: false })
  expect(localStorage.getItem(appLockConfigKey('u2'))).not.toBeNull()
})
