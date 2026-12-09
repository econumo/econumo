import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { Toaster } from '@/components/ui/sonner'
import { server } from '@/test/msw'
import { onlineManager } from '@tanstack/react-query'
import { getOps, loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { addChange } from '@/features/pendingWrites/queue'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureLabels, fixtureOwner, fixtureUsd } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import type { RecurringDto } from '@/api/dto/recurring'
import type { TransactionDto } from '@/api/dto/transaction'
import { TransactionDialog } from './TransactionDialog'
import { DRAFT_TTL_MS, hasDraftContent } from './transactionDraft'
import type { TransactionFormState } from './useTransactionForm'

function mockMatchMedia(phone = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: phone && q === '(max-width: 639px)', media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderDialog(routePath = '/account/a1') {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false, networkMode: 'always' } } })
  const router = createMemoryRouter(
    [{ path: '/account/:id', element: <TransactionDialog /> }, { path: '/', element: <TransactionDialog /> }],
    { initialEntries: [routePath] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

const wireTxEcho = (over: Record<string, unknown> = {}) => ({
  id: 't-created', author: fixtureOwner, type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '9.99', amountRecipient: '9.99', categoryId: 'cat-food', description: '', payeeId: null, tagId: null,
  labelIds: [], date: '2026-07-03 10:00:00', ...over,
})

const wireLabel = (over: Record<string, unknown> = {}) => ({
  id: 'label2', ownerUserId: 'u1', name: 'travel', icon: 'flight', position: 1, isArchived: 0,
  createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00', ...over,
})

const captureUpdate = () => {
  const seen: { body?: Record<string, unknown> } = {}
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      seen.body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  return seen
}

// The accessible name is "<name> <kind word>" (the kind word is untranslated
// until Task 8 lands the catalogue entries), so match on the leading name and
// pick the kind from data-kind.
const chip = (name: string, kind: 'tag' | 'label') => {
  const found = screen.getAllByRole('checkbox', { name: new RegExp('^' + name + '\\b') }).find((el) => el.getAttribute('data-kind') === kind)
  if (!found) {
    throw new Error(`no ${kind} chip named ${name}`)
  }
  return found
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockMatchMedia()
  useUiStore.setState({ transactionModal: null, switchAccountPrompt: null })
})

it('Escape closes the dialog (outside clicks stay blocked via onInteractOutside)', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
})

it('Escape with a picker open closes the picker, not the dialog', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  expect(await screen.findByRole('option', { name: 'Food' })).toBeInTheDocument()

  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('option', { name: 'Food' })).not.toBeInTheDocument())
  expect(useUiStore.getState().transactionModal).not.toBeNull()

  await user.keyboard('{Escape}')
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
})

it('clicking anywhere on a select card (label/padding) opens the picker', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(screen.getByText('Category'))
  expect(await screen.findByPlaceholderText('Search or enter a new name')).toBeInTheDocument()
})

it('jumps directly to a past year/month, keeps the chosen date on reopen, and submits it', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  const year = String(new Date().getFullYear() - 5)
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '5')

  const dateButton = screen.getByRole('button', { name: 'date' })
  const originalDate = dateButton.textContent
  await user.click(dateButton)
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Year' }), year)
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Month' }), '1')
  expect(dateButton).toHaveTextContent(originalDate!)
  await user.click(screen.getByRole('button', { name: new RegExp(`February 15th, ${year}`) }))
  expect(dateButton).toHaveTextContent(`${year}-02-15`)
  expect(screen.queryByRole('combobox', { name: 'Choose the Year' })).not.toBeInTheDocument()

  await user.click(dateButton)
  expect(screen.getByRole('combobox', { name: 'Choose the Year' })).toHaveValue(year)
  expect(screen.getByRole('combobox', { name: 'Choose the Month' })).toHaveValue('1')
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(body?.date).toBe(`${year}-02-15 00:00:00`))
})

it('opens at an existing future transaction date and allows jumping further ahead', async () => {
  const user = userEvent.setup()
  const year = new Date().getFullYear() + 2
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ date: `${year}-12-15 10:00:00` }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(screen.getByRole('button', { name: 'date' }))
  expect(screen.getByRole('combobox', { name: 'Choose the Year' })).toHaveValue(String(year))
  expect(screen.getByRole('combobox', { name: 'Choose the Month' })).toHaveValue('11')
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Year' }), String(year + 1))
  await user.click(screen.getByRole('button', { name: new RegExp(`December 15th, ${year + 1}`) }))
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent(`${year + 1}-12-15`)
})

it('on a phone, picks a past date in a bottom sheet and returns to the transaction form', async () => {
  mockMatchMedia(true)
  const user = userEvent.setup()
  const year = String(new Date().getFullYear() - 5)
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '12.50')
  const dateButton = screen.getByRole('button', { name: 'date' })
  await user.click(dateButton)

  expect(await screen.findByRole('dialog', { name: 'Date' })).toHaveAttribute('data-slot', 'drawer-content')
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Year' }), year)
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Month' }), '1')
  await user.click(screen.getByRole('button', { name: new RegExp(`February 15th, ${year}`) }))

  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Date' })).not.toBeInTheDocument())
  expect(screen.getByRole('heading', { name: 'Add transaction' })).toBeInTheDocument()
  expect(dateButton).toHaveTextContent(`${year}-02-15`)
  expect(screen.getByLabelText('Amount')).toHaveValue('12.50')
  await waitFor(() => expect(dateButton).toHaveFocus())
})

it('on a phone, Cancel and Escape dismiss only the date sheet without changing the date', async () => {
  mockMatchMedia(true)
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  const dateButton = screen.getByRole('button', { name: 'date' })
  const originalDate = dateButton.textContent
  await user.click(dateButton)
  await user.selectOptions(screen.getByRole('combobox', { name: 'Choose the Year' }), String(new Date().getFullYear() - 5))
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Date' })).not.toBeInTheDocument())
  expect(dateButton).toHaveTextContent(originalDate!)
  await waitFor(() => expect(dateButton).toHaveFocus())

  await user.click(dateButton)
  expect(await screen.findByRole('dialog', { name: 'Date' })).toBeInTheDocument()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Date' })).not.toBeInTheDocument())
  expect(useUiStore.getState().transactionModal).not.toBeNull()
  expect(dateButton).toHaveTextContent(originalDate!)
})

it('Tab from the amount goes to the next field, not the calculator keypad', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  const amount = await screen.findByLabelText('Amount')
  amount.focus()
  await user.tab()
  expect(screen.getByRole('combobox', { name: 'Category' })).toHaveFocus()
  await user.tab({ shift: true })
  expect(amount).toHaveFocus()
})

