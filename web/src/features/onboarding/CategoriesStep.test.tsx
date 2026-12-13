import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import i18n from '@/app/i18n'
import { server } from '@/test/msw'
import { coreHandlers, fixtureCategories } from '@/test/fixtures'
import { CategoriesStep, CategoriesStepBody, type ExistingCategory } from './CategoriesStep'
import { METRICS, trackEvent } from '@/lib/metrics'
import { queryKeys } from '@/app/queryKeys'
import { emptyDraft, loadDraft, saveDraft, type CategoryRow } from './draft'
import { stepRoutes, userWith } from './onboardingRoutes.test-utils'
import { setToken } from '@/lib/storage'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

function renderStep(props: Partial<React.ComponentProps<typeof CategoriesStep>> = {}) {
  const onContinue = vi.fn()
  const onSkip = vi.fn()
  render(<CategoriesStep existing={[]} onContinue={onContinue} onSkip={onSkip} pending={false} {...props} />)
  return { onContinue, onSkip }
}

const submitted = (fn: ReturnType<typeof vi.fn>) => fn.mock.calls[0][0] as CategoryRow[]
const removeButtons = () => screen.queryAllByRole('button', { name: /^Remove / })

const food: ExistingCategory = { id: 'cat-1', name: 'Groceries', type: 'expense', icon: 'cake' }
const pay: ExistingCategory = { id: 'cat-2', name: 'Paycheck', type: 'income', icon: 'work' }

beforeEach(() => {
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('lists all 14 defaults with a remove button after the name, in one card per type', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  expect(removeButtons()).toHaveLength(14)
  const first = screen.getAllByTestId('category-row')[0]
  const name = within(first).getByLabelText('Category name')
  expect(name.compareDocumentPosition(within(first).getByRole('button', { name: 'Remove Groceries' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(within(screen.getByTestId('group-expense')).getAllByTestId('category-row')).toHaveLength(11)
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const rows = submitted(onContinue)
  expect(rows).toHaveLength(14)
  expect(rows.filter((r) => r.type === 'expense').map((r) => r.name).slice(8, 10)).toEqual(['Kids', 'Pets'])
  expect(rows.filter((r) => r.type === 'income').map((r) => r.name)).toEqual(['Salary', 'Bonus', 'Other income'])
})

it('a removed category leaves the list and is not submitted; the rest go out in display order', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await user.click(screen.getByRole('button', { name: 'Remove Kids' }))
  expect(screen.queryByDisplayValue('Kids')).not.toBeInTheDocument()
  expect(screen.getAllByTestId('category-row')).toHaveLength(13)
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const names = submitted(onContinue).map((r) => r.name)
  expect(names).toHaveLength(13)
  expect(names).not.toContain('Kids')
  expect(names.slice(7, 9)).toEqual(['Entertainment', 'Pets'])
})

it('a removed category typed again under Add your own comes back as a normal row', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await user.click(screen.getByRole('button', { name: 'Remove Kids' }))
  await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Kids{Enter}')
  expect(screen.getByRole('button', { name: 'Remove Kids' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).filter((r) => r.name === 'Kids')).toHaveLength(1)
})

it('passes a rename and an icon change through', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  const first = screen.getAllByTestId('category-row')[0]
  const input = within(first).getByLabelText('Category name')
  await user.clear(input)
  await user.type(input, '  Food ')
  await user.click(within(first).getByRole('button', { name: 'Change icon' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('option', { name: 'account_balance_wallet' }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue)[0]).toMatchObject({ name: 'Food', icon: 'account_balance_wallet', type: 'expense' })
})

it('adds your own expense and income rows on Enter and blur', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Pets{Enter}')
  await user.type(within(screen.getByTestId('group-income')).getByPlaceholderText('Add your own'), 'Gifts')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  const rows = submitted(onContinue)
  expect(rows.find((r) => r.name === 'Pets')).toMatchObject({ type: 'expense' })
  expect(rows.find((r) => r.name === 'Gifts')).toMatchObject({ type: 'income' })
})

it('merges duplicate names within a type, case-insensitively', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'groceries{Enter}')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).filter((r) => r.name.toLowerCase() === 'groceries')).toHaveLength(1)
})

