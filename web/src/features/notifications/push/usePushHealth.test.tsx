import { renderHook, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { usePushHealth } from './usePushHealth'
import { repairPush } from './operations'
import { writePushState } from './store'

vi.mock('./operations', () => ({ repairPush: vi.fn(async () => {}) }))
vi.mock('./support', () => ({ pushSupport: () => 'supported' }))
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
}

beforeEach(() => {
  localStorage.clear()
  vi.mocked(repairPush).mockClear()
  onlineManager.setOnline(true)
  setToken('tok', 'u1')
})

it('asks for nothing without push state', () => {
  renderHook(() => usePushHealth(), { wrapper })
  expect(repairPush).not.toHaveBeenCalled()
})

it('repairs a remembered device once per start and again on coming online, without an event', async () => {
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
  renderHook(() => usePushHealth(), { wrapper })
  expect(repairPush).toHaveBeenCalledTimes(1)
  expect(repairPush).toHaveBeenCalledWith({ userId: 'u1', token: 'tok' })
  act(() => onlineManager.setOnline(false))
  expect(repairPush).toHaveBeenCalledTimes(1)
  act(() => onlineManager.setOnline(true))
  expect(repairPush).toHaveBeenCalledTimes(2)
  expect(trackEvent).not.toHaveBeenCalled()
  expect(METRICS.NOTIFICATION_CHANNEL_CONNECT).toBeDefined()
})
