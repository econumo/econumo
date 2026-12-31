import { cleanup, render as rtlRender, screen, within } from '@testing-library/react'
import type { ReactElement } from 'react'
import type { AccountDto } from '@/api/dto/account'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe, fixtureOwner } from '@/test/fixtures'
import { userClient, userClientWrapper } from '@/test/moneyFormat'
import { TransactionRow } from './TransactionRow'
import type { ViewTransaction } from './useAccountTransactions'

const pageAccount = {
  id: 'a1',
  owner: fixtureOwner,
  folderId: null,
  name: 'Cash',
  position: 0,
  currency: { id: 'usd', code: 'USD', symbol: '$', fractionDigits: 2 },
  balance: '100',
  type: 1,
  icon: 'wallet',
  sharedAccess: [],
} as unknown as AccountDto

const baseTx = {
  id: 't1',
  author: fixtureOwner,
  type: 'expense',
  accountId: 'a1',
  accountRecipientId: null,
  amount: '9.99',
  amountRecipient: '9.99',
  categoryId: 'cat1',
  description: '',
  payeeId: null,
  tagId: null,
  date: '2026-07-02 09:30:00',
  account: pageAccount,
  category: { id: 'cat1', name: 'Groceries', icon: 'fastfood' },
  isInFuture: false,
  recurringId: null,
} as unknown as ViewTransaction

function render(ui: ReactElement, recipe?: NumberRecipe) {
  return rtlRender(ui, { wrapper: userClientWrapper(userClient(recipe)) })
}

function renderRow(overrides: Partial<ViewTransaction> = {}, recipe?: NumberRecipe) {
  render(<TransactionRow transaction={{ ...baseTx, ...overrides } as ViewTransaction} pageAccount={pageAccount} />, recipe)
  return document.querySelector('[data-testid="tx-t1"]') as HTMLElement
}

const recurringIcon = () => screen.queryByLabelText('Recurring transaction')

it('shows no recurring icon on a hand-entered transaction', () => {
  renderRow()
  expect(recurringIcon()).toBeNull()
})

it('shows the recurring icon on a transaction posted from a template', () => {
  renderRow({ recurringId: 'r1' })
  expect(recurringIcon()).toBeInTheDocument()
})

it('shows the recurring icon on an unposted virtual row', () => {
  renderRow({ recurring: { id: 'r1' } as ViewTransaction['recurring'] })
  expect(recurringIcon()).toBeInTheDocument()
})

it('does NOT dim a posted transaction — it is settled money', () => {
  const row = renderRow({ recurringId: 'r1' })
  expect(row.className).not.toContain('opacity-50')
})

it('dims the unposted virtual row', () => {
  const row = renderRow({ recurring: { id: 'r1' } as ViewTransaction['recurring'] })
  expect(row.className).toContain('opacity-50')
})

it('renders the title and amount notes when provided, and neither by default', () => {
  render(
    <TransactionRow
      transaction={baseTx}
      pageAccount={pageAccount}
      titleNote="Monthly"
      amountNote={<span>2026-09-17</span>}
    />,
  )
  expect(screen.getByText('Monthly')).toBeInTheDocument()
  expect(screen.getByText('2026-09-17')).toBeInTheDocument()

  cleanup()
  renderRow()
  expect(screen.queryByText('Monthly')).toBeNull()
  expect(screen.queryByText('2026-09-17')).toBeNull()
})

