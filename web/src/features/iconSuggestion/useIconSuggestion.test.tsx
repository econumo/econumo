import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useIconSuggestion, type IconSuggestionOptions } from './useIconSuggestion'

let asked: URLSearchParams[]

function serve(icon: (name: string) => string = () => 'house') {
  asked = []
  server.use(...coreHandlers())
  // added later, so it answers ahead of the core handlers
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
      const params = new URL(request.url).searchParams
      asked.push(params)
      return HttpResponse.json({ success: true, message: '', data: { icon: icon(params.get('name') ?? '') } })
    }),
  )
}

function renderSuggestion(initial: IconSuggestionOptions, user?: Omit<typeof fixtureUser, 'accessLevel'> & { accessLevel: 'full' | 'readonly' }) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (user) queryClient.setQueryData(queryKeys.user, user)
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return renderHook((opts: IconSuggestionOptions) => useIconSuggestion(opts), { initialProps: initial, wrapper })
}

// the debounce alone takes 600 ms
const eventually = (check: () => void) => waitFor(check, { timeout: 3000 })
const settle = (ms = 900) => new Promise((resolve) => setTimeout(resolve, ms))

beforeEach(() => {
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
})

afterEach(() => {
  window.econumoConfig = {}
  onlineManager.setOnline(true)
})

it('asks once the typing pauses, for the last name only', async () => {
  serve()
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Mo', type: 'expense', enabled: true })
  rerender({ kind: 'category', name: 'Mort', type: 'expense', enabled: true })
  rerender({ kind: 'category', name: ' Mortgage ', type: 'expense', enabled: true })
  expect(result.current).toBeNull()
  await eventually(() => expect(result.current).toBe('house'))
  expect(asked).toHaveLength(1)
  expect(Object.fromEntries(asked[0])).toEqual({ kind: 'category', name: 'Mortgage', type: 'expense' })
})

it('sends an account currency and answers each name from the session cache after the first time', async () => {
  serve((name) => (name === 'Cash' ? 'payments' : 'credit_card'))
  const { result, rerender } = renderSuggestion({ kind: 'account', name: 'Cash', currency: 'EUR', enabled: true })
  await eventually(() => expect(result.current).toBe('payments'))
  expect(asked[0].get('currency')).toBe('EUR')
  rerender({ kind: 'account', name: 'Revolut', currency: 'EUR', enabled: true })
  await eventually(() => expect(result.current).toBe('credit_card'))
  rerender({ kind: 'account', name: 'cash', currency: 'EUR', enabled: true })
  await eventually(() => expect(result.current).toBe('payments'))
  expect(asked).toHaveLength(2)
})

it('asks nothing for a short name, while disabled, offline, or without AI', async () => {
  serve()
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'M', enabled: true })
  await settle()
  rerender({ kind: 'category', name: 'Mortgage', enabled: false })
  await settle()
  onlineManager.setOnline(false)
  rerender({ kind: 'category', name: 'Mortgage', enabled: true })
  await settle()
  onlineManager.setOnline(true)
  window.econumoConfig = {}
  rerender({ kind: 'category', name: 'Rent', enabled: true })
  await settle()
  expect(asked).toHaveLength(0)
  expect(result.current).toBeNull()
})

it('asks nothing when only the chat model is configured', async () => {
  serve()
  window.econumoConfig = { AI_ENABLED: true }
  const { result } = renderSuggestion({ kind: 'category', name: 'Mortgage', enabled: true })
  await settle()
  expect(asked).toHaveLength(0)
  expect(result.current).toBeNull()
})

