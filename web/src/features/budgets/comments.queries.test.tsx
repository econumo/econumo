import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { trackEvent } from '@/lib/metrics'
import { queryKeys } from '@/app/queryKeys'
import { useBudgetComments, useCreateComment, commentCellKey } from './queries'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

const comment = {
  id: 'cm1',
  elementId: 'e1',
  period: '2026-05-01',
  comment: 'Trip to Lisbon',
  author: { id: 'u1', avatar: 'face:emerald', name: 'Ada' },
  createdAt: '2026-05-17 09:00:00',
  updatedAt: '2026-05-17 09:00:00',
}

beforeEach(() => {
  localStorage.clear()
  server.use(...coreHandlers())
  vi.mocked(toast.error).mockClear()
  vi.mocked(trackEvent).mockClear()
})

it('groups comments by element and period', async () => {
  server.use(
    http.get('*/api/v1/budget/get-comment-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [comment], truncated: false } }),
    ),
  )
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(result.current.byCell.size).toBe(1))
  expect(result.current.byCell.get(commentCellKey('e1', '2026-05-01'))).toHaveLength(1)
  expect(result.current.truncated).toBe(false)
})

it('sends the window as query parameters', async () => {
  let url = ''
  server.use(
    http.get('*/api/v1/budget/get-comment-list', ({ request }) => {
      url = request.url
      return HttpResponse.json({ success: true, message: '', data: { items: [], truncated: false } })
    }),
  )
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBudgetComments('b1', '2026-05-01', 4), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(url).toContain('budgetId=b1')
  expect(url).toContain('from=2026-05-01')
  expect(url).toContain('months=4')
})

it('sends the key as the header and no body id, and only its pending row becomes the server comment', async () => {
  const posts: { key: string; body: Record<string, unknown> }[] = []
  let releaseSecond: () => void = () => {}
  let listReads = 0
  server.use(
    http.get('*/api/v1/budget/get-comment-list', () => {
      listReads++
      return HttpResponse.json({ success: true, message: '', data: { items: [], truncated: false } })
    }),
    http.post('*/api/v1/budget/create-comment', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      posts.push({ key: request.headers.get('Idempotency-Key') ?? '', body })
      if (body.comment === 'Second') {
        await new Promise<void>((resolve) => {
          releaseSecond = resolve
        })
        return HttpResponse.json({ success: true, message: '', data: { item: { ...comment, id: 'cm2', comment: 'Second' } } })
      }
      return HttpResponse.json({ success: true, message: '', data: { item: comment } })
    }),
  )
  const { wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const second = renderHook(() => useCreateComment('b1'), { wrapper })
  second.result.current.mutate({ idempotencyKey: 'key-2', elementId: 'e2', period: '2026-05-01', comment: 'Second' })
  await waitFor(() => expect(posts).toHaveLength(1))
  const pendingSecond = listHook.result.current.items.find((c) => c.comment === 'Second')!
  expect(pendingSecond).toMatchObject({ id: 'pending:key-2', pending: true })

  const first = renderHook(() => useCreateComment('b1'), { wrapper })
  const item = await first.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  expect(item).toEqual(comment)
  expect(posts.map((p) => p.key)).toEqual(['key-2', 'key-1'])
  expect(posts.every((p) => !('id' in p.body))).toBe(true)
  expect(posts[1].body).toEqual({ budgetId: 'b1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['pending:key-2', 'cm1']))
  expect(listHook.result.current.items[1]).not.toHaveProperty('pending')
  expect(vi.mocked(trackEvent)).toHaveBeenCalledWith('appBudgetCreateComment')

  releaseSecond()
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['cm2', 'cm1']))
  // nothing read the thread back: the answers replaced their own rows
  expect(listReads).toBe(1)
})

it('a replay reads the thread back with no rollback and no error toast', async () => {
  let listed: typeof comment[] = []
  let releaseList: () => void = () => {}
  let listReads = 0
  server.use(
    http.get('*/api/v1/budget/get-comment-list', async () => {
      listReads++
      if (listReads > 1) {
        await new Promise<void>((resolve) => {
          releaseList = resolve
        })
      }
      return HttpResponse.json({ success: true, message: '', data: { items: listed, truncated: false } })
    }),
    http.post('*/api/v1/budget/create-comment', () => {
      listed = [comment]
      return HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })
    }),
  )
  const { wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const mutationHook = renderHook(() => useCreateComment('b1'), { wrapper })
  const item = await mutationHook.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  expect(item).toBeNull()
  await waitFor(() => expect(listReads).toBe(2))
  // the read back is still running: the posted row stays, nothing is rolled back
  expect(listHook.result.current.items.map((c) => c.id)).toEqual(['pending:key-1'])
  releaseList()
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['cm1']))
  expect(toast.error).not.toHaveBeenCalled()
  expect(vi.mocked(trackEvent)).toHaveBeenCalledWith('appBudgetCreateComment')
})

