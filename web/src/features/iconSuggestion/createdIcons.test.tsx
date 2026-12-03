import { renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import type { CategoryDto } from '@/api/dto/category'
import { useCreateCategory } from '@/features/classifications/queries'
import { useCreateAccount } from '@/features/accounts/queries'
import { useCreateEnvelope } from '@/features/budgets/queries'
import { placeholderIcon } from '@/lib/icons'
import { removeToken, setToken } from '@/lib/storage'
import { scheduleIconRefresh } from './refresh'

vi.mock('./refresh', () => ({ scheduleIconRefresh: vi.fn() }))

const category: CategoryDto = {
  id: 'cat-new', ownerUserId: 'u1', name: 'Mortgage', position: 9, type: 'expense', icon: placeholderIcon, isArchived: 0,
  createdAt: '2026-11-30 10:00:00', updatedAt: '2026-11-30 10:00:00',
} as CategoryDto

let asked: number

function wrap() {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })
  queryClient.setQueryData<CategoryDto[]>(queryKeys.categories, [])
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return { queryClient, wrapper }
}

beforeEach(() => {
  setToken('token', 'u1')
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  vi.mocked(scheduleIconRefresh).mockClear()
  asked = 0
  server.use(
    http.post('*/api/v1/category/create-category', async ({ request }) => {
      const body = (await request.json()) as { icon?: string }
      return HttpResponse.json({ success: true, message: '', data: { item: { ...category, icon: body.icon ?? placeholderIcon } } })
    }),
    http.get('*/api/v1/onboarding/suggest-icon', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { icon: 'house' } })
    }),
  )
})

afterEach(() => {
  window.econumoConfig = {}
  removeToken()
})

// The server picks the icon of an item created on the placeholder; the client only looks again.
it('an inline category create asks for no icon itself and looks for the server’s one later', async () => {
  const { queryClient, wrapper } = wrap()
  const { result } = renderHook(() => useCreateCategory(), { wrapper })
  await result.current.mutateAsync({ name: 'Mortgage', type: 'expense' })
  expect(scheduleIconRefresh).toHaveBeenCalledWith(queryClient, 'category', placeholderIcon)
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(asked).toBe(0)
})

it('a category found by name is no create and schedules nothing', async () => {
  const { queryClient, wrapper } = wrap()
  queryClient.setQueryData<CategoryDto[]>(queryKeys.categories, [category])
  const { result } = renderHook(() => useCreateCategory(), { wrapper })
  await result.current.mutateAsync({ name: 'mortgage', type: 'expense' })
  expect(scheduleIconRefresh).not.toHaveBeenCalled()
})

it('an account create hands its icon to the refresh', async () => {
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: true, message: '', data: { item: { id: 'a1', folderId: 'f1', icon: placeholderIcon, name: 'Visa' }, transaction: null } }),
    ),
  )
  const { queryClient, wrapper } = wrap()
  const { result } = renderHook(() => useCreateAccount(), { wrapper })
  await result.current.mutateAsync({ id: 'op', name: 'Visa', currencyId: 'c1', balance: '0', icon: placeholderIcon, folderId: 'f1' })
  expect(scheduleIconRefresh).toHaveBeenCalledWith(queryClient, 'account', placeholderIcon)
})

it('an envelope create hands its icon to the refresh', async () => {
  server.use(
    http.post('*/api/v1/budget/create-envelope', () =>
      HttpResponse.json({ success: true, message: '', data: { item: { id: 'e1', icon: placeholderIcon, name: 'Food' } } }),
    ),
  )
  const { queryClient, wrapper } = wrap()
  const { result } = renderHook(() => useCreateEnvelope(), { wrapper })
  await result.current.mutateAsync({ budgetId: 'b1', id: 'e1', name: 'Food', icon: placeholderIcon, currencyId: 'c1', folderId: null, categories: [] })
  expect(scheduleIconRefresh).toHaveBeenCalledWith(queryClient, 'envelope', placeholderIcon)
})
