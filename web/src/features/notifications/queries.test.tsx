import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, timeoutManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { useNotificationList, useUpdateNotificationSettings } from './queries'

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

describe('the Inbox switch and the app notification list', () => {
  const settings = {
    range: { from: 9, to: 22 },
    lowBalance: { enabled: true },
    channels: [{ provider: 'inbox', enabled: false }],
  }
  const body = { from: 9, to: 22, lowBalance: true, inbox: false }
  const apps = [{ id: 'a1' }]
  const notices = { items: [{ id: 'n1', appId: 'a1', text: 'x', path: '', expiresAt: '' }], apps: {} }

  function populated() {
    const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
    queryClient.setQueryData(['apps'], apps)
    queryClient.setQueryData(['appNotifications'], notices)
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    return { queryClient, wrapper }
  }

  beforeEach(() => {
    setToken('tok', 'u1')
  })

  it('saving the Inbox switch invalidates the app notification list', async () => {
    server.use(http.post('*/api/v1/notification/update-settings', () => HttpResponse.json({ success: true, message: '', data: settings })))
    const { queryClient, wrapper } = populated()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useUpdateNotificationSettings(), { wrapper })
    result.current.mutate(body)
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['notifications'] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
  })

  it('a settings answer of a previous session does not invalidate the new session\'s app notification list', async () => {
    let answer: () => void = () => {}
    server.use(http.post('*/api/v1/notification/update-settings', async () => {
      await new Promise<void>((resolve) => { answer = resolve })
      return HttpResponse.json({ success: true, message: '', data: settings })
    }))
    const { queryClient, wrapper } = populated()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useUpdateNotificationSettings(), { wrapper })
    result.current.mutate(body)
    await waitFor(() => expect(result.current.isPending).toBe(true))
    await new Promise((r) => setTimeout(r, 20))
    setToken('another', 'u2')
    answer()
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
    expect(queryClient.getQueryState(['appNotifications'])?.isInvalidated).toBe(false)
    expect(queryClient.getQueryData(['appNotifications'])).toEqual(notices)
    expect(queryClient.getQueryData(['apps'])).toEqual(apps)
  })
})