it('tag chips are keyboard-reachable and toggle with Enter and Space', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  const chip = await screen.findByRole('checkbox', { name: /^vacation\b/ })
  screen.getByRole('combobox', { name: 'Recipient' }).focus()
  await user.tab()
  expect(chip).toHaveFocus()

  await user.keyboard('{Enter}')
  expect(chip).toHaveAttribute('aria-checked', 'true')
  await user.keyboard(' ')
  expect(chip).toHaveAttribute('aria-checked', 'false')
})

it('creates an expense with the exact payload shape', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })

  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '5+4.99=')
  expect(screen.getByLabelText('Amount')).toHaveValue('9.99')

  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByText('Food'))
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.type).toBe('expense')
  expect(body!.accountId).toBe('a1')
  expect(body!.amount).toBe('9.99')
  expect(body!.categoryId).toBe('cat-food')
  expect(body!.accountRecipientId).toBeNull()
  expect(body!.amountRecipient).toBeNull()
  expect(body!.tagId).toBeNull()
  expect(body!.date).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
})

it('submits an expense with no category', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho({ categoryId: null }), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '5')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.categoryId).toBeNull()
  expect(screen.queryByText('Category is required')).not.toBeInTheDocument()
})

it('clears an existing category via the select\'s clear row', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho({ categoryId: null }), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ categoryId: 'cat-food' }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByText('—'))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.categoryId).toBeNull()
})

it('tags show on expense but not income; income payee label is Sender', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  expect(await screen.findByRole('checkbox', { name: /^vacation\b/ })).toBeInTheDocument()
  expect(screen.getByRole('combobox', { name: 'Recipient' })).toBeInTheDocument()

  await user.click(screen.getByRole('radio', { name: 'Income' }))
  expect(screen.queryByRole('checkbox', { name: /^vacation\b/ })).not.toBeInTheDocument()
  expect(screen.getByRole('combobox', { name: 'Sender' })).toBeInTheDocument()
})

it('swap recomputes the recipient prefill for the new direction', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'transfer', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '100')
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/Euro Stash/))
  expect(await screen.findByLabelText('Amount in EUR')).toHaveValue('90')
  // EUR -> USD: 100 / 0.9
  await user.click(screen.getByRole('button', { name: 'swap accounts' }))
  expect(await screen.findByLabelText('Amount in USD')).toHaveValue('111.11')
})

it('editing a transfer allows changing the sender account', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountId: 'a2', accountRecipientId: 'a3' }), accounts: fixtureAccounts },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    // The wire echo carries string amounts, as the API returns them.
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a3', amountRecipient: '9' }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  const fromSelect = screen.getByRole('combobox', { name: 'from account' })
  expect(fromSelect).toBeEnabled()
  await user.click(fromSelect)
  await user.click(await screen.findByText(/Bank/))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.accountId).toBe('a2')
  expect(body!.accountRecipientId).toBe('a3')
})

it('editing a same-currency transfer amount re-syncs the recipient amount', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a2' }), accounts: fixtureAccounts },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a2', amount: '9.99', amountRecipient: '9.99', categoryId: null }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  const amount = screen.getByLabelText('Amount')
  await user.clear(amount)
  await user.type(amount, '25')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.amount).toBe('25')
  // the recipient side must follow the edited amount, not keep the old one
  expect(body!.amountRecipient).toBe('25')
})

it('editing a transfer re-syncs the recipient amount when the destination account changes', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a3' }), accounts: fixtureAccounts },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a2', amount: '10', amountRecipient: '10', categoryId: null }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  // USD -> EUR at rate 0.9: the old same-currency recipient amount must not survive
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/Euro Stash/))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.accountRecipientId).toBe('a3')
  expect(body!.amountRecipient).toBe('9')
})

it('editing a transfer re-syncs the recipient amount when the SENDER account changes', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountId: 'a3', accountRecipientId: 'a2' }), accounts: fixtureAccounts },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a2', amount: '10', amountRecipient: '10', categoryId: null }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  // EUR -> USD at rate 0.9: 10 EUR = 11.11 USD; the stale same-currency
  // recipient amount must not survive a sender-currency change
  await user.click(screen.getByRole('combobox', { name: 'from account' }))
  await user.click(await screen.findByText(/Euro Stash/))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.accountId).toBe('a3')
  expect(body!.amountRecipient).toBe('11.11')
})

it('cross-currency transfer prefills the converted recipient amount and prompts to switch', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountRecipientId: 'a3' }), accounts: fixtureAccounts },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'transfer', accountId: 'a1' })

  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '100')
  // recipient: a3 is the EUR account (rate 0.9) -> 100 USD = 90 EUR
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/Euro Stash/))
  const recipientAmount = await screen.findByLabelText('Amount in EUR')
  expect(recipientAmount).toHaveValue('90')

  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(body).toBeDefined())
  expect(body!.type).toBe('transfer')
  expect(body!.accountRecipientId).toBe('a3')
  expect(body!.amountRecipient).toBe('90')
  expect(body!.categoryId).toBeNull()
  await waitFor(() => expect(useUiStore.getState().switchAccountPrompt).toBe('a3'))
})

const addExpense = async (routePath: string, pickAccount: string | null) => {
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () =>
      HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } }),
    ),
  )
  const user = userEvent.setup()
  renderDialog(routePath)
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  if (pickAccount) {
    await user.click(screen.getByRole('combobox', { name: 'account' }))
    await user.click(await screen.findByText(new RegExp('^' + pickAccount)))
  }
  await user.type(await screen.findByLabelText('Amount'), '5')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
}

it('an expense added to another account than the open one offers to switch to it', async () => {
  await addExpense('/account/a1', 'Bank')
  expect(useUiStore.getState().switchAccountPrompt).toBe('a2')
})

it('an expense added to the open account offers no switch', async () => {
  await addExpense('/account/a1', null)
  expect(useUiStore.getState().switchAccountPrompt).toBeNull()
})

it('an expense added outside an account page offers no switch', async () => {
  await addExpense('/', 'Bank')
  expect(useUiStore.getState().switchAccountPrompt).toBeNull()
})

it('a transfer into the open account offers no switch: it is listed there', async () => {
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () =>
      HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ type: 'transfer', accountId: 'a2', accountRecipientId: 'a1' }), accounts: fixtureAccounts },
      }),
    ),
  )
  const user = userEvent.setup()
  renderDialog('/account/a1')
  useUiStore.getState().openTransactionModal({ type: 'transfer', accountId: 'a2' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '5')
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/^Cash/))
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(useUiStore.getState().switchAccountPrompt).toBeNull()
})

