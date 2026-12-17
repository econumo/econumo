import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { useRevokeConnectedApp } from './queries'

const apps = [{ id: 'a1' }]
const notices = { items: [{ id: 'n1', appId: 'a1', text: 'x', path: '', expiresAt: '' }], apps: {} }

function populated() {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  queryClient.setQueryData(['apps'], apps)
  queryClient.setQueryData(['appNotifications'], notices)
  queryClient.setQueryData(['authserver', 'connected-apps'], [{ id: 'g1' }])
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return { queryClient, wrapper }
}

beforeEach(() => {
  localStorage.clear()
  setToken('tok', 'u1')
})

test('revoking a connected app invalidates the apps list and the app notification list', async () => {
  server.use(http.post('*/api/v1/authserver/revoke-connected-app', () => HttpResponse.json({ success: true, message: '', data: { appId: 'a1', approval: 'appr-1' } })))
  const { queryClient, wrapper } = populated()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useRevokeConnectedApp(), { wrapper })
  result.current.mutate('g1')
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['authserver', 'connected-apps'] })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
})

test('a revoke answer of a previous session invalidates neither', async () => {
  let answer: () => void = () => {}
  server.use(http.post('*/api/v1/authserver/revoke-connected-app', async () => {
    await new Promise<void>((resolve) => { answer = resolve })
    return HttpResponse.json({ success: true, message: '', data: { appId: 'a1', approval: 'appr-1' } })
  }))
  const { queryClient, wrapper } = populated()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useRevokeConnectedApp(), { wrapper })
  result.current.mutate('g1')
  await waitFor(() => expect(result.current.isPending).toBe(true))
  await new Promise((r) => setTimeout(r, 20))
  setToken('another', 'u2')
  answer()
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ['apps'] })
  expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
  expect(queryClient.getQueryState(['apps'])?.isInvalidated).toBe(false)
  expect(queryClient.getQueryState(['appNotifications'])?.isInvalidated).toBe(false)
})
