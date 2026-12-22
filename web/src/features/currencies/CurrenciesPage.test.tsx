import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureDeRecipe, fixtureUser, fixtureUsd, fixtureEur, userWithRecipe } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { formatDate, formatShortDay } from '@/lib/datetime'
import { CurrenciesPage } from './CurrenciesPage'

const fixturePts = { id: 'cur-pts', code: 'PTS', name: 'Points', symbol: 'pt', fractionDigits: 0, scope: 'own', isHidden: 0, isDeleted: 0 }
const fixtureGbp = { id: 'cur-gbp', code: 'GBP', name: 'Pound', symbol: '£', fractionDigits: 2, scope: 'global', isHidden: 1, isDeleted: 0 }

const defaultRates = [
  { currencyId: 'cur-usd', baseCurrencyId: 'cur-usd', rate: '1', updatedAt: '2026-07-01 00:00:00' },
  { currencyId: 'cur-eur', baseCurrencyId: 'cur-usd', rate: '0.9', updatedAt: '2026-07-01 00:00:00' },
  { currencyId: 'cur-pts', baseCurrencyId: 'cur-usd', rate: '3.5', updatedAt: '2026-07-01 00:00:00' },
]

function mockViewport(compact = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('max-width') ? compact : false,
    media: q,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter([{ path: '/x', element: <CurrenciesPage /> }], { initialEntries: ['/x'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixturePts, fixtureGbp],
      rates: defaultRates,
    }),
  )
  mockViewport()
})

it('renders My currencies and Econumo currencies sections; an own custom with a rate shows it by symbol in place of its code', async () => {
  renderPage()
  expect(await screen.findByText('My currencies')).toBeInTheDocument()
  // The user-vs-global note is always visible, like the recurring page's.
  expect(screen.getByText(/Econumo currencies are available to everyone on this server/)).toBeInTheDocument()
  expect(screen.getByText('Econumo currencies')).toBeInTheDocument()
  expect(await screen.findByText('Points')).toBeInTheDocument()
  // both sides are amounts: the symbol is each one's label, placed by the number format
  expect(screen.getByText('$1 = pt 3.5')).toBeInTheDocument()
  expect(screen.queryByText('PTS · pt')).toBeNull()
  expect(screen.getByText('USD · base currency')).toBeInTheDocument()
})

it('writes the rate caption in the stored number format, the rate with its own digits', async () => {
  server.use(...coreHandlers({
    currencies: [fixtureUsd, fixtureEur, fixturePts, fixtureGbp],
    rates: [...defaultRates.slice(0, 2), { ...defaultRates[2], rate: '1234.56789' }],
    user: userWithRecipe(fixtureDeRecipe),
  }))
  renderPage()
  expect(await screen.findByText('1 $ = 1.234,56789 pt')).toBeInTheDocument()
})

it('create flow: uppercased code posted with no id, list invalidated', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/currency/create-currency', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: { id: 'cur-new', code: body.code, name: body.name, symbol: 'pt', fractionDigits: 0, scope: 'own', isHidden: 0 } },
      })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: /Create currency/ }))
  await user.type(await screen.findByLabelText('Code *'), 'pts2')
  await user.type(screen.getByLabelText('Name *'), 'Second Points')
  await user.type(screen.getByLabelText('Exchange rate *'), '3.5')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body).not.toHaveProperty('id')
  expect(body!.code).toBe('PTS')
  expect(body!.name).toBe('Second Points')
  expect(body!.rate).toBe('3.5')
  await waitFor(() => expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: queryKeys.currencies }))
})

it('does not list a deleted own currency', async () => {
  server.use(...coreHandlers({ currencies: [fixtureUsd, { ...fixturePts, isDeleted: 1 }], rates: defaultRates }))
  renderPage()
  expect(await screen.findByText('US Dollar')).toBeInTheDocument()
  expect(screen.queryByText('Points')).not.toBeInTheDocument()
})

it('gives own customs no enable/disable switch', async () => {
  renderPage()
  await screen.findByText('Points')
  expect(screen.queryByLabelText('enable Points')).not.toBeInTheDocument()
  // Globals keep theirs.
  expect(screen.getByLabelText('enable Euro')).toBeInTheDocument()
})

it('delete flow surfaces server refusal text', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/currency/delete-currency', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(
        { success: false, message: 'Currency is in use and cannot be deleted', code: 400, errors: {} },
        { status: 400 },
      )
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: 'actions Points' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  await screen.findByText('Delete currency?')
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(body).toEqual({ id: 'cur-pts' }))
  expect(await screen.findByText('Currency is in use and cannot be deleted')).toBeInTheDocument()
})

