import type { ReactNode } from 'react'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { AccountsStep, type ExistingAccount } from './AccountsStep'
import { CategoriesStep, type ExistingCategory } from './CategoriesStep'
import type { AccountsForm, CategoriesForm, CategoryRow } from './draft'

// A reload is a fresh mount seeded with the form the last mount reported.

vi.mock('@/components/SortableList', () => ({
  SortableList: <T extends { id: string }>({
    items,
    onReorder,
    renderItem,
  }: {
    items: T[]
    onReorder: (orderedIds: string[], movedId: string) => void
    renderItem: (item: T, handle: { attributes: Record<string, never>; listeners: undefined }) => ReactNode
  }) => (
    <ul>
      {items.map((item, i) => (
        <li key={item.id}>
          {renderItem(item, { attributes: {}, listeners: undefined })}
          {i > 0 && (
            <button
              type="button"
              aria-label={`move-up ${item.id}`}
              onClick={() => {
                const ids = items.map((x) => x.id)
                ;[ids[i - 1], ids[i]] = [ids[i], ids[i - 1]]
                onReorder(ids, item.id)
              }}
            />
          )}
        </li>
      ))}
    </ul>
  ),
}))

beforeEach(() => {
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

describe('Categories after a reload', () => {
  const food: ExistingCategory = { id: 'cat-1', name: 'Groceries', type: 'expense', icon: 'cake' }
  let form: CategoriesForm | undefined

  function mount(existing: ExistingCategory[] = []) {
    const onContinue = vi.fn()
    render(
      <CategoriesStep
        existing={existing}
        initialForm={form}
        onFormChange={(f) => (form = f)}
        onContinue={onContinue}
        onSkip={vi.fn()}
        pending={false}
      />,
    )
    return onContinue
  }
  const reload = (existing: ExistingCategory[] = []) => {
    cleanup()
    return mount(existing)
  }
  const expenseNames = () =>
    within(screen.getByTestId('group-expense'))
      .getAllByTestId('category-row')
      .map((r) => within(r).queryByLabelText('Category name')?.getAttribute('value') ?? r.textContent)

  beforeEach(() => {
    form = undefined
  })

  it('keeps an unsaved order and sends it on Save and continue', async () => {
    const user = userEvent.setup()
    mount()
    const pets = screen.getByDisplayValue('Pets').closest('li')!
    await user.click(within(pets).getByRole('button', { name: /^move-up / }))
    const before = expenseNames()
    const onContinue = reload()
    expect(expenseNames()).toEqual(before)
    expect(before.indexOf('Pets')).toBeLessThan(before.indexOf('Kids'))
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    const [rows, order] = onContinue.mock.calls[0] as [CategoryRow[], string[]]
    expect(order).toEqual(rows.map((r) => r.key))
    // the analytics list of offered defaults survives too
    expect(onContinue.mock.calls[0][2]).toHaveLength(14)
  })

  it('keeps renames, removals and text typed under Add your own; every default removed stays removed', async () => {
    const user = userEvent.setup()
    mount()
    await user.clear(screen.getByDisplayValue('Groceries'))
    await user.type(screen.getAllByLabelText('Category name')[0], 'Food')
    await user.click(screen.getByRole('button', { name: 'Remove Kids' }))
    const keys = form!.rows.map((r) => r.key)
    reload()
    expect(screen.getByDisplayValue('Food')).toBeInTheDocument()
    expect(screen.queryByDisplayValue('Kids')).not.toBeInTheDocument()
    expect(form!.rows.map((r) => r.key)).toEqual(keys)
    for (const button of screen.getAllByRole('button', { name: /^Remove / })) await user.click(button)
    await user.type(within(screen.getByTestId('group-income')).getByPlaceholderText('Add your own'), 'Tips')
    const onContinue = reload()
    // the text left in the field becomes its row, as though the field had lost focus
    expect(screen.getAllByTestId('category-row')).toHaveLength(1)
    expect(screen.getByDisplayValue('Tips')).toBeInTheDocument()
    expect(within(screen.getByTestId('group-income')).getByPlaceholderText('Add your own')).toHaveValue('')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect((onContinue.mock.calls[0][0] as CategoryRow[]).map((r) => r.name)).toEqual(['Tips'])
  })

  it('a row renamed to an archived category survives the reload and restores it', async () => {
    const user = userEvent.setup()
    const gym: ExistingCategory = { id: 'cat-3', name: 'Gym', type: 'expense', icon: 'fitness', archived: true }
    const pay: ExistingCategory = { id: 'cat-2', name: 'Paycheck', type: 'income', icon: 'work' }
    form = {
      rows: [{ key: 'k1', name: 'Sport', type: 'expense', icon: 'sports' }],
      order: [], reordered: false, icons: {}, archived: {}, adding: { expense: '', income: '' }, offered: [], fromDefaults: false,
    }
    mount([gym, pay])
    await user.clear(screen.getByDisplayValue('Sport'))
    await user.type(screen.getByLabelText('Category name'), 'Gym')
    const onContinue = reload([gym, pay])
    expect(screen.getByDisplayValue('Gym')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][3]).toMatchObject({ restore: ['cat-3'] })
  })

  it('an archive undone before the reload leaves no choice behind', async () => {
    const user = userEvent.setup()
    mount([food])
    await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
    await user.click(screen.getByRole('button', { name: 'Restore Groceries' }))
    expect(form!.archived).toEqual({})
  })

  it('keeps an existing category archived; archived meanwhile elsewhere, it is not restored', async () => {
    const user = userEvent.setup()
    const pay: ExistingCategory = { id: 'cat-2', name: 'Paycheck', type: 'income', icon: 'work' }
    mount([food, pay])
    await user.click(screen.getByRole('button', { name: 'Archive Groceries' }))
    let onContinue = reload([food, pay])
    expect(screen.getByRole('button', { name: 'Restore Groceries' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][3]).toMatchObject({ archive: ['cat-1'], restore: [] })
    onContinue = reload([{ ...food, archived: true }, pay])
    expect(screen.getByRole('button', { name: 'Restore Groceries' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][3]).toMatchObject({ archive: [], restore: [] })
  })
})

describe('Accounts after a reload', () => {
  const card: ExistingAccount = { id: 'a1', name: 'Card', icon: 'credit_card', balance: '10', currencyId: 'cur-usd' }
  let form: AccountsForm | undefined

  function mount(existing: ExistingAccount[] = []) {
    server.use(...coreHandlers())
    const onContinue = vi.fn()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={queryClient}>
        <AccountsStep
          existing={existing}
          initialForm={form}
          onFormChange={(f) => (form = f)}
          onContinue={onContinue}
          onSkip={vi.fn()}
          pending={false}
        />
      </QueryClientProvider>,
    )
    return onContinue
  }
  const reload = (existing: ExistingAccount[] = []) => {
    cleanup()
    return mount(existing)
  }
  const ready = () => waitFor(() => expect(screen.getByRole('button', { name: /^Main currency/ })).toHaveAccessibleName(/^Main currency: [A-Z]{3}$/))

  beforeEach(() => {
    form = undefined
  })

  it('keeps typed rows, a blank row and raw balance text, and creates them under the same keys', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.clear(screen.getByLabelText('Account name'))
    await user.type(screen.getByLabelText('Account name'), 'Wallet')
    await user.type(screen.getByLabelText('Balance'), '12.5')
    await user.click(screen.getByRole('button', { name: 'Add account' }))
    const key = form!.rows[0].key
    const onContinue = reload()
    await ready()
    expect(screen.getAllByLabelText('Account name').map((i) => (i as HTMLInputElement).value)).toEqual(['Wallet', ''])
    expect(screen.getAllByLabelText('Balance')[0]).toHaveValue('12.5')
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    expect(onContinue.mock.calls[0][0]).toEqual([expect.objectContaining({ key, name: 'Wallet', balance: '12.5' })])
  })

  it('a currency picked on a row leaves Main where it was after the reload', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    const main = screen.getByRole('button', { name: /^Main currency/ }).getAttribute('aria-label')
    await user.click(screen.getAllByLabelText(/^(Currency|Choose currency for .+)$/)[0])
    await user.click(await screen.findByRole('option', { name: /^EUR/ }))
    expect(screen.getByRole('button', { name: /^Main currency/ })).toHaveAttribute('aria-label', main!)
    reload()
    await ready()
    expect(screen.getByRole('button', { name: /^Main currency/ })).toHaveAttribute('aria-label', main!)
  })

  it('a Main never picked follows accounts that arrived while the form was away', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    expect(form!.mainCurrencyId).toBeNull()
    await user.click(screen.getByRole('button', { name: /^Remove/ }))
    reload([{ ...card, currencyId: 'cur-eur' }])
    await waitFor(() => expect(screen.getByRole('button', { name: /^Main currency/ })).toHaveAccessibleName('Main currency: EUR'))
  })

  it('an account that appeared while the form was away takes over the row of its name', async () => {
    const wallet: ExistingAccount = { id: 'a9', name: 'Wallet', icon: 'wallet', balance: '5', currencyId: 'cur-usd' }
    form = {
      rows: [{ key: 'k1', name: 'Wallet', balance: '', currencyId: '', icon: 'wallet', edited: {} }],
      extraCurrencyIds: [], mainCurrencyId: 'cur-usd', currencies: {}, icons: {}, balances: {}, hidden: {},
      considered: [], notes: {}, conflicts: [], knownAccounts: [],
    }
    mount([wallet])
    await ready()
    expect(screen.queryAllByLabelText('Account name')).toHaveLength(0)
    expect(form!.considered).toEqual(['a9'])
  })

  it('balances typed in another UI language are rewritten for this one', async () => {
    form = {
      rows: [{ key: 'k1', name: 'Wallet', balance: '1,5', currencyId: 'cur-usd', icon: 'wallet', edited: { balance: true } }],
      extraCurrencyIds: [], mainCurrencyId: 'cur-usd', currencies: {}, icons: {}, balances: {}, hidden: {},
      considered: [], notes: {}, conflicts: [], locale: 'de',
    }
    mount()
    await ready()
    expect(screen.getByLabelText('Balance')).toHaveValue('1.5')
  })

  it('a removed Cash row does not come back', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.click(screen.getByRole('button', { name: /^Remove/ }))
    reload()
    await ready()
    expect(screen.queryAllByLabelText('Account name')).toHaveLength(0)
  })

  it('keeps an existing account archived and a balance typed into it', async () => {
    const user = userEvent.setup()
    mount([card, { ...card, id: 'a2', name: 'Bank' }])
    await ready()
    const bank = () => screen.getByRole('textbox', { name: /Bank/ })
    await user.clear(bank())
    await user.type(bank(), '99')
    await user.click(screen.getByRole('button', { name: 'Archive Card' }))
    const onContinue = reload([card, { ...card, id: 'a2', name: 'Bank' }])
    await ready()
    expect(screen.getByRole('button', { name: 'Restore Card' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save and continue' }))
    const review = onContinue.mock.calls[0][3]
    expect(review.hide).toEqual(['a1'])
    expect(review.balances).toEqual([{ accountId: 'a2', balance: '99' }])
  })
})