it('creates a category on the fly and selects it', async () => {
  let created: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/category/create-category', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: { id: 'cat-new', ownerUserId: 'u1', name: 'Books', position: 9, type: 'expense', icon: '', isArchived: 0, createdAt: '2026-01-01 00:00:00', updatedAt: '2026-01-01 00:00:00' } },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  // the picker is the field itself: typing filters in place
  await user.keyboard('Books')
  await user.click(await screen.findByText(/Add «Books»/))
  await waitFor(() => expect(created).toBeDefined())
  expect(created!.name).toBe('Books')
  expect(created!.type).toBe('expense')
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue('Books'))
})

it('posting a recurring template: regular add dialog + date prefill, submits to post-recurring-transaction (not create-transaction)', async () => {
  // relative to the real clock, not a hard-coded date: only a template still
  // AHEAD of schedule prefills its own date, so a fixed date would silently
  // change what this test covers once it slipped into the past
  const due = new Date()
  due.setDate(due.getDate() + 5)
  const dueDay = `${due.getFullYear()}-${String(due.getMonth() + 1).padStart(2, '0')}-${String(due.getDate()).padStart(2, '0')}`
  const wireRecurringDto: RecurringDto = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '42.5', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'rent',
    schedule: 'monthly', nextPaymentAt: `${dueDay} 00:00:00`, endsAt: null, completedAt: null,
  }
  let createCalled = false
  let postBody: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () => {
      createCalled = true
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
    http.post('*/api/v1/recurring/post-recurring-transaction', async ({ request }) => {
      postBody = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: {
          item: wireTxEcho({ id: 't-posted', date: wireRecurringDto.nextPaymentAt }),
          accounts: fixtureAccounts,
          nextPaymentAt: '2026-08-05 00:00:00',
        },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ postRecurring: wireRecurringDto })

  // posting reads as the ordinary add dialog — the template only prefills it
  await screen.findByRole('heading', { name: 'Add transaction' })
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent(dueDay)
  // the account list hasn't resolved yet at the moment the form seeds its
  // initial state (TransactionForm only mounts once the modal opens), so the
  // amount echoes normalizeNumber's un-padded value rather than the account's
  // fraction digits — same limitation the edit-mode seed already has
  expect(screen.getByLabelText('Amount')).toHaveValue('42.5')

  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(postBody).toBeDefined())
  expect(postBody!.recurringId).toBe('r1')
  expect(postBody!.type).toBe('expense')
  expect(postBody!.accountId).toBe('a1')
  // the occurrence the dialog was opened for, apart from the editable date;
  // the form's local id never reaches the wire
  expect(postBody!.expectedNextPaymentAt).toBe(wireRecurringDto.nextPaymentAt)
  expect('id' in postBody!).toBe(false)
  expect(createCalled).toBe(false)
})

it('read-only shared accounts are disabled in the transfer account pickers', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const readOnlyShared = {
    id: 'a-ro', owner: partner, folderId: null, name: 'Partner cash', position: 9,
    currency: fixtureUsd, balance: '50', type: 1, icon: 'wallet',
    sharedAccess: [{ user: fixtureOwner, role: 'guest', isAccepted: 1 }],
  }
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, readOnlyShared] }))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'transfer' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  const toPicker = () => screen.getByRole('combobox', { name: 'to account' }) as HTMLInputElement
  await user.click(toPicker())
  const locked = await screen.findByRole('option', { name: /Partner cash/ })
  expect(locked).toHaveAttribute('aria-disabled', 'true')
  await user.click(locked)
  expect(toPicker().value).not.toContain('Partner cash')

  // a writable account remains selectable
  await user.click(await screen.findByRole('option', { name: /Bank/ }))
  await waitFor(() => expect(toPicker().value).toContain('Bank'))
})


it('Transfer is unavailable with only one writable account', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const readOnlyShared = {
    ...fixtureAccounts[1], id: 'a-ro', owner: partner, name: 'Partner cash',
    sharedAccess: [{ user: fixtureOwner, role: 'guest', isAccepted: 1 }],
  }
  server.use(...coreHandlers({ accounts: [fixtureAccounts[0], readOnlyShared] }))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  await waitFor(() => expect(screen.getByRole('radio', { name: 'Transfer' })).toBeDisabled())
  await user.click(screen.getByRole('radio', { name: 'Transfer' }))
  expect(screen.getByRole('radio', { name: 'Expense' })).toHaveAttribute('aria-checked', 'true')
  expect(screen.getByRole('radio', { name: 'Income' })).toBeEnabled()
})

it('Transfer stays available with two writable accounts', async () => {
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await screen.findByRole('combobox', { name: 'account' })
  expect(screen.getByRole('radio', { name: 'Transfer' })).toBeEnabled()
})

it('editing an existing transfer keeps the Transfer type with one writable account', async () => {
  server.use(...coreHandlers({ accounts: [fixtureAccounts[0]] }))
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a2', categoryId: null }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  const transfer = screen.getByRole('radio', { name: 'Transfer' })
  expect(transfer).toBeEnabled()
  expect(transfer).toHaveAttribute('aria-checked', 'true')
})

it('editing offers a hidden-folder account only to a search of three characters', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho() as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })

  const picker = await screen.findByRole('combobox', { name: 'account' })
  await waitFor(() => expect((picker as HTMLInputElement).value).toContain('Cash'))
  await user.click(picker)
  await screen.findByRole('option', { name: /Bank/ })
  // the folder list arrives on its own request
  await waitFor(() => expect(screen.queryByRole('option', { name: /Under the mattress/ })).not.toBeInTheDocument())

  await user.keyboard('und')
  expect(await screen.findByRole('option', { name: /Under the mattress.*Hidden folder/ })).toBeInTheDocument()
})

it('editing a transaction of a hidden-folder account still names that account', async () => {
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ accountId: 'a-hidden' }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })

  await waitFor(() => expect(screen.getByRole<HTMLInputElement>('combobox', { name: 'account' }).value).toContain('Under the mattress'))
  expect(await screen.findByRole('img', { name: 'Hidden folder' })).toBeInTheDocument()
})

