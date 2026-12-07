import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { analyticsUserId } from '@/lib/analyticsId'
import { analyticsAllowed, rememberAnalyticsPreference } from '@/lib/analyticsPreference'
import { analyticsEventName, METRICS } from '@/lib/metrics'
import { useCreateProfile, useOpenProfile } from './queries'

const SDK_URL = 'https://t.econumo.com/js/twillingate.js'

// The real analytics wrapper runs; only the collector's script is faked. The
// wrapper keeps module state, so the SDK is loaded once for the file and each
// test starts from a profile switch's reset.
const log: Array<[string, ...unknown[]]> = []
const instance = {
  init: () => {},
  identify: (user: string) => log.push(['identify', user]),
  group: () => {},
  track: (name: string) => log.push(['track', name]),
  page: () => {},
  flush: () => log.push(['flush']),
  reset: () => log.push(['reset']),
}

function loadSdkOnce(): void {
  if (window.twillingate) {
    return
  }
  const script = document.head.querySelector<HTMLScriptElement>(`script[src="${SDK_URL}"]`)
  if (!script) {
    return
  }
  window.twillingate = { get: () => undefined, create: () => instance }
  script.dispatchEvent(new Event('load'))
}

// The identity the SDK held when it was handed the event; undefined when the
// event never reached it.
function identityAt(event: string): string | null | undefined {
  let current: string | null = null
  for (const [call, arg] of log) {
    if (call === 'identify') {
      current = arg as string
    } else if (call === 'reset') {
      current = null
    } else if (call === 'track' && arg === event) {
      return current
    }
  }
  return undefined
}

function session(id: string, options: { name: string; value: string }[] = []) {
  return { token: `tok-${id}`, user: { id, name: 'N', email: 'e@x.test', avatar: '', options, currency: 'USD', reportPeriod: 'month', hasPassword: false } }
}

const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}>{children}</QueryClientProvider>
)

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop', PRODUCT_ANALYTICS: true }
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
  server.use(http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  resetAnalyticsIdentity()
  log.length = 0
})

afterEach(() => {
  window.econumoConfig = {}
})

it('opening a profile reports the open under the opened user', async () => {
  server.use(http.post('*/api/v1/desktop/open-profile', () => HttpResponse.json(session('u-anna'))))
  const { result } = renderHook(() => useOpenProfile(), { wrapper })
  result.current.mutate({ id: 'u-anna' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  loadSdkOnce()
  expect(identityAt(analyticsEventName(METRICS.PROFILE_OPEN))).toBe(analyticsUserId('u-anna'))
})

it("the previous user's opt-out does not silence a new profile that has analytics on", async () => {
  rememberAnalyticsPreference(false)
  server.use(http.post('*/api/v1/desktop/create-profile', () => HttpResponse.json(session('u-new', [{ name: 'analytics', value: '1' }]))))
  const { result } = renderHook(() => useCreateProfile(), { wrapper })
  result.current.mutate({ name: 'New', email: 'new@x.test' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  loadSdkOnce()
  expect(identityAt(analyticsEventName(METRICS.PROFILE_CREATE))).toBe(analyticsUserId('u-new'))
})

it('a profile that opted out sends nothing, whatever the previous user chose', async () => {
  rememberAnalyticsPreference(true)
  server.use(http.post('*/api/v1/desktop/open-profile', () => HttpResponse.json(session('u-quiet', [{ name: 'analytics', value: '0' }]))))
  const { result } = renderHook(() => useOpenProfile(), { wrapper })
  result.current.mutate({ id: 'u-quiet' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  loadSdkOnce()
  expect(log.some(([call]) => call === 'track')).toBe(false)
  expect(analyticsAllowed()).toBe(false)
})
