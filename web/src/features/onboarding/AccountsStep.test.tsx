import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import i18n from '@/app/i18n'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { http, HttpResponse } from 'msw'
import { fixtureAccounts, fixtureEur, fixtureUsd } from '@/test/fixtures'
import * as metrics from '@/lib/metrics'
import { AccountsStep, AccountsStepBody, type ExistingAccount } from './AccountsStep'
import { emptyDraft, loadDraft, saveDraft, type AccountRow } from './draft'
import { stepRoutes, userWith } from './onboardingRoutes.test-utils'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { EN_US_RECIPE, recipeJson } from '@/lib/numberFormat/recipe'
import { resetImportFinalizeMemory, useImportFinalizeStore } from './importFinalize'

// a new row's currency button, or an existing account's (named with its state and the account)
const CURRENCY = /^(Currency|Choose currency for .+|.+, currency for .+)$/

function renderStep(props: Partial<React.ComponentProps<typeof AccountsStep>> = {}, handlers: Parameters<typeof coreHandlers>[0] = {}) {
  server.use(...coreHandlers(handlers))
  const onContinue = vi.fn()
  const onSkip = vi.fn()
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <AccountsStep existing={[]} onContinue={onContinue} onSkip={onSkip} pending={false} {...props} />
    </QueryClientProvider>,
  )
  return { onContinue, onSkip, queryClient }
}

const nameInputs = () => screen.getAllByLabelText('Account name')
const balanceInputs = () => screen.getAllByLabelText('Balance')
const rowsEls = () => screen.getAllByTestId('account-row')
const addAccount = (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByRole('button', { name: 'Add account' }))
const removeRow = (user: ReturnType<typeof userEvent.setup>, i: number) => user.click(within(rowsEls()[i]).getByRole('button', { name: /^Remove/ }))

const mainChip = () => screen.getByRole('button', { name: /^Main currency/ })

async function ready() {
  // the default currency resolves once the currency list and profile load
  await waitFor(() => expect(mainChip()).toHaveAccessibleName(/^Main currency: [A-Z]{3}$/), { timeout: 3000 })
}

async function pickCurrency(user: ReturnType<typeof userEvent.setup>, rowIndex: number, code: string) {
  await user.click(screen.getAllByLabelText(CURRENCY)[rowIndex])
  await user.click(await screen.findByRole('option', { name: new RegExp(`^${code}`) }))
}

beforeEach(() => {
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('starts a user with no accounts on a prefilled Cash row: cash icon, blank balance, no savings switch', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  expect(nameInputs()).toHaveLength(1)
  expect(nameInputs()[0]).toHaveValue('Cash')
  expect(balanceInputs()[0]).toHaveValue('')
  expect(within(rowsEls()[0]).getByText('payments')).toBeInTheDocument()
  expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Account details' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0][0]).not.toHaveProperty('savings')
  expect(onContinue.mock.calls[0][0]).toEqual([expect.objectContaining({ name: 'Cash', balance: '', currencyId: 'cur-usd', icon: 'payments' })])
  expect(onContinue.mock.calls[0][2]).toBe('cur-usd')
})

it('the language guess picks the global currency of the guessed code over the user\'s own one', async () => {
  vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['de-DE'])
  const ownEur = { ...fixtureEur, id: 'own-eur', scope: 'own' as const }
  const user = userEvent.setup()
  const { onContinue } = renderStep({}, { currencies: [ownEur, fixtureEur, fixtureUsd] })
  await ready()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0]).toEqual([expect.objectContaining({ name: 'Cash', currencyId: fixtureEur.id })])
  vi.restoreAllMocks()
})

it('a number format capture landing while a row is typed keeps the typed values', async () => {
  const user = userEvent.setup()
  const { queryClient } = renderStep()
  await ready()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'Wallet')
  await user.type(balanceInputs()[0], '12')
  const cached = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!
  await act(async () => {
    writeUser(queryClient, { ...cached, options: [...cached.options, { name: 'number_format', value: recipeJson(EN_US_RECIPE) }] }, { format: beginUserWrite() })
    await new Promise((r) => setTimeout(r, 20))
  })
  expect(nameInputs()[0]).toHaveValue('Wallet')
  expect(balanceInputs()[0]).toHaveValue('12')
})

describe('in the UI language', () => {
  afterEach(async () => {
    await act(() => i18n.changeLanguage('en'))
  })

  it('re-labels the untouched Cash row on a language switch and submits the current label', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    await ready()
    await act(() => i18n.changeLanguage('de'))
    const name = screen.getByLabelText('Kontoname')
    expect(name).toHaveValue('Bargeld')
    expect(within(rowsEls()[0]).getByText('payments')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Speichern und weiter' }))
    expect(onContinue.mock.calls[0][0][0]).toMatchObject({ name: 'Bargeld', labelKey: 'onboarding.accounts.default_cash', icon: 'payments' })
  })

  it('keeps a renamed Cash row as typed after a language switch', async () => {
    const user = userEvent.setup()
    renderStep()
    await ready()
    await user.clear(nameInputs()[0])
    await user.type(nameInputs()[0], 'Wallet')
    await act(() => i18n.changeLanguage('de'))
    expect(screen.getByLabelText('Kontoname')).toHaveValue('Wallet')
  })

  it('a stored draft row with a label key reloads in the current language', async () => {
    await act(() => i18n.changeLanguage('de'))
    renderStep({ initialRows: [{ key: 'k1', name: 'Cash', labelKey: 'onboarding.accounts.default_cash', balance: '', currencyId: 'cur-eur', icon: 'payments' }] })
    expect(await screen.findByLabelText('Kontoname')).toHaveValue('Bargeld')
  })
})

it('gives no Cash row to a user who already has accounts', () => {
  renderStep({ existing: [{ id: 'a1', name: 'Wallet', icon: 'payments', balance: '5', currencyId: 'cur-eur' }] })
  expect(screen.queryByDisplayValue('Cash')).not.toBeInTheDocument()
})

it('gives no Cash row to a resumed draft with rows', () => {
  renderStep({ initialRows: [{ key: 'k1', name: 'Card', balance: '1', currencyId: 'cur-eur', icon: 'credit_card' }] })
  expect(screen.queryByDisplayValue('Cash')).not.toBeInTheDocument()
})

it('starts with one row and adds another with Add account', async () => {
  const user = userEvent.setup()
  renderStep()
  await ready()
  expect(nameInputs()).toHaveLength(1)
  await addAccount(user)
  expect(nameInputs()).toHaveLength(2)
  expect(nameInputs()[1]).toHaveFocus()
})