it('adding reaches a hidden-folder account through a search too', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  await user.click(await screen.findByRole('combobox', { name: 'account' }))
  await screen.findByRole('option', { name: /Bank/ })
  // the folder list arrives on its own request
  await waitFor(() => expect(screen.queryByRole('option', { name: /Under the mattress/ })).not.toBeInTheDocument())

  await user.keyboard('und')
  expect(await screen.findByRole('option', { name: /Under the mattress/ })).toBeInTheDocument()
})

it.each([
  ['adding', { type: 'expense' as const }, 'Add transaction'],
  ['editing', { transaction: wireTxEcho() as unknown as TransactionDto }, 'Edit transaction'],
])('%s: Transfer is unavailable when the only other writable account sits in a hidden folder', async (_mode, params, heading) => {
  const hidden = fixtureAccounts.find((a) => a.id === 'a-hidden')!
  server.use(...coreHandlers({ accounts: [fixtureAccounts[0], hidden] }))
  renderDialog()
  useUiStore.getState().openTransactionModal(params)
  await screen.findByRole('heading', { name: heading })

  await waitFor(() => expect(screen.getByRole('radio', { name: 'Transfer' })).toBeDisabled())
})

it('an existing transfer can go back to Transfer after trying another type', async () => {
  const hidden = fixtureAccounts.find((a) => a.id === 'a-hidden')!
  server.use(...coreHandlers({ accounts: [fixtureAccounts[0], hidden] }))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({
    transaction: wireTxEcho({ type: 'transfer', accountId: 'a1', accountRecipientId: 'a-hidden', categoryId: null }) as unknown as TransactionDto,
  })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await screen.findByRole('combobox', { name: 'to account' })

  await user.click(screen.getByRole('radio', { name: 'Expense' }))
  expect(screen.getByRole('radio', { name: 'Transfer' })).toBeEnabled()
})

it('a transfer reaches a hidden-folder account through a search in the To field', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'transfer', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })

  await user.click(await screen.findByRole('combobox', { name: 'to account' }))
  await screen.findByRole('option', { name: /Bank/ })
  // the folder list arrives on its own request
  await waitFor(() => expect(screen.queryByRole('option', { name: /Under the mattress/ })).not.toBeInTheDocument())

  await user.keyboard('und')
  expect(await screen.findByRole('option', { name: /Under the mattress.*Hidden folder/ })).toBeInTheDocument()
})

it('editing a transaction round-trips its existing labels', async () => {
  // update-transaction REPLACES the label set: an edit that forgets to resend
  // the attached ids deletes them, which is what this asserts against
  const seen = captureUpdate()
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ labelIds: ['label1'] }) as unknown as TransactionDto })

  await screen.findByRole('heading', { name: 'Edit transaction' })
  await waitFor(() => expect(chip('health', 'label')).toHaveAttribute('aria-checked', 'true'))
  // an edit that touches something else entirely must not disturb the labels
  await user.type(screen.getByLabelText('Notes'), 'x')
  await user.click(screen.getByRole('button', { name: 'Update' }))

  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.labelIds).toEqual(['label1'])
  expect(seen.body!.description).toBe('x')
})

it('toggling label chips adds and removes ids independently of the tag', async () => {
  server.use(...coreHandlers({ labels: [...fixtureLabels, wireLabel()] }))
  const seen = captureUpdate()
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ labelIds: ['label1'] }) as unknown as TransactionDto })

  await screen.findByRole('heading', { name: 'Edit transaction' })
  await waitFor(() => expect(chip('travel', 'label')).toBeInTheDocument())
  await user.click(chip('travel', 'label'))
  expect(chip('travel', 'label')).toHaveAttribute('aria-checked', 'true')
  // both stay on: labels are a free multi-select, unlike the radio-like tag
  expect(chip('health', 'label')).toHaveAttribute('aria-checked', 'true')
  await user.click(chip('health', 'label'))
  await user.click(chip('vacation', 'tag'))
  await user.click(screen.getByRole('button', { name: 'Update' }))

  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.labelIds).toEqual(['label2'])
  expect(seen.body!.tagId).toBe('tag1')
})

it('keeps an attached archived label on the row, hides an unattached one', async () => {
  server.use(
    ...coreHandlers({
      labels: [
        ...fixtureLabels,
        wireLabel({ id: 'label-old', name: 'retired', isArchived: 1 }),
        wireLabel({ id: 'label-gone', name: 'unused', isArchived: 1 }),
      ],
    }),
  )
  const seen = captureUpdate()
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ labelIds: ['label-old'] }) as unknown as TransactionDto })

  await screen.findByRole('heading', { name: 'Edit transaction' })
  // archived but attached: it must stay visible AND survive the save, since
  // hiding it would silently detach it on the next write
  await waitFor(() => expect(chip('retired', 'label')).toHaveAttribute('aria-checked', 'true'))
  expect(screen.queryByRole('checkbox', { name: /^unused\b/ })).not.toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.labelIds).toEqual(['label-old'])
})

it('a transfer posts an empty label set', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ labelIds: ['label1'] }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(screen.getByRole('radio', { name: 'Transfer' }))
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/Bank/))
  await user.click(screen.getByRole('button', { name: 'Update' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.labelIds).toEqual([])
  expect(body!.tagId).toBeNull()
})

it('the inline create dialog picks the label kind and attaches the new label', async () => {
  let created: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/label/create-label', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireLabel({ id: 'label-new', name: 'Books' }) } })
    }),
  )
  const seen = captureUpdate()
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho() as unknown as TransactionDto })

  await screen.findByRole('heading', { name: 'Edit transaction' })
  // the button only appears once the user query resolves (canChangeAccountData)
  await user.click(await screen.findByRole('button', { name: 'Add tag or label' }))
  // reporting is the default kind, so the dialog needs no kind click
  await user.type(await screen.findByLabelText('Name'), 'Books')
  await user.click(screen.getByRole('button', { name: 'Create' }))

  await waitFor(() => expect(created).toBeDefined())
  expect(created!.name).toBe('Books')
  await waitFor(() => expect(chip('Books', 'label')).toHaveAttribute('aria-checked', 'true'))

  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.labelIds).toEqual(['label-new'])
})

it('a rejected inline create shows the server message and keeps the dialog open', async () => {
  // both kinds share one name namespace, so creating a label named
  // after an existing tag is rejected by the server, not by this form
  server.use(
    http.post('*/api/v1/label/create-label', () =>
      HttpResponse.json(
        { success: false, message: 'Name is already taken', code: 400, errors: {} },
        { status: 400 },
      ),
    ),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho() as unknown as TransactionDto })

  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(await screen.findByRole('button', { name: 'Add tag or label' }))
  await user.type(await screen.findByLabelText('Name'), 'vacation')
  await user.click(screen.getByRole('button', { name: 'Create' }))

  expect(await screen.findByText('Name is already taken')).toBeInTheDocument()
  // the dialog stays open on the still-typed name so the user can correct it
  expect(screen.getByLabelText('Name')).toHaveValue('vacation')
})


