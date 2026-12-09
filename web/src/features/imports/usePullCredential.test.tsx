import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import type { ImportSourceDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { KeyLockedError, decryptCredential } from '@/lib/importCrypto'
import { credentialBinding, usePullCredential } from './usePullCredential'

vi.mock('@/lib/importCrypto', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/importCrypto')>()),
  decryptCredential: vi.fn(),
}))

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>

const source = (over: Partial<ImportSourceDto> = {}) => ({
  id: 's1', provider: 'simplefin', name: 'SimpleFIN', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '', credentialCiphertext: 'v1:a:old', cards: [], ...over,
}) as ImportSourceDto

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (err: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const decrypt = vi.mocked(decryptCredential)

beforeEach(() => {
  decrypt.mockReset()
  client = new QueryClient()
})

it('decrypts once per (source, ciphertext, key)', async () => {
  decrypt.mockResolvedValue('https://old.example')
  const s = source()
  const { result, rerender } = renderHook(({ src, tag }) => usePullCredential(src, tag), { wrapper, initialProps: { src: s, tag: 'k1' as string | null } })
  await waitFor(() => expect(result.current.accessUrl).toBe('https://old.example'))
  expect(result.current.binding).toBe(credentialBinding(s, 'k1'))
  expect(result.current.undecryptable).toBe(false)
  rerender({ src: { ...s }, tag: 'k1' })
  rerender({ src: { ...s, lastSyncedAt: '2026-09-02 00:00:00' }, tag: 'k1' })
  expect(result.current.accessUrl).toBe('https://old.example')
  expect(decrypt).toHaveBeenCalledTimes(1)
})

it('a reconnect elsewhere (new ciphertext) drops the URL at once and decrypts again', async () => {
  const second = deferred<string>()
  decrypt.mockResolvedValueOnce('https://old.example').mockReturnValueOnce(second.promise)
  const { result, rerender } = renderHook(({ src }) => usePullCredential(src, 'k1'), { wrapper, initialProps: { src: source() } })
  await waitFor(() => expect(result.current.accessUrl).toBe('https://old.example'))
  const next = source({ credentialCiphertext: 'v1:b:new' })
  rerender({ src: next })
  expect(result.current.accessUrl).toBeNull()
  expect(result.current.binding).toBeNull()
  expect(decrypt).toHaveBeenLastCalledWith('v1:b:new')
  await act(async () => second.resolve('https://new.example'))
  expect(result.current.accessUrl).toBe('https://new.example')
  expect(result.current.binding).toBe(credentialBinding(next, 'k1'))
})

it('a key change elsewhere drops the URL', async () => {
  decrypt.mockResolvedValueOnce('https://old.example').mockReturnValueOnce(new Promise(() => {}))
  const s = source()
  const { result, rerender } = renderHook(({ tag }) => usePullCredential(s, tag), { wrapper, initialProps: { tag: 'k1' as string | null } })
  await waitFor(() => expect(result.current.accessUrl).toBe('https://old.example'))
  rerender({ tag: 'k2' })
  expect(result.current.accessUrl).toBeNull()
  expect(result.current.binding).toBeNull()
  expect(decrypt).toHaveBeenCalledTimes(2)
  rerender({ tag: null })
  expect(result.current.accessUrl).toBeNull()
  expect(decrypt).toHaveBeenCalledTimes(2)
})

it('a decrypt that resolves after the ciphertext changed is discarded', async () => {
  const first = deferred<string>()
  const second = deferred<string>()
  decrypt.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
  const { result, rerender } = renderHook(({ src }) => usePullCredential(src, 'k1'), { wrapper, initialProps: { src: source() } })
  rerender({ src: source({ credentialCiphertext: 'v1:b:new' }) })
  await act(async () => first.resolve('https://old.example'))
  expect(result.current.accessUrl).toBeNull()
  expect(result.current.undecryptable).toBe(false)
  await act(async () => second.resolve('https://new.example'))
  expect(result.current.accessUrl).toBe('https://new.example')
})

it('a ciphertext under an old key reports undecryptable', async () => {
  decrypt.mockRejectedValue(new DOMException('', 'OperationError'))
  const { result } = renderHook(() => usePullCredential(source(), 'k1'), { wrapper })
  await waitFor(() => expect(result.current.undecryptable).toBe(true))
  expect(result.current.accessUrl).toBeNull()
  expect(result.current.binding).toBeNull()
})

it('nothing is decrypted without a source, a ciphertext or a key', () => {
  renderHook(() => usePullCredential(null, 'k1'), { wrapper })
  renderHook(() => usePullCredential(source({ credentialCiphertext: '' }), 'k1'), { wrapper })
  renderHook(() => usePullCredential(source(), null), { wrapper })
  expect(decrypt).not.toHaveBeenCalled()
})

it('a key missing from this device is not "under another key": the local key is read again', async () => {
  decrypt.mockRejectedValue(new KeyLockedError())
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  const { result } = renderHook(() => usePullCredential(source(), 'k1'), { wrapper })
  await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.importLocalKey }))
  expect(result.current.undecryptable).toBe(false)
  expect(result.current.accessUrl).toBeNull()
})