it('picks the cash icon for Cash and never guesses the piggy bank from a savings name', async () => {
  const user = userEvent.setup()
  renderStep()
  await ready()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'Cash')
  expect(within(rowsEls()[0]).getByText('payments')).toBeInTheDocument()
  await addAccount(user)
  await user.type(nameInputs()[1], 'Savings')
  expect(within(rowsEls()[1]).getByText('radio_button_unchecked')).toBeInTheDocument()
  expect(within(rowsEls()[1]).queryByText('savings')).not.toBeInTheDocument()
})

it('removes a new row with its inline remove button', async () => {
  const user = userEvent.setup()
  renderStep()
  await ready()
  await addAccount(user)
  await user.type(nameInputs()[1], 'Card')
  await removeRow(user, 1)
  expect(nameInputs()).toHaveLength(1)
  expect(nameInputs()[0]).toHaveValue('Cash')
})

it('submits a typed balance as a normalized decimal string and the main currency', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'Card')
  await user.type(balanceInputs()[0], '1,234.50')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue).toHaveBeenCalledTimes(1)
  const [rows, extras, main] = onContinue.mock.calls[0]
  expect(rows).toHaveLength(1)
  expect(rows[0]).toMatchObject({ name: 'Card', balance: '1234.50', currencyId: 'cur-usd', icon: 'payments' })
  expect(extras).toEqual([])
  expect(main).toBe('cur-usd')
})

it('treats a blank balance as 0 and rejects garbage', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Card')
  await user.type(balanceInputs()[0], 'abc')
  expect(screen.getByText(/Enter a number/)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  await user.clear(balanceInputs()[0])
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  // '' is zero to the server, and a draft of it is no typed balance to carry onto an imported account
  expect(onContinue.mock.calls[0][0][0].balance).toBe('')
  expect(onContinue.mock.calls[0][0][0].edited?.balance).toBeUndefined()
})

it('reads a comma as the en group mark, so 2,500 is two and a half thousand', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Card')
  await user.type(balanceInputs()[0], '2,500')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0][0].balance).toBe('2500')
})

it('flags a name outside 3-64 characters once the field is left and blocks Continue', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'AB')
  expect(screen.queryByText('Account name must be 3-64 characters')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  await user.click(balanceInputs()[0])
  expect(screen.getByText('Account name must be 3-64 characters')).toBeInTheDocument()
  expect(nameInputs()[0]).toHaveAttribute('aria-invalid', 'true')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue).not.toHaveBeenCalled()

  await user.type(nameInputs()[0], 'C')
  expect(screen.queryByText('Account name must be 3-64 characters')).not.toBeInTheDocument()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'x'.repeat(65))
  expect(screen.getByText('Account name must be 3-64 characters')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
})

it('needs one named row to continue', async () => {
  const user = userEvent.setup()
  renderStep()
  await ready()
  await user.clear(nameInputs()[0])
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
})

it("a row's currency is its own: picking one never changes the other rows or Main", async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Aaa')
  await addAccount(user)
  await user.type(nameInputs()[1], 'Bbb')
  await addAccount(user)
  await user.type(nameInputs()[2], 'Ccc')
  await pickCurrency(user, 1, 'EUR')
  await pickCurrency(user, 0, 'EUR')
  const codes = () => screen.getAllByLabelText(CURRENCY).map((el) => el.textContent)
  expect(codes()).toEqual(['EUR', 'EUR', 'USD'])
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
  await pickCurrency(user, 0, 'USD')
  expect(codes()).toEqual(['USD', 'EUR', 'USD'])
  // a new row starts in the main currency
  await addAccount(user)
  await user.type(nameInputs()[3], 'Ddd')
  expect(codes()).toEqual(['USD', 'EUR', 'USD', 'USD'])
  await pickCurrency(user, 0, 'EUR')
  expect(codes()).toEqual(['EUR', 'EUR', 'USD', 'USD'])
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, extras, main] = onContinue.mock.calls[0]
  expect(rows.map((r: AccountRow) => r.currencyId)).toEqual(['cur-eur', 'cur-eur', 'cur-usd', 'cur-usd'])
  expect(extras).toEqual([])
  expect(main).toBe('cur-usd')
})

it('keeps Main and lists it when no account uses it any more', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await pickCurrency(user, 0, 'EUR')
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
  expect(screen.getByRole('button', { name: 'EUR' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, extras, main] = onContinue.mock.calls[0]
  expect(rows[0].currencyId).toBe('cur-eur')
  expect(extras).toEqual(['cur-usd'])
  expect(main).toBe('cur-usd')
})

it('an explicit Main pick moves no account', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Aaa')
  await user.click(mainChip())
  await user.click(await screen.findByRole('option', { name: /^EUR/ }))
  expect(screen.getAllByLabelText(CURRENCY).map((el) => el.textContent)).toEqual(['USD'])
  await addAccount(user)
  expect(screen.getAllByLabelText(CURRENCY).map((el) => el.textContent)).toEqual(['USD', 'EUR'])
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0].map((r: AccountRow) => r.currencyId)).toEqual(['cur-usd'])
  expect(onContinue.mock.calls[0][2]).toBe('cur-eur')
})

it('with only EUR accounts and a blank row, Main is the existing currency, not the default', async () => {
  const user = userEvent.setup()
  const existing: ExistingAccount[] = [{ id: 'a1', name: 'Wallet', icon: 'payments', balance: '5', currencyId: 'cur-eur' }]
  const { onContinue } = renderStep({ existing })
  await ready()
  await addAccount(user)
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][2]).toBe('cur-eur')
})

it('resumes draft rows with their own currencies; Main is the first row\'s and new rows take it', async () => {
  const user = userEvent.setup()
  const initialRows: AccountRow[] = [
    { key: 'k1', name: 'Aaa', balance: '1', currencyId: 'cur-eur', icon: 'credit_card' },
    { key: 'k2', name: 'Bbb', balance: '1', currencyId: 'cur-usd', icon: 'credit_card' },
  ]
  renderStep({ initialRows })
  await ready()
  expect(mainChip()).toHaveAccessibleName('Main currency: EUR')
  await addAccount(user)
  expect(screen.getAllByLabelText(CURRENCY).map((el) => el.textContent)).toEqual(['EUR', 'USD', 'EUR'])
})

