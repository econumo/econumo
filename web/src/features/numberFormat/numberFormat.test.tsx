import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { useUpdateName } from '@/features/user/queries'
import { resetUserCacheSession } from '@/features/user/userCache'
import { EN_US_RECIPE, recipeJson, type NumberRecipe } from '@/lib/numberFormat/recipe'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useNumberRecipe, useUpdateNumberFormat } from './useNumberFormat'
import { resetNumberFormatCapture, useCaptureNumberFormat } from './useCaptureNumberFormat'

vi.mock('sonner', async (importOriginal) => ({
  ...(await importOriginal<typeof import('sonner')>()),
  toast: Object.assign(vi.fn(), { error: vi.fn(), success: vi.fn() }),
}))

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const DE: NumberRecipe = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }
const RU: NumberRecipe = { locale: 'ru-RU', decimal: ',', group: ' ', groupSizes: [3], minGrouping: 2, symbol: 'after', space: true }

function userWith(format: string | null, name = fixtureUser.name): CurrentUserDto {
  const options = fixtureUser.options.filter((o) => o.name !== 'number_format')
  return { ...fixtureUser, name, hasPassword: true, options: format === null ? options : [...options, { name: 'number_format', value: format }] } as CurrentUserDto
}

const formatOf = (queryClient: QueryClient) =>
  queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.options.find((o) => o.name === 'number_format')?.value ?? null

type Post = { recipe: NumberRecipe; onlyIfUnset: boolean }

// A server that commits each format write on arrival and answers when the test releases it.
function formatServer(opts: { stored?: string | null; hold?: (body: Post, n: number) => boolean; fail?: (body: Post, n: number) => boolean } = {}) {
  const state = { stored: opts.stored ?? null, name: fixtureUser.name }
  const posts: Post[] = []
  const held: (() => void)[] = []
  const heldFetches: (() => void)[] = []
  let holdFetches = false
  server.use(
    http.post('*/api/v1/user/update-number-format', async ({ request }) => {
      const body = (await request.json()) as Post
      const n = posts.push(body) - 1
      if (opts.fail?.(body, n)) return HttpResponse.error()
      const keep = body.onlyIfUnset && state.stored !== null
      if (!keep) state.stored = recipeJson(body.recipe)
      const answer = userWith(state.stored, state.name)
      if (opts.hold?.(body, n)) await new Promise<void>((resolve) => held.push(resolve))
      return HttpResponse.json({ success: true, message: '', data: { user: answer } })
    }),
    http.post('*/api/v1/user/update-name', async ({ request }) => {
      state.name = ((await request.json()) as { name: string }).name
      return HttpResponse.json({ success: true, message: '', data: { user: userWith(state.stored, state.name) } })
    }),
    http.get('*/api/v1/user/get-user-data', async () => {
      const answer = userWith(state.stored, state.name)
      if (holdFetches) await new Promise<void>((resolve) => heldFetches.push(resolve))
      return HttpResponse.json({ success: true, message: '', data: { user: answer } })
    }),
  )
  return {
    state,
    posts,
    held,
    heldFetches,
    holdFetches: (on: boolean) => {
      holdFetches = on
    },
  }
}

function makeWrapper(initial: CurrentUserDto | undefined) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  if (initial) queryClient.setQueryData(queryKeys.user, initial)
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return { queryClient, wrapper }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  resetUserCacheSession()
  resetNumberFormatCapture()
  onlineManager.setOnline(true)
  vi.mocked(trackEvent).mockClear()
})