it('disables Continue only once every category is removed on a fresh account', async () => {
  const user = userEvent.setup()
  renderStep()
  const buttons = removeButtons()
  for (const b of buttons.slice(0, -1)) await user.click(b)
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeEnabled()
  await user.click(buttons.at(-1)!)
  expect(screen.queryAllByTestId('category-row')).toHaveLength(0)
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
})

it('keeps Continue enabled with every new row removed while the user has categories', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [food], initialRows: [{ key: 'k1', name: 'Fun', type: 'expense', icon: 'movie' }] })
  await user.click(screen.getByRole('button', { name: 'Remove Fun' }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue)).toEqual([])
})

it('lists existing categories with their name locked, with no remove button, and offers no defaults on top of them', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [food, pay] })
  const expense = within(screen.getByTestId('group-expense')).getAllByTestId('category-row')
  expect(expense).toHaveLength(1)
  expect(expense[0]).toHaveTextContent('Groceries')
  expect(within(expense[0]).queryByLabelText('Category name')).not.toBeInTheDocument()
  expect(within(expense[0]).queryByRole('checkbox')).not.toBeInTheDocument()
  expect(within(expense[0]).queryByRole('button', { name: /^Remove / })).not.toBeInTheDocument()
  expect(within(screen.getByTestId('group-income')).getAllByTestId('category-row')[0]).toHaveTextContent('Paycheck')
  expect(screen.queryByDisplayValue('Housing')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue)).toEqual([])
})

it('does not offer a default named like an archived category, and lists the archived one muted with Restore', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [{ id: 'cat-9', name: 'groceries', type: 'expense', icon: 'cake', archived: true }] })
  expect(screen.queryByDisplayValue('Groceries')).not.toBeInTheDocument()
  expect(screen.getByDisplayValue('Housing')).toBeInTheDocument()
  const archivedRow = screen.getByText('groceries').closest('[data-testid="category-row"]') as HTMLElement
  expect(archivedRow).toHaveAttribute('data-archived', 'true')
  expect(within(archivedRow).getByRole('button', { name: 'Restore groceries' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).map((r) => r.name)).not.toContain('Groceries')
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: [], restore: [], icons: [] })
})

it('reviews existing categories: Archive and Restore flip rows, and Continue sends the diff against the server', async () => {
  const user = userEvent.setup()
  const old: ExistingCategory = { id: 'cat-3', name: 'Old hobby', type: 'expense', icon: 'cake', archived: true }
  const { onContinue } = renderStep({ existing: [food, pay, old] })
  // a user with categories is offered no defaults, and an existing name is not editable
  expect(removeButtons()).toHaveLength(0)
  expect(screen.queryByLabelText('Category name')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
  const row = screen.getByText('Groceries').closest('[data-testid="category-row"]') as HTMLElement
  expect(row).toHaveAttribute('data-archived', 'true')
  await user.click(screen.getByRole('button', { name: 'Restore Old hobby' }))
  // flipped back and forth is no change
  await user.click(screen.getByRole('button', { name: 'Archive Paycheck' }))
  await user.click(screen.getByRole('button', { name: 'Restore Paycheck' }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: ['cat-1'], restore: ['cat-3'], icons: [] })
})

it('an existing category takes an icon from its tile; Continue sends it, and the pick survives a refetch of the list', async () => {
  const user = userEvent.setup()
  const onContinue = vi.fn()
  const props = { onContinue, onSkip: vi.fn(), pending: false }
  const { rerender } = render(<CategoriesStep existing={[food, pay]} {...props} />)
  const row = () => screen.getByText('Groceries').closest('[data-testid="category-row"]') as HTMLElement
  await user.click(within(row()).getByRole('button', { name: 'Change icon' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('option', { name: 'account_balance_wallet' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(within(row()).getByText('account_balance_wallet')).toBeInTheDocument()
  // the list refetched (an AI icon landing on another category) keeps the pick
  rerender(<CategoriesStep existing={[{ ...food }, { ...pay, icon: 'savings' }]} {...props} />)
  expect(within(row()).getByText('account_balance_wallet')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: [], restore: [], icons: [{ id: 'cat-1', icon: 'account_balance_wallet' }] })
})

it('an archived category shows no icon button and keeps its icon: a pick dropped by Archive is not sent', async () => {
  const user = userEvent.setup()
  const old: ExistingCategory = { id: 'cat-3', name: 'Old hobby', type: 'expense', icon: 'cake', archived: true }
  const { onContinue } = renderStep({ existing: [food, pay, old] })
  const row = (name: string) => screen.getByText(name).closest('[data-testid="category-row"]') as HTMLElement
  expect(within(row('Old hobby')).queryByRole('button', { name: 'Change icon' })).not.toBeInTheDocument()
  await user.click(within(row('Groceries')).getByRole('button', { name: 'Change icon' }))
  await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'account_balance_wallet' }))
  await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
  expect(within(row('Groceries')).getByText('cake')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: ['cat-1'], restore: [], icons: [] })
})

it('archiving a category drops its icon pick for good: restored, it shows and sends the server icon', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [food, pay] })
  const row = () => screen.getByText('Groceries').closest('[data-testid="category-row"]') as HTMLElement
  await user.click(within(row()).getByRole('button', { name: 'Change icon' }))
  await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'account_balance_wallet' }))
  await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
  await user.click(screen.getByRole('button', { name: 'Restore Groceries' }))
  expect(within(row()).getByText('cake')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3].icons).toEqual([])
})