it('removing the first row changes no other row and not Main', async () => {
  const user = userEvent.setup()
  renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Aaa')
  await addAccount(user)
  await user.type(nameInputs()[1], 'Bbb')
  await pickCurrency(user, 1, 'EUR')
  await removeRow(user, 0)
  await addAccount(user)
  expect(screen.getAllByLabelText(CURRENCY).map((el) => el.textContent)).toEqual(['EUR', 'USD'])
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
})

it('adds an extra currency and passes it on', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Card')
  await user.click(screen.getByRole('button', { name: /Add currency/ }))
  await user.click(await screen.findByRole('option', { name: /^EUR/ }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][1]).toEqual(['cur-eur'])
})

it('lets the user pick another selected currency as Main', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Card')
  await user.click(screen.getByRole('button', { name: /Add currency/ }))
  await user.click(await screen.findByRole('option', { name: /^EUR/ }))
  await user.click(mainChip())
  await user.click(await screen.findByRole('option', { name: /^EUR/ }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][2]).toBe('cur-eur')
})

it('says which currencies to pick under the Currencies label', async () => {
  renderStep()
  await ready()
  expect(screen.getByText('Select the currencies you use most often. You can add more later in Settings.')).toBeInTheDocument()
})

it('changes a new row\'s icon through the icon picker and keeps it when the name changes', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.click(within(rowsEls()[0]).getByRole('button', { name: 'Change icon' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('option', { name: 'account_balance_wallet' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(rowsEls()[0]).getByText('account_balance_wallet')).toBeInTheDocument()
  await user.clear(nameInputs()[0])
  await user.type(nameInputs()[0], 'Savings')
  expect(within(rowsEls()[0]).getByText('account_balance_wallet')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0]).toEqual([expect.objectContaining({ name: 'Savings', icon: 'account_balance_wallet' })])
})

describe('icon suggestions', () => {
  let asked: URLSearchParams[]

  beforeEach(() => {
    window.econumoConfig = { AI_DECISIONS_ENABLED: true }
    asked = []
  })

  afterEach(() => vi.restoreAllMocks())

  function serveSuggestions() {
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const params = new URL(request.url).searchParams
        asked.push(params)
        return HttpResponse.json({ success: true, message: '', data: { icon: 'savings' } })
      }),
    )
  }

  it('a new row named by the user takes the suggested icon, reported once', async () => {
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    const user = userEvent.setup()
    const { onContinue } = renderStep({ existing: [{ id: 'a1', name: 'Card', icon: 'credit_card', balance: '0', currencyId: 'cur-usd' }] })
    serveSuggestions()
    await addAccount(user)
    await user.type(nameInputs()[0], 'Tagesgeld')
    await waitFor(() => expect(within(rowsEls()[1]).getByText('savings')).toBeInTheDocument(), { timeout: 3000 })
    expect(Object.fromEntries(asked[0])).toEqual({ kind: 'account', name: 'Tagesgeld', currency: 'USD' })
    expect(track.mock.calls.filter(([name]) => name === metrics.METRICS.ICON_SUGGESTION_APPLIED)).toEqual([
      [metrics.METRICS.ICON_SUGGESTION_APPLIED, { kind: 'account', source: 'onboarding' }],
    ])
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][0][1]).toMatchObject({ name: 'Tagesgeld', icon: 'savings' })
  })

  it('the untouched Cash row asks nothing; renamed, it does', async () => {
    const user = userEvent.setup()
    renderStep()
    serveSuggestions()
    await ready()
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(asked).toHaveLength(0)
    await user.clear(nameInputs()[0])
    await user.type(nameInputs()[0], 'Wallet')
    await waitFor(() => expect(within(rowsEls()[0]).getByText('savings')).toBeInTheDocument(), { timeout: 3000 })
  })

  it('a picked icon is never replaced', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    serveSuggestions()
    await ready()
    await user.click(within(rowsEls()[0]).getByRole('button', { name: 'Change icon' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'wallet' }))
    await user.clear(nameInputs()[0])
    await user.type(nameInputs()[0], 'Tagesgeld')
    await new Promise((resolve) => setTimeout(resolve, 900))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][0][0]).toMatchObject({ name: 'Tagesgeld', icon: 'wallet' })
    expect(asked).toHaveLength(0)
  })
})

it('an existing account takes an icon from its tile; Continue sends it in icons and on its row', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [imported, rainy] })
  await ready()
  await user.click(within(rowsEls()[0]).getByRole('button', { name: 'Change icon' }))
  await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'account_balance_wallet' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(rowsEls()[0]).getByText('account_balance_wallet')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, , , review] = onContinue.mock.calls[0]
  expect(review.icons).toEqual([{ id: 'acc-imp', icon: 'account_balance_wallet' }])
  expect(rows[0]).toMatchObject({ accountId: 'acc-imp', icon: 'account_balance_wallet' })
  expect(rows[1]).toMatchObject({ accountId: 'acc-sav', icon: 'savings' })
})

it('an archived account shows no icon button, and a resumed draft brings back a picked icon', async () => {
  const user = userEvent.setup()
  const archived: ExistingAccount = { id: 'acc-old', name: 'Old card', icon: 'credit_card', balance: '0', currencyId: 'cur-usd', hidden: true }
  const { onContinue } = renderStep({ existing: [imported, archived], initialIcons: { 'acc-imp': 'payments' } })
  await ready()
  expect(within(rowsEls()[1]).queryByRole('button', { name: 'Change icon' })).not.toBeInTheDocument()
  expect(within(rowsEls()[0]).getByText('payments')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3].icons).toEqual([{ id: 'acc-imp', icon: 'payments' }])
})

it('an icon an old draft row shows is not a pick: an icon the server set since is kept', async () => {
  const user = userEvent.setup()
  const draftRow: AccountRow = { key: 'account:acc-imp', name: 'Imported card', balance: '', currencyId: 'cur-eur', icon: 'radio_button_unchecked', accountId: 'acc-imp' }
  const { onContinue } = renderStep({ existing: [imported], initialRows: [draftRow] })
  await ready()
  expect(within(rowsEls()[0]).getByText('credit_card')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3].icons).toEqual([])
})

it('archiving an account drops its icon pick for good: restored, it shows and sends the server icon', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [imported, rainy] })
  await ready()
  await user.click(within(rowsEls()[0]).getByRole('button', { name: 'Change icon' }))
  await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'account_balance_wallet' }))
  await user.click(screen.getByRole('button', { name: 'Archive Imported card' }))
  await user.click(screen.getByRole('button', { name: 'Restore Imported card' }))
  expect(within(rowsEls()[0]).getByText('credit_card')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3].icons).toEqual([])
})