it('renders the icon after the name, and the name still truncates', () => {
  renderRow({ recurringId: 'r1', category: { id: 'cat1', name: 'Groceries', icon: 'fastfood' } as ViewTransaction['category'] })
  const name = screen.getByTitle('Groceries')
  expect(name.className).toContain('truncate')
  const icon = recurringIcon()
  // DOCUMENT_POSITION_FOLLOWING: the icon comes after the name in document order
  expect(name.compareDocumentPosition(icon!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('lets the title note wrap below the name instead of taking its width', () => {
  render(
    <TransactionRow
      transaction={{ ...baseTx, recurringId: 'r1', category: { id: 'cat1', name: 'Groceries', icon: 'fastfood' } } as ViewTransaction}
      pageAccount={pageAccount}
      titleNote="Every 2 weeks"
    />,
  )
  const note = screen.getByText('Every 2 weeks')
  expect(note.parentElement).toHaveClass('flex-wrap')
  expect(note).not.toHaveClass('shrink-0')
  // the name and its icon move as one item, so the icon never wraps away from the name
  const name = screen.getByTitle('Groceries').parentElement
  expect(name).toHaveClass('max-w-full')
  expect(name).toContainElement(recurringIcon() as HTMLElement)
  expect(name).not.toContainElement(note)
})

it('shows labels beside the tag', () => {
  const row = renderRow({
    tag: { id: 'tg1', name: 'Italy 2026', icon: 'tag' },
    labels: [
      { id: 'lb1', name: 'Kitty', icon: 'label' },
      { id: 'lb2', name: 'Doggo', icon: 'label' },
    ],
  } as Partial<ViewTransaction>)
  expect(row).toHaveTextContent('Italy 2026')
  expect(row).toHaveTextContent('Kitty')
  expect(row).toHaveTextContent('Doggo')
})

it('shows labels even when the transaction has no tag', () => {
  const row = renderRow({ labels: [{ id: 'lb1', name: 'Kitty', icon: 'label' }] } as Partial<ViewTransaction>)
  expect(row).toHaveTextContent('Kitty')
})

it('marks an imported transaction with the import glyph', () => {
  renderRow({ isImported: 1 })
  expect(screen.getByLabelText('Imported')).toBeInTheDocument()
})

it('shows no import glyph on a hand-entered transaction', () => {
  renderRow({ isImported: 0 })
  expect(screen.queryByLabelText('Imported')).toBeNull()
})

it('marks a transaction the AI classified with a sparkle instead of the import glyph', () => {
  renderRow({ isImported: 1, isAiAssigned: 1 })
  expect(screen.getByLabelText('Set by AI')).toBeInTheDocument()
  expect(screen.getByTitle('Set by AI')).toBeInTheDocument()
  expect(screen.queryByLabelText('Imported')).toBeNull()
})

it('shows the import glyph, not the sparkle, once the AI-chosen category and payee are gone', () => {
  renderRow({ isImported: 1, isAiAssigned: 1, categoryId: null, category: undefined, payeeId: null, payee: undefined })
  expect(screen.queryByLabelText('Set by AI')).toBeNull()
  expect(screen.getByLabelText('Imported')).toBeInTheDocument()
})

it('shows the import glyph and no sparkle when the AI did not classify the transaction', () => {
  renderRow({ isImported: 1, isAiAssigned: 0 })
  expect(screen.queryByLabelText('Set by AI')).toBeNull()
  expect(screen.getByLabelText('Imported')).toBeInTheDocument()
})

it('never promotes a label to the row title', () => {
  // the title chain is category -> description -> tag -> payee; a
  // label stays a badge, so a title-less row reads "Uncategorized"
  const row = renderRow({
    category: undefined,
    labels: [{ id: 'lb1', name: 'Kitty', icon: 'label' }],
  } as Partial<ViewTransaction>)
  expect(row).toHaveTextContent('Uncategorized')
  expect(row.textContent?.match(/Kitty/g) ?? []).toHaveLength(1)
})

describe('global mode (no page account)', () => {
  const card = { ...pageAccount, id: 'a2', name: 'Card', icon: 'credit_card' } as AccountDto

  it('names the account with its icon on the right, under the amount', () => {
    render(<TransactionRow transaction={baseTx} />)
    const line = screen.getByTestId('tx-account-t1')
    expect(line.closest('[data-testid="amount-col-t1"]')).not.toBeNull()
    expect(line).toHaveTextContent(pageAccount.icon)
  })

  it('shows the author avatar only when asked, regardless of sharing', () => {
    render(<TransactionRow transaction={baseTx} showAuthor />)
    expect(screen.getByTitle(fixtureOwner.name)).toBeInTheDocument()
    cleanup()
    render(<TransactionRow transaction={baseTx} showAuthor={false} />)
    expect(screen.queryByTitle(fixtureOwner.name)).not.toBeInTheDocument()
  })

  it('shows the account name line and signs expense/income', () => {
    render(<TransactionRow transaction={baseTx} />)
    expect(screen.getByTestId('tx-account-t1')).toHaveTextContent('Cash')
    expect(screen.getByTestId('amount-col-t1').firstElementChild?.textContent).toBe('\u2212$9.99')

    cleanup()
    render(<TransactionRow transaction={{ ...baseTx, type: 'income' } as ViewTransaction} />)
    expect(screen.getByTestId('amount-col-t1').firstElementChild?.textContent).toBe('+$9.99')
  })

  it('shows From → To for a transfer, its description as title, and no sign', () => {
    const transfer = {
      ...baseTx,
      type: 'transfer',
      accountRecipientId: 'a2',
      accountRecipient: card,
      amount: '100',
      amountRecipient: '100',
      categoryId: null,
      category: undefined,
      description: 'move money',
    } as unknown as ViewTransaction
    render(<TransactionRow transaction={transfer} />)
    const line = screen.getByTestId('tx-account-t1')
    expect(within(line).getByText('Cash')).toBeInTheDocument()
    expect(within(line).getByText('Card')).toBeInTheDocument()
    expect(line).toHaveTextContent('→')
    expect(screen.getByText('move money')).toBeInTheDocument()
    expect(screen.queryByText(/Transfer to/)).not.toBeInTheDocument()
    expect(screen.getByTestId('amount-col-t1').firstElementChild?.textContent).toBe('$100.00')
  })

  it('a transfer out of a hidden account shows the amount received, in the recipient currency', () => {
    const euro = { ...card, currency: { id: 'eur', code: 'EUR', symbol: '€', fractionDigits: 2 } } as unknown as AccountDto
    const transfer = {
      ...baseTx,
      type: 'transfer',
      account: undefined,
      accountRecipientId: 'a2',
      accountRecipient: euro,
      amount: '100',
      amountRecipient: '92.5',
      categoryId: null,
      category: undefined,
    } as unknown as ViewTransaction
    render(<TransactionRow transaction={transfer} />)
    expect(screen.getByTestId('amount-col-t1').firstElementChild?.textContent).toBe('\u20ac92.50')
  })

  it('falls back to the Transfer type label when a transfer has no description', () => {
    const transfer = {
      ...baseTx,
      type: 'transfer',
      accountRecipientId: 'a2',
      accountRecipient: card,
      categoryId: null,
      category: undefined,
      description: '',
    } as unknown as ViewTransaction
    render(<TransactionRow transaction={transfer} />)
    expect(screen.getByTitle('Transfer')).toBeInTheDocument()
  })

  it('shows no account line on the account page', () => {
    renderRow()
    expect(screen.queryByTestId('tx-account-t1')).toBeNull()
  })
})

it('renders no not-saved marker on a row that has a waiting change', async () => {
  const { loadPendingWrites, mutate } = await import('@/features/pendingWrites/store')
  const { addChange } = await import('@/features/pendingWrites/queue')
  await loadPendingWrites('u1')
  await mutate((ops) => addChange(ops, { kind: 'tx-delete', txId: 't1', previous: null }, { key: 'k1', seq: 1 }, false))
  renderRow()
  expect(screen.queryByText('Not saved')).toBeNull()
})

describe('amount', () => {
  const amountText = () => screen.getByTestId('amount-col-t1').firstElementChild?.textContent

  it('places the label where the number format puts it, styled apart from the number', () => {
    renderRow()
    expect(amountText()).toBe('\u2212$9.99')
    expect(screen.getByText('$').className).toContain('text-muted-foreground')
    cleanup()
    renderRow({}, fixtureDeRecipe)
    expect(amountText()).toBe('\u22129,99\u00a0$')
    expect(screen.getByText('$').className).toContain('text-muted-foreground')
  })

  it('signs income with a plus and keeps the stored digits beyond the currency', () => {
    renderRow({ type: 'income', amount: '1234.567' } as Partial<ViewTransaction>, fixtureDeRecipe)
    expect(amountText()).toBe('+1.234,567\u00a0$')
  })

  it('on the recipient page a cross-currency transfer shows the received side in its currency', () => {
    const euroPage = { ...pageAccount, id: 'a2', name: 'Euro', currency: { id: 'eur', code: 'EUR', symbol: '\u20ac', fractionDigits: 2 } } as unknown as AccountDto
    const transfer = {
      ...baseTx, type: 'transfer', accountRecipientId: 'a2', accountRecipient: euroPage, amount: '100', amountRecipient: '92.5',
      categoryId: null, category: undefined,
    } as unknown as ViewTransaction
    render(<TransactionRow transaction={transfer} pageAccount={euroPage} />, fixtureDeRecipe)
    expect(amountText()).toBe('+92,50\u00a0\u20ac')
    cleanup()
    render(<TransactionRow transaction={transfer} pageAccount={pageAccount} />, fixtureDeRecipe)
    expect(amountText()).toBe('\u2212100,00\u00a0$')
  })

  it('omitCurrency drops the symbol only for the page account currency, on both sides of a cross-currency transfer', () => {
    const euroPage = { ...pageAccount, id: 'a2', name: 'Euro', currency: { id: 'eur', code: 'EUR', symbol: '\u20ac', fractionDigits: 2 } } as unknown as AccountDto
    const transfer = {
      ...baseTx, type: 'transfer', accountRecipientId: 'a2', accountRecipient: euroPage, amount: '100', amountRecipient: '92.5',
      categoryId: null, category: undefined,
    } as unknown as ViewTransaction
    render(<TransactionRow transaction={transfer} pageAccount={euroPage} omitCurrency />, fixtureDeRecipe)
    expect(amountText()).toBe('+92,50')
    cleanup()
    render(<TransactionRow transaction={transfer} pageAccount={pageAccount} omitCurrency />, fixtureDeRecipe)
    expect(amountText()).toBe('\u2212100,00')
    cleanup()
    // a row whose shown side is in another currency than the page keeps its symbol
    render(<TransactionRow transaction={{ ...transfer, accountRecipient: { ...euroPage, currency: { id: 'gbp', code: 'GBP', symbol: '\u00a3', fractionDigits: 2 } } } as unknown as ViewTransaction} pageAccount={euroPage} omitCurrency />, fixtureDeRecipe)
    expect(amountText()).toBe('+92,50\u00a0\u00a3')
  })
})
