import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { Toaster } from '@/components/ui/sonner'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureFolders, fixtureLabels, fixturePayees, fixtureTags } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore } from '@/app/uiStore'
import { setToken } from '@/lib/storage'
import type { RecurringDto } from '@/api/dto/recurring'
import type { TransactionPrefill } from '@/api/dto/transaction'
import { RecurringDialog } from './RecurringDialog'

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderDialog() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  queryClient.setQueryData(queryKeys.folders, fixtureFolders)
  queryClient.setQueryData(queryKeys.categories, fixtureCategories)
  queryClient.setQueryData(queryKeys.payees, fixturePayees)
  queryClient.setQueryData(queryKeys.tags, fixtureTags)
  queryClient.setQueryData(queryKeys.labels, fixtureLabels)
  const router = createMemoryRouter([{ path: '/', element: <RecurringDialog /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
      <Toaster />
    </QueryClientProvider>,
  )
  return queryClient
}

type Mode = 'ok' | 'lose' | 'drop' | 'refuse' | Promise<'ok' | 'lose' | 'refuse'>

interface Post {
  key: string
  body: Record<string, unknown>
}

const replay = (resourceId: string) =>
  HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {}, resourceId }, { status: 409 })

// The server in miniature. A create commits under its key and then answers
// as the next mode says: 'lose' commits but loses the answer, 'drop' loses it
// without committing, 'refuse' answers an endsAt refusal without committing.
// A key seen before answers the replay with the committed id.
function serveCreates(...modes: Mode[]) {
  const templates = new Map<string, RecurringDto>()
  const byKey = new Map<string, string>()
  const creates: Post[] = []
  const updates: Post[] = []
  let replays = 0
  let readsSinceReplay = 0
  let listReply: (() => Promise<Response> | Response) | null = null
  server.use(
    http.post('*/api/v1/recurring/create-recurring-transaction', async ({ request }) => {
      const key = request.headers.get('Idempotency-Key') ?? ''
      const body = (await request.json()) as Record<string, unknown>
      creates.push({ key, body })
      const committed = byKey.get(key)
      if (committed) {
        replays++
        readsSinceReplay = 0
        return replay(committed)
      }
      const next = modes.shift() ?? 'ok'
      const mode = typeof next === 'string' ? next : await next
      if (mode === 'drop') return HttpResponse.error()
      if (mode === 'refuse') {
        return HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { endsAt: ['Too early'] } }, { status: 400 })
      }
      const id = `r-saved-${templates.size + 1}`
      const item = { ...body, id, ownerUserId: 'u1', amount: String(body.amount), completedAt: null } as unknown as RecurringDto
      templates.set(id, item)
      byKey.set(key, id)
      if (mode === 'lose') return HttpResponse.error()
      return HttpResponse.json({ success: true, message: '', data: { item } })
    }),
    http.post('*/api/v1/recurring/update-recurring-transaction', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      updates.push({ key: request.headers.get('Idempotency-Key') ?? '', body })
      return HttpResponse.json({ success: true, message: '', data: { item: { ...body, ownerUserId: 'u1', amount: String(body.amount) } } })
    }),
    http.get('*/api/v1/recurring/get-recurring-transaction-list', () => {
      readsSinceReplay++
      if (listReply) return listReply()
      return HttpResponse.json({ success: true, message: '', data: { items: [...templates.values()] } })
    }),
  )
  return {
    creates,
    updates,
    templates,
    get replays() {
      return replays
    },
    get readsSinceReplay() {
      return readsSinceReplay
    },
    /** every list read answers this while it is set (the dialog's own list query reads it too) */
    answerLists(reply: (() => Promise<Response> | Response) | null) {
      listReply = reply
    },
    liveList: () => HttpResponse.json({ success: true, message: '', data: { items: [...templates.values()] } }),
    /** a change made elsewhere to the committed template */
    change(over: Partial<RecurringDto>) {
      const [id, item] = [...templates.entries()][0]
      templates.set(id, { ...item, ...over })
    },
  }
}