it('a replay whose read back another post cancels reads the thread again once that post settles', async () => {
  let listed: typeof comment[] = []
  let listReads = 0
  let releaseSecond: () => void = () => {}
  server.use(
    http.get('*/api/v1/budget/get-comment-list', async () => {
      listReads++
      // the replay's read back hangs: only a cancel ends it
      if (listReads === 2) await new Promise(() => {})
      return HttpResponse.json({ success: true, message: '', data: { items: listed, truncated: false } })
    }),
    http.post('*/api/v1/budget/create-comment', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      if (body.comment === 'Second') {
        await new Promise<void>((resolve) => {
          releaseSecond = resolve
        })
        const second = { ...comment, id: 'cm2', comment: 'Second' }
        listed = [...listed, second]
        return HttpResponse.json({ success: true, message: '', data: { item: second } })
      }
      listed = [comment]
      return HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })
    }),
  )
  const { wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const first = renderHook(() => useCreateComment('b1'), { wrapper })
  await first.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  await waitFor(() => expect(listReads).toBe(2))
  expect(listHook.result.current.items.map((c) => c.id)).toEqual(['pending:key-1'])

  const second = renderHook(() => useCreateComment('b1'), { wrapper })
  second.result.current.mutate({ idempotencyKey: 'key-2', elementId: 'e1', period: '2026-05-01', comment: 'Second' })
  // the cancelled read back no longer holds a row waiting with Edit and Delete off
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['pending:key-2']))
  releaseSecond()
  // read again after the other post settled: the replayed comment shows
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['cm1', 'cm2']))
  expect(listReads).toBe(3)
  expect(toast.error).not.toHaveBeenCalled()
})

it('a replay whose read back fails drops its waiting row', async () => {
  let listReads = 0
  server.use(
    http.get('*/api/v1/budget/get-comment-list', () => {
      listReads++
      if (listReads > 1) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      return HttpResponse.json({ success: true, message: '', data: { items: [], truncated: false } })
    }),
    http.post('*/api/v1/budget/create-comment', () =>
      HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })),
  )
  const { wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const create = renderHook(() => useCreateComment('b1'), { wrapper })
  await create.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  await waitFor(() => expect(listReads).toBe(2))
  await waitFor(() => expect(listHook.result.current.items).toEqual([]))
})

it('rolls back the optimistic row and toasts when create fails', async () => {
  server.use(
    http.get('*/api/v1/budget/get-comment-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [], truncated: false } }),
    ),
    // a small delay keeps the optimistic row observable before the mocked
    // rejection rolls it back — an instant mock response can otherwise resolve
    // (and roll back) before waitFor gets a chance to see the interim state
    http.post('*/api/v1/budget/create-comment', async () => {
      await new Promise((resolve) => setTimeout(resolve, 100))
      return HttpResponse.json({ success: false, message: 'Bad request', code: 400, errors: {} }, { status: 400 })
    }),
  )
  const { wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))

  const mutationHook = renderHook(() => useCreateComment('b1'), { wrapper })
  mutationHook.result.current.mutate({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })

  await waitFor(() => expect(listHook.result.current.byCell.size).toBe(1))
  await waitFor(() => expect(mutationHook.result.current.isError).toBe(true))
  await waitFor(() => expect(listHook.result.current.byCell.size).toBe(0))
  expect(toast.error).toHaveBeenCalledWith(expect.any(String), { id: 'budget-comment-error' })
})

it('a thread read started while the post waited is read again, so it cannot drop the new row', async () => {
  let listed: typeof comment[] = []
  let listReads = 0
  let releaseStale: () => void = () => {}
  let releasePost: () => void = () => {}
  server.use(
    http.get('*/api/v1/budget/get-comment-list', async () => {
      listReads++
      const snapshot = listed
      // another comment's edit refetched the thread while the post waited: this read predates the commit
      if (listReads === 2) {
        await new Promise<void>((resolve) => {
          releaseStale = resolve
        })
      }
      return HttpResponse.json({ success: true, message: '', data: { items: snapshot, truncated: false } })
    }),
    http.post('*/api/v1/budget/create-comment', async () => {
      await new Promise<void>((resolve) => {
        releasePost = resolve
      })
      listed = [comment]
      return HttpResponse.json({ success: true, message: '', data: { item: comment } })
    }),
  )
  const { queryClient, wrapper } = makeWrapper()
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const create = renderHook(() => useCreateComment('b1'), { wrapper })
  const posted = create.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  await waitFor(() => expect(listHook.result.current.items.map((c) => c.id)).toEqual(['pending:key-1']))
  void queryClient.invalidateQueries({ queryKey: listHook.result.current.commentsKey })
  await waitFor(() => expect(listReads).toBe(2))
  releasePost()
  await posted
  releaseStale()
  await waitFor(() => expect(listReads).toBe(3))
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  expect(listHook.result.current.items.map((c) => c.id)).toEqual(['cm1'])
})

it('a replay leaves a window nobody shows stale, not fresh without the comment', async () => {
  server.use(
    http.get('*/api/v1/budget/get-comment-list', () => HttpResponse.json({ success: true, message: '', data: { items: [comment], truncated: false } })),
    http.post('*/api/v1/budget/create-comment', () =>
      HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })),
  )
  const { queryClient, wrapper } = makeWrapper()
  const hiddenKey = [...queryKeys.budgetComments, 'b1', '2026-04-01', 3]
  queryClient.setQueryData(hiddenKey, { items: [], truncated: false })
  const listHook = renderHook(() => useBudgetComments('b1', '2026-05-01', 1), { wrapper })
  await waitFor(() => expect(listHook.result.current.isSuccess).toBe(true))
  const create = renderHook(() => useCreateComment('b1'), { wrapper })
  await create.result.current.mutateAsync({ idempotencyKey: 'key-1', elementId: 'e1', period: '2026-05-01', comment: 'Trip to Lisbon' })
  await waitFor(() => expect(queryClient.getQueryData<{ items: unknown[] }>(hiddenKey)?.items).toEqual([]))
  await waitFor(() => expect(queryClient.getQueryState(hiddenKey)?.isInvalidated).toBe(true))
})
