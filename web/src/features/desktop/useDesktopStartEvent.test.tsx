import type { ReactNode } from 'react'
import { renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { setToken } from '@/lib/storage'
import { useDesktopStartEvent } from './useDesktopStartEvent'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const SHELL = (channel: string) => `Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (${channel})`

function start(user: unknown = { id: 'u1', options: [] }) {
  const client = new QueryClient()
  if (user) {
    client.setQueryData(queryKeys.user, user)
  }
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return renderHook(() => useDesktopStartEvent(), { wrapper })
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  vi.mocked(trackEvent).mockClear()
  setToken('tok')
})

afterEach(() => {
  vi.restoreAllMocks()
})

it('reports a Cloud start in the desktop window once per install, with the channel', () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL('msstore'))
  start().unmount()
  start().unmount()
  expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.DESKTOP_CLOUD, { channel: 'msstore' }]])
})

it('waits for the signed-in user', () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL('direct'))
  start(null)
  expect(trackEvent).not.toHaveBeenCalled()
})

it('reports a local start once and never a Cloud one', () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL('mas'))
  window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_CHANNEL: 'mas' }
  start().unmount()
  start().unmount()
  expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.DESKTOP_LOCAL]])
})

it('reports nothing in a browser', () => {
  start()
  expect(trackEvent).not.toHaveBeenCalled()
})
