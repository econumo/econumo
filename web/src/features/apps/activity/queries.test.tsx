import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { ReactNode } from 'react'
import { getAppActivityList } from '@/api/apps'
import type { AppActivityListDto } from '@/api/dto/apps'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
import { SessionChangedError } from '../errors'
import { useAppActivity } from './queries'

vi.mock('@/api/apps', () => ({ getAppActivityList: vi.fn() }))

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const appId = 'e1000000-0000-0000-0000-000000000003'

const page = (nextCursor: string | null, subject = 'transaction'): AppActivityListDto => ({
  items: [{
    type: 'write', clientId: appId, appName: 'Notes', subject, verb: 'added', day: '2026-12-08',
    at: '2026-12-08 10:00:00', outcome: 'ok', count: 1, counts: null, link: null,
  }],
  apps: [{ id: appId, name: 'Notes' }],
  timezone: 'UTC',
  nextCursor,
})

function cursorRefused(): AxiosError {
  const response = {
    status: 400,
    data: { success: false, message: 'This list changed. Load it again.', code: 400, errors: {}, messageCode: 'authserver.activity_cursor_invalid' },
    statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
  } as AxiosResponse
  return new AxiosError('Request failed', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

const list = vi.mocked(getAppActivityList)

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  list.mockReset()
  vi.mocked(trackEvent).mockClear()
})

it('pages with the server cursor and stops when nextCursor is null', async () => {
  list.mockResolvedValueOnce(page('c1')).mockResolvedValueOnce(page(null, 'account'))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.hasNextPage).toBe(true)
  await act(() => result.current.fetchNextPage())
  await waitFor(() => expect(result.current.data?.pages.map((p) => p.items[0].subject)).toEqual(['transaction', 'account']))
  expect(list.mock.calls).toEqual([[{ appId, cursor: undefined }], [{ appId, cursor: 'c1' }]])
  expect(result.current.hasNextPage).toBe(false)
})

it('asks without a filter when no app is given', async () => {
  list.mockResolvedValueOnce(page(null))
  const { wrapper, queryClient } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ surface: 'settings' }), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(list.mock.calls).toEqual([[{ appId: undefined, cursor: undefined }]])
  expect(queryClient.getQueryData(['authserver', 'app-activity', null])).toBeDefined()
})

it('starts over when the cursor is refused', async () => {
  list
    .mockResolvedValueOnce(page('c1'))
    .mockRejectedValueOnce(cursorRefused())
    .mockResolvedValueOnce(page('c2', 'account'))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  await act(async () => { await result.current.fetchNextPage() })
  await waitFor(() => expect(list).toHaveBeenCalledTimes(3))
  await waitFor(() => expect(result.current.data?.pages.map((p) => p.items[0].subject)).toEqual(['account']))
  expect(list.mock.calls).toEqual([[{ appId, cursor: undefined }], [{ appId, cursor: 'c1' }], [{ appId, cursor: undefined }]])
  expect(result.current.error).toBeNull()
  await new Promise((r) => setTimeout(r, 20))
  expect(list).toHaveBeenCalledTimes(3)
  expect(trackEvent).toHaveBeenCalledTimes(1)
})

it('treats a refusal of the first page as an ordinary error, never a reset', async () => {
  list.mockRejectedValue(cursorRefused())
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  await new Promise((r) => setTimeout(r, 20))
  expect(list).toHaveBeenCalledTimes(1)
  expect(result.current.isError).toBe(true)
  expect(trackEvent).not.toHaveBeenCalled()
})

it('retries other failures twice, then shows the error', async () => {
  list.mockRejectedValue(new AxiosError('Network Error', 'ERR_NETWORK'))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(list).toHaveBeenCalledTimes(3)
})

it('fires appAppActivityView once with surface and filtered only', async () => {
  list.mockResolvedValueOnce(page('c1')).mockResolvedValueOnce(page(null))
  const { wrapper } = makeWrapper()
  const { result, rerender } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  await act(() => result.current.fetchNextPage())
  rerender()
  expect(trackEvent).toHaveBeenCalledTimes(1)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_ACTIVITY_VIEW, { surface: 'page', filtered: true })
})

it('reports an unfiltered settings view as not filtered', async () => {
  list.mockResolvedValueOnce(page(null))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ surface: 'settings' }), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_ACTIVITY_VIEW, { surface: 'settings', filtered: false }]])
})

it('drops an answer that lands after the session changed', async () => {
  list.mockImplementationOnce(async () => {
    setToken('tok2', 'u2')
    return page(null)
  })
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(result.current.error).toBeInstanceOf(SessionChangedError)
  expect(result.current.data).toBeUndefined()
  expect(list).toHaveBeenCalledTimes(1)
  expect(trackEvent).not.toHaveBeenCalled()
})

it('does not fetch while apps are unavailable or signed out', async () => {
  const { wrapper } = makeWrapper()
  window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
  const off = renderHook(() => useAppActivity({ surface: 'settings' }), { wrapper })
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  removeToken()
  const signedOut = renderHook(() => useAppActivity({ appId, surface: 'page' }), { wrapper })
  await new Promise((r) => setTimeout(r, 20))
  expect(off.result.current.fetchStatus).toBe('idle')
  expect(signedOut.result.current.fetchStatus).toBe('idle')
  expect(list).not.toHaveBeenCalled()
})
