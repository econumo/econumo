import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { retryPolicy } from '@/lib/appQueryClient'
import type { ImportBridgeDto } from '@/api/dto/imports'
import { bridgesQueryOptions, useBridges } from './useBridges'

const backendHost = vi.fn<() => string>()
vi.mock('@/lib/config', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/config')>()),
  backendHost: () => backendHost(),
}))

const A = 'https://a-server.example'
const B = 'https://b-server.example'
const monobank: ImportBridgeDto = { provider: 'bridge:monobank', name: 'Monobank' }
const citybank: ImportBridgeDto = { provider: 'bridge:citybank', name: 'Citybank' }
const LONG_AGO = Date.now() - 60 * 60_000

let requests: string[] = []

function answer(items: ImportBridgeDto[]) {
  return HttpResponse.json({ success: true, message: '', data: { items } })
}

function serve(respond: () => Response) {
  server.use(http.get('*/api/v1/import/get-bridge-list', ({ request }) => {
    requests.push(request.url)
    return respond()
  }))
}

// The app's own retry default (network failures retried forever) is what this query must bound.
function makeWrapper(retryDelay = 0) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: retryPolicy, retryDelay } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

beforeEach(() => {
  requests = []
  backendHost.mockReturnValue(A)
})

it('lists bridges in server order', async () => {
  serve(() => answer([monobank, citybank]))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBridges(), { wrapper })
  expect(result.current.bridges).toEqual([])
  expect(result.current.loaded).toBe(false)
  await waitFor(() => expect(result.current.confirmed).toBe(true))
  expect(result.current.bridges).toEqual([monobank, citybank])
  expect(result.current.loaded).toBe(true)
  expect(result.current.isError).toBe(false)
  expect(requests).toEqual([`${A}/api/v1/import/get-bridge-list`])
})

it('a 404 counts as no bridges and is loaded, not an error', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'Not Found', code: 0, errors: {} }, { status: 404 }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBridges(), { wrapper })
  await waitFor(() => expect(result.current.loaded).toBe(true))
  expect(result.current.bridges).toEqual([])
  expect(result.current.isError).toBe(false)
  expect(result.current.confirmed).toBe(true)
  expect(requests).toHaveLength(1)
})

it('a 500 while online is an error with retry and is not loaded', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBridges(), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(result.current.loaded).toBe(false)
  expect(result.current.confirmed).toBe(false)
  expect(result.current.bridges).toEqual([])
  const before = requests.length
  serve(() => answer([monobank]))
  act(() => result.current.refetch())
  await waitFor(() => expect(result.current.confirmed).toBe(true))
  expect(requests.length).toBe(before + 1)
  expect(result.current.bridges).toEqual([monobank])
  expect(result.current.isError).toBe(false)
})

it('an unreachable server is retried twice, then reported as an error', async () => {
  serve(() => HttpResponse.error())
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBridges(), { wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(requests).toHaveLength(3)
  expect(result.current.loaded).toBe(false)
  // nothing more is scheduled behind the error
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(requests).toHaveLength(3)
})

it('a restored list followed by a failed refetch is loaded, an error, and not confirmed', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importBridges(A), [], { updatedAt: LONG_AGO })
  const { result } = renderHook(() => useBridges(), { wrapper })
  expect(result.current.loaded).toBe(true)
  expect(result.current.confirmed).toBe(false)
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(result.current.loaded).toBe(true)
  expect(result.current.confirmed).toBe(false)
  serve(() => answer([monobank]))
  act(() => result.current.refetch())
  await waitFor(() => expect(result.current.confirmed).toBe(true))
  expect(result.current.isError).toBe(false)
  expect(result.current.bridges).toEqual([monobank])
})

it('a list from one API address is never shown for another', async () => {
  serve(() => answer([citybank]))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importBridges(A), [monobank])
  const { result, rerender } = renderHook(() => useBridges(), { wrapper })
  expect(result.current.bridges).toEqual([monobank])
  expect(requests).toEqual([])
  backendHost.mockReturnValue(B)
  rerender()
  expect(result.current.loaded).toBe(false)
  expect(result.current.bridges).toEqual([])
  await waitFor(() => expect(result.current.confirmed).toBe(true))
  expect(result.current.bridges).toEqual([citybank])
  expect(requests).toEqual([`${B}/api/v1/import/get-bridge-list`])
  expect(queryClient.getQueryData(queryKeys.importBridges(A))).toEqual([monobank])
})

it('a query built for one address sends nothing once the app has moved to another', async () => {
  serve(() => answer([monobank]))
  const { queryClient } = makeWrapper()
  const a = bridgesQueryOptions()
  expect(a.queryKey).toEqual(queryKeys.importBridges(A))
  backendHost.mockReturnValue(B)
  await expect(queryClient.fetchQuery(a)).rejects.toThrow()
  expect(requests).toEqual([])
  const state = queryClient.getQueryState(queryKeys.importBridges(A))
  expect(state?.fetchStatus).toBe('idle')
  expect(state?.status).not.toBe('error')
  expect(state?.errorUpdateCount).toBe(0)
  expect(state?.data).toBeUndefined()
  expect(queryClient.getQueryData(queryKeys.importBridges(B))).toBeUndefined()
})

it('a cancelled refresh keeps the list already held for that address', async () => {
  serve(() => answer([citybank]))
  const { queryClient } = makeWrapper()
  queryClient.setQueryData(queryKeys.importBridges(A), [monobank], { updatedAt: LONG_AGO })
  const a = bridgesQueryOptions()
  backendHost.mockReturnValue(B)
  await queryClient.fetchQuery(a).catch(() => undefined)
  expect(requests).toEqual([])
  const state = queryClient.getQueryState(queryKeys.importBridges(A))
  expect(state?.fetchStatus).toBe('idle')
  expect(state?.status).toBe('success')
  expect(state?.errorUpdateCount).toBe(0)
  expect(state?.data).toEqual([monobank])
})

it('a retry waiting on an unreachable server is dropped once the app moves to another address', async () => {
  serve(() => HttpResponse.error())
  const { queryClient } = makeWrapper(50)
  const a = bridgesQueryOptions()
  // The switch lands on the first failure, as it is recorded and before the backoff
  // starts: polling for the request instead could notice it only after the retry ran.
  let switchedInBackoff = false
  const unsubscribe = queryClient.getQueryCache().subscribe(({ query }) => {
    if (!switchedInBackoff && query.queryHash === JSON.stringify(a.queryKey) && query.state.fetchFailureCount === 1) {
      switchedInBackoff = true
      backendHost.mockReturnValue(B)
    }
  })
  await queryClient.fetchQuery(a).catch(() => undefined)
  unsubscribe()
  expect(switchedInBackoff).toBe(true)
  expect(requests).toEqual([`${A}/api/v1/import/get-bridge-list`])
  const state = queryClient.getQueryState(queryKeys.importBridges(A))
  expect(state?.fetchStatus).toBe('idle')
  expect(state?.status).not.toBe('error')
  expect(state?.errorUpdateCount).toBe(0)
})

it('a restored list that the server has since shortened loses the row after the refetch', async () => {
  serve(() => answer([citybank]))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.importBridges(A), [monobank, citybank], { updatedAt: LONG_AGO })
  const { result } = renderHook(() => useBridges(), { wrapper })
  expect(result.current.bridges).toEqual([monobank, citybank])
  await waitFor(() => expect(result.current.confirmed).toBe(true))
  expect(result.current.bridges).toEqual([citybank])
})
