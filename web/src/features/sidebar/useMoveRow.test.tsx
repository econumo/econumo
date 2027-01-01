import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { MOVE_TIMEOUT_MS } from '@/api/client'
import { server } from '@/test/msw'
import { accountRow, appRow } from '@/test/sidebarRows'
import { queryKeys } from '@/app/queryKeys'
import { fetchAccounts } from '@/features/accounts/accountsQuery'
import { useAppList } from '@/features/apps/queries'
import { resetAppKeysForTests } from '@/features/apps/appKeys'
import { INVALIDATION_WAIT_MS } from '@/features/apps/connectivity'
import { removeToken, setToken } from '@/lib/storage'
import type { RowMove } from './sidebarDrop'
import { LOOSE_APPS_ID } from './sidebarTree'
import { useMoveRow, useMoveRowStore } from './useMoveRow'

const account = accountRow({ id: 'acc-1', folderId: 'f1', sortKey: 'a0' })
const app = appRow({ id: 'app-1', folderId: 'f1', sortKey: 'a1' })
const accountMove: RowMove = { row: { kind: 'account', id: 'acc-1', account }, folderId: 'f2', afterId: 'app-1', localAfterId: null }
const appMove: RowMove = { row: { kind: 'app', id: 'app-1', app }, folderId: 'f2', afterId: 'acc-1', localAfterId: 'acc-1' }

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const refused = (message: string) => HttpResponse.json({ success: false, message, code: 0, errors: {} }, { status: 400 })

interface Held {
  count: number
  answer: (response: Response) => void
}

// Each request waits until the test answers it.
function hold(method: 'get' | 'post', path: string, seen?: (body: unknown) => void): Held {
  const held: Held = { count: 0, answer: () => {} }
  server.use(
    http[method](`*${path}`, async ({ request }) => {
      if (seen) seen(await request.json())
      held.count++
      return new Promise<Response>((resolve) => { held.answer = resolve }) as Promise<HttpResponse<null>>
    }),
  )
  return held
}