it('hide/show switch on globals posts hide-currency / show-currency', async () => {
  let hideBody: unknown
  let showBody: unknown
  server.use(
    http.post('*/api/v1/currency/hide-currency', async ({ request }) => {
      hideBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
    http.post('*/api/v1/currency/show-currency', async ({ request }) => {
      showBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Euro')
  // EUR is visible (isHidden 0), not base, not profile currency -> togglable, hides it
  await user.click(screen.getByRole('switch', { name: 'enable Euro' }))
  await waitFor(() => expect(hideBody).toEqual({ id: 'cur-eur' }))
  // GBP starts hidden -> toggling shows it
  await user.click(screen.getByRole('switch', { name: 'enable Pound' }))
  await waitFor(() => expect(showBody).toEqual({ id: 'cur-gbp' }))
})

it("base currency row's visibility switch is disabled", async () => {
  renderPage()
  await screen.findByText('US Dollar')
  const sw = screen.getByRole('switch', { name: 'enable US Dollar' })
  expect(sw).toBeDisabled()
  expect(sw).toHaveAttribute('title', 'The base currency is always enabled')
})

it("profile currency row's visibility switch is disabled", async () => {
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixturePts, fixtureGbp],
      rates: defaultRates,
      user: { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'currency_id' ? { ...o, value: 'cur-eur' } : o)) },
    }),
  )
  renderPage()
  await screen.findByText('Euro')
  const sw = screen.getByRole('switch', { name: 'enable Euro' })
  expect(sw).toBeDisabled()
  expect(sw).toHaveAttribute('title', 'Your profile currency is always enabled')
})

it('edit dialog prefills the fixed rate and posts it with update-currency', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/currency/update-currency', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: 'actions Points' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  const rateInput = await screen.findByLabelText('Exchange rate *')
  // prefilled from the rates query (cur-pts fixed rate 3.5)
  expect(rateInput).toHaveValue('3.5')
  await user.clear(rateInput)
  await user.type(rateInput, '20')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body).toEqual({ id: 'cur-pts', name: 'Points', symbol: 'pt', fractionDigits: 0, rate: '20' })
  // the fixed rate rides update-currency: BOTH the list and the rates view refresh
  await waitFor(() => expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: queryKeys.currencyRates }))
})

it('own rows get a kebab with Edit / Delete; global rows get a kebab with only Enable/Disable', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: 'actions Points' }))
  const ownMenu = await screen.findByRole('menu')
  expect(within(ownMenu).getByRole('menuitem', { name: 'Edit' })).toBeInTheDocument()
  expect(within(ownMenu).queryByRole('menuitem', { name: 'Set exchange rate' })).toBeNull()
  expect(within(ownMenu).getByRole('menuitem', { name: 'Delete' })).toBeInTheDocument()
  await user.keyboard('{Escape}')

  // Pound is hidden -> its single menu action reads Enable; no Edit/Delete.
  await user.click(screen.getByRole('button', { name: 'actions Pound' }))
  const globalMenu = await screen.findByRole('menu')
  expect(within(globalMenu).getByRole('menuitem', { name: 'Enable' })).toBeInTheDocument()
  expect(within(globalMenu).queryByRole('menuitem', { name: 'Edit' })).toBeNull()
  expect(within(globalMenu).queryByRole('menuitem', { name: 'Delete' })).toBeNull()
})