it('asks nothing while the user has turned AI off', async () => {
  serve()
  const optedOut = { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai', value: '0' }] }
  const { result } = renderSuggestion({ kind: 'category', name: 'Mortgage', enabled: true }, optedOut)
  await settle()
  expect(asked).toHaveLength(0)
  expect(result.current).toBeNull()
})

it('asks nothing for a readonly user, whose AI option is still on', async () => {
  serve()
  const readonly = { ...fixtureUser, accessLevel: 'readonly' as const }
  const { result } = renderSuggestion({ kind: 'category', name: 'Mortgage', enabled: true }, readonly)
  await settle()
  expect(asked).toHaveLength(0)
  expect(result.current).toBeNull()
})

it('an empty answer is remembered: the same name asks nothing again, whatever the icons to avoid', async () => {
  serve(() => '')
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Misc', enabled: true })
  await eventually(() => expect(asked).toHaveLength(1))
  await settle(100)
  expect(result.current).toBeNull()
  rerender({ kind: 'category', name: 'Other', enabled: true })
  await eventually(() => expect(asked).toHaveLength(2))
  rerender({ kind: 'category', name: 'Misc', enabled: true })
  await settle()
  rerender({ kind: 'category', name: 'Misc', enabled: true, exclude: ['home'] })
  await settle()
  expect(asked).toHaveLength(2)
  expect(result.current).toBeNull()
})

// Every icon the Categories step applies changes the other rows' lists: rows without a
// suggestion must not ask again each time.
it('rows whose lists keep changing ask once per name', async () => {
  serve((name) => (name === 'Rent' ? 'house' : ''))
  const names = ['Rent', 'Misc', 'Other', 'Stuff']
  const rows = names.map((name) => renderSuggestion({ kind: 'category', name, type: 'expense', enabled: true }))
  await eventually(() => expect(asked).toHaveLength(names.length))
  let exclude: string[] = []
  for (const icon of ['car', 'star', 'coffee', 'gift', 'pets']) {
    exclude = [...exclude, icon]
    for (const [i, row] of rows.entries()) row.rerender({ kind: 'category', name: names[i], type: 'expense', enabled: true, exclude })
    await settle(700)
  }
  expect(asked).toHaveLength(names.length)
  expect(rows[0].result.current).toBe('house')
})

it('a remembered icon taken now is asked about again, and an empty answer then does not forget it', async () => {
  serve(() => (asked.length > 1 ? '' : 'house'))
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Rent', type: 'expense', enabled: true })
  await eventually(() => expect(result.current).toBe('house'))
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: ['house'] })
  await eventually(() => expect(asked).toHaveLength(2))
  await settle(100)
  expect(result.current).toBeNull()
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: [] })
  await eventually(() => expect(result.current).toBe('house'))
  expect(asked).toHaveLength(2)
})

it('sends the icons to avoid as one sorted, comma-joined list without the placeholder', async () => {
  serve()
  const { result } = renderSuggestion({ kind: 'category', name: 'Mortgage', type: 'expense', enabled: true, exclude: ['home', 'house', 'radio_button_unchecked', 'home', ''] })
  await eventually(() => expect(result.current).toBe('house'))
  expect(asked[0].get('exclude')).toBe('home,house')
})

it('sends no exclude when there is nothing to avoid', async () => {
  serve()
  const { result } = renderSuggestion({ kind: 'envelope', name: 'Holidays', enabled: true, exclude: ['radio_button_unchecked'] })
  await eventually(() => expect(result.current).toBe('house'))
  expect(asked[0].has('exclude')).toBe(false)
  expect(asked[0].get('kind')).toBe('envelope')
})

it('never returns a cached icon that is taken now, and asks again', async () => {
  serve((name) => (asked.length > 1 ? 'savings' : name === 'Rent' ? 'house' : 'x'))
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Rent', type: 'expense', enabled: true })
  await eventually(() => expect(result.current).toBe('house'))
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: ['house'] })
  await eventually(() => expect(result.current).toBe('savings'))
  expect(asked).toHaveLength(2)
  expect(asked[1].get('exclude')).toBe('house')
})

it('still answers from the cache when the cached icon is not taken', async () => {
  serve()
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Rent', type: 'expense', enabled: true })
  await eventually(() => expect(result.current).toBe('house'))
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: ['home'] })
  await eventually(() => expect(result.current).toBe('house'))
  expect(asked).toHaveLength(1)
})

it('keeps its answer while a changed exclude is pending, unless the answer is taken now', async () => {
  serve()
  const { result, rerender } = renderSuggestion({ kind: 'category', name: 'Rent', type: 'expense', enabled: true })
  await eventually(() => expect(result.current).toBe('house'))
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: ['home'] })
  expect(result.current).toBe('house')
  rerender({ kind: 'category', name: 'Rent', type: 'expense', enabled: true, exclude: ['home', 'house'] })
  expect(result.current).toBeNull()
  rerender({ kind: 'category', name: 'Mortgage', type: 'expense', enabled: true, exclude: ['home'] })
  expect(result.current).toBeNull()
})