it('calls onSkip', async () => {
  const user = userEvent.setup()
  const { onSkip } = renderStep()
  await user.click(screen.getByRole('button', { name: 'Skip' }))
  expect(onSkip).toHaveBeenCalledTimes(1)
})

const imported: ExistingAccount = { id: 'acc-imp', name: 'Imported card', icon: 'credit_card', balance: '1234.5', currencyId: 'cur-eur' }
const rainy: ExistingAccount = { id: 'acc-sav', name: 'Rainy day savings', icon: 'savings', balance: '10', currencyId: 'cur-usd' }

it('lists existing accounts first with their name locked and their balance editable, and passes them on as existing rows', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [imported, rainy] })
  await ready()
  const first = rowsEls()[0]
  expect(first).toHaveTextContent('Imported card')
  expect(within(first).getByLabelText('Balance of Imported card')).toHaveValue('1234.50')
  expect(within(first).queryByLabelText('Account name')).not.toBeInTheDocument()
  expect(within(first).getByText('EUR')).toBeInTheDocument()
  // existing accounts need no new row, and have no remove button or savings switch
  expect(nameInputs).toThrow()
  expect(within(rowsEls()[0]).queryByRole('button', { name: /^Remove/ })).not.toBeInTheDocument()
  expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [out] = onContinue.mock.calls[0]
  expect(out).toEqual([
    expect.objectContaining({ accountId: 'acc-imp', currencyId: 'cur-eur' }),
    expect.objectContaining({ accountId: 'acc-sav', currencyId: 'cur-usd' }),
  ])
})

