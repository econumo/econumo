import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import i18n from '@/app/i18n'
import type { CurrentUserDto } from '@/api/dto/user'
import { METRICS, trackEvent } from '@/lib/metrics'
import { applyRecipe } from '@/lib/numberFormat/apply'
import { currencyLabel, deriveRecipe, recipeJson, type NumberRecipe } from '@/lib/numberFormat/recipe'
import type { MoneyCurrency } from '@/lib/money'
import { CURATED_LOCALES } from '@/features/numberFormat/locales'
import { NumberFormatDialog } from './NumberFormatDialog'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const USD: MoneyCurrency = { symbol: '$', code: 'USD', fractionDigits: 2 }
const JPY: MoneyCurrency = { symbol: '¥', code: 'JPY', fractionDigits: 0 }

type Post = { recipe: NumberRecipe; onlyIfUnset: boolean }

function userWith(format: string | null): CurrentUserDto {
  const options = fixtureUser.options.filter((o) => o.name !== 'number_format')
  return { ...fixtureUser, hasPassword: true, options: format === null ? options : [...options, { name: 'number_format', value: format }] } as CurrentUserDto
}

function setup(opts: { stored?: NumberRecipe; currency?: MoneyCurrency } = {}) {
  const posts: Post[] = []
  server.use(
    http.post('*/api/v1/user/update-number-format', async ({ request }) => {
      const body = (await request.json()) as Post
      posts.push(body)
      return HttpResponse.json({ success: true, message: '', data: { user: userWith(recipeJson(body.recipe)) } })
    }),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
  queryClient.setQueryData(queryKeys.user, userWith(opts.stored ? recipeJson(opts.stored) : null))
  const onClose = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <NumberFormatDialog open onClose={onClose} currency={opts.currency ?? USD} />
    </QueryClientProvider>,
  )
  return { posts, onClose }
}

const sample = (tag: string, c: MoneyCurrency) => applyRecipe('1234.56', deriveRecipe(tag), currencyLabel(c.symbol, c.code), c.fractionDigits)

beforeEach(() => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn(),
  }))
})

afterEach(async () => {
  vi.mocked(trackEvent).mockClear()
  await act(() => i18n.changeLanguage('en'))
})

it('every option shows its own sample for the default currency', async () => {
  setup()
  const dialog = await screen.findByRole('dialog')
  const options = within(dialog).getAllByRole('option')
  expect(options.length).toBeGreaterThanOrEqual(CURATED_LOCALES.length)
  expect(within(dialog).getByRole('option', { name: /Germany/ }).textContent).toContain(sample('de-DE', USD))
  expect(within(dialog).getByRole('option', { name: /India \(English\)/ }).textContent).toContain(sample('en-IN', USD))
  expect(sample('de-DE', USD)).not.toBe(sample('en-US', USD))
})

it('a currency without decimals shows none', async () => {
  setup({ currency: JPY })
  const dialog = await screen.findByRole('dialog')
  const germany = within(dialog).getByRole('option', { name: /Germany/ })
  expect(germany.textContent).toContain(sample('de-DE', JPY))
  expect(germany.textContent).not.toMatch(/,\d/)
})

it('picking Switzerland (German) saves its recipe for good and fires the metric', async () => {
  const user = userEvent.setup()
  const { posts, onClose } = setup()
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('option', { name: /Switzerland \(German\)/ }))
  await waitFor(() => expect(posts).toHaveLength(1))
  expect(posts[0]).toEqual({ recipe: deriveRecipe('de-CH'), onlyIfUnset: false })
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NUMBER_FORMAT_CHANGE))
  expect(onClose).toHaveBeenCalled()
})

it('the current tag shows even when the curated list does not carry it', async () => {
  expect(CURATED_LOCALES).not.toContain('de-BE')
  setup({ stored: deriveRecipe('de-BE') })
  const dialog = await screen.findByRole('dialog')
  const current = within(dialog).getByRole('option', { name: /Belgium \(German\)/ })
  expect(current).toHaveAttribute('data-checked', 'true')
})

it('searches entry names in the UI language', async () => {
  await act(() => i18n.changeLanguage('de'))
  const user = userEvent.setup()
  setup()
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByRole('combobox'), 'schw')
  expect(within(dialog).getByRole('option', { name: /Schweiz \(Deutsch\)/ })).toBeInTheDocument()
  expect(within(dialog).queryByRole('option', { name: /Deutschland/ })).not.toBeInTheDocument()
})

it('going offline while the picker is open makes a choice send nothing', async () => {
  const user = userEvent.setup()
  const { posts } = setup()
  const dialog = await screen.findByRole('dialog')
  act(() => onlineManager.setOnline(false))
  try {
    await user.click(within(dialog).getByRole('option', { name: /Switzerland \(German\)/ }))
  } finally {
    act(() => onlineManager.setOnline(true))
  }
  await new Promise((r) => setTimeout(r, 50))
  expect(posts).toHaveLength(0)
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NUMBER_FORMAT_CHANGE)
})

it('every curated tag is unique and keeps its own tag when derived', () => {
  expect(new Set(CURATED_LOCALES).size).toBe(CURATED_LOCALES.length)
  expect(CURATED_LOCALES.filter((tag) => deriveRecipe(tag).locale !== tag)).toEqual([])
})