it('reseeds icons picked for existing categories from the draft', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [food], initialIcons: { 'cat-1': 'savings' } })
  expect(within(screen.getByText('Groceries').closest('[data-testid="category-row"]') as HTMLElement).getByText('savings')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][3].icons).toEqual([{ id: 'cat-1', icon: 'savings' }])
})

it('typing the name of an archived category restores it instead of adding a duplicate', async () => {
  const user = userEvent.setup()
  const old: ExistingCategory = { id: 'cat-3', name: 'Old hobby', type: 'expense', icon: 'cake', archived: true }
  const { onContinue } = renderStep({ existing: [food, old] })
  await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'old HOBBY{Enter}')
  expect(screen.getByRole('button', { name: 'Archive Old hobby' })).toBeInTheDocument()
  expect(screen.queryByDisplayValue('old HOBBY')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0]).toEqual([])
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: [], restore: ['cat-3'], icons: [] })
})

it('a new row renamed to an archived category restores that category on Continue', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [{ id: 'cat-9', name: 'Pets', type: 'expense', icon: 'pets', archived: true }] })
  const kids = screen.getByDisplayValue('Kids')
  await user.clear(kids)
  await user.type(kids, 'pets')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(onContinue.mock.calls[0][0].map((r: CategoryRow) => r.name)).not.toContain('pets')
  expect(onContinue.mock.calls[0][3]).toEqual({ archive: [], restore: ['cat-9'], icons: [] })
})

it('withdraws the untouched defaults once categories of the user arrive, keeping a renamed one', async () => {
  const user = userEvent.setup()
  const onContinue = vi.fn()
  const props = { onContinue, onSkip: vi.fn(), pending: false }
  const { rerender } = render(<CategoriesStep existing={[]} {...props} />)
  const kids = screen.getByDisplayValue('Kids')
  await user.clear(kids)
  await user.type(kids, 'Children')
  rerender(<CategoriesStep existing={[food, pay]} {...props} />)
  expect(removeButtons()).toHaveLength(1)
  expect(screen.getByDisplayValue('Children')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).map((r) => r.name)).toEqual(['Children'])
  expect(onContinue.mock.calls[0][2]).toEqual([])
})

it('cannot continue with every category archived and nothing new', async () => {
  const user = userEvent.setup()
  renderStep({ existing: [food] })
  await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
})

it('never submits a new row named like an existing category', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep({ existing: [food] })
  await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'GROCERIES{Enter}')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue)).toEqual([])
})

it('reseeds from a stored draft keeping keys, showing created ones as existing only', async () => {
  const user = userEvent.setup()
  const rows = [
    { key: 'k1', name: 'Groceries', type: 'expense', icon: 'cake' },
    { key: 'k2', name: 'Fun', type: 'expense', icon: 'movie' },
    { key: 'k4', name: 'Books', type: 'expense', icon: 'book' },
  ] as CategoryRow[]
  const { onContinue } = renderStep({ initialRows: rows, existing: [food] })
  expect(screen.getAllByTestId('category-row')).toHaveLength(3)
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).map((r) => r.key)).toEqual(['k2', 'k4'])
})

