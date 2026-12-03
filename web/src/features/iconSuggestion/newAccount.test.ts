import { QueryClient, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { queryKeys } from '@/app/queryKeys'
import { UserOptions } from '@/api/dto/user'
import { newAccountIconSuggester } from './newAccount'

let asked: URLSearchParams[]
let suggested: () => Promise<Response | string>

const codes: Record<string, string> = { c1: 'EUR' }
const currencyCode = (id: string) => codes[id] ?? null

function client(user?: unknown) {
  const queryClient = new QueryClient()
  if (user) queryClient.setQueryData(queryKeys.user, user)
  return queryClient
}

beforeEach(() => {
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  onlineManager.setOnline(true)
  asked = []
  suggested = async () => 'account_balance'
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', async ({ request }) => {
      asked.push(new URL(request.url).searchParams)
      const answer = await suggested()
      return typeof answer === 'string' ? HttpResponse.json({ success: true, message: '', data: { icon: answer } }) : answer
    }),
  )
})

afterEach(() => {
  window.econumoConfig = {}
  onlineManager.setOnline(true)
})

it('asks for an account icon by name and currency code, with nothing to avoid', async () => {
  const iconFor = newAccountIconSuggester(client(), currencyCode)
  expect(await iconFor!('Girokonto', 'c1')).toBe('account_balance')
  expect(asked).toHaveLength(1)
  expect(Object.fromEntries(asked[0])).toEqual({ kind: 'account', name: 'Girokonto', currency: 'EUR' })
})

it('asks nothing with AI decisions off, offline, or the user’s AI option off', () => {
  window.econumoConfig = { AI_ENABLED: true }
  expect(newAccountIconSuggester(client(), currencyCode)).toBeUndefined()
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  onlineManager.setOnline(false)
  expect(newAccountIconSuggester(client(), currencyCode)).toBeUndefined()
  onlineManager.setOnline(true)
  expect(newAccountIconSuggester(client({ id: 'u1', options: [{ name: UserOptions.AI, value: '0' }] }), currencyCode)).toBeUndefined()
  expect(newAccountIconSuggester(client({ id: 'u1', accessLevel: 'readonly', options: [] }), currencyCode)).toBeUndefined()
  expect(newAccountIconSuggester(client({ id: 'u1', options: [{ name: UserOptions.AI_SUGGEST_ICONS, value: '0' }] }), currencyCode)).toBeUndefined()
  expect(asked).toEqual([])
})

it('a failed suggestion is no icon', async () => {
  suggested = async () => HttpResponse.json({ success: false, message: 'down', code: 0 }, { status: 500 })
  expect(await newAccountIconSuggester(client(), currencyCode)!('Cash', 'c1')).toBe('')
})

it('a suggestion that takes too long is no icon', async () => {
  suggested = () => new Promise(() => undefined)
  vi.useFakeTimers({ shouldAdvanceTime: true })
  try {
    const answer = newAccountIconSuggester(client(), currencyCode)!('Cash', 'c1')
    await vi.waitFor(() => expect(asked).toHaveLength(1))
    await vi.advanceTimersByTimeAsync(11_000)
    expect(await answer).toBe('')
  } finally {
    vi.useRealTimers()
  }
})

it('keeps at most 4 suggestions in flight, and a queued one is not timed out while it waits', async () => {
  let inFlight = 0
  let peak = 0
  const releases: (() => void)[] = []
  suggested = () => {
    inFlight++
    peak = Math.max(peak, inFlight)
    return new Promise((resolve) =>
      releases.push(() => {
        inFlight--
        resolve('account_balance')
      }),
    )
  }
  vi.useFakeTimers({ shouldAdvanceTime: true })
  try {
    const iconFor = newAccountIconSuggester(client(), currencyCode)!
    const all = Array.from({ length: 8 }, (_unused, n) => iconFor(`Account ${n}`, 'c1'))
    await vi.waitFor(() => expect(asked).toHaveLength(4))
    await vi.advanceTimersByTimeAsync(9_000)
    expect(asked).toHaveLength(4)
    releases.splice(0).forEach((r) => r())
    await vi.waitFor(() => expect(asked).toHaveLength(8))
    // the queued four started 9 s ago on the clock, yet none has timed out
    await vi.advanceTimersByTimeAsync(5_000)
    releases.splice(0).forEach((r) => r())
    expect(await Promise.all(all)).toEqual(Array(8).fill('account_balance'))
    expect(peak).toBeLessThanOrEqual(4)
  } finally {
    vi.useRealTimers()
  }
})