it('posting a template sends the chips the user actually left checked', async () => {
  // post-recurring-transaction inherits the template's labels when labelIds is
  // ABSENT, so the dialog must always send the field — otherwise a toggle made
  // here is silently overwritten by the template's set server-side
  const wireRecurringWithLabels: RecurringDto = {
    id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
    amount: '42.5', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: ['label1'],
    description: 'rent', schedule: 'monthly', nextPaymentAt: '2026-07-05 00:00:00', endsAt: null, completedAt: null,
  }
  server.use(...coreHandlers({ labels: [...fixtureLabels, wireLabel()] }))
  let postBody: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/recurring/post-recurring-transaction', async ({ request }) => {
      postBody = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({
        success: true, message: '',
        data: { item: wireTxEcho({ id: 't-posted', labelIds: ['label2'] }), accounts: fixtureAccounts, nextPaymentAt: '2026-08-05 00:00:00' },
      })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ postRecurring: wireRecurringWithLabels })

  await screen.findByRole('heading', { name: 'Add transaction' })
  // the chips start as the template's set
  await waitFor(() => expect(chip('health', 'label')).toHaveAttribute('aria-checked', 'true'))
  await user.click(chip('health', 'label'))
  await user.click(chip('travel', 'label'))
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(postBody).toBeDefined())
  expect(postBody!.recurringId).toBe('r1')
  expect(postBody!.labelIds).toEqual(['label2'])
})

it('a queued import posts import-queued-event with the link id and the edited transaction', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/import/import-queued-event', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho({ isImported: 1 }), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderDialog('/')
  // the real flow always opens this dialog from the queue page, which has
  // already loaded accounts into the shared cache — seed it the same way so
  // the currency-match check below does not race the accounts fetch
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  useUiStore.getState().openTransactionModal({
    importQueued: { linkId: 'l1', type: 'expense', accountId: 'a1', amount: '12.5', currency: 'USD', payee: 'Blue Bottle', date: '2026-08-20 10:42:03', pull: false },
  })

  await screen.findByRole('heading', { name: 'Add transaction' })
  expect(screen.getByLabelText('Amount')).toHaveValue('12.50')
  // same-currency card amount line is shown regardless
  expect(screen.getByText('Card amount: 12.5 USD')).toBeInTheDocument()
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByText('Food'))
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.linkId).toBe('l1')
  const tx = body!.transaction as Record<string, unknown>
  expect(tx.accountId).toBe('a1')
  expect(tx.amount).toBe('12.5')
  expect(tx.categoryId).toBe('cat-food')
  expect(tx.description).toBe('Blue Bottle')
  expect(tx.date).toBe('2026-08-20 10:42:03')
  expect('id' in tx).toBe(false)
  expect(Object.keys(body!).sort()).toEqual(['linkId', 'transaction'])
})

it('a queued import in a foreign currency opens with an empty amount and shows the card amount', async () => {
  const user = userEvent.setup()
  const queryClient = renderDialog('/')
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  useUiStore.getState().openTransactionModal({
    importQueued: { linkId: 'l1', type: 'expense', accountId: 'a1', amount: '12.5', currency: 'EUR', payee: 'Blue Bottle', date: '2026-08-20 10:42:03', pull: false },
  })

  await screen.findByRole('heading', { name: 'Add transaction' })
  // a1 is USD: the EUR tap amount must NOT be prefilled as if it were USD
  expect(screen.getByLabelText('Amount')).toHaveValue('')
  expect(screen.getByText('Card amount: 12.5 EUR')).toBeInTheDocument()
  await user.type(screen.getByLabelText('Amount'), '11')
  expect(screen.getByLabelText('Amount')).toHaveValue('11')
})

it('a queued pull row shows "Bank amount" and a wallet row "Card amount"', async () => {
  const queryClient = renderDialog('/')
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  useUiStore.getState().openTransactionModal({
    importQueued: { linkId: 'l1', type: 'expense', accountId: 'a1', amount: '12.5', currency: 'EUR', payee: 'Blue Bottle', date: '2026-08-20 10:42:03', pull: true, origin: 'Example Two · Savings' },
  })
  await screen.findByRole('heading', { name: 'Add transaction' })
  const line = screen.getByText('Example Two · Savings · Bank amount: 12.5 EUR')
  // wraps on a phone rather than cutting off where the row came from
  expect(line).toHaveClass('break-words')
  for (let el: HTMLElement | null = line; el; el = el.parentElement) {
    expect(el.className).not.toMatch(/\btruncate\b|whitespace-nowrap/)
  }
  expect(screen.queryByText(/Card amount/)).toBeNull()
})

it('an edit that only queued does not prompt for a rule: the server has not taken it yet', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const importLink = {
    id: 'l1', sourceId: 's1', runId: 'r1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'wallet',
    externalTransactionId: 'tap-1', externalPayee: 'BLUE BOTTLE COFFEE #142', externalDescription: '', externalAmount: '9.99',
    externalCurrency: 'USD', externalPostedAt: '2026-07-03 10:00:00', status: 'created', importedAt: '2026-07-03 10:00:05',
    appliedCategoryId: 'cat-food', appliedPayeeId: '', appliedTagId: '', appliedLabelIds: [], appliedRuleId: '',
  }
  server.use(
    http.get('*/api/v1/import/get-transaction-import-list', () => HttpResponse.json({ success: true, message: '', data: { items: [importLink] } })),
    http.post('*/api/v1/transaction/update-transaction', () => HttpResponse.error()),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.setState({ rulePrompt: null })
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ id: 't-imported', isImported: 1 }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await waitFor(() => expect(chip('health', 'label')).toBeInTheDocument())
  await user.click(chip('health', 'label'))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(getOps()).toHaveLength(1)
  expect(useUiStore.getState().rulePrompt).toBeNull()
  await mutate(() => [])
})

