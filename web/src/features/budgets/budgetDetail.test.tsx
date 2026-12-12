import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser, fixtureWireBudget as wireBudget } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useBudget, useSetLimit, usePlanSetLimit, useMoveBudgetFolder, canUpdateLimits, canEditBudget, canEditStructure, canDeleteEnvelope } from './queries'
import { useBudgetPeriodStore } from './budgetStore'
import type { BudgetDto, BudgetMetaDto } from '@/api/dto/budget'

const userWithBudget = {
  ...fixtureUser,
  options: fixtureUser.options.map((o) => (o.name === 'budget' ? { ...o, value: 'b1' } : o)),
}

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  useBudgetPeriodStore.setState({ selectedDate: '2026-07-01', unfoldedElements: {}, foldBudgetId: null })
})

it('fetches the default budget for the selected period and resets folds on budget switch', async () => {
  let requested = ''
  server.use(
    ...coreHandlers({ user: userWithBudget }),
    http.get('*/api/v1/budget/get-budget', ({ request }) => {
      requested = request.url
      return HttpResponse.json({ success: true, message: '', data: { item: wireBudget } })
    }),
  )
  useBudgetPeriodStore.setState({ foldBudgetId: 'other-budget', unfoldedElements: { x: true } })
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBudget(), { wrapper })
  await waitFor(() => expect(result.current.data).toBeTruthy())
  expect(requested).toContain('id=b1')
  expect(requested).toContain('date=2026-07-01')
  // fold map reset because the budget id changed
  expect(useBudgetPeriodStore.getState().unfoldedElements).toEqual({})
  expect(useBudgetPeriodStore.getState().foldBudgetId).toBe('b1')
})

it('no default budget -> data null with no budget request', async () => {
  let hits = 0
  server.use(
    ...coreHandlers(),
    http.get('*/api/v1/budget/get-budget', () => {
      hits++
      return HttpResponse.json({ success: true, message: '', data: { item: wireBudget } })
    }),
  )
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useBudget(), { wrapper })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(result.current.data).toBeNull()
  expect(hits).toBe(0)
})

it('set-limit patches budgeted optimistically and rolls back on error', async () => {
  server.use(
    http.post('*/api/v1/budget/set-limit', () =>
      HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  const key = [...queryKeys.budget, 'b1', '2026-07-01']
  const initial = { ...wireBudget } as unknown as BudgetDto
  queryClient.setQueryData(key, initial)

  const { result } = renderHook(() => useSetLimit(), { wrapper })
  result.current.mutate({ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: '999' })
  await waitFor(() => {
    const cached = queryClient.getQueryData<BudgetDto>(key)!
    expect(cached.structure.elements[0].budgeted === '999' || result.current.isError).toBe(true)
  })
  await waitFor(() => expect(result.current.isError).toBe(true))
  // rolled back
  const cached = queryClient.getQueryData<BudgetDto>(key)!
  expect(cached.structure.elements[0].budgeted).toBe('200')
})

it('a saved limit records the onboarding plan step once, in both views', async () => {
  const posts: unknown[] = []
  server.use(
    http.post('*/api/v1/budget/set-limit', () => HttpResponse.json({ success: true, message: '', data: {} })),
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const body = (await request.json()) as { value: string }
      posts.push(body)
      return HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value: body.value } : o)) } } })
    }),
  )
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value: '!import' } : o)) })
  const { result } = renderHook(() => ({ budget: useSetLimit(), plan: usePlanSetLimit(['plan-key']) }), { wrapper })
  await result.current.budget.mutateAsync({ budgetId: 'b1', elementId: 'cat-food', period: '2026-07-01', amount: '10' })
  await result.current.plan.mutateAsync({ budgetId: 'b1', elementId: 'cat-food', period: '2026-08-01', amount: '10', monthIndex: 1 })
  await waitFor(() => expect(posts).toEqual([{ value: '!import,plan' }]))
})

it('order-folders patches folder positions optimistically and rolls back on error', async () => {
  server.use(
    http.post('*/api/v1/budget/order-folder-list', () =>
      HttpResponse.json({ success: false, message: 'nope', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const { queryClient, wrapper } = makeWrapper()
  const key = [...queryKeys.budget, 'b1', '2026-07-01']
  const twoFolders = {
    ...wireBudget,
    structure: { ...wireBudget.structure, folders: [{ id: 'bf1', name: 'Essentials', position: 0 }, { id: 'bf2', name: 'Fun', position: 1 }] },
  } as unknown as BudgetDto
  queryClient.setQueryData(key, twoFolders)

  const { result } = renderHook(() => useMoveBudgetFolder(), { wrapper })
  result.current.mutate({ budgetId: 'b1', id: 'bf1', afterId: 'bf2' })
  await waitFor(() => {
    const cached = queryClient.getQueryData<BudgetDto>(key)!
    expect(cached.structure.folders.find((f) => f.id === 'bf1')?.position === 1 || result.current.isError).toBe(true)
  })
  await waitFor(() => expect(result.current.isError).toBe(true))
  // rolled back
  const cached = queryClient.getQueryData<BudgetDto>(key)!
  expect(cached.structure.folders.find((f) => f.id === 'bf1')?.position).toBe(0)
})

it('canEditBudget mirrors backend canUpdate: owner|admin|user yes, guest/pending/stranger no', () => {
  const withRole = (role: string, isAccepted: 0 | 1 = 1) =>
    ({
      ...wireBudget.meta,
      access: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role, isAccepted }],
    }) as unknown as BudgetMetaDto
  expect(canEditBudget(withRole('owner'), 'u1')).toBe(true)
  expect(canEditBudget(withRole('admin'), 'u1')).toBe(true)
  expect(canEditBudget(withRole('user'), 'u1')).toBe(true)
  expect(canEditBudget(withRole('guest'), 'u1')).toBe(false)
  expect(canEditBudget(withRole('user', 0), 'u1')).toBe(false)
  expect(canEditBudget(withRole('user'), 'stranger')).toBe(false)
  // the structure (folders, envelopes, moves) is the owner's and admins', like the server's
  // canConfigure: a user-role partner plans amounts only
  expect(canEditStructure(withRole('admin'), 'u1')).toBe(true)
  expect(canEditStructure(withRole('user'), 'u1')).toBe(false)
  expect(canEditStructure(withRole('guest'), 'u1')).toBe(false)
  expect(canDeleteEnvelope(withRole('user'), 'u1')).toBe(false)
})

it('canUpdateLimits requires an accepted editing role and the period at/after start', () => {
  const meta = wireBudget.meta as unknown as BudgetMetaDto
  expect(canUpdateLimits(meta, 'u1', '2026-07-01')).toBe(true)
  expect(canUpdateLimits(meta, 'u1', '2025-12-01')).toBe(false)
  expect(canUpdateLimits(meta, 'stranger', '2026-07-01')).toBe(false)
  const ended = { ...meta, endedAt: '2026-08-01 00:00:00' }
  expect(canUpdateLimits(ended, 'u1', '2026-08-01')).toBe(true)
  expect(canUpdateLimits(ended, 'u1', '2026-09-01')).toBe(false)
})