it('the global kebab Disable action posts hide-currency; locked rows have it disabled', async () => {
  let hideBody: unknown
  server.use(
    http.post('*/api/v1/currency/hide-currency', async ({ request }) => {
      hideBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Euro')
  await user.click(screen.getByRole('button', { name: 'actions Euro' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Disable' }))
  await waitFor(() => expect(hideBody).toEqual({ id: 'cur-eur' }))

  // USD is base + profile currency: the action is present but disabled.
  await user.click(screen.getByRole('button', { name: 'actions US Dollar' }))
  const menu = await screen.findByRole('menu')
  expect(within(menu).getByRole('menuitem', { name: 'Disable' })).toHaveAttribute('aria-disabled', 'true')
})

it('compact: own rows sheet has Edit/Delete; global rows sheet has only Enable/Disable', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Points'))
  const sheet = await screen.findByRole('dialog')
  expect(within(sheet).getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(within(sheet).queryByRole('button', { name: 'Set exchange rate' })).toBeNull()
  expect(within(sheet).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  await user.click(screen.getByText('Pound'))
  const globalSheet = await screen.findByRole('dialog')
  expect(within(globalSheet).getByRole('button', { name: 'Enable' })).toBeInTheDocument()
  expect(within(globalSheet).queryByRole('button', { name: 'Edit' })).toBeNull()
  expect(within(globalSheet).queryByRole('button', { name: 'Delete' })).toBeNull()
})

it('no active-only filter: hidden currencies are always listed, Pound switch off', async () => {
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, { ...fixturePts, isHidden: 1 }, fixtureGbp],
      rates: defaultRates,
    }),
  )
  renderPage()
  expect(await screen.findByText('Points')).toBeInTheDocument()
  expect(screen.getByText('Pound')).toBeInTheDocument()
  expect(screen.getByRole('switch', { name: 'enable Pound' })).not.toBeChecked()
  expect(screen.queryByRole('switch', { name: 'Active only' })).toBeNull()
})

it('enabled globals sort above disabled ones, code order kept within each half; own customs carry no switch', async () => {
  server.use(
    ...coreHandlers({
      currencies: [
        fixtureUsd, // global, enabled
        fixtureGbp, // global, disabled
        fixtureEur, // global, enabled
        { ...fixturePts, id: 'cur-old', code: 'OLD', name: 'Old points', isHidden: 1 },
        fixturePts, // own, enabled
      ],
      rates: defaultRates,
    }),
  )
  renderPage()
  await screen.findByText('Points')
  const names = screen.getAllByRole('switch').map((sw) => sw.getAttribute('aria-label'))
  expect(names).toEqual([
    // Only globals carry a switch -- own customs have Delete as their one
    // lifecycle action, so Points and Old points contribute none, and the
    // enabled-first sort applies to the globals section alone.
    'enable US Dollar',
    'enable Euro',
    'enable Pound',
  ])
})

it('the base currency leads the globals section, ahead of enabled currencies earlier in code order', async () => {
  const fixtureAud = { ...fixtureGbp, id: 'cur-aud', code: 'AUD', name: 'Australian Dollar', isHidden: 0 }
  server.use(
    ...coreHandlers({
      currencies: [fixtureAud, fixtureEur, fixtureGbp, fixtureUsd],
      rates: [
        { currencyId: 'cur-eur', baseCurrencyId: 'cur-eur', rate: '1', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-usd', baseCurrencyId: 'cur-eur', rate: '1.1', updatedAt: '2026-07-01 00:00:00' },
      ],
    }),
  )
  renderPage()
  await screen.findByRole('switch', { name: 'enable Euro' })
  const names = screen.getAllByRole('switch').map((sw) => sw.getAttribute('aria-label'))
  expect(names).toEqual(['enable Euro', 'enable Australian Dollar', 'enable US Dollar', 'enable Pound'])
})

it('every global but the base shows its current rate; a currency without a rate shows none', async () => {
  const fixtureJpy = { ...fixtureGbp, id: 'cur-jpy', code: 'JPY', symbol: '¥', name: 'Yen', isHidden: 1 }
  const fixtureIdr = { ...fixtureGbp, id: 'cur-idr', code: 'IDR', symbol: 'Rp', name: 'Rupiah', isHidden: 1 }
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixtureGbp, fixtureJpy, fixtureIdr],
      rates: [
        { currencyId: 'cur-usd', baseCurrencyId: 'cur-idr', rate: '0.00006130', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-eur', baseCurrencyId: 'cur-idr', rate: '0.00005612', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-jpy', baseCurrencyId: 'cur-idr', rate: '0.00942857', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-idr', baseCurrencyId: 'cur-idr', rate: '1', updatedAt: '2026-07-01 00:00:00' },
      ],
    }),
  )
  renderPage()
  // a rate below 1 keeps 4 significant digits, trailing zeros dropped
  expect(await screen.findByText('Rp 1 = $0.0000613')).toBeInTheDocument()
  expect(screen.getByText('Rp 1 = €0.00005612')).toBeInTheDocument()
  expect(screen.getByText('Rp 1 = ¥0.009429')).toBeInTheDocument()
  expect(screen.getByText('IDR · base currency')).toBeInTheDocument()
  // no rate: the code line stays and no rate line is made up
  expect(screen.getByText('GBP')).toBeInTheDocument()
  expect(screen.queryByText(/= GBP/)).toBeNull()
})

it('a provider rate is rounded to 4 decimals with no zeros padded back', async () => {
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixtureGbp, { ...fixtureGbp, id: 'cur-jpy', code: 'JPY', symbol: '¥', name: 'Yen' }],
      rates: [
        { currencyId: 'cur-usd', baseCurrencyId: 'cur-usd', rate: '1', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-eur', baseCurrencyId: 'cur-usd', rate: '0.9', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-gbp', baseCurrencyId: 'cur-usd', rate: '1234.56789012', updatedAt: '2026-07-01 00:00:00' },
        { currencyId: 'cur-jpy', baseCurrencyId: 'cur-usd', rate: '0.04999999', updatedAt: '2026-07-01 00:00:00' },
      ],
    }),
  )
  renderPage()
  expect(await screen.findByText('$1 = £1,234.5679')).toBeInTheDocument()
  expect(screen.getByText('$1 = €0.9')).toBeInTheDocument()
  // rounding leaves no padded zeros behind
  expect(screen.getByText('$1 = ¥0.05')).toBeInTheDocument()
})

