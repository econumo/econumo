import { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { UserOptions } from '@/api/dto/user'
import { placeholderIcon } from '@/lib/icons'
import { ICON_REFRESH_DELAY_MS, scheduleIconRefresh } from './refresh'

function client(user: unknown = { id: 'u1', accessLevel: 'full', options: [] }) {
  const queryClient = new QueryClient()
  queryClient.setQueryData(queryKeys.user, user)
  const invalidated: unknown[] = []
  vi.spyOn(queryClient, 'invalidateQueries').mockImplementation(async (filters) => {
    invalidated.push(filters?.queryKey)
  })
  return { queryClient, invalidated }
}

beforeEach(() => {
  vi.useFakeTimers()
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
})

afterEach(() => {
  vi.useRealTimers()
  window.econumoConfig = {}
})

it('refetches the list once, 15 s after an item was created on the placeholder', () => {
  expect(ICON_REFRESH_DELAY_MS).toBe(15_000)
  const { queryClient, invalidated } = client()
  scheduleIconRefresh(queryClient, 'category', placeholderIcon)
  vi.advanceTimersByTime(ICON_REFRESH_DELAY_MS - 1)
  expect(invalidated).toEqual([])
  vi.advanceTimersByTime(1)
  expect(invalidated).toContainEqual(queryKeys.categories)
  const count = invalidated.length
  vi.advanceTimersByTime(ICON_REFRESH_DELAY_MS * 4)
  expect(invalidated).toHaveLength(count)
})

it.each([
  ['account', queryKeys.accounts],
  ['envelope', queryKeys.budget],
] as const)('refetches what shows a new %s', (kind, key) => {
  const { queryClient, invalidated } = client()
  scheduleIconRefresh(queryClient, kind, placeholderIcon)
  vi.advanceTimersByTime(ICON_REFRESH_DELAY_MS)
  expect(invalidated).toContainEqual(key)
})

it('waits for nothing when the item has an icon, the server has no decision model or the user has icons off', () => {
  for (const [setup, icon] of [
    [() => client(), 'home'],
    [() => { window.econumoConfig = { AI_ENABLED: true }; return client() }, placeholderIcon],
    [() => client({ id: 'u1', accessLevel: 'full', options: [{ name: UserOptions.AI_SUGGEST_ICONS, value: '0' }] }), placeholderIcon],
    [() => client({ id: 'u1', accessLevel: 'full', options: [{ name: UserOptions.AI, value: '0' }] }), placeholderIcon],
    [() => client({ id: 'u1', accessLevel: 'readonly', options: [] }), placeholderIcon],
  ] as const) {
    window.econumoConfig = { AI_DECISIONS_ENABLED: true }
    const { queryClient, invalidated } = setup()
    scheduleIconRefresh(queryClient, 'category', icon)
    vi.advanceTimersByTime(ICON_REFRESH_DELAY_MS)
    expect(invalidated).toEqual([])
  }
})

it('a sign-out or another user meanwhile cancels it', () => {
  const { queryClient, invalidated } = client()
  scheduleIconRefresh(queryClient, 'category', placeholderIcon)
  queryClient.setQueryData(queryKeys.user, { id: 'u2', accessLevel: 'full', options: [] })
  vi.advanceTimersByTime(ICON_REFRESH_DELAY_MS)
  expect(invalidated).toEqual([])
})
