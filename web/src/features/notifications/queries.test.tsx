import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, timeoutManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { setToken } from '@/lib/storage'
import { useDismissNotification, useNotificationList, useUpdateNotificationSettings, useUpdateReminder } from './queries'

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

describe('list shape', () => {
  const item = { id: 'n1', kind: 'low_balance', accountId: 'a1', accountName: 'Cash', currencyId: 'cur-eur', paymentKind: 'transaction', paymentId: 't1', paymentDate: '2026-07-02', nameKind: 'payment', name: 'Rent', amount: '12.50', needed: '2.00' }

  it('carries the items and the list-level number format', async () => {
    server.use(http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: true, message: '', data: { items: [item], numberFormat: '{"x":1}' } })))
    const { result } = renderList()
    await waitFor(() => expect(result.current.data).toEqual({ items: [item], reminder: null, numberFormat: '{"x":1}' }))
  })

  it('reads a list stored by an earlier build (a bare array) as items with no format', () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    queryClient.setQueryData(queryKeys.notifications, [item])
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    const { result } = renderHook(() => useNotificationList(), { wrapper })
    expect(result.current.data).toEqual({ items: [item], reminder: null, numberFormat: null })
  })

  it('a dismissal drops the item from a list stored by an earlier build', async () => {
    server.use(
      http.post('*/api/v1/notification/dismiss-notification', () => HttpResponse.json({ success: true, message: '', data: {} })),
      http.get('*/api/v1/notification/get-notification-list', () => new Promise(() => {})),
    )
    const queryClient = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    queryClient.setQueryData(queryKeys.notifications, [item, { ...item, id: 'n2' }])
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    const { result } = renderHook(() => useDismissNotification(), { wrapper })
    await act(() => result.current.mutateAsync('n1'))
    expect(queryClient.getQueryData(queryKeys.notifications)).toEqual({ items: [{ ...item, id: 'n2' }], reminder: null, numberFormat: null })
  })
})

describe('the reminder', () => {
  const reminder = { id: 'r1', date: '2026-12-10', expiresAt: '2026-12-10 21:00:00' }

  it('is carried next to the items, and reads as null when the list has none', async () => {
    server.use(http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: true, message: '', data: { items: [], reminder, numberFormat: null } })))
    const { result } = renderList()
    await waitFor(() => expect(result.current.data?.reminder).toEqual(reminder))
  })

  it('reads as null from a list an older server sent', async () => {
    server.use(http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: true, message: '', data: { items: [], numberFormat: null } })))
    const { result } = renderList()
    await waitFor(() => expect(result.current.data).toEqual({ items: [], reminder: null, numberFormat: null }))
  })

  it('a dismissal clears the matching reminder and keeps another one', async () => {
    server.use(
      http.post('*/api/v1/notification/dismiss-notification', () => HttpResponse.json({ success: true, message: '', data: {} })),
      http.get('*/api/v1/notification/get-notification-list', () => new Promise(() => {})),
    )
    const queryClient = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
    queryClient.setQueryData(queryKeys.notifications, { items: [], reminder, numberFormat: null })
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    const { result } = renderHook(() => useDismissNotification(), { wrapper })
    await act(() => result.current.mutateAsync('other'))
    expect(queryClient.getQueryData<{ reminder: unknown }>(queryKeys.notifications)?.reminder).toEqual(reminder)
    await act(() => result.current.mutateAsync('r1'))
    expect(queryClient.getQueryData<{ reminder: unknown }>(queryKeys.notifications)?.reminder).toBeNull()
  })
})

describe('useUpdateReminder', () => {
  it('sends only the given field and keeps the other cached fields', async () => {
    const queryClient = new QueryClient()
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    const base = { range: { from: 9, to: 20 }, lowBalance: { enabled: true }, channels: [], reminder: { enabled: false, hour: 20, paused: '' as const } }
    queryClient.setQueryData(queryKeys.notificationSettings, base)
    const bodies: unknown[] = []
    server.use(http.post('*/api/v1/notification/update-reminder', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: { ...base, reminder: { enabled: true, hour: 19, paused: '' } } })
    }))
    const { result } = renderHook(() => useUpdateReminder(), { wrapper })
    await act(() => result.current.mutateAsync({ reminder: true, source: 'onboarding' }))
    expect(bodies).toEqual([{ reminder: true }])
    expect(queryClient.getQueryData<typeof base>(queryKeys.notificationSettings)?.reminder).toEqual({ enabled: true, hour: 19, paused: '' })
  })
})