it('editing an imported transaction prompts for a rule only when the classification diverges from what the import applied', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const seen = captureUpdate()
  const importLink = {
    id: 'l1', sourceId: 's1', runId: 'r1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'wallet',
    externalTransactionId: 'tap-1', externalPayee: 'BLUE BOTTLE COFFEE #142', externalDescription: '', externalAmount: '9.99',
    externalCurrency: 'USD', externalPostedAt: '2026-07-03 10:00:00', status: 'created', importedAt: '2026-07-03 10:00:05',
    appliedCategoryId: 'cat-food', appliedPayeeId: '', appliedTagId: '', appliedLabelIds: [], appliedRuleId: '',
  }
  server.use(http.get('*/api/v1/import/get-transaction-import-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [importLink] } })))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.setState({ rulePrompt: null })
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ id: 't-imported', isImported: 1 }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })

  // notes-only edit: category still equals the applied snapshot → no prompt
  await user.type(screen.getByLabelText('Notes'), 'x')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(seen.body).toBeDefined())
  expect(useUiStore.getState().rulePrompt).toBeNull()

  // adding a label diverges from the snapshot → prompt with exactly that diff
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ id: 't-imported', isImported: 1 }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await waitFor(() => expect(chip('health', 'label')).toBeInTheDocument())
  await user.click(chip('health', 'label'))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(useUiStore.getState().rulePrompt).not.toBeNull())
  expect(useUiStore.getState().rulePrompt).toEqual({ kind: 'edit', link: importLink, diff: { labelIds: ['label1'] } })
})

// An account shared with the user takes its owner's rules, which the user
// cannot create or edit: a correction there must not offer a rule.
it('editing an imported transaction on a shared account never prompts for a rule', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const shared = {
    id: 'a-sh', owner: partner, folderId: null, name: 'Joint', position: 9,
    currency: fixtureUsd, balance: '50', type: 1, icon: 'wallet', transactionsRevision: 1,
    sharedAccess: [{ user: fixtureOwner, role: 'user', isAccepted: 1 }],
  }
  const partnersCafe = { ...fixtureCategories[0], id: 'cat-cafe', ownerUserId: 'u2', name: 'Cafe' }
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, shared], categories: [...fixtureCategories, partnersCafe] }))
  const seen = captureUpdate()
  const importLink = {
    id: 'l1', sourceId: 's1', runId: 'r1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'wallet',
    externalTransactionId: 'tap-1', externalPayee: 'BLUE BOTTLE COFFEE #142', externalDescription: '', externalAmount: '9.99',
    externalCurrency: 'USD', externalPostedAt: '2026-07-03 10:00:00', status: 'created', importedAt: '2026-07-03 10:00:05',
    appliedCategoryId: '', appliedPayeeId: '', appliedTagId: '', appliedLabelIds: [], appliedRuleId: '',
  }
  server.use(http.get('*/api/v1/import/get-transaction-import-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [importLink] } })))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.setState({ rulePrompt: null })
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ id: 't-imported', isImported: 1, accountId: 'a-sh', categoryId: null }) as unknown as TransactionDto })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByRole('option', { name: 'Cafe' }))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.categoryId).toBe('cat-cafe')
  expect(useUiStore.getState().rulePrompt).toBeNull()
})

// The row a rule was created from is "edited" by construction, so a default
// apply skips it and its applied_* snapshot is never refreshed. Comparing the
// save against that stale snapshot alone re-opened the prompt on every later
// save of the same transaction — offering to create a SECOND identical rule.
it('re-saving an already corrected import does not prompt again, but a further correction does', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const seen = captureUpdate()
  const importLink = {
    id: 'l1', sourceId: 's1', runId: 'r1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'wallet',
    externalTransactionId: 'tap-1', externalPayee: 'BLUE BOTTLE COFFEE #142', externalDescription: '', externalAmount: '9.99',
    externalCurrency: 'USD', externalPostedAt: '2026-07-03 10:00:00', status: 'created', importedAt: '2026-07-03 10:00:05',
    // the import applied nothing (and the apply that followed the rule
    // creation skipped this row), while the user set the category by hand
    appliedCategoryId: '', appliedPayeeId: '', appliedTagId: '', appliedLabelIds: [], appliedRuleId: '',
  }
  server.use(http.get('*/api/v1/import/get-transaction-import-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [importLink] } })))
  const user = userEvent.setup()
  renderDialog()
  useUiStore.setState({ rulePrompt: null })

  const corrected = wireTxEcho({ id: 't-imported', isImported: 1, categoryId: 'cat-food' }) as unknown as TransactionDto
  useUiStore.getState().openTransactionModal({ transaction: corrected })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.type(screen.getByLabelText('Notes'), 'typo fixed')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(seen.body).toBeDefined())
  expect(seen.body!.categoryId).toBe('cat-food')
  expect(useUiStore.getState().rulePrompt).toBeNull()

  // changing the classification again is a fresh correction: that one prompts
  useUiStore.getState().openTransactionModal({ transaction: corrected })
  await screen.findByRole('heading', { name: 'Edit transaction' })
  await waitFor(() => expect(chip('health', 'label')).toBeInTheDocument())
  await user.click(chip('health', 'label'))
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(useUiStore.getState().rulePrompt).not.toBeNull())
  expect(useUiStore.getState().rulePrompt).toEqual({ kind: 'edit', link: importLink, diff: { labelIds: ['label1'] } })
})

// Issue #261: a transfer saved with no "to" account was persisted with a NULL
// recipient and rendered as "[Hidden account]". The form must refuse it.
it('refuses to submit a transfer without a recipient account', async () => {
  let called = false
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'transfer', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '300')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByText('Required field')).toBeInTheDocument()
  expect(called).toBe(false)
  // the dialog stays open for the user to pick the account
  expect(screen.getByRole('heading', { name: 'Add transaction' })).toBeInTheDocument()
})

it('account pickers match the account name with skipped letters, never its balance', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense' })
  const picker = await screen.findByRole('combobox', { name: 'account' })

  await user.click(picker)
  await user.clear(picker)
  await user.keyboard('eurstsh')
  const options = await screen.findAllByRole('option')
  expect(options).toHaveLength(1)
  expect(options[0]).toHaveTextContent('Euro Stash')

  // "2000" is Bank's balance, not part of any name
  await user.clear(picker)
  await user.keyboard('2000')
  expect(screen.queryAllByRole('option')).toHaveLength(0)
})