function deferred<T = void>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

const advancedDate = '2031-03-15 00:00:00'
const startDate = '2031-01-15 00:00:00'

async function openNew(user: ReturnType<typeof userEvent.setup>, amount = '10') {
  useUiStore.getState().openRecurringModal({})
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  await user.type(screen.getByLabelText('Amount'), amount)
}

async function save(user: ReturnType<typeof userEvent.setup>, name = 'Add') {
  await user.click(screen.getByRole('button', { name }))
}

const notes = () => screen.getByLabelText('Notes')

async function retype(user: ReturnType<typeof userEvent.setup>, el: HTMLElement, text: string) {
  await user.clear(el)
  if (text) await user.type(el, text)
}

const reopenedToast = 'An earlier save went through. Check your latest changes and save again.'
const retryToast = 'Something went wrong. Please try again.'
// the lost answer's own no-response toast reads the same, so count them
const retryToasts = () => screen.queryAllByText(retryToast).length
const otherUserToast = "Another account has signed in, so this form can't be saved here."

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('eco_ses_test', 'u1')
  server.use(...coreHandlers())
  // the analytics identity probe a signed-in session fires
  server.use(http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  mockMatchMedia()
  useUiStore.setState({ recurringModal: null })
  toast.dismiss()
})

it('after a lost answer the next Save sends the current form under the same key', async () => {
  const srv = serveCreates('drop')
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(srv.creates).toHaveLength(1))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())

  await user.type(notes(), 'gym')
  await save(user)
  await waitFor(() => expect(useUiStore.getState().recurringModal).toBeNull())
  expect(srv.creates).toHaveLength(2)
  expect(srv.creates[1].key).toBe(srv.creates[0].key)
  expect(srv.creates[1].body.description).toBe('gym')
  expect('id' in srv.creates[1].body).toBe(false)
})

it('an answered server error shows one toast, not one from the hook and one from the dialog', async () => {
  server.use(
    http.post('*/api/v1/recurring/create-recurring-transaction', () =>
      HttpResponse.json({ success: false, message: 'Server melted', code: 0, exceptionType: 'Error' }, { status: 500 })),
  )
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  expect(await screen.findByText('Server melted')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.getAllByText('Server melted')).toHaveLength(1)
})

it('a replay whose saved template already holds the edits closes as saved and refreshes', async () => {
  const srv = serveCreates('lose')
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.budget, { stale: false })
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())

  // edited after the lost answer, and back to what was sent
  await retype(user, screen.getByLabelText('Amount'), '15')
  await retype(user, screen.getByLabelText('Amount'), '10')
  await save(user)

  await waitFor(() => expect(useUiStore.getState().recurringModal).toBeNull())
  expect(srv.creates.map((c) => c.key)).toEqual([srv.creates[0].key, srv.creates[0].key])
  expect(srv.templates.size).toBe(1)
  expect(queryClient.getQueryState(queryKeys.budget)?.isInvalidated).toBe(true)
  expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
})

it('a replay that differs on an edit reopens the saved template for update with only the edits on top', async () => {
  const srv = serveCreates('lose')
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({})
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  await user.type(screen.getByLabelText('Amount'), '10')
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())

  await user.type(notes(), 'gym')
  // a payment posted elsewhere meanwhile moved the schedule
  srv.change({ nextPaymentAt: advancedDate })
  await save(user)

  expect(await screen.findByText(reopenedToast)).toBeInTheDocument()
  await screen.findByRole('button', { name: 'Update' })
  expect(useUiStore.getState().recurringModal?.recurring?.id).toBe('r-saved-1')
  expect(notes()).toHaveValue('gym')
  expect(screen.getByLabelText('Amount')).toHaveValue('10')
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent('2031-03-15')
  expect(srv.creates).toHaveLength(2)
  expect(srv.updates).toHaveLength(0)

  await save(user, 'Update')
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].key).not.toBe(srv.creates[0].key)
  expect(srv.updates[0].body).toMatchObject({ id: 'r-saved-1', description: 'gym', nextPaymentAt: advancedDate })
})

