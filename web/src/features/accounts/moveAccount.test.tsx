import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { delay, http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import type { AccountDto } from '@/api/dto/account'
import { removeToken, setToken } from '@/lib/storage'
import { useMoveAccount } from './queries'

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

const owner = { id: 'u1', avatar: '', name: 'Ada' }
const usd = { id: 'usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 }
const account = (id: string, position: number): AccountDto => ({
  id, owner, folderId: null, name: id, position, currency: usd, balance: '0', type: 1, icon: 'wallet', sharedAccess: [],
})

// The RAW accounts cache holds get-account-list's response, which is REVERSED
// (highest position first) -- useAccounts sorts a derived view, never the
// cache. The optimistic move must not assume the cache is in position order:
// applyMove re-stamps positions by array index, so applied to the reversed
// array it flips the entire list until the server echo lands.
it('optimistic account move keeps visual order on the reversed cache', async () => {
  server.use(
    http.post('*/api/v1/account/move-account', async () => {
      await delay('infinite')
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  const { queryClient, wrapper } = makeWrapper()
  // Visual order A(0), B(1), C(2) -- stored reversed, as the server sends it.
  queryClient.setQueryData(queryKeys.accounts, [account('C', 2), account('B', 1), account('A', 0)])

  const { result } = renderHook(() => useMoveAccount(), { wrapper })
  result.current.mutate({ id: 'C', afterId: 'A', folderId: null })

  await waitFor(() => {
    const cached = queryClient.getQueryData<AccountDto[]>(queryKeys.accounts)!
    const visual = [...cached].sort((a, b) => a.position - b.position).map((a) => a.id)
    expect(visual).toEqual(['A', 'C', 'B'])
  })
})

it('sends the app it lands after, and puts it after the nearest account in the cache', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/account/move-account', async ({ request }) => {
      body = await request.json()
      await delay('infinite')
      return HttpResponse.json({})
    }),
  )
  const { queryClient, wrapper } = makeWrapper()
  const keyed = (id: string, position: number) => ({ ...account(id, position), sortKey: `a${position}` })
  queryClient.setQueryData(queryKeys.accounts, [keyed('C', 2), keyed('B', 1), keyed('A', 0)])

  const { result } = renderHook(() => useMoveAccount(), { wrapper })
  result.current.mutate({ id: 'C', afterId: 'some-app', folderId: 'f1', localAfterId: 'A' })

  await waitFor(() => expect(body).toEqual({ id: 'C', afterId: 'some-app', folderId: 'f1' }))
  const cached = [...queryClient.getQueryData<AccountDto[]>(queryKeys.accounts)!].sort((a, b) => a.position - b.position)
  // the old key of the moved account no longer says where it stands
  expect(cached.map((a) => [a.id, a.folderId, a.sortKey])).toEqual([['A', null, 'a0'], ['C', 'f1', undefined], ['B', null, 'a1']])
})

it.each([
  ['an answer', 'isSuccess', () => HttpResponse.json({ success: true, message: '', data: { items: [account('A', 0)] } })],
  ['a refusal', 'isError', () => HttpResponse.json({ success: false, message: 'Nope', code: 0, errors: {} }, { status: 400 })],
] as const)('%s that lands after another user signed in leaves the cached accounts alone', async (_case, outcome, response) => {
  let answer = () => {}
  const held = new Promise<void>((resolve) => { answer = resolve })
  let asked = false
  server.use(
    http.post('*/api/v1/account/move-account', async () => {
      asked = true
      await held
      return response()
    }),
  )
  setToken('tok-1', 'u1')
  onTestFinished(removeToken)
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.accounts, [account('B', 1), account('A', 0)])
  const { result } = renderHook(() => useMoveAccount(), { wrapper })
  result.current.mutate({ id: 'B', afterId: null, folderId: null })
  await waitFor(() => expect(asked).toBe(true))

  setToken('tok-2', 'u2')
  const theirs = [account('theirs', 0)]
  queryClient.setQueryData(queryKeys.accounts, theirs)
  answer()
  await waitFor(() => expect(result.current[outcome]).toBe(true))
  expect(queryClient.getQueryData(queryKeys.accounts)).toEqual(theirs)
})
