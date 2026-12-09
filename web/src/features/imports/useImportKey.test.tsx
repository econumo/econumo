import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { retryPolicy } from '@/lib/appQueryClient'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { useImportKey } from './useImportKey'

vi.mock('@/lib/importCrypto', () => ({ loadStoredKey: vi.fn(async () => null) }))

const wrapped = { wrappedDataKey: 'wrapped', kdf: 'pbkdf2', updatedAt: '2026-09-01 00:00:00' }

let requests = 0

function serve(respond: () => Response) {
  server.use(http.get('*/api/v1/import/get-credential-key', () => {
    requests += 1
    return respond()
  }))
}

// the app's own default, which retries an unreachable server forever
function makeWrapper() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: retryPolicy, retryDelay: 0 } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}

beforeEach(() => {
  requests = 0
})

it('offline, the key stored on this device is still read', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  const client = new QueryClient()
  client.setQueryData(queryKeys.importCredentialKey, { wrappedDataKey: 'wrapped' } as ImportCredentialKeyDto)
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('locked'))
})

it('a failed key read with nothing cached is an error, not "no key"', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('error'))
  serve(() => HttpResponse.json({ success: true, message: '', data: wrapped }))
  act(() => result.current.retry())
  await waitFor(() => expect(result.current.state.status).toBe('locked'))
})

it('a 404 from the key route is an error too', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'Not Found', code: 0, errors: {} }, { status: 404 }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('error'))
})

it('an unreachable server is retried twice, then reported as an error', async () => {
  serve(() => HttpResponse.error())
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('error'))
  expect(requests).toBe(3)
})

it('200 with an empty wrappedDataKey is no key', async () => {
  serve(() => HttpResponse.json({ success: true, message: '', data: { wrappedDataKey: '', kdf: '', updatedAt: '' } }))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('none'))
})

it('a restored "no key" whose refresh fails is an error, not "no key"', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const { client, wrapper } = makeWrapper()
  client.setQueryData(queryKeys.importCredentialKey, null, { updatedAt: 1 })
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('error'))
  serve(() => HttpResponse.json({ success: true, message: '', data: wrapped }))
  act(() => result.current.retry())
  await waitFor(() => expect(result.current.state.status).toBe('locked'))
})

it('a restored "no key" with no answer after the retries is an error', async () => {
  serve(() => HttpResponse.error())
  const { client, wrapper } = makeWrapper()
  client.setQueryData(queryKeys.importCredentialKey, null, { updatedAt: 1 })
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(result.current.state.status).toBe('error'))
  expect(requests).toBe(3)
})

it('a cached key whose refresh fails keeps working', async () => {
  serve(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const { client, wrapper } = makeWrapper()
  client.setQueryData(queryKeys.importCredentialKey, wrapped, { updatedAt: 1 })
  const { result } = renderHook(() => useImportKey(), { wrapper })
  await waitFor(() => expect(client.getQueryState(queryKeys.importCredentialKey)?.status).toBe('error'))
  expect(result.current.state.status).toBe('locked')
})
