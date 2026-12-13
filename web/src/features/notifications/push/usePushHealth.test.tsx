import { renderHook, act, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { trackEvent } from '@/lib/metrics'
import { usePushHealth } from './usePushHealth'
import { resetPushChannelForTests, usePushChannel } from './usePushChannel'
import { readPushState, writePushState } from './store'

vi.mock('./support', () => ({ pushSupport: () => 'supported', workerSupportsPush: async () => true, upcomingWorker: async () => null, isBrave: async () => false }))
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
}

let reads = 0

function define(target: object, name: string, value: unknown) {
  Object.defineProperty(target, name, { value, configurable: true, writable: true })
}

beforeEach(() => {
  localStorage.clear()
  resetPushChannelForTests()
  reads = 0
  vi.mocked(trackEvent).mockClear()
  onlineManager.setOnline(true)
  setToken('tok', 'u1')
  define(navigator, 'locks', { request: (_name: string, fn: () => Promise<unknown>) => fn() })
  define(navigator, 'serviceWorker', { getRegistration: async () => undefined })
  server.use(http.get('*/api/v1/notification/get-settings', () => {
    reads++
    return HttpResponse.json({ success: true, message: '', data: { range: { from: 9, to: 22 }, lowBalance: { enabled: true }, channels: [{ provider: 'webpush', kind: 'device', available: true, publicKey: 'K', devices: [] }] } })
  }))
})

afterEach(() => {
  delete (navigator as unknown as Record<string, unknown>).locks
  delete (navigator as unknown as Record<string, unknown>).serviceWorker
})

it('asks for nothing without push state', async () => {
  renderHook(() => usePushHealth(), { wrapper })
  await new Promise((r) => setTimeout(r, 30))
  expect(reads).toBe(0)
})

it('really repairs a remembered device, refreshes the shared channel, and fires no event', async () => {
  writePushState('u1', { remembered: { deviceId: 'gone', endpointHash: 'h' } })
  const { result } = renderHook(() => { usePushHealth(); return usePushChannel() }, { wrapper })
  // the repair's own read and the channel's mount read, then the refresh after the repair
  await waitFor(() => expect(readPushState('u1').remembered).toBeUndefined())
  await waitFor(() => expect(reads).toBeGreaterThanOrEqual(3))
  expect(result.current.held?.channel?.publicKey).toBe('K')
  expect(trackEvent).not.toHaveBeenCalled()
})

it('repairs once per start and again on coming online', async () => {
  writePushState('u1', { remembered: { deviceId: 'gone', endpointHash: 'h' } })
  renderHook(() => usePushHealth(), { wrapper })
  await waitFor(() => expect(readPushState('u1').remembered).toBeUndefined())
  const before = reads
  writePushState('u1', { remembered: { deviceId: 'gone2', endpointHash: 'h' } })
  act(() => onlineManager.setOnline(false))
  act(() => onlineManager.setOnline(true))
  await waitFor(() => expect(reads).toBeGreaterThan(before))
  await waitFor(() => expect(readPushState('u1').remembered).toBeUndefined())
})
