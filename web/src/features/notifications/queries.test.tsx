import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, timeoutManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { useNotificationList } from './queries'

// Query intervals are recorded instead of scheduled, so a test can fire the
// next poll or see that none is pending; timeouts stay real.
const intervals = new Map<number, { callback: () => void; delay: number }>()
let nextInterval = 1
timeoutManager.setTimeoutProvider({
  setTimeout: (callback, delay) => window.setTimeout(callback, delay),
  clearTimeout: (id) => window.clearTimeout(id),
  setInterval: (callback, delay) => {
    const id = nextInterval++
    intervals.set(id, { callback, delay })
    return id
  },
  clearInterval: (id) => {
    if (id !== undefined) intervals.delete(Number(id))
  },
})

function firePolls() {
  for (const { callback } of [...intervals.values()]) callback()
}

function renderList() {
  const queryClient = new QueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return renderHook(() => useNotificationList(), { wrapper })
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  intervals.clear()
})

it('keeps polling every minute while the server answers', async () => {
  let calls = 0
  server.use(
    http.get('*/api/v1/notification/get-notification-list', () => {
      calls++
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  const { result } = renderList()
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect([...intervals.values()].map((i) => i.delay)).toEqual([60_000])
  act(() => firePolls())
  await waitFor(() => expect(calls).toBe(2))
})

it('stops polling once the route answers 404 (an older server)', async () => {
  let calls = 0
  server.use(
    http.get('*/api/v1/notification/get-notification-list', () => {
      calls++
      return HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })
    }),
  )
  const { result } = renderList()
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(calls).toBe(1)
  expect(intervals.size).toBe(0)
})