it('treats an unticked row of an older draft as removed', async () => {
  const user = userEvent.setup()
  const rows = [
    { key: 'k2', name: 'Fun', type: 'expense', icon: 'movie', checked: true },
    { key: 'k3', name: 'Kids', type: 'expense', icon: 'child_care', checked: false },
  ] as unknown as CategoryRow[]
  const { onContinue } = renderStep({ initialRows: rows })
  expect(screen.queryByDisplayValue('Kids')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).map((r) => r.key)).toEqual(['k2'])
})

it('Skip calls onSkip', async () => {
  const user = userEvent.setup()
  const { onSkip } = renderStep()
  await user.click(screen.getByRole('button', { name: 'Skip' }))
  expect(onSkip).toHaveBeenCalled()
})

it('is inert while pending', () => {
  renderStep({ pending: true })
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Skip' })).toBeDisabled()
})

it('flags a renamed or added category outside 3-64 characters and blocks Continue until it is fixed or removed', async () => {
  const user = userEvent.setup()
  const { onContinue } = renderStep()
  const first = screen.getAllByTestId('category-row')[0]
  const input = within(first).getByLabelText('Category name')
  await user.clear(input)
  await user.type(input, 'Fo')
  expect(screen.queryByText('Category name must be 3-64 characters')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  await user.tab()
  expect(within(first).getByText('Category name must be 3-64 characters')).toBeInTheDocument()
  expect(input).toHaveAttribute('aria-invalid', 'true')

  await user.type(input, 'od')
  expect(screen.queryByText('Category name must be 3-64 characters')).not.toBeInTheDocument()

  await user.type(within(screen.getByTestId('group-income')).getByPlaceholderText('Add your own'), 'Tx{Enter}')
  const added = screen.getAllByTestId('category-row').at(-1)!
  expect(within(added).getByText('Category name must be 3-64 characters')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and continue' })).toBeDisabled()
  await user.click(within(added).getByRole('button', { name: 'Remove Tx' }))
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(submitted(onContinue).map((r) => r.name)).not.toContain('Tx')
})

it('gives every row a keyboard-reachable drag handle on a desktop width, none on a phone', () => {
  renderStep({ existing: [food], initialRows: [{ key: 'k1', name: 'Pets', type: 'expense', icon: 'pets' }] })
  expect(screen.getByRole('button', { name: 'Reorder Groceries' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Reorder Pets' })).toHaveAttribute('tabindex', '0')
})

it('shows no drag handles on a phone or tablet width', () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: true, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  renderStep({ existing: [food] })
  expect(screen.queryByRole('button', { name: /^Reorder / })).not.toBeInTheDocument()
})

describe('icon suggestions', () => {
  let asked: string[]
  let excludes: (string | null)[]

  beforeEach(() => {
    window.econumoConfig = { AI_DECISIONS_ENABLED: true }
    asked = []
    excludes = []
    vi.mocked(trackEvent).mockClear()
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const name = new URL(request.url).searchParams.get('name') ?? ''
        asked.push(name)
        excludes.push(new URL(request.url).searchParams.get('exclude'))
        const icons: Record<string, string> = { Mortgage: 'house', Salary: '' }
        return HttpResponse.json({ success: true, message: '', data: { icon: icons[name] ?? 'pets' } })
      }),
    )
  })

  it('asks for an icon the other rows do not show', async () => {
    const user = userEvent.setup()
    renderStep()
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(asked).toEqual(['Mortgage']), { timeout: 3000 })
    const list = (excludes[0] ?? '').split(',')
    expect(list).toContain('shopping_cart')
    expect(list).not.toContain('radio_button_unchecked')
  })

  it('avoids the icons of live existing categories only, as the server does', async () => {
    const user = userEvent.setup()
    renderStep({ existing: [food, { id: 'cat-3', name: 'Old', type: 'expense', icon: 'delete', archived: true }] })
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(asked).toEqual(['Mortgage']), { timeout: 3000 })
    expect(excludes[0]).toBe('cake')
  })

  it('avoids the icons of the categories live in this step: a restored one counts', async () => {
    const user = userEvent.setup()
    renderStep({ existing: [food, { id: 'cat-3', name: 'Old', type: 'expense', icon: 'delete', archived: true }] })
    await user.click(screen.getByRole('button', { name: 'Restore Old' }))
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(asked).toEqual(['Mortgage']), { timeout: 3000 })
    expect(excludes[0]).toBe('cake,delete')
  })

  const suggested = () => vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.ICON_SUGGESTION_APPLIED)

  it('a typed row takes the suggested icon; untouched defaults ask nothing', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    expect(suggested()[0][1]).toEqual({ kind: 'category', source: 'onboarding' })
    expect(asked).toEqual(['Mortgage'])
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(submitted(onContinue).find((r) => r.name === 'Mortgage')).toMatchObject({ icon: 'house' })
    expect(submitted(onContinue)[0]).toMatchObject({ name: 'Groceries', icon: 'shopping_cart' })
  })

  it('a row renamed to a name with no suggestion goes back to its starting icon', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    const row = screen.getAllByTestId('category-row').find((r) => within(r).queryByDisplayValue('Mortgage'))!
    const input = within(row).getByLabelText('Category name')
    await user.clear(input)
    await user.type(input, 'Salary')
    await waitFor(() => expect(asked).toEqual(['Mortgage', 'Salary']), { timeout: 3000 })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(submitted(onContinue).find((r) => r.name === 'Salary')).toMatchObject({ icon: 'radio_button_unchecked' })
  })

  it('a renamed default asks for its new name', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    const input = within(screen.getAllByTestId('category-row')[0]).getByLabelText('Category name')
    await user.clear(input)
    await user.type(input, 'Mortgage')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(submitted(onContinue)[0]).toMatchObject({ name: 'Mortgage', icon: 'house' })
  })

  it('an icon picked by hand stays, whatever is typed after', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    const row = screen.getAllByTestId('category-row').find((r) => within(r).queryByDisplayValue('Mortgage'))!
    await user.click(within(row).getByRole('button', { name: 'Change icon' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('option', { name: 'wallet' }))
    const input = within(row).getByLabelText('Category name')
    await user.clear(input)
    await user.type(input, 'Vet')
    await new Promise((resolve) => setTimeout(resolve, 900))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(submitted(onContinue).find((r) => r.name === 'Vet')).toMatchObject({ icon: 'wallet', iconPicked: true })
    expect(asked).toEqual(['Mortgage'])
  })

  const iconsOf = (fn: ReturnType<typeof vi.fn>) => Object.fromEntries(submitted(fn).map((r) => [r.name, r.icon]))

  it('two typed rows with different suggestions settle, each keeping its icon, and stop asking', async () => {
    const errors = vi.spyOn(console, 'error')
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const name = new URL(request.url).searchParams.get('name') ?? ''
        asked.push(name)
        return HttpResponse.json({ success: true, message: '', data: { icon: name === 'Rent' ? 'home' : 'house' } })
      }),
    )
    const user = userEvent.setup()
    const { onContinue } = renderStep({ existing: [food] })
    const add = within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own')
    await user.type(add, 'Mortgage{Enter}')
    await waitFor(() => expect(asked).toEqual(['Mortgage']), { timeout: 3000 })
    await user.type(add, 'Rent{Enter}')
    await waitFor(() => expect(asked).toEqual(['Mortgage', 'Rent']), { timeout: 3000 })
    // Mortgage's list changed once Rent took its icon, so it asks once more (a category always asks the server)
    await waitFor(() => expect(asked).toEqual(['Mortgage', 'Rent', 'Mortgage']), { timeout: 3000 })
    await new Promise((resolve) => setTimeout(resolve, 1500))
    expect(asked).toHaveLength(3)
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(iconsOf(onContinue)).toEqual({ Mortgage: 'house', Rent: 'home' })
    expect(errors.mock.calls.flat().join(' ')).not.toContain('Maximum update depth')
    errors.mockRestore()
  })

  it('two rows suggested the same icon at once: the earlier keeps it, the later asks again for another', async () => {
    const errors = vi.spyOn(console, 'error')
    const excluded: (string | null)[] = []
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const params = new URL(request.url).searchParams
        asked.push(params.get('name') ?? '')
        excluded.push(params.get('exclude'))
        return HttpResponse.json({ success: true, message: '', data: { icon: (params.get('exclude') ?? '').includes('house') ? 'savings' : 'house' } })
      }),
    )
    const user = userEvent.setup()
    const { onContinue } = renderStep({
      existing: [food],
      initialRows: [
        { key: 'r1', name: 'Mortgage', type: 'expense', icon: 'radio_button_unchecked' },
        { key: 'r2', name: 'Rent', type: 'expense', icon: 'radio_button_unchecked' },
      ],
    })
    await waitFor(() => expect(asked.length).toBeGreaterThanOrEqual(3), { timeout: 3000 })
    expect(excluded.some((e) => e?.split(',').includes('house'))).toBe(true)
    await new Promise((resolve) => setTimeout(resolve, 1500))
    const settled = asked.length
    expect(settled).toBeLessThanOrEqual(4)
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(iconsOf(onContinue)).toEqual({ Mortgage: 'house', Rent: 'savings' })
    expect(errors.mock.calls.flat().join(' ')).not.toContain('Maximum update depth')
    errors.mockRestore()
  })

  const serveIcons = (icons: Record<string, string>) =>
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        const name = new URL(request.url).searchParams.get('name') ?? ''
        asked.push(name)
        return HttpResponse.json({ success: true, message: '', data: { icon: icons[name] ?? '' } })
      }),
    )

  it('a default withdrawn from view does not keep its icon from a typed row', async () => {
    serveIcons({ Mortgage: 'shopping_cart' })
    const user = userEvent.setup()
    const onContinue = vi.fn()
    const props = { onContinue, onSkip: vi.fn(), pending: false }
    const { rerender } = render(<CategoriesStep existing={[]} {...props} />)
    rerender(<CategoriesStep existing={[pay]} {...props} />)
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(iconsOf(onContinue)).toEqual({ Mortgage: 'shopping_cart' })
  })

  it('a suggestion another row took first is not counted as applied', async () => {
    serveIcons({ Mortgage: 'house', Rent: 'house' })
    const user = userEvent.setup()
    const { onContinue } = renderStep({
      existing: [food],
      initialRows: [
        { key: 'r1', name: 'Mortgage', type: 'expense', icon: 'radio_button_unchecked' },
        { key: 'r2', name: 'Rent', type: 'expense', icon: 'radio_button_unchecked' },
      ],
    })
    await waitFor(() => expect(asked).toEqual(['Mortgage', 'Rent', 'Rent']), { timeout: 3000 })
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(suggested()).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(iconsOf(onContinue)).toEqual({ Mortgage: 'house', Rent: 'radio_button_unchecked' })
  })

  it('a row whose starting icon another row shows by now goes back to the placeholder', async () => {
    serveIcons({ Mortgage: 'house', Food: 'shopping_cart' })
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    const first = screen.getAllByTestId('category-row')[0]
    const input = within(first).getByLabelText('Category name')
    await user.clear(input)
    await user.type(input, 'Mortgage')
    await waitFor(() => expect(suggested()).toHaveLength(1), { timeout: 3000 })
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Food{Enter}')
    await waitFor(() => expect(suggested()).toHaveLength(2), { timeout: 3000 })
    await user.clear(input)
    await user.type(input, 'Stuff')
    await waitFor(() => expect(asked).toContain('Stuff'), { timeout: 3000 })
    await new Promise((resolve) => setTimeout(resolve, 300))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(iconsOf(onContinue)).toMatchObject({ Stuff: 'radio_button_unchecked', Food: 'shopping_cart' })
  })

  it('without AI nothing is asked', async () => {
    window.econumoConfig = {}
    const user = userEvent.setup()
    renderStep()
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Mortgage{Enter}')
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(asked).toEqual([])
  })
})