it('a label toggled while the Save was pending survives with the server-advanced date', async () => {
  const answer = deferred<'lose'>()
  const srv = serveCreates(answer.promise)
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(srv.creates).toHaveLength(1))

  await user.click(await screen.findByRole('checkbox', { name: /^health\b/ }))
  answer.resolve('lose')
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  srv.change({ nextPaymentAt: advancedDate })
  await save(user)

  await screen.findByRole('button', { name: 'Update' })
  expect(screen.getByRole('checkbox', { name: /^health\b/ })).toHaveAttribute('aria-checked', 'true')
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent('2031-03-15')
})

it('from a transaction: a schedule change alone keeps the server-advanced date on reopen and update', async () => {
  const srv = serveCreates('lose')
  const user = userEvent.setup()
  renderDialog()
  const tx = {
    id: 't1', type: 'expense', accountId: 'a1', accountRecipientId: null, amount: '7', amountRecipient: null,
    categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'coffee', date: '2030-12-15 00:00:00',
    recurringId: null, isImported: 0, isAiAssigned: 0,
  } as TransactionPrefill
  useUiStore.getState().openRecurringModal({ fromTransaction: tx })
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  expect(srv.creates[0].body).toMatchObject({ schedule: 'monthly', nextPaymentAt: startDate, sourceTransactionId: 't1' })

  await user.click(screen.getByRole('combobox', { name: 'Repeats' }))
  await user.click(await screen.findByRole('option', { name: 'Weekly' }))
  srv.change({ nextPaymentAt: advancedDate })
  await save(user)

  await screen.findByRole('button', { name: 'Update' })
  expect(screen.getByRole('combobox', { name: 'Repeats' })).toHaveTextContent('Weekly')
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent('2031-03-15')
  await save(user, 'Update')
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].body).toMatchObject({ schedule: 'weekly', nextPaymentAt: advancedDate })
  expect('sourceTransactionId' in srv.updates[0].body).toBe(false)
})

it('a calculator amount equal to the saved one closes; a different one reopens with the formula and saves its value', async () => {
  const srv = serveCreates('lose', 'lose')
  const user = userEvent.setup()
  renderDialog()

  await openNew(user, '10')
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await retype(user, screen.getByLabelText('Amount'), '5+5')
  await save(user)
  await waitFor(() => expect(useUiStore.getState().recurringModal).toBeNull())

  await openNew(user, '9')
  await save(user)
  await waitFor(() => expect(srv.creates).toHaveLength(3))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await retype(user, screen.getByLabelText('Amount'), '5+5')
  await save(user)
  await screen.findByRole('button', { name: 'Update' })
  expect(screen.getByLabelText('Amount')).toHaveValue('5+5')
  await save(user, 'Update')
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].body).toMatchObject({ id: 'r-saved-2', amount: '10' })
})

it('an amount typed invalid while the check runs reopens with the raw text instead of closing', async () => {
  const srv = serveCreates('lose')
  const held = deferred()
  const user = userEvent.setup()
  renderDialog()
  await openNew(user, '12')
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  srv.answerLists(async () => {
    await held.promise
    return srv.liveList()
  })
  await save(user)
  await waitFor(() => expect(srv.replays).toBe(1))
  await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
  // still pending, but editable
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  await retype(user, screen.getByLabelText('Amount'), '12abc')
  held.resolve()

  await screen.findByRole('button', { name: 'Update' })
  expect(screen.getByLabelText('Amount')).toHaveValue('12abc')
})

it('a list read already in flight when the replay arrives does not stand in for the fresh one', async () => {
  const srv = serveCreates('lose')
  const stale = deferred()
  const after = deferred()
  const user = userEvent.setup()
  const queryClient = renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  // a list query fetch from before the commit is still on its way; reads after the replay wait too
  srv.answerLists(async () => {
    if (srv.replays === 0) {
      await stale.promise
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }
    await after.promise
    return srv.liveList()
  })
  void queryClient.refetchQueries({ queryKey: queryKeys.recurring })
  await act(async () => {
    await new Promise((r) => setTimeout(r, 20))
  })

  await user.type(notes(), 'gym')
  await save(user)
  // the replay's refresh of the list query and the dialog's own read are two
  // requests: a read joined to the query would be one
  await waitFor(() => expect(srv.readsSinceReplay).toBe(2))
  after.resolve()
  await screen.findByRole('button', { name: 'Update' })
  stale.resolve()
})