it('reviews existing accounts: Archive and Restore flip rows, hidden ones read muted, and Continue sends the diff', async () => {
  const user = userEvent.setup()
  const archived: ExistingAccount = { id: 'acc-old', name: 'Old card', icon: 'credit_card', balance: '0', currencyId: 'cur-usd', hidden: true }
  const { onContinue } = renderStep({ existing: [imported, rainy, archived] })
  await ready()
  expect(screen.queryByText(/Archive folder/)).not.toBeInTheDocument()
  const oldRow = rowsEls()[2]
  expect(oldRow).toHaveAttribute('data-hidden', 'true')
  expect(within(oldRow).getByText('Archived')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Archive Imported card' }))
  expect(rowsEls()[0]).toHaveAttribute('data-hidden', 'true')
  await user.click(screen.getByRole('button', { name: 'Restore Old card' }))
  expect(rowsEls()[2]).not.toHaveAttribute('data-hidden')
  // flipped twice is no change
  await user.click(screen.getByRole('button', { name: 'Archive Rainy day savings' }))
  await user.click(screen.getByRole('button', { name: 'Restore Rainy day savings' }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3]).toEqual({ hide: ['acc-imp'], unhide: ['acc-old'], currencies: [], balances: [], icons: [] })
})

it('an existing account takes a currency from its chip; Continue sends it as a currencies diff and the name stays locked', async () => {
  const user = userEvent.setup()
  const lead: ExistingAccount = { id: 'acc-lead', name: 'Main card', icon: 'credit_card', balance: '5', currencyId: 'cur-usd' }
  const other: ExistingAccount = { id: 'acc-other', name: 'Other card', icon: 'credit_card', balance: '7', currencyId: 'cur-usd' }
  const { onContinue } = renderStep({ existing: [lead, other] })
  await ready()
  await pickCurrency(user, 1, 'EUR')
  expect(within(rowsEls()[1]).getByRole('button', { name: CURRENCY })).toHaveTextContent('EUR')
  expect(within(rowsEls()[1]).queryByLabelText('Account name')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, , main, review] = onContinue.mock.calls[0]
  expect(review.currencies).toEqual([{ accountId: 'acc-other', currencyId: 'cur-eur' }])
  expect(rows).toEqual([
    expect.objectContaining({ accountId: 'acc-lead', currencyId: 'cur-usd' }),
    expect.objectContaining({ accountId: 'acc-other', currencyId: 'cur-eur' }),
  ])
  // the first row is unchanged, so the main currency is too
  expect(main).toBe('cur-usd')
})

it('existing accounts take currencies independently: the first one\'s pick moves no other account, no new row and not Main', async () => {
  const user = userEvent.setup()
  const lead: ExistingAccount = { id: 'acc-lead', name: 'Main card', icon: 'credit_card', balance: '5', currencyId: 'cur-usd' }
  const second: ExistingAccount = { id: 'acc-second', name: 'Second card', icon: 'credit_card', balance: '7', currencyId: 'cur-usd' }
  const third: ExistingAccount = { id: 'acc-third', name: 'Third card', icon: 'credit_card', balance: '9', currencyId: 'cur-eur' }
  const { onContinue } = renderStep({ existing: [lead, second, third] })
  await ready()
  await pickCurrency(user, 2, 'USD')
  await addAccount(user)
  await user.type(nameInputs()[0], 'Travel fund')
  await pickCurrency(user, 0, 'EUR')
  expect(within(rowsEls()[1]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
  expect(within(rowsEls()[2]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
  expect(within(rowsEls()[3]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, , main, review] = onContinue.mock.calls[0]
  expect(review.currencies).toEqual([
    { accountId: 'acc-lead', currencyId: 'cur-eur' },
    { accountId: 'acc-third', currencyId: 'cur-usd' },
  ])
  expect(rows[3]).toMatchObject({ name: 'Travel fund', currencyId: 'cur-usd' })
  expect(main).toBe('cur-usd')
})

it('an existing account\'s balance is editable: a changed one goes out in balances, an unreadable one blocks Continue', async () => {
  const user = userEvent.setup()
  const lead: ExistingAccount = { id: 'acc-lead', name: 'Main card', icon: 'credit_card', balance: '5', currencyId: 'cur-usd' }
  const other: ExistingAccount = { id: 'acc-other', name: 'Other card', icon: 'credit_card', balance: '7.5', currencyId: 'cur-usd' }
  const { onContinue } = renderStep({ existing: [lead, other] })
  await ready()
  const leadBalance = screen.getByLabelText('Balance of Main card')
  expect(leadBalance).toHaveValue('5.00')
  await user.clear(leadBalance)
  await user.type(leadBalance, 'abc')
  expect(screen.getByText('Enter a number, for example 1234.50')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  await user.clear(leadBalance)
  await user.type(leadBalance, '1,250.75')
  // retyping the same amount is no change
  await user.clear(screen.getByLabelText('Balance of Other card'))
  await user.type(screen.getByLabelText('Balance of Other card'), '7.50')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, , , review] = onContinue.mock.calls[0]
  expect(review.balances).toEqual([{ accountId: 'acc-lead', balance: '1250.75' }])
  expect(rows[0]).toMatchObject({ accountId: 'acc-lead', balance: '1250.75' })
})

it('labels the toggle Archive / Restore and shows no hint under the list', async () => {
  const archived: ExistingAccount = { id: 'acc-old', name: 'Old card', icon: 'credit_card', balance: '0', currencyId: 'cur-usd', hidden: true }
  renderStep({ existing: [imported, archived] })
  await ready()
  expect(screen.getByRole('button', { name: 'Archive Imported card' })).toHaveTextContent('Archive')
  expect(screen.getByRole('button', { name: 'Restore Old card' })).toHaveTextContent('Restore')
  expect(screen.queryByText(/Archive folder/)).not.toBeInTheDocument()
})

const gbp = { id: 'cur-gbp', code: 'GBP', name: 'Pound', symbol: '£', fractionDigits: 2, scope: 'global', isHidden: 0, isDeleted: 0 }

it('currencies are one row of chips: the main one first and filled, then the others, then Add currency', async () => {
  renderStep({ existing: [rainy] }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  const list = screen.getByRole('list', { name: 'Selected currencies' })
  expect(within(list).getAllByRole('button').map((b) => b.textContent)).toEqual(['USD· Main', 'Add currency'])
  expect(screen.getByText('Tap a currency to make it main or remove it.')).toBeInTheDocument()
})

it('the main chip opens the full currency list: the pick becomes main and joins the chips, the old main stays', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [rainy] }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  await user.click(mainChip())
  expect(screen.getAllByRole('option').map((o) => o.textContent?.slice(0, 3))).toEqual(expect.arrayContaining(['USD', 'EUR', 'GBP']))
  await user.click(screen.getByRole('option', { name: /^GBP/ }))
  await waitFor(() => expect(mainChip()).toHaveAccessibleName('Main currency: GBP'))
  expect(screen.getByRole('button', { name: 'USD' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][1]).toEqual(['cur-gbp'])
  expect(onContinue.mock.calls[0][2]).toBe('cur-gbp')
})

it('a non-main chip offers Make main and Remove; an account\'s currency cannot be removed', async () => {
  const user = userEvent.setup()
  const euro: ExistingAccount = { id: 'acc-eur', name: 'Euro card', icon: 'credit_card', balance: '1', currencyId: 'cur-eur' }
  const { onContinue } = renderStep({ existing: [rainy, euro] }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  // EUR is a listed account's currency: Make main only
  await user.click(screen.getByRole('button', { name: 'EUR' }))
  expect(await screen.findByRole('menuitem', { name: 'Make main' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Remove' })).not.toBeInTheDocument()
  await user.keyboard('{Escape}')
  // an added one can be removed
  await user.click(screen.getByRole('button', { name: /Add currency/ }))
  await user.click(await screen.findByRole('option', { name: /^GBP/ }))
  await user.click(await screen.findByRole('button', { name: 'GBP' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Remove' }))
  await waitFor(() => expect(screen.queryByRole('button', { name: 'GBP' })).not.toBeInTheDocument())
  // Make main moves the main chip
  await user.click(screen.getByRole('button', { name: 'EUR' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Make main' }))
  await waitFor(() => expect(mainChip()).toHaveAccessibleName('Main currency: EUR'))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][1]).toEqual([])
  expect(onContinue.mock.calls[0][2]).toBe('cur-eur')
})

it('Add currency only adds: the main currency stays', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [rainy] }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  await user.click(screen.getByRole('button', { name: /Add currency/ }))
  await user.click(await screen.findByRole('option', { name: /^GBP/ }))
  expect(await screen.findByRole('button', { name: 'GBP' })).toBeInTheDocument()
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][1]).toEqual(['cur-gbp'])
  expect(onContinue.mock.calls[0][2]).toBe('cur-usd')
})

it('a currency the user hid is still offered by Add and the main chip, and picking it adds a chip', async () => {
  const user = userEvent.setup()
  const hiddenGbp = { ...gbp, isHidden: 1 }
  const hiddenChf = { id: 'cur-chf', code: 'CHF', name: 'Franc', symbol: 'Fr', fractionDigits: 2, scope: 'global', isHidden: 1, isDeleted: 0 }
  const deleted = { id: 'cur-old', code: 'OLD', name: 'Old', symbol: 'O', fractionDigits: 2, scope: 'own', isHidden: 0, isDeleted: 1 }
  const { onContinue } = renderStep({ existing: [rainy] }, { currencies: [fixtureUsd, fixtureEur, hiddenGbp, hiddenChf, deleted] })
  await ready()
  await user.click(screen.getByRole('button', { name: /Add currency/ }))
  expect(screen.getAllByRole('option').map((o) => o.textContent?.slice(0, 3))).toEqual(expect.arrayContaining(['EUR', 'GBP', 'CHF']))
  expect(screen.queryByRole('option', { name: /^OLD/ })).not.toBeInTheDocument()
  await user.click(screen.getByRole('option', { name: /^GBP/ }))
  expect(await screen.findByRole('button', { name: 'GBP' })).toBeInTheDocument()
  await user.click(mainChip())
  await user.click(await screen.findByRole('option', { name: /^CHF/ }))
  await waitFor(() => expect(mainChip()).toHaveAccessibleName('Main currency: CHF'))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][1]).toEqual(['cur-gbp', 'cur-chf'])
  expect(onContinue.mock.calls[0][2]).toBe('cur-chf')
})

it('cannot continue with every account hidden and no new row', async () => {
  const user = userEvent.setup()
  renderStep({ existing: [imported] })
  await ready()
  await user.click(screen.getByRole('button', { name: 'Archive Imported card' }))
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
})

it('withdraws the untouched Cash row once accounts of the user arrive', async () => {
  server.use(...coreHandlers())
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const props = { onContinue: vi.fn(), onSkip: vi.fn(), pending: false }
  const ui = (existing: ExistingAccount[]) => (
    <QueryClientProvider client={queryClient}>
      <AccountsStep existing={existing} {...props} />
    </QueryClientProvider>
  )
  const { rerender } = render(ui([]))
  expect(nameInputs()[0]).toHaveValue('Cash')
  rerender(ui([imported]))
  expect(screen.queryByLabelText('Account name')).not.toBeInTheDocument()
  expect(rowsEls()).toHaveLength(1)
})

describe('an imported account arriving under a typed row\'s name', () => {
  function mount(initialRows: AccountRow[], strict = false) {
    server.use(...coreHandlers())
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const props = { onContinue: vi.fn(), onSkip: vi.fn(), pending: false, initialRows }
    const ui = (existing: ExistingAccount[], importedIds: string[] = []) => {
      const tree = (
        <QueryClientProvider client={queryClient}>
          <AccountsStep existing={existing} importedIds={importedIds} {...props} />
        </QueryClientProvider>
      )
      return strict ? <StrictMode>{tree}</StrictMode> : tree
    }
    const view = render(ui([]))
    return { ...view, ui, onContinue: props.onContinue }
  }
  const typed: AccountRow = { key: 'k1', name: 'Bank', balance: '100', currencyId: 'cur-usd', icon: 'payments', edited: { balance: 'ambiguous', currency: true } }
  const bank: ExistingAccount = { id: 'acc-bank', name: 'Bank', icon: 'wallet', balance: '80', currencyId: 'cur-eur' }

  it('a hidden one leaves the typed row a new account with its edits', async () => {
    const user = userEvent.setup()
    const { rerender, ui, onContinue } = mount([typed])
    await ready()
    rerender(ui([{ ...bank, hidden: true }], ['acc-bank']))
    expect(nameInputs()[0]).toHaveValue('Bank')
    expect(balanceInputs()[0]).toHaveValue('100')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][0].filter((r: AccountRow) => !r.accountId)).toMatchObject([{ name: 'Bank', balance: '100' }])
  })

  it('under StrictMode, each question is asked once', async () => {
    const { rerender, ui } = mount([typed], true)
    await ready()
    rerender(ui([bank], ['acc-bank']))
    expect(await screen.findAllByRole('group', { name: 'Which currency is right?' })).toHaveLength(1)
    expect(screen.getAllByRole('group', { name: 'Which balance is right?' })).toHaveLength(1)
  })
})

it('reseeds from a stored draft: rows standing for existing accounts stay locked, the rest stay editable', async () => {
  const user = userEvent.setup()
  const rows: AccountRow[] = [
    { key: 'k1', name: 'Imported card', balance: '10.00', currencyId: 'cur-eur', icon: 'payments', accountId: 'acc-imp' },
    { key: 'k2', name: 'Pending', balance: '5', currencyId: 'cur-eur', icon: 'credit_card' },
  ]
  const { onContinue } = renderStep({ existing: [imported], initialRows: rows })
  await ready()
  expect(rowsEls()).toHaveLength(2)
  expect(within(rowsEls()[0]).queryByLabelText('Account name')).not.toBeInTheDocument()
  expect(nameInputs()).toHaveLength(1)
  expect(nameInputs()[0]).toHaveValue('Pending')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [out] = onContinue.mock.calls[0]
  expect(out.map((r: AccountRow) => [r.key, r.accountId])).toEqual([['account:acc-imp', 'acc-imp'], ['k2', undefined]])
})

it('a draft restored after a failed submit keeps each account\'s pick and nothing else', async () => {
  const gbp = { id: 'cur-gbp', code: 'GBP', name: 'Pound', symbol: '£', fractionDigits: 2, scope: 'global', isHidden: 0, isDeleted: 0 }
  const card: ExistingAccount = { id: 'acc-card', name: 'Card', icon: 'credit_card', balance: '5', currencyId: 'cur-usd' }
  const cash: ExistingAccount = { id: 'acc-cash', name: 'Cash', icon: 'payments', balance: '7', currencyId: 'cur-usd' }
  const user = userEvent.setup()
  const first = renderStep({ existing: [card, cash] }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  await pickCurrency(user, 0, 'EUR')
  expect(within(rowsEls()[1]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  // the submit failed: the form comes back from the rows it sent
  const [sent] = first.onContinue.mock.calls[0]
  cleanup()
  const second = renderStep({ existing: [card, cash], initialRows: sent }, { currencies: [fixtureUsd, fixtureEur, gbp] })
  await ready()
  expect(within(rowsEls()[0]).getByRole('button', { name: CURRENCY })).toHaveTextContent('EUR')
  expect(within(rowsEls()[1]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
  expect(mainChip()).toHaveAccessibleName('Main currency: USD')
  await pickCurrency(user, 1, 'GBP')
  expect(within(rowsEls()[0]).getByRole('button', { name: CURRENCY })).toHaveTextContent('EUR')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(second.onContinue.mock.calls[0][3].currencies).toEqual([
    { accountId: 'acc-card', currencyId: 'cur-eur' },
    { accountId: 'acc-cash', currencyId: 'cur-gbp' },
  ])
})

it('a cleared balance on an existing account is no change, never a zero balance', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [imported] })
  await ready()
  await user.clear(screen.getByLabelText('Balance of Imported card'))
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const [rows, , , review] = onContinue.mock.calls[0]
  expect(review.balances).toEqual([])
  expect(rows[0]).toMatchObject({ accountId: 'acc-imp', balance: '' })
})

it('ignores a bad balance on a row with no name', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await ready()
  await user.type(nameInputs()[0], 'Card')
  await addAccount(user)
  await user.type(balanceInputs()[1], 'abc')
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0]).toHaveLength(1)
})

it('disables Skip while pending', async () => {
  renderStep({ pending: true })
  expect(screen.getByRole('button', { name: 'Skip' })).toBeDisabled()
})

describe('AccountsStepBody', () => {
  const renderBody = (onDone = vi.fn(() => Promise.resolve())) => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    return { onDone, queryClient }
  }

  it('Continue posts one save-accounts with the new rows, the currencies and the main one, then moves on', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'categories' })
    server.use(...coreHandlers({ accounts: [fixtureAccounts[0]], user: userWith('categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const { onDone } = renderBody()
    await ready()
    await addAccount(user)
    await user.type(nameInputs()[0], 'Travel fund')
    await user.type(balanceInputs()[0], '20')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls).toHaveLength(1)
    const body = routes.srv.calls[0].body
    expect(body.accounts).toEqual([{ key: expect.any(String), name: 'Travel fund', balance: '20', currencyId: body.mainCurrencyId, icon: expect.any(String) }])
    expect(body.currencyIds).toEqual(expect.arrayContaining([fixtureAccounts[0].currency.id, body.mainCurrencyId]))
    expect(loadDraft('u1')!.budgetId).toBe('b-onb')
    expect(body.hide).toBeUndefined()
    expect(body.unhide).toBeUndefined()
  })

  it('waits for the refetch of an account list cached before an import: no Cash row is offered or created', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'import,categories' })
    server.use(...coreHandlers({ accounts: [fixtureAccounts[0]], user: userWith('import,categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    queryClient.setQueryData(['accounts'], [])
    void queryClient.invalidateQueries({ queryKey: ['accounts'], refetchType: 'none' })
    const onDone = vi.fn(() => Promise.resolve())
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    await ready()
    expect(screen.queryByLabelText('Account name')).not.toBeInTheDocument()
    expect(rowsEls()[0]).toHaveTextContent(fixtureAccounts[0].name)
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[0].body.accounts).toEqual([])
  })

  it('an account in a hidden folder shows as hidden; Restore and Archive go out as unhide and hide', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'categories' })
    const inHidden = { ...fixtureAccounts[1], id: 'a-hid', name: 'Old savings', folderId: 'f-hidden' }
    server.use(...coreHandlers({ accounts: [fixtureAccounts[0], inHidden], user: userWith('categories') }), ...routes.handlers)
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    const user = userEvent.setup()
    const { onDone } = renderBody()
    await ready()
    expect(rowsEls()[1]).toHaveAttribute('data-hidden', 'true')
    await user.click(screen.getByRole('button', { name: 'Restore Old savings' }))
    await user.click(screen.getByRole('button', { name: `Archive ${fixtureAccounts[0].name}` }))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[0].body).toMatchObject({ accounts: [], hide: [fixtureAccounts[0].id], unhide: ['a-hid'] })
    expect(track).toHaveBeenCalledWith(metrics.METRICS.ONBOARDING_ACCOUNTS_COMPLETE, expect.objectContaining({ accounts: 0, hidden: 1, shown: 1 }))
    track.mockRestore()
  })

  it('changing the first imported account\'s currency posts only that account and keeps the main currency', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'import,categories' })
    server.use(...coreHandlers({ accounts: fixtureAccounts, user: userWith('import,categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const { onDone } = renderBody()
    await ready()
    await pickCurrency(user, 0, 'EUR')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const body = routes.srv.calls[0].body
    expect(body.currencies).toEqual([{ accountId: 'a1', currencyId: 'cur-eur' }])
    expect(body.mainCurrencyId).toBe('cur-usd')
    expect(body.accounts).toEqual([])
    expect(body.currencyIds).toEqual(expect.arrayContaining(['cur-eur', 'cur-usd']))
  })

  it('an edited imported balance goes out in balances with the locale\'s decimal mark', async () => {
    localStorage.clear()
    await act(() => i18n.changeLanguage('de'))
    try {
      const routes = stepRoutes({ option: 'import,categories' })
      server.use(...coreHandlers({ accounts: [fixtureAccounts[0]], user: userWith('import,categories') }), ...routes.handlers)
      const user = userEvent.setup()
      const { onDone } = renderBody()
      await waitFor(() => expect(screen.getByLabelText('Kontostand von Cash')).toHaveValue('100,50'))
      await user.clear(screen.getByLabelText('Kontostand von Cash'))
      await user.type(screen.getByLabelText('Kontostand von Cash'), '80,25')
      await user.click(screen.getByRole('button', { name: 'Speichern und weiter' }))
      await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
      expect(routes.srv.calls[0].body.balances).toEqual([{ accountId: 'a1', balance: '80.25' }])
    } finally {
      await act(() => i18n.changeLanguage('en'))
    }
  })

  it('a stored draft from a failed submit reseeds the form and resends its key', async () => {
    localStorage.clear()
    const rows: AccountRow[] = [{ key: 'k2', name: 'Travel fund', balance: '20', currencyId: 'cur-usd', icon: 'savings' }]
    saveDraft('u1', { ...emptyDraft(), keys: { accounts: 'key-acc' }, rows })
    const routes = stepRoutes()
    server.use(...coreHandlers({ accounts: [fixtureAccounts[0]], user: userWith('') }), ...routes.handlers)
    const user = userEvent.setup()
    const { onDone } = renderBody()
    await ready()
    expect(nameInputs()).toHaveLength(1)
    expect(nameInputs()[0]).toHaveValue('Travel fund')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls.map((c) => [c.key, c.body.accounts.map((a: AccountRow) => a.key)])).toEqual([['key-acc', ['k2']]])
    expect('id' in routes.srv.calls[0].body).toBe(false)
    expect(loadDraft('u1')!.keys.accounts).toBeUndefined()
  })

  it('a failed save shows the error, stays on the step and keeps the key for the retry', async () => {
    localStorage.clear()
    const routes = stepRoutes()
    routes.srv.failNext.accounts = 'http500'
    server.use(...coreHandlers({ accounts: [], user: userWith('') }), ...routes.handlers)
    const user = userEvent.setup()
    const { onDone } = renderBody()
    await ready()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(onDone).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[1].key).toBe(routes.srv.calls[0].key)
  })
})