describe('capture', () => {
  it('posts the browser recipe once with onlyIfUnset when the option is absent and online', async () => {
    const srv = formatServer()
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    const { rerender } = renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE)))
    rerender()
    expect(srv.posts).toEqual([{ recipe: EN_US_RECIPE, onlyIfUnset: true }])
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NUMBER_FORMAT_CHANGE)
  })

  it('does not post when a valid option is stored', async () => {
    const srv = formatServer({ stored: recipeJson(DE) })
    const { wrapper } = makeWrapper(userWith(recipeJson(DE)))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toEqual([])
  })

  it('posts an invalid stored option over', async () => {
    const srv = formatServer({ stored: '{"locale":"x"}' })
    const { wrapper } = makeWrapper(userWith('{"locale":"x"}'))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.posts).toHaveLength(1))
  })

  it('offline, posts once after the online event', async () => {
    onlineManager.setOnline(false)
    const srv = formatServer()
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toEqual([])
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE)))
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toHaveLength(1)
  })

  it('a failed capture does not loop, even after the user refetch it triggers', async () => {
    const srv = formatServer({ fail: () => true })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    const fetched = vi.fn()
    queryClient.getQueryCache().subscribe((e) => {
      if (e.type === 'updated' && e.action.type === 'success') fetched()
    })
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(fetched).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 50))
    expect(srv.posts).toHaveLength(1)
  })

  it('a remount while the capture is in flight does not send again', async () => {
    const srv = formatServer({ hold: () => true })
    const { wrapper } = makeWrapper(userWith(null))
    const first = renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.posts).toHaveLength(1))
    first.unmount()
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toHaveLength(1)
  })

  it('a remount after a failed capture does not send again', async () => {
    const srv = formatServer({ fail: () => true })
    const { wrapper } = makeWrapper(userWith(null))
    const first = renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.posts).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 30))
    first.unmount()
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toHaveLength(1)
  })

  it('an online failure is retried exactly once on the next online event, and succeeds', async () => {
    const srv = formatServer({ fail: (_b, n) => n === 0 })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.posts).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 30))
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE)))
    act(() => {
      window.dispatchEvent(new Event('online'))
    })
    await new Promise((r) => setTimeout(r, 30))
    expect(srv.posts).toHaveLength(2)
  })
})