it('a replay whose template is gone says so and keeps the values and the key; a failed check asks to retry', async () => {
  const srv = serveCreates('lose')
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await user.type(notes(), 'gym')

  srv.answerLists(() => HttpResponse.json({ success: true, message: '', data: { items: [] } }))
  await save(user)
  expect(await screen.findByText('An earlier save went through, but it is no longer available.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled()
  expect(notes()).toHaveValue('gym')

  srv.answerLists(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
  const shown = retryToasts()
  await save(user)
  await waitFor(() => expect(retryToasts()).toBeGreaterThan(shown))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  expect(notes()).toHaveValue('gym')
  expect(useUiStore.getState().recurringModal).not.toBeNull()
  expect(new Set(srv.creates.map((c) => c.key)).size).toBe(1)
  expect(srv.creates).toHaveLength(3)
})

it('a late check after Cancel leaves the form opened since alone', async () => {
  const srv = serveCreates('lose')
  const held = deferred()
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await user.type(notes(), 'gym')
  srv.answerLists(async () => {
    await held.promise
    return srv.liveList()
  })
  await save(user)
  await waitFor(() => expect(srv.replays).toBe(1))
  await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
  await user.click(screen.getByRole('button', { name: 'Cancel' }))

  await openNew(user, '33')
  const second = useUiStore.getState().recurringModal
  held.resolve()
  await act(async () => {
    await new Promise((r) => setTimeout(r, 50))
  })
  expect(useUiStore.getState().recurringModal).toBe(second)
  expect(screen.getByLabelText('Amount')).toHaveValue('33')
  expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled()
  expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
})

it('a late same-key resend that saves leaves a second form of the same dialog open with its edits', async () => {
  const resend = deferred<'ok'>()
  const srv = serveCreates('drop', 'refuse', resend.promise)
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.budget, { stale: false })
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await save(user)
  // the refusal under the kept key triggers one resend, held here
  await waitFor(() => expect(srv.creates).toHaveLength(3))
  await user.click(screen.getByRole('button', { name: 'Cancel' }))

  await openNew(user, '44')
  await user.type(notes(), 'second')
  const second = useUiStore.getState().recurringModal
  resend.resolve('ok')
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.budget)?.isInvalidated).toBe(true))
  expect(useUiStore.getState().recurringModal).toBe(second)
  expect(screen.getByLabelText('Amount')).toHaveValue('44')
  expect(notes()).toHaveValue('second')
  expect(new Set(srv.creates.map((c) => c.key)).size).toBe(1)
})

it('after another user signs in, Save sends nothing and a replay result is not applied', async () => {
  const srv = serveCreates('drop')
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())

  setToken('eco_ses_other', 'u2')
  await user.type(notes(), 'gym')
  await save(user)
  expect(await screen.findByText(otherUserToast)).toBeInTheDocument()
  expect(srv.creates).toHaveLength(1)
  expect(useUiStore.getState().recurringModal).not.toBeNull()
})

it('a replay whose check resolves after another user signed in is not applied', async () => {
  const srv = serveCreates('lose')
  const held = deferred()
  const user = userEvent.setup()
  renderDialog()
  await openNew(user)
  await save(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Add' })).toBeEnabled())
  await user.type(notes(), 'gym')
  srv.answerLists(async () => {
    await held.promise
    return srv.liveList()
  })
  await save(user)
  await waitFor(() => expect(srv.replays).toBe(1))
  await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
  setToken('eco_ses_other', 'u2')
  held.resolve()

  expect(await screen.findByText(otherUserToast)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Add' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Update' })).toBeNull()
})