describe('in the UI language', () => {
  afterEach(async () => {
    await act(() => i18n.changeLanguage('en'))
  })

  it('re-labels untouched defaults on a language switch, keeps a renamed row, and submits the current labels', async () => {
    const user = userEvent.setup()
    const { onContinue } = renderStep()
    const names = () => screen.getAllByLabelText(/Category name|Kategoriename/).map((el) => (el as HTMLInputElement).value)
    await user.clear(screen.getAllByLabelText('Category name')[1])
    await user.type(screen.getAllByLabelText('Category name')[1], 'Rent')
    await act(() => i18n.changeLanguage('de'))
    expect(names().slice(0, 3)).toEqual(['Lebensmittel', 'Rent', 'Nebenkosten'])
    expect(names()).toContain('Haustiere')
    await user.click(screen.getByRole('button', { name: 'Speichern und weiter' }))
    const rows = submitted(onContinue)
    expect(rows[0]).toMatchObject({ name: 'Lebensmittel', labelKey: 'onboarding.categories.groceries' })
    expect(rows[1].name).toBe('Rent')
    expect(rows[1].labelKey).toBeUndefined()
  })

  it('a stored draft with label keys reloads in the current language', async () => {
    await act(() => i18n.changeLanguage('de'))
    renderStep({
      initialRows: [
        { key: 'k1', name: 'Pets', labelKey: 'onboarding.categories.pets', type: 'expense', icon: 'pets' },
        { key: 'k2', name: 'Rent', type: 'expense', icon: 'home' },
      ],
    })
    expect(screen.getAllByLabelText('Kategoriename').map((el) => (el as HTMLInputElement).value)).toEqual(['Haustiere', 'Rent'])
  })
})