describe('unfinished new transaction', () => {
  const draftKey = 'econumo.transaction-draft'

  const openNew = async () => {
    useUiStore.getState().openTransactionModal({ type: 'expense' })
    await screen.findByRole('heading', { name: 'Add transaction' })
  }

  const typeAmountAndCancel = async (user: ReturnType<typeof userEvent.setup>, amount = '42') => {
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), amount)
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  }

  const offer = () => screen.queryByRole('button', { name: 'Restore' })

  afterEach(() => vi.restoreAllMocks())

  it('offers a cancelled form and restores it, sending no id', async () => {
    let body: Record<string, unknown> | undefined
    server.use(
      http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
        body = (await request.json()) as Record<string, unknown>
        return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
      }),
    )
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user)

    await openNew()
    expect(offer()).toBeInTheDocument()
    expect(screen.getByLabelText('Amount')).toHaveValue('')

    await user.click(screen.getByRole('button', { name: 'Restore' }))
    expect(screen.getByLabelText('Amount')).toHaveValue('42')
    expect(offer()).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(body).toBeDefined())
    expect(body).toMatchObject({ amount: '42' })
    expect(body).not.toHaveProperty('id')
    await waitFor(() => expect(localStorage.getItem(draftKey)).toBeNull())
  })

  it('survives a page reload without Cancel', async () => {
    const user = userEvent.setup()
    renderDialog()
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), '7')
    cleanup()

    useUiStore.setState({ transactionModal: null })
    renderDialog()
    await openNew()
    expect(offer()).toBeInTheDocument()
  })

  it('stops offering after two minutes, counted from leaving the form', async () => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user)
    const left = Date.now()

    vi.spyOn(Date, 'now').mockReturnValue(left + DRAFT_TTL_MS + 5000)
    await openNew()
    expect(offer()).not.toBeInTheDocument()
    expect(localStorage.getItem(draftKey)).toBeNull()
  })

  it('still offers when the form sat idle and was then cancelled', async () => {
    const user = userEvent.setup()
    const start = Date.now()
    renderDialog()
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), '42')

    const left = start + DRAFT_TTL_MS * 5
    vi.spyOn(Date, 'now').mockReturnValue(left)
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())

    vi.spyOn(Date, 'now').mockReturnValue(left + DRAFT_TTL_MS - 1000)
    await openNew()
    expect(offer()).toBeInTheDocument()
  })

  it.each([
    ['Cancel', (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByRole('button', { name: 'Cancel' }))],
    ['Escape', (user: ReturnType<typeof userEvent.setup>) => user.keyboard('{Escape}')],
  ])('is dropped by %s while it is still offered', async (_name, close) => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user)

    await openNew()
    expect(offer()).toBeInTheDocument()
    await close(user)
    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
    expect(localStorage.getItem(draftKey)).toBeNull()

    await openNew()
    expect(offer()).not.toBeInTheDocument()
  })

  it('stays offered across a reload while it is showing', async () => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user)

    await openNew()
    cleanup()
    useUiStore.setState({ transactionModal: null })
    renderDialog()
    await openNew()
    expect(offer()).toBeInTheDocument()
  })

  it('is offered again when the restored form is cancelled', async () => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user)

    await openNew()
    await user.click(screen.getByRole('button', { name: 'Restore' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())

    await openNew()
    expect(offer()).toBeInTheDocument()
  })

  it('is replaced by typing into the new form, even if it is emptied again', async () => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user, '42')

    await openNew()
    const amount = screen.getByLabelText('Amount')
    await user.type(amount, '9')
    expect(offer()).not.toBeInTheDocument()
    expect((JSON.parse(localStorage.getItem(draftKey)!) as { form: { amount: string } }).form.amount).toBe('9')

    await user.clear(amount)
    expect(offer()).not.toBeInTheDocument()
    expect(localStorage.getItem(draftKey)).toBeNull()
  })

  it('is kept when adding fails', async () => {
    server.use(
      http.post('*/api/v1/transaction/create-transaction', () =>
        HttpResponse.json({ success: false, message: 'nope', code: 400, errors: {} }, { status: 400 }),
      ),
    )
    const user = userEvent.setup()
    renderDialog()
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), '42')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await screen.findByRole('button', { name: 'Add' })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
    expect(localStorage.getItem(draftKey)).not.toBeNull()
    expect(useUiStore.getState().transactionModal).not.toBeNull()
  })

  it('does not save a form where only the prefilled choices changed', async () => {
    const user = userEvent.setup()
    renderDialog()
    await openNew()
    await user.click(screen.getByRole('radio', { name: 'Income' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(localStorage.getItem(draftKey)).toBeNull()
  })

  it('is neither offered nor overwritten by a prefilled form', async () => {
    const user = userEvent.setup()
    renderDialog()
    await typeAmountAndCancel(user, '42')
    const before = localStorage.getItem(draftKey)

    useUiStore.getState().openTransactionModal({
      importQueued: { linkId: 'l1', accountId: 'a1', amount: '5.00', currency: 'USD', type: 'expense', payee: 'Shop', date: '2026-07-03 10:00:00', pull: false },
    })
    await screen.findByRole('heading', { name: 'Add transaction' })
    expect(offer()).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Amount'), '1')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(localStorage.getItem(draftKey)).toBe(before)
  })

  it('restamps when the app is backgrounded', async () => {
    const user = userEvent.setup()
    const start = Date.now()
    renderDialog()
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), '42')

    const hiddenAt = start + DRAFT_TTL_MS * 5
    vi.spyOn(Date, 'now').mockReturnValue(hiddenAt)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))

    expect((JSON.parse(localStorage.getItem(draftKey)!) as { savedAt: number }).savedAt).toBe(hiddenAt)
  })

  it('is not offered to another user', async () => {
    const user = userEvent.setup()
    localStorage.setItem('sessionUserId', 'user-a')
    renderDialog()
    await typeAmountAndCancel(user)

    localStorage.setItem('sessionUserId', 'user-b')
    await openNew()
    expect(offer()).not.toBeInTheDocument()
    expect(localStorage.getItem(draftKey)).toBeNull()
  })

  it('leaves a newer draft alone when an earlier add succeeds', async () => {
    const newer = JSON.stringify({ savedAt: Date.now(), userId: null, form: { id: 'newer', amount: '1', description: '', labelIds: [] } })
    server.use(
      http.post('*/api/v1/transaction/create-transaction', () => {
        localStorage.setItem(draftKey, newer)
        return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
      }),
    )
    const user = userEvent.setup()
    renderDialog()
    await openNew()
    await user.type(await screen.findByLabelText('Amount'), '42')
    await user.click(screen.getByRole('button', { name: 'Add' }))

    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
    expect(localStorage.getItem(draftKey)).toBe(newer)
  })

  it('counts only what the current type shows as content', () => {
    const empty: TransactionFormState = {
      id: 'x', isNew: true, type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '', amountRecipient: '',
      categoryId: null, payeeId: null, tagId: null, labelIds: [], description: '', date: '2026-07-03 10:00:00',
    }
    expect(hasDraftContent(empty)).toBe(false)
    expect(hasDraftContent({ ...empty, accountRecipientId: 'a2' })).toBe(false)
    expect(hasDraftContent({ ...empty, type: 'transfer', accountRecipientId: 'a2' })).toBe(true)
    expect(hasDraftContent({ ...empty, type: 'transfer', payeeId: 'p1' })).toBe(false)
    expect(hasDraftContent({ ...empty, payeeId: 'p1' })).toBe(true)
    expect(hasDraftContent({ ...empty, tagId: 't1' })).toBe(true)
    expect(hasDraftContent({ ...empty, type: 'income', tagId: 't1', labelIds: ['l1'] })).toBe(false)
  })

  it.each([
    ['invalid JSON', () => '{not json'],
    ['the wrong shape', () => JSON.stringify({ savedAt: Date.now(), userId: null, form: {} })],
  ])('ignores a stored draft with %s', async (_name, stored) => {
    localStorage.setItem(draftKey, stored())
    renderDialog()
    await openNew()
    expect(offer()).not.toBeInTheDocument()
    expect(localStorage.getItem(draftKey)).toBeNull()
  })
})