describe('a typed row meets an imported account of the same name', () => {
  afterEach(() => resetImportFinalizeMemory())

  const importCash = async (queryClient: QueryClient, account: (typeof fixtureAccounts)[number]) => {
    server.use(http.get('*/api/v1/account/get-account-list', () => HttpResponse.json({ success: true, message: '', data: { items: [account] } })))
    act(() => {
      useImportFinalizeStore.setState({ entries: { 'u1:up-1': { uploadId: 'up-1', ids: [account.id], key: 'k-up', state: 'done' } } })
    })
    await act(() => queryClient.invalidateQueries({ queryKey: ['accounts'] }))
  }

  it('becomes the imported account\'s row: no new Cash, its edits sent on the imported id, Save waits for the currency', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'categories' })
    server.use(...coreHandlers({ accounts: [], user: userWith('categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const onDone = vi.fn(() => Promise.resolve())
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    await ready()
    expect(nameInputs()[0]).toHaveValue('Cash')
    await user.type(balanceInputs()[0], '100')
    await pickCurrency(user, 0, 'EUR')
    await user.click(within(rowsEls()[0]).getByRole('button', { name: 'Change icon' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'account_balance_wallet' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    const importedCash = { ...fixtureAccounts[0], id: 'acc-imp-cash', name: 'Cash', balance: '80', currency: fixtureUsd, icon: 'wallet' }
    await importCash(queryClient, importedCash)

    await waitFor(() => expect(screen.queryByLabelText('Account name')).not.toBeInTheDocument())
    expect(rowsEls()).toHaveLength(1)
    expect(screen.getByLabelText('Balance of Cash')).toHaveValue('100')
    expect(screen.getByText('Imported balance: $80.00')).toBeInTheDocument()
    expect(within(rowsEls()[0]).getByText('account_balance_wallet')).toBeInTheDocument()
    const prompt = screen.getByRole('group', { name: 'Which currency is right?' })
    expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
    // neither side looks chosen while the question is open, and nothing is converted
    expect(within(rowsEls()[0]).getByRole('button', { name: 'Choose currency for Cash' })).toHaveTextContent('Choose currency')
    // the currency column keeps its width in both states, and each answer is its own 44px box on phones
    expect(within(rowsEls()[0]).getByRole('button', { name: 'Choose currency for Cash' })).toHaveClass('w-16')
    expect(within(rowsEls()[0]).getByRole('button', { name: 'Choose currency for Cash' })).not.toHaveClass('w-auto')
    for (const chip of within(prompt).getAllByRole('button')) expect(chip).toHaveClass('max-sm:h-11')
    expect(within(prompt).getByText('The amount stays 100.')).toBeInTheDocument()
    // an emptied field keeps the imported balance; an unreadable one says nothing
    await user.clear(screen.getByLabelText('Balance of Cash'))
    expect(within(prompt).getByText('The amount stays 80.00.')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Balance of Cash'), 'abc')
    expect(within(prompt).queryByText(/^The amount stays/)).not.toBeInTheDocument()
    await user.clear(screen.getByLabelText('Balance of Cash'))
    await user.type(screen.getByLabelText('Balance of Cash'), '100')
    expect(within(prompt).getByRole('button', { name: 'USD · from file' })).toBeInTheDocument()
    // the row's own picker opens with neither currency ticked
    await user.click(within(rowsEls()[0]).getByRole('button', { name: CURRENCY }))
    const sheet = await screen.findByRole('dialog')
    expect(sheet.querySelectorAll('[data-checked="true"]')).toHaveLength(0)
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    await user.click(within(prompt).getByRole('button', { name: 'EUR · you entered' }))
    expect(screen.queryByRole('group', { name: 'Which currency is right?' })).not.toBeInTheDocument()
    expect(within(rowsEls()[0]).getByRole('button', { name: 'EUR, currency for Cash' })).toHaveTextContent('EUR')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const body = routes.srv.calls[0].body
    expect(body.accounts).toEqual([])
    expect(body.balances).toEqual([{ accountId: 'acc-imp-cash', balance: '100' }])
    expect(body.currencies).toEqual([{ accountId: 'acc-imp-cash', currencyId: 'cur-eur' }])
    expect(body.icons).toEqual([{ id: 'acc-imp-cash', icon: 'account_balance_wallet' }])
  })

  it('choosing the imported currency keeps it and converts nothing', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'categories' })
    server.use(...coreHandlers({ accounts: [], user: userWith('categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const onDone = vi.fn(() => Promise.resolve())
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    await ready()
    await user.type(balanceInputs()[0], '100')
    await pickCurrency(user, 0, 'EUR')
    await importCash(queryClient, { ...fixtureAccounts[0], id: 'acc-imp-cash', name: 'Cash', balance: '80', currency: fixtureUsd })
    const prompt = await screen.findByRole('group', { name: 'Which currency is right?' })
    await user.click(within(prompt).getByRole('button', { name: 'USD · from file' }))
    expect(within(rowsEls()[0]).getByRole('button', { name: CURRENCY })).toHaveTextContent('USD')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const body = routes.srv.calls[0].body
    expect(body.currencies).toBeUndefined()
    expect(body.balances).toEqual([{ accountId: 'acc-imp-cash', balance: '100' }])
  })

  it('an untouched row merges silently: the imported values stand', async () => {
    localStorage.clear()
    const routes = stepRoutes({ option: 'categories' })
    server.use(...coreHandlers({ accounts: [], user: userWith('categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const onDone = vi.fn(() => Promise.resolve())
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    await ready()
    await addAccount(user)
    await user.type(nameInputs()[1], 'Bank')
    await importCash(queryClient, { ...fixtureAccounts[1], id: 'acc-imp-bank', name: 'bank', currency: fixtureEur })
    // the Bank row became the imported account's, and the untouched Cash row withdrew
    await waitFor(() => expect(screen.queryByLabelText('Account name')).not.toBeInTheDocument())
    expect(rowsEls()).toHaveLength(1)
    expect(screen.queryByRole('group', { name: 'Which currency is right?' })).not.toBeInTheDocument()
    expect(screen.queryByText(/^Imported balance/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const body = routes.srv.calls[0].body
    expect(body.accounts).toEqual([])
    expect(body.balances).toBeUndefined()
    expect(body.currencies).toBeUndefined()
  })

  it('a legacy draft row of 0 against an imported 80 asks which balance and sends the one chosen', async () => {
    localStorage.clear()
    localStorage.setItem('econumo-day0:u1', JSON.stringify({ keys: {}, rows: [{ key: 'k1', name: 'Cash', balance: '0', currencyId: 'cur-usd', icon: 'payments' }] }))
    const routes = stepRoutes({ option: 'categories' })
    server.use(...coreHandlers({ accounts: [], user: userWith('categories') }), ...routes.handlers)
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const onDone = vi.fn(() => Promise.resolve())
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={onDone} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    await ready()
    await importCash(queryClient, { ...fixtureAccounts[0], id: 'acc-imp-cash', name: 'Cash', balance: '80', currency: fixtureUsd })
    const prompt = await screen.findByRole('group', { name: 'Which balance is right?' })
    expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
    await user.click(within(prompt).getByRole('button', { name: '$0.00' }))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[0].body.balances).toEqual([{ accountId: 'acc-imp-cash', balance: '0' }])
  })
})

describe('AccountsStepBody recovery', () => {
  const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

  it('a failed account list shows the error with a retry instead of an empty form', async () => {
    let fail = true
    server.use(
      http.get('*/api/v1/account/get-account-list', () =>
        fail ? HttpResponse.json({ success: false, message: 'Server down' }, { status: 500 }) : ok({ items: fixtureAccounts }),
      ),
      ...coreHandlers(),
    )
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStepBody onDone={() => Promise.resolve()} onSkip={() => Promise.resolve()} />
      </QueryClientProvider>,
    )
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save and continue' })).not.toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Euro Stash')).toBeInTheDocument()
  })
})