it('the rate is required: an empty rate blocks submit with a validation message', async () => {
  let called = false
  server.use(
    http.post('*/api/v1/currency/update-currency', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: 'actions Points' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  const rateInput = await screen.findByLabelText('Exchange rate *')
  await user.clear(rateInput)
  await user.click(screen.getByRole('button', { name: 'Update' }))
  expect(await screen.findAllByText('Required field')).not.toHaveLength(0)
  expect(called).toBe(false)
})

it("the globals section carries a 'Disable all' link that posts hide-all-currencies", async () => {
  let called = false
  server.use(
    http.post('*/api/v1/currency/hide-all-currencies', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Euro')
  await user.click(screen.getByRole('button', { name: 'Disable all' }))
  await waitFor(() => expect(called).toBe(true))
})

it("with every non-locked global disabled the link flips to 'Enable all' posting show-all-currencies", async () => {
  let called = false
  server.use(
    ...coreHandlers({
      // EUR hidden too: only the locked USD stays enabled -> Enable all
      currencies: [fixtureUsd, { ...fixtureEur, isHidden: 1 }, fixturePts, fixtureGbp],
      rates: defaultRates,
    }),
    http.post('*/api/v1/currency/show-all-currencies', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Euro')
  expect(screen.queryByRole('button', { name: 'Disable all' })).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Enable all' }))
  await waitFor(() => expect(called).toBe(true))
})

it('with no own currencies the globals section still carries the bulk link', async () => {
  server.use(
    ...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixtureGbp],
      rates: defaultRates,
    }),
  )
  renderPage()
  await screen.findByText('Euro')
  expect(screen.queryByText('My currencies')).toBeNull()
  expect(screen.getByRole('button', { name: 'Disable all' })).toBeInTheDocument()
})

it('the dialog frames the rate as a live equation and sizes fields compactly', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: /Create currency/ }))
  // Equation prefix uses the instance base; the suffix tracks the typed code.
  expect(await screen.findByText('1 USD =')).toBeInTheDocument()
  await user.type(screen.getByLabelText('Code *'), 'pts')
  expect(screen.getByText('PTS', { selector: 'span' })).toBeInTheDocument()
  // Decimal places is a 0-8 slider defaulting to 2.
  // { hidden: true } skips the a11y-visibility computation: jsdom 30 crashes
  // resolving the Radix slider's font-size in getComputedStyle.
  const slider = screen.getByRole('slider', { hidden: true })
  expect(slider).toHaveAttribute('aria-valuenow', '2')
  expect(slider).toHaveAttribute('aria-valuemax', '8')
  // one tick dot per selectable value, 0 through 8
  expect(document.querySelectorAll('[data-slot="slider-tick"]')).toHaveLength(9)
})

it('the decimal-places slider prefills in edit mode and rides the update', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/currency/update-currency', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: 'actions Points' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  const slider = await screen.findByRole('slider', { hidden: true })
  expect(slider).toHaveAttribute('aria-valuenow', '0') // PTS has 0 decimals
  slider.focus()
  await user.keyboard('{ArrowRight}{ArrowRight}{ArrowRight}')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.fractionDigits).toBe(3)
})

it('a server refusal on create shows INSIDE the dialog, not behind it', async () => {
  server.use(
    http.post('*/api/v1/currency/create-currency', () =>
      HttpResponse.json(
        { success: false, message: 'Form validation error', code: 400, errors: { code: ['Currency already exists'] } },
        { status: 400 },
      ),
    ),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByText('Points')
  await user.click(screen.getByRole('button', { name: /Create currency/ }))
  await user.type(await screen.findByLabelText('Code *'), 'PTS')
  await user.type(screen.getByLabelText('Name *'), 'Duplicate points')
  await user.type(screen.getByLabelText('Exchange rate *'), '2')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  const dialog = await screen.findByRole('dialog')
  expect(await within(dialog).findByText('Currency already exists')).toBeInTheDocument()
})

it('offline: creating a currency is disabled', async () => {
  renderPage()
  await screen.findByText('Points')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getAllByRole('button', { name: /Create/ })[0]).toBeDisabled()
})

