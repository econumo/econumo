import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { queryKeys } from '@/app/queryKeys'
import { setToken } from '@/lib/storage'
import { server } from '@/test/msw'
import { readDeviceKey } from './deviceKey'
import { runSession, type BridgeResult } from './runSession'
import { sessionMarks } from './sessionMarks'
import { useBridgeSession, type BridgeJob } from './useBridgeSession'

vi.mock('./runSession', () => ({ runSession: vi.fn() }))
vi.mock('./deviceKey', () => ({ readDeviceKey: vi.fn() }))

const key = { wrappedDataKey: 'w', kdf: '', updatedAt: '', revision: 1, publicKey: 'p', privateKeyCiphertext: 'c' }
const provider = 'ebridge:hub:northwind' as const
const period = { startDate: '2026-12-01', endDate: '2026-12-22' }
const accounts = { kind: 'accounts', answer: { accounts: [] } } as unknown as BridgeResult
const mark = (connectionId: string) => ({ id: 'x', provider, connectionId, key: 'k', at: Date.now() })

let started: { provider: string; sourceId?: string }[]

function setup() {
  const client = new QueryClient()
  const { result } = renderHook(() => useBridgeSession(), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  })
  const onAccounts = vi.fn()
  const start = (job: Partial<BridgeJob> = {}) => act(async () => {
    void result.current.start({ provider, name: 'Northwind Bank', onAccounts, ...job })
  })
  return { client, result, onAccounts, start }
}
const calls = () => vi.mocked(runSession).mock.calls.map(([o]) => o)

beforeEach(() => {
  localStorage.clear()
  setToken('tok', 'u1')
  started = []
  vi.mocked(runSession).mockReset().mockResolvedValue(accounts)
  vi.mocked(readDeviceKey).mockReset().mockResolvedValue({ key })
  server.use(http.post('*/api/v1/import/start-bridge-connection', async ({ request }) => {
    const body = (await request.json()) as { provider: string; sourceId?: string }
    started.push(body)
    const sourceId = body.sourceId ?? 'new' + String(started.length)
    return HttpResponse.json({ success: true, message: '', data: { sourceId, connectionId: sourceId + '.0', answerKey: 'key' } })
  }))
})

it('asks for the passphrase before the bank is contacted, then goes on', async () => {
  vi.mocked(readDeviceKey).mockResolvedValueOnce({ ask: null, stale: false })
  const { result, start, onAccounts } = setup()
  await start()
  await waitFor(() => expect(result.current.view?.kind).toBe('passphrase'))
  expect(started).toEqual([])
  act(() => {
    const { view } = result.current
    if (view?.kind === 'passphrase') view.done(false)
  })
  await waitFor(() => expect(onAccounts).toHaveBeenCalledWith(expect.anything(), 'new1', 'new1.0', false))
  expect(calls()[0]).toMatchObject({ key, answerKey: 'key' })
  expect(result.current.view).toBeNull()
})

it('a new passphrase turns a sync into a sign-in, as every connection ended', async () => {
  vi.mocked(readDeviceKey).mockResolvedValueOnce({ ask: key, stale: false })
  const { result, start } = setup()
  await start({ source: { sourceId: 's1', connectionId: 's1.0' }, period })
  await waitFor(() => expect(result.current.view?.kind).toBe('passphrase'))
  act(() => {
    const { view } = result.current
    if (view?.kind === 'passphrase') view.done(true)
  })
  await waitFor(() => expect(runSession).toHaveBeenCalled())
  expect(started).toEqual([{ provider, sourceId: 's1' }])
  expect(calls()[0].period).toBeUndefined()
})

it('a key that changed under a running session is asked for again', async () => {
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'locked' })
  const { start, onAccounts } = setup()
  await start({ source: { sourceId: 's1', connectionId: 's1.0' }, period })
  await waitFor(() => expect(onAccounts).toHaveBeenCalled())
  expect(readDeviceKey).toHaveBeenCalledTimes(2)
})

it('a first sign-in cut off by a reload goes on with its source', async () => {
  sessionMarks.put('cut', mark('cut.0'))
  const { start } = setup()
  await start()
  await waitFor(() => expect(runSession).toHaveBeenCalled())
  expect(started).toEqual([{ provider, sourceId: 'cut' }])
  expect(calls()[0].skipIfBusy).toBe(true)
})

it('a connection the list knows is not taken for an unfinished one', async () => {
  sessionMarks.put('s1', mark('s1.0'))
  const { client, start } = setup()
  client.setQueryData(queryKeys.importSources, [{ id: 's1' }])
  await start()
  await waitFor(() => expect(started).toEqual([{ provider }]))
})

it('a sign-in still open in another tab is left alone: this is another login', async () => {
  sessionMarks.put('cut', mark('cut.0'))
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'busy' })
  const { start, onAccounts } = setup()
  await start()
  await waitFor(() => expect(onAccounts).toHaveBeenCalledWith(expect.anything(), 'new2', 'new2.0', false))
  expect(started).toEqual([{ provider, sourceId: 'cut' }, { provider }])
})

it('trying again after an error makes no second connection', async () => {
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'error', error: 'try_later', retryAfter: 0 })
  const { result, start, onAccounts } = setup()
  await start()
  await waitFor(() => expect(result.current.view?.kind).toBe('error'))
  act(() => {
    const { view } = result.current
    if (view?.kind === 'error') view.retry?.()
  })
  await waitFor(() => expect(onAccounts).toHaveBeenCalled())
  expect(started).toEqual([{ provider }, { provider, sourceId: 'new1' }])
})

it('a connection that ended elsewhere offers a sign-in', async () => {
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'ended' })
  const { result, start } = setup()
  await start({ source: { sourceId: 's1', connectionId: 's1.0' }, period })
  await waitFor(() => expect(result.current.view).toMatchObject({ kind: 'error', error: 'sign_in_again' }))
  act(() => {
    const { view } = result.current
    if (view?.kind === 'error') view.retry?.()
  })
  await waitFor(() => expect(runSession).toHaveBeenCalledTimes(2))
  expect(started).toEqual([{ provider, sourceId: 's1' }])
  expect(calls()[1].period).toBeUndefined()
})

it('closing the dialog while the passphrase is asked for contacts nobody', async () => {
  vi.mocked(readDeviceKey).mockResolvedValueOnce({ ask: null, stale: false })
  const { result, start } = setup()
  await start()
  await waitFor(() => expect(result.current.view?.kind).toBe('passphrase'))
  act(() => result.current.stop())
  expect(result.current).toMatchObject({ view: null, running: false })
  expect(started).toEqual([])
})
