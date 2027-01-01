import { waitFor } from '@testing-library/react'
import { QueryClient, QueryObserver } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { queryKeys } from '@/app/queryKeys'
import { server } from '@/test/msw'
import { fixtureAccounts } from '@/test/fixtures'
import { fetchAccounts } from './accountsQuery'

const settle = () => new Promise((r) => setTimeout(r, 50))

// every request waits for release(); the list names each request by its number
function holdAccounts() {
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => { release = r })
  const held = { signals: [] as AbortSignal[], release: () => release(), aborted: () => held.signals.map((s) => s.aborted) }
  server.use(http.get('*/api/v1/account/get-account-list', async ({ request }) => {
    const nth = held.signals.push(request.signal)
    await gate
    return HttpResponse.json({ success: true, message: '', data: { items: [{ ...fixtureAccounts[0], name: `answer ${nth}` }] } })
  }))
  return held
}

function setup(data?: unknown[]) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (data) {
    queryClient.setQueryData(queryKeys.accounts, data)
  }
  const observe = () => new QueryObserver(queryClient, { queryKey: queryKeys.accounts, queryFn: fetchAccounts, staleTime: Infinity }).subscribe(() => {})
  const fetch = () => queryClient.fetchQuery({ queryKey: queryKeys.accounts, queryFn: fetchAccounts })
  const names = () => queryClient.getQueryData<{ name: string }[]>(queryKeys.accounts)?.map((a) => a.name)
  return { queryClient, observe, fetch, names }
}

it('a repeated refresh stops the request it replaces, and only the last one answers', async () => {
  const { queryClient, observe, names } = setup([])
  onTestFinished(observe())
  const held = holdAccounts()
  for (let n = 1; n <= 3; n++) {
    void queryClient.invalidateQueries({ queryKey: queryKeys.accounts })
    await waitFor(() => expect(held.signals).toHaveLength(n))
  }
  await waitFor(() => expect(held.aborted()).toEqual([true, true, false]))
  held.release()
  await waitFor(() => expect(names()).toEqual(['answer 3']))
  expect(queryClient.getQueryState(queryKeys.accounts)).toMatchObject({ status: 'success', error: null, fetchFailureCount: 0 })
})

it('a first load keeps running when the last component showing the accounts unmounts', async () => {
  const { observe, fetch } = setup()
  const held = holdAccounts()
  const unmount = observe()
  await waitFor(() => expect(held.signals).toHaveLength(1))
  // what the transaction sync does: it joins the request already running
  const joined = fetch()
  unmount()
  await settle()
  expect(held.aborted()).toEqual([false])
  held.release()
  expect((await joined).map((a) => a.name)).toEqual(['answer 1'])
})

it('leaves the request of another client alone', async () => {
  const held = holdAccounts()
  const first = setup().fetch()
  await waitFor(() => expect(held.signals).toHaveLength(1))
  const second = setup().fetch()
  await waitFor(() => expect(held.signals).toHaveLength(2))
  await settle()
  expect(held.aborted()).toEqual([false, false])
  held.release()
  await Promise.all([first, second])
})