describe('rates source line', () => {
  it.each([
    ['frankfurter', 'Frankfurter', 'https://frankfurter.dev'],
    ['ecb', 'European Central Bank', 'https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html'],
    ['openexchangerates', 'Open Exchange Rates', 'https://openexchangerates.org'],
  ])('%s: names the source and links to it in a new tab', async (provider, name, href) => {
    window.econumoConfig = { RATES_PROVIDER: provider }
    renderPage()
    const link = await screen.findByRole('link', { name })
    expect(link).toHaveAttribute('href', href)
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'))
    expect(link.closest('p')).toHaveTextContent(`Exchange rates: ${name}`)
  })

  it('adds the day the provider rates were last updated, whatever a custom currency or the base row is dated', async () => {
    window.econumoConfig = { RATES_PROVIDER: 'frankfurter' }
    server.use(...coreHandlers({
      currencies: [fixtureUsd, fixtureEur, fixturePts, fixtureGbp],
      rates: [
        { ...defaultRates[0], updatedAt: '2026-07-09 00:00:00' },
        { ...defaultRates[1], updatedAt: '2026-07-01 00:00:00' },
        { ...defaultRates[2], updatedAt: '2026-07-09 10:00:00' },
        { currencyId: 'cur-gbp', baseCurrencyId: 'cur-usd', rate: '0.8', updatedAt: '2026-07-03 00:00:00' },
      ],
    }))
    renderPage()
    expect(await screen.findByText(/Exchange rates:/)).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Frankfurter' }).closest('p')).toHaveTextContent(
        /^Exchange rates: Frankfurter, last updated Jul 3, 2026$/,
      ),
    )
  })

  it('never names a day after today: the wire day is UTC', async () => {
    window.econumoConfig = { RATES_PROVIDER: 'frankfurter' }
    const tomorrow = new Date()
    tomorrow.setDate(tomorrow.getDate() + 1)
    server.use(...coreHandlers({
      currencies: [fixtureUsd, fixtureEur],
      rates: [{ ...defaultRates[1], updatedAt: `${formatDate(tomorrow)} 00:00:00` }],
    }))
    renderPage()
    const today = formatShortDay(formatDate(new Date()), 'en')
    expect(await screen.findByText(new RegExp(`last updated ${today}$`))).toBeInTheDocument()
  })

  it('names only the source while no provider rate is stored', async () => {
    window.econumoConfig = { RATES_PROVIDER: 'frankfurter' }
    server.use(...coreHandlers({ currencies: [fixtureUsd, fixturePts], rates: [defaultRates[0], defaultRates[2]] }))
    renderPage()
    expect(await screen.findByText('$1 = pt 3.5')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Frankfurter' }).closest('p')).toHaveTextContent(/^Exchange rates: Frankfurter$/)
  })

  it('renders nothing when the server downloads no rates', async () => {
    window.econumoConfig = { RATES_PROVIDER: '' }
    renderPage()
    expect(await screen.findByText('My currencies')).toBeInTheDocument()
    expect(screen.queryByText(/Exchange rates:/)).not.toBeInTheDocument()
  })

  it('renders nothing when the key is missing', async () => {
    renderPage()
    expect(await screen.findByText('My currencies')).toBeInTheDocument()
    expect(screen.queryByText(/Exchange rates:/)).not.toBeInTheDocument()
  })

  it('compact: the line still shows', async () => {
    mockViewport(true)
    window.econumoConfig = { RATES_PROVIDER: 'ecb' }
    renderPage()
    expect(await screen.findByRole('link', { name: 'European Central Bank' })).toBeInTheDocument()
  })

  it('shows the source next to a server refusal', async () => {
    window.econumoConfig = { RATES_PROVIDER: 'frankfurter' }
    server.use(
      http.post('*/api/v1/currency/hide-currency', () =>
        HttpResponse.json({ success: false, message: 'Refused', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    renderPage()
    const user = userEvent.setup()
    await user.click(await screen.findByRole('switch', { name: 'enable Euro' }))
    expect(await screen.findByText('Refused')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Frankfurter' })).toBeInTheDocument()
  })
})