describe('cache rule', () => {
  it('late capture does not revert a pick', async () => {
    const srv = formatServer({ hold: (b) => b.onlyIfUnset })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.held).toHaveLength(1))
    const { result } = renderHook(() => useUpdateNumberFormat(), { wrapper })
    await act(() => result.current.mutateAsync(DE))
    expect(formatOf(queryClient)).toBe(recipeJson(DE))
    // the capture committed first on the server, so its answer carries the browser recipe
    srv.state.stored = recipeJson(DE)
    srv.held[0]()
    await new Promise((r) => setTimeout(r, 50))
    expect(formatOf(queryClient)).toBe(recipeJson(DE))
  })

  it('two overlapping picks committed out of order end on the value the server kept', async () => {
    const srv = formatServer({ hold: (_b, n) => n === 0 })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    const { result } = renderHook(() => ({ format: useUpdateNumberFormat(), recipe: useNumberRecipe() }), { wrapper })
    const first = result.current.format.mutateAsync(DE)
    await waitFor(() => expect(srv.held).toHaveLength(1))
    await act(() => result.current.format.mutateAsync(RU))
    expect(formatOf(queryClient)).toBe(recipeJson(RU))
    // the first pick reached the database last
    srv.state.stored = recipeJson(DE)
    srv.held[0]()
    await act(() => first)
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(DE)))
    expect(result.current.recipe).toEqual(DE)
  })

  it('a name save answering with an older format keeps the newer one', async () => {
    const srv = formatServer({ stored: recipeJson(RU) })
    const { queryClient, wrapper } = makeWrapper(userWith(recipeJson(RU)))
    const { result } = renderHook(() => ({ format: useUpdateNumberFormat(), name: useUpdateName() }), { wrapper })
    await act(() => result.current.format.mutateAsync(DE))
    // another device put RU back before the name save
    srv.state.stored = recipeJson(RU)
    await act(() => result.current.name.mutateAsync('Grace'))
    const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!
    expect(user.name).toBe('Grace')
    expect(formatOf(queryClient)).toBe(recipeJson(DE))
  })

  it('a failed manual save refetches the user and adopts the server recipe', async () => {
    formatServer({ stored: recipeJson(RU), fail: () => true })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    const { result } = renderHook(() => ({ format: useUpdateNumberFormat(), recipe: useNumberRecipe() }), { wrapper })
    await act(() => result.current.format.mutateAsync(DE).catch(() => undefined))
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(RU)))
    expect(result.current.recipe).toEqual(RU)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NUMBER_FORMAT_CHANGE)
  })

  it('a pick after a failed save is not overwritten by the recovery fetch that started earlier', async () => {
    const srv = formatServer({ stored: recipeJson(RU), fail: (_b, n) => n === 0 })
    const { queryClient, wrapper } = makeWrapper(userWith(recipeJson(RU)))
    const { result } = renderHook(() => ({ format: useUpdateNumberFormat(), recipe: useNumberRecipe() }), { wrapper })
    srv.holdFetches(true)
    await act(() => result.current.format.mutateAsync(DE).catch(() => undefined))
    await waitFor(() => expect(srv.heldFetches).toHaveLength(1))
    srv.holdFetches(false)
    await act(() => result.current.format.mutateAsync(EN_US_RECIPE))
    expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE))
    // the recovery fetch read the server before the pick
    srv.state.stored = recipeJson(RU)
    srv.heldFetches[0]()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.user)?.fetchStatus).toBe('idle'))
    expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE))
  })

  it('a rename followed by a late capture answer keeps the new name and the format', async () => {
    const srv = formatServer({ hold: (b) => b.onlyIfUnset })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    renderHook(() => useCaptureNumberFormat(), { wrapper })
    await waitFor(() => expect(srv.held).toHaveLength(1))
    const { result } = renderHook(() => useUpdateName(), { wrapper })
    await act(() => result.current.mutateAsync('Grace'))
    srv.held[0]()
    await waitFor(() => expect(formatOf(queryClient)).toBe(recipeJson(EN_US_RECIPE)))
    expect(queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!.name).toBe('Grace')
  })

  it('a format answer landing after a sign-out cleared the cache writes nothing', async () => {
    const srv = formatServer({ hold: () => true })
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    const { result } = renderHook(() => useUpdateNumberFormat(), { wrapper })
    const saved = result.current.mutateAsync(DE)
    await waitFor(() => expect(srv.held).toHaveLength(1))
    queryClient.removeQueries({ queryKey: queryKeys.user })
    srv.held[0]()
    await act(() => saved)
    expect(queryClient.getQueryData(queryKeys.user)).toBeUndefined()
  })

  it('a save the server refuses tells the user', async () => {
    server.use(http.post('*/api/v1/user/update-number-format', () => HttpResponse.json({ success: false, message: 'Bad recipe', code: 400, errors: {} }, { status: 400 })))
    const { wrapper } = makeWrapper(userWith(null))
    const { result } = renderHook(() => useUpdateNumberFormat(), { wrapper })
    await act(() => result.current.mutateAsync(DE).catch(() => undefined))
    expect(toast.error).toHaveBeenCalled()
  })

  it('fires NUMBER_FORMAT_CHANGE once after a manual save', async () => {
    formatServer()
    const { wrapper } = makeWrapper(userWith(null))
    const { result } = renderHook(() => useUpdateNumberFormat(), { wrapper })
    await act(() => result.current.mutateAsync(DE))
    expect(vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.NUMBER_FORMAT_CHANGE)).toHaveLength(1)
  })

  it('a manual save makes the low balance list read again: it carries the format', async () => {
    formatServer()
    const { queryClient, wrapper } = makeWrapper(userWith(null))
    queryClient.setQueryData(queryKeys.notifications, { items: [], numberFormat: null })
    const { result } = renderHook(() => useUpdateNumberFormat(), { wrapper })
    await act(() => result.current.mutateAsync(DE))
    expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(true)
  })
})

describe('useNumberRecipe', () => {
  it('returns the stored recipe', () => {
    const { wrapper } = makeWrapper(userWith(recipeJson(DE)))
    const { result } = renderHook(() => useNumberRecipe(), { wrapper })
    expect(result.current).toEqual(DE)
  })

  it('falls back to the browser recipe when the stored value is invalid', () => {
    const { wrapper } = makeWrapper(userWith('{"locale":"de-DE"}'))
    const { result } = renderHook(() => useNumberRecipe(), { wrapper })
    expect(result.current).toEqual(EN_US_RECIPE)
  })
})