async function setup() {
  server.use(
    http.get('*/api/v1/account/get-account-list', () => ok({ items: [account] })),
    http.get('*/api/v1/apps/get-app-list', () => ok([app])),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  const { result } = renderHook(
    () => ({
      accounts: useQuery({ queryKey: queryKeys.accounts, queryFn: fetchAccounts, staleTime: Infinity }),
      apps: useAppList(),
      row: useMoveRow(),
    }),
    { wrapper },
  )
  await waitFor(() => expect(result.current.accounts.isSuccess && result.current.apps.isSuccess).toBe(true))
  return { queryClient, result, wrapper }
}

const settle = () => act(() => new Promise((r) => setTimeout(r, 20)))

beforeEach(() => {
  localStorage.clear()
  resetAppKeysForTests()
  useMoveRowStore.setState({ current: null })
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  vi.spyOn(toast, 'error').mockImplementation(() => '')
})
afterEach(() => vi.restoreAllMocks())

it('an account move stays pending until both lists were fetched again', async () => {
  const { result } = await setup()
  let body: unknown
  const write = hold('post', '/api/v1/account/move-account', (b) => { body = b })
  const accounts = hold('get', '/api/v1/account/get-account-list')
  const apps = hold('get', '/api/v1/apps/get-app-list')

  act(() => result.current.row.move(accountMove))
  expect(result.current.row.pending).toBe(accountMove)
  await waitFor(() => expect(write.count).toBe(1))
  expect(body).toEqual({ id: 'acc-1', afterId: 'app-1', folderId: 'f2' })
  write.answer(ok({ items: [{ ...account, folderId: 'f2' }] }))

  await waitFor(() => expect([accounts.count, apps.count]).toEqual([1, 1]))
  accounts.answer(ok({ items: [{ ...account, folderId: 'f2' }] }))
  await settle()
  expect(result.current.row.pending).toBe(accountMove)
  apps.answer(ok([app]))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
})

it('an app move sends move-app and waits for both lists, also when one of them fails', async () => {
  const { result } = await setup()
  let body: unknown
  const write = hold('post', '/api/v1/apps/move-app', (b) => { body = b })
  const accounts = hold('get', '/api/v1/account/get-account-list')
  const apps = hold('get', '/api/v1/apps/get-app-list')

  act(() => result.current.row.move(appMove))
  await waitFor(() => expect(write.count).toBe(1))
  expect(body).toEqual({ id: 'app-1', afterId: 'acc-1', folderId: 'f2' })
  write.answer(ok({ ...app, folderId: 'f2', sortKey: 'a0V' }))

  await waitFor(() => expect([accounts.count, apps.count]).toEqual([1, 1]))
  // the answer is in the list before the refetch
  expect(result.current.apps.data).toMatchObject([{ id: 'app-1', folderId: 'f2', sortKey: 'a0V' }])
  apps.answer(ok([{ ...app, folderId: 'f2', sortKey: 'a0V' }]))
  await settle()
  expect(result.current.row.pending).toBe(appMove)
  accounts.answer(new HttpResponse(null, { status: 500 }))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(accounts.count).toBe(1)
  expect(apps.count).toBe(1)
})

it.each([
  ['account', accountMove, '/api/v1/account/move-account'],
  ['app', appMove, '/api/v1/apps/move-app'],
] as const)('a refused %s move clears at once, toasts once, restores the lists and fetches them again', async (_kind, move, path) => {
  const { queryClient, result } = await setup()
  queryClient.setQueryData(queryKeys.folders, [])
  server.use(http.post(`*${path}`, () => refused('No such folder')))
  const accounts = hold('get', '/api/v1/account/get-account-list')

  act(() => result.current.row.move(move))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(toast.error).toHaveBeenCalledTimes(1)
  expect(toast.error).toHaveBeenCalledWith('No such folder')
  await waitFor(() => expect(accounts.count).toBe(1))
  expect(queryClient.getQueryState(queryKeys.folders)?.isInvalidated).toBe(true)
  expect(result.current.accounts.data).toMatchObject([{ id: 'acc-1', folderId: 'f1', sortKey: 'a0' }])
  expect(result.current.apps.data).toMatchObject([{ id: 'app-1', folderId: 'f1', sortKey: 'a1' }])
})

it('an app moved to the apps group is sent without a folder and an anchor', async () => {
  const { result } = await setup()
  let body: unknown
  const write = hold('post', '/api/v1/apps/move-app', (b) => { body = b })
  const toGroup: RowMove = { ...appMove, folderId: LOOSE_APPS_ID, afterId: 'app-2', localAfterId: null }
  act(() => result.current.row.move(toGroup))
  await waitFor(() => expect(write.count).toBe(1))
  expect(body).toEqual({ id: 'app-1', afterId: null, folderId: null })
  expect(result.current.row.pending).toBe(toGroup)
  write.answer(ok({ ...app, folderId: null, sortKey: '' }))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
})

it('an account that lands without the folder it was moved to fetches the folders again', async () => {
  const { queryClient, result } = await setup()
  queryClient.setQueryData(queryKeys.folders, [])
  const stale = () => queryClient.getQueryState(queryKeys.folders)?.isInvalidated
  const answerWith = (folderId: string | null) => server.use(
    http.post('*/api/v1/account/move-account', () => ok({ items: [{ ...account, folderId }] })),
  )
  answerWith('f2')
  act(() => result.current.row.move(accountMove))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(stale()).toBe(false)

  answerWith(null)
  act(() => result.current.row.move(accountMove))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(stale()).toBe(true)
})

it('a second move while one is pending is ignored, and the next one after it goes', async () => {
  const { result } = await setup()
  const write = hold('post', '/api/v1/account/move-account')
  const other = hold('post', '/api/v1/apps/move-app')
  act(() => {
    result.current.row.move(accountMove)
    result.current.row.move(appMove)
  })
  await waitFor(() => expect(write.count).toBe(1))
  act(() => result.current.row.move(appMove))
  await settle()
  expect(other.count).toBe(0)
  expect(result.current.row.pending).toBe(accountMove)

  write.answer(refused('Nope'))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  act(() => result.current.row.move(appMove))
  await waitFor(() => expect(other.count).toBe(1))
  other.answer(refused('Nope'))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
})

it('every list sees the move under way, and none starts another', async () => {
  const { result, wrapper } = await setup()
  const other = renderHook(() => useMoveRow(), { wrapper })
  const write = hold('post', '/api/v1/account/move-account')
  const second = hold('post', '/api/v1/apps/move-app')
  act(() => result.current.row.move(accountMove))
  expect(other.result.current.pending).toBe(accountMove)
  act(() => other.result.current.move(appMove))
  await waitFor(() => expect(write.count).toBe(1))
  await settle()
  expect(second.count).toBe(0)
  write.answer(refused('Nope'))
  await waitFor(() => expect(other.result.current.pending).toBeNull())
})

it('a move still under way after a sign-out neither shows nor blocks the next session, and ends only itself', async () => {
  const { result, wrapper } = await setup()
  const first = hold('post', '/api/v1/account/move-account')
  const second = hold('post', '/api/v1/apps/move-app')
  act(() => result.current.row.move(accountMove))
  await waitFor(() => expect(first.count).toBe(1))
  setToken('tok-2', 'u2')
  const next = renderHook(() => useMoveRow(), { wrapper })
  expect(next.result.current.pending).toBeNull()
  act(() => next.result.current.move(appMove))
  await waitFor(() => expect(second.count).toBe(1))
  first.answer(refused('Nope'))
  await settle()
  expect(next.result.current.pending).toBe(appMove)
  second.answer(refused('No'))
  await waitFor(() => expect(next.result.current.pending).toBeNull())
})

it.each([
  ['account', accountMove, '/api/v1/account/move-account'],
  ['app', appMove, '/api/v1/apps/move-app'],
] as const)('a %s failure that lands after sign-out clears without a toast', async (_kind, move, path) => {
  const { result } = await setup()
  const write = hold('post', path)
  act(() => result.current.row.move(move))
  await waitFor(() => expect(write.count).toBe(1))
  removeToken()
  write.answer(refused('Nope'))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
  expect(toast.error).not.toHaveBeenCalled()
})

describe.each([
  ['account', accountMove, '/api/v1/account/move-account'],
  ['app', appMove, '/api/v1/apps/move-app'],
] as const)('an %s move the server does not answer', (_kind, move, path) => {
  // it may have been applied all the same
  it('ends after the time limit with a toast, and both lists are fetched again', async () => {
    const { result } = await setup()
    const write = hold('post', path)
    const accounts = hold('get', '/api/v1/account/get-account-list')
    const apps = hold('get', '/api/v1/apps/get-app-list')
    vi.useFakeTimers({ shouldAdvanceTime: true })
    onTestFinished(() => {
      vi.useRealTimers()
    })
    act(() => result.current.row.move(move))
    await waitFor(() => expect(write.count).toBe(1))
    await act(() => vi.advanceTimersByTimeAsync(MOVE_TIMEOUT_MS - 2_000))
    expect(result.current.row.pending).toBe(move)
    await act(() => vi.advanceTimersByTimeAsync(2_500))
    await waitFor(() => expect(result.current.row.pending).toBeNull())
    expect(toast.error).toHaveBeenCalledTimes(1)
    await waitFor(() => expect([accounts.count, apps.count]).toEqual([1, 1]))
  })

  it('fetches nothing for a session that has ended', async () => {
    const { result } = await setup()
    const write = hold('post', path)
    const accounts = hold('get', '/api/v1/account/get-account-list')
    act(() => result.current.row.move(move))
    await waitFor(() => expect(write.count).toBe(1))
    setToken('tok-2', 'u2')
    write.answer(HttpResponse.error())
    await settle()
    expect(accounts.count).toBe(0)
    expect(toast.error).not.toHaveBeenCalled()
  })
})

describe('a move whose component is gone', () => {
  it.each([
    ['account', accountMove, '/api/v1/account/move-account', { items: [account] }],
    ['app', appMove, '/api/v1/apps/move-app', app],
  ] as const)('an %s move still fetches both lists again', async (_kind, move, path, answer) => {
    const { wrapper } = await setup()
    const row = renderHook(() => useMoveRow(), { wrapper })
    const write = hold('post', path)
    const accounts = hold('get', '/api/v1/account/get-account-list')
    const apps = hold('get', '/api/v1/apps/get-app-list')
    act(() => row.result.current.move(move))
    await waitFor(() => expect(write.count).toBe(1))
    row.unmount()
    write.answer(ok(answer))
    await waitFor(() => expect([accounts.count, apps.count]).toEqual([1, 1]))
    accounts.answer(ok({ items: [account] }))
    apps.answer(ok([app]))
    await settle()
    expect(toast.error).not.toHaveBeenCalled()
  })

  it.each([
    ['account', accountMove, '/api/v1/account/move-account'],
    ['app', appMove, '/api/v1/apps/move-app'],
  ] as const)('a refused %s move still toasts once', async (_kind, move, path) => {
    const { wrapper } = await setup()
    const row = renderHook(() => useMoveRow(), { wrapper })
    const write = hold('post', path)
    act(() => row.result.current.move(move))
    await waitFor(() => expect(write.count).toBe(1))
    row.unmount()
    write.answer(refused('Nope'))
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Nope'))
    await settle()
    expect(toast.error).toHaveBeenCalledTimes(1)
  })
})

it.each([
  ['account', accountMove, '/api/v1/account/move-account', { items: [account] }],
  ['app', appMove, '/api/v1/apps/move-app', app],
] as const)('an %s move ends after the time limit when the accounts never answer', async (_kind, move, path, answer) => {
  const { result } = await setup()
  const write = hold('post', path)
  const accounts = hold('get', '/api/v1/account/get-account-list')
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => {
    vi.useRealTimers()
  })
  act(() => result.current.row.move(move))
  await waitFor(() => expect(write.count).toBe(1))
  write.answer(ok(answer))
  await waitFor(() => expect(accounts.count).toBe(1))
  await act(() => vi.advanceTimersByTimeAsync(INVALIDATION_WAIT_MS - 2_000))
  expect(result.current.row.pending).toBe(move)
  await act(() => vi.advanceTimersByTimeAsync(2_000))
  expect(result.current.row.pending).toBeNull()

  act(() => result.current.row.move(move))
  await waitFor(() => expect(write.count).toBe(2))
  write.answer(refused('Nope'))
  await waitFor(() => expect(result.current.row.pending).toBeNull())
})