describe('CategoriesStepBody', () => {
  const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
  let routes: ReturnType<typeof stepRoutes>

  function renderBody(categories: unknown[], first: Parameters<typeof server.use> = [], staleCache?: unknown[]) {
    routes = stepRoutes()
    server.use(...first, ...coreHandlers({ categories, user: userWith('') }), ...routes.handlers)
    const onDone = vi.fn(() => Promise.resolve())
    const onSkip = vi.fn(() => Promise.resolve())
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    if (staleCache) {
      // what a CSV import leaves behind: the list cached before it, invalidated but not refetched
      queryClient.setQueryData(queryKeys.categories, staleCache)
      void queryClient.invalidateQueries({ queryKey: queryKeys.categories, refetchType: 'none' })
    }
    render(
      <QueryClientProvider client={queryClient}>
        <CategoriesStepBody onDone={onDone} onSkip={onSkip} />
      </QueryClientProvider>,
    )
    return { onDone, onSkip }
  }

  beforeEach(() => {
    localStorage.clear()
    vi.mocked(trackEvent).mockClear()
  })

  it('reports removed, renamed and custom categories by catalogue key once the save lands', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody([])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Remove Kids' }))
    await user.click(screen.getByRole('button', { name: 'Remove Pets' }))
    const groceries = screen.getByDisplayValue('Groceries')
    await user.clear(groceries)
    await user.type(groceries, 'Food')
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Gym{Enter}')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const calls = vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.ONBOARDING_CATEGORIES_COMPLETE)
    expect(calls).toEqual([[METRICS.ONBOARDING_CATEGORIES_COMPLETE, { renamed: 'groceries', custom: 1, offered: 14, archived: 0, restored: 0, iconChanged: 0 }]])
    const removed = vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.ONBOARDING_CATEGORY_REMOVED)
    expect(removed).toEqual([
      [METRICS.ONBOARDING_CATEGORY_REMOVED, { category: 'kids' }],
      [METRICS.ONBOARDING_CATEGORY_REMOVED, { category: 'pets' }],
    ])
  })

  it('a reload before Save and continue brings back the edits, and the save then creates each row once', async () => {
    setToken('tok', 'u1')
    const user = userEvent.setup()
    renderBody([])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Remove Kids' }))
    await user.type(within(screen.getByTestId('group-expense')).getByPlaceholderText('Add your own'), 'Gym{Enter}')
    cleanup()
    const { onDone } = renderBody([])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    expect(screen.queryByDisplayValue('Kids')).not.toBeInTheDocument()
    expect(screen.getByDisplayValue('Gym')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    const names = routes.srv.calls[0].body.categories.map((c: { name: string }) => c.name)
    expect(names.filter((n: string) => n === 'Gym')).toHaveLength(1)
    expect(names).not.toContain('Kids')
    expect(loadDraft('u1')!.forms?.categories).toBeUndefined()
  })

  it('sends no removal events when nothing was changed', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody([])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, { renamed: '', custom: 0, offered: 14, archived: 0, restored: 0, iconChanged: 0 })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORY_REMOVED, expect.anything())
  })

  it('Continue posts one save-categories with every row in display order, then moves on', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody([])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls).toHaveLength(1)
    const body = routes.srv.calls[0].body
    expect(body.order).toBeUndefined()
    expect(body.categories).toHaveLength(14)
    expect(body.categories[0]).toEqual({ key: expect.any(String), name: 'Groceries', type: 'expense', icon: expect.any(String) })
    expect(loadDraft('u1')!.keys.categories).toBeUndefined()
    expect('id' in body).toBe(false)
  })

  it('a user who already has categories continues with no new rows', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody(fixtureCategories)
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls.map((c) => c.body.categories)).toEqual([[]])
    expect(routes.srv.calls[0].body.archive).toBeUndefined()
    expect(routes.srv.calls[0].body.restore).toBeUndefined()
  })

  it('the review sends archive and restore for the flipped categories, leaves them out when untouched, and counts them', async () => {
    const user = userEvent.setup()
    const archived = { id: 'cat-old', ownerUserId: 'u1', name: 'Old hobby', position: 9, type: 'expense', icon: 'cake', isArchived: 1, createdAt: '2026-11-08 21:37:17', updatedAt: '2026-11-08 21:37:17' }
    const { onDone } = renderBody([...fixtureCategories, archived])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    const live = fixtureCategories.find((c) => c.isArchived === 0)!
    await user.click(screen.getByRole('button', { name: `Archive ${live.name}` }))
    await user.click(screen.getByRole('button', { name: 'Restore Old hobby' }))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[0].body).toMatchObject({ categories: [], archive: [live.id], restore: ['cat-old'] })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, { renamed: '', custom: 0, offered: 0, archived: 1, restored: 1, iconChanged: 0 })
  })

  it('waits for the refetch of a list cached before an import: no defaults are offered or created', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody(fixtureCategories, [], [])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    expect(removeButtons()).toHaveLength(0)
    expect(screen.getByRole('button', { name: 'Archive Food' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls[0].body.categories).toEqual([])
  })

  it('a stored draft from a failed submit reseeds the form and resends its key', async () => {
    const rows: CategoryRow[] = [
      { key: 'k1', name: 'Gifts', type: 'expense', icon: 'redeem' },
      { key: 'k2', name: 'Fun', type: 'expense', icon: 'movie' },
    ]
    saveDraft('u1', { ...emptyDraft(), keys: { categories: 'key-cats' }, categoryRows: rows })
    const user = userEvent.setup()
    const { onDone } = renderBody(fixtureCategories)
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    expect(screen.getByDisplayValue('Gifts')).toBeInTheDocument()
    expect(screen.getByDisplayValue('Fun')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(routes.srv.calls.map((c) => [c.key, c.body.categories.map((r: CategoryRow) => r.key)])).toEqual([['key-cats', ['k1', 'k2']]])
    expect(loadDraft('u1')!.keys.categories).toBeUndefined()
  })

  it('an archived category of the user keeps its default name out of the offered rows and is listed as archived', async () => {
    // get-category-list as the server sends it: archived categories are included, isArchived 1
    renderBody([{ id: 'cat-a', ownerUserId: 'u1', name: 'Groceries', position: 0, type: 'expense', icon: 'shopping_cart', isArchived: 1, createdAt: '2026-11-08 21:37:17', updatedAt: '2026-11-08 21:37:17' }])
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    expect(screen.queryByDisplayValue('Groceries')).not.toBeInTheDocument()
    expect(screen.getByDisplayValue('Housing')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Restore Groceries' })).toBeInTheDocument()
  })

  it('a failed save shows the error and stays on the step', async () => {
    const user = userEvent.setup()
    const { onDone } = renderBody([])
    server.use(http.post('*/api/v1/onboarding/save-categories', () => HttpResponse.json({ success: false, message: 'Nope', code: 400, errors: {} }, { status: 400 })))
    await screen.findByRole('heading', { name: 'What do you spend on?' })
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Nope')
    expect(onDone).not.toHaveBeenCalled()
  })

  it('a failed category list shows the error with a retry instead of the defaults', async () => {
    let fail = true
    renderBody([], [
      http.get('*/api/v1/category/get-category-list', () =>
        fail ? HttpResponse.json({ success: false, message: 'Server down' }, { status: 500 }) : ok({ items: fixtureCategories }),
      ),
    ])
    const user = userEvent.setup()
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Remove / })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save and continue' })).not.toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Food')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove Food' })).not.toBeInTheDocument()
  })
})