it('offline Add closes the dialog with no request and queues the change', async () => {
  let called = false
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () => {
      called = true
      return HttpResponse.json({ success: true, message: '', data: { item: wireTxEcho(), accounts: fixtureAccounts } })
    }),
  )
  onlineManager.setOnline(false)
  try {
    await loadPendingWrites('u1')
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openTransactionModal({ type: 'expense', accountId: 'a1' })
    await screen.findByRole('heading', { name: 'Add transaction' })
    await user.type(await screen.findByLabelText('Amount'), '7')
    await user.click(screen.getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
    expect(called).toBe(false)
    expect(getOps()).toMatchObject([{ kind: 'tx-create', payload: { amount: '7', accountId: 'a1' } }])
  } finally {
    onlineManager.setOnline(true)
  }
})

it('a server error closes the dialog and queues the add under the key it was sent with, with no id', async () => {
  const seen: { key: string | null; body: Record<string, unknown> }[] = []
  server.use(
    http.post('*/api/v1/transaction/create-transaction', async ({ request }) => {
      seen.push({ key: request.headers.get('idempotency-key'), body: (await request.json()) as Record<string, unknown> })
      return HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
    }),
  )
  await loadPendingWrites('u1')
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openTransactionModal({ type: 'expense', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '7')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())

  expect(seen).toHaveLength(1)
  expect(seen[0].key).toMatch(/^[0-9a-f-]{36}$/)
  expect(seen[0].body).not.toHaveProperty('id')
  expect(getOps()).toMatchObject([{ kind: 'tx-create', key: seen[0].key, attempted: true, status: 'waiting' }])
})

it('a 402 leaves its toast to the API client', async () => {
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () =>
      HttpResponse.json({ success: false, message: 'Read only envelope', code: 402, errors: {} }, { status: 402 }),
    ),
  )
  await loadPendingWrites('u1')
  const user = userEvent.setup()
  renderDialog()
  render(<Toaster />)
  useUiStore.getState().openTransactionModal({ type: 'expense', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '7')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  expect(screen.queryByText('Read only envelope')).not.toBeInTheDocument()
})

it('a refused add reads as the add it still is', async () => {
  await loadPendingWrites('u1')
  const change = { kind: 'tx-create' as const, txId: 't-queued', payload: { id: 't-queued', type: 'expense' as const, accountId: 'a1', accountRecipientId: null, amount: '7', amountRecipient: null, categoryId: null, description: '', payeeId: null, tagId: null, labelIds: [], date: '2026-07-03 10:00:00' } }
  await mutate((ops) => addChange(ops, change, { key: 't-queued', seq: 1 }).map((o) => ({ ...o, status: 'failed' as const, error: 'No' })))
  renderDialog()
  useUiStore.getState().openTransactionModal({ transaction: wireTxEcho({ id: 't-queued', amount: '7' }) as unknown as TransactionDto })
  expect(await screen.findByRole('heading', { name: 'Add transaction' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Add' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Update' })).not.toBeInTheDocument()
  await mutate(() => [])
})

it('an online validation refusal still shows in the dialog', async () => {
  server.use(
    http.post('*/api/v1/transaction/create-transaction', () =>
      HttpResponse.json({ success: false, message: 'Refused by server', code: 0, errors: {} }, { status: 400 }),
    ),
  )
  await loadPendingWrites('u1')
  const user = userEvent.setup()
  renderDialog()
  render(<Toaster />)
  useUiStore.getState().openTransactionModal({ type: 'expense', accountId: 'a1' })
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.type(await screen.findByLabelText('Amount'), '7')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  expect(await screen.findByText('Refused by server')).toBeInTheDocument()
  expect(useUiStore.getState().transactionModal).not.toBeNull()
  expect(getOps()).toEqual([])
})

describe('offline', () => {
  beforeEach(() => {
    onlineManager.setOnline(false)
  })
  afterEach(() => {
    act(() => onlineManager.setOnline(true))
  })

  it('offers no create row in the pickers and no "+" for a tag', async () => {
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openTransactionModal({ transaction: wireTxEcho() as unknown as TransactionDto })
    await screen.findByRole('heading', { name: 'Edit transaction' })
    // the user query decides the "+" online; wait on a settled picker instead
    await screen.findByRole('combobox', { name: 'Category' })
    expect(screen.queryByRole('button', { name: 'Add tag or label' })).toBeNull()

    await user.click(screen.getByRole('combobox', { name: 'Category' }))
    expect(await screen.findByPlaceholderText('Search')).toBeInTheDocument()
    expect(screen.queryByPlaceholderText('Search or enter a new name')).toBeNull()
  })

  it('keeps adding and updating a transaction enabled, posting a template is not', async () => {
    renderDialog()
    useUiStore.getState().openTransactionModal({ type: 'expense' })
    expect(await screen.findByRole('button', { name: 'Add' })).toBeEnabled()
    act(() => useUiStore.getState().closeTransactionModal())

    const template: RecurringDto = {
      id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
      amount: '42.5', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [],
      description: 'rent', schedule: 'monthly', nextPaymentAt: '2026-07-05 00:00:00', endsAt: null, completedAt: null,
    }
    useUiStore.getState().openTransactionModal({ postRecurring: template })
    expect(await screen.findByRole('button', { name: 'Add' })).toBeDisabled()
  })
})
