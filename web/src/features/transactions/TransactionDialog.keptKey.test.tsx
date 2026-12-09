import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { Toaster } from '@/components/ui/sonner'
import { server } from '@/test/msw'
import { loadPendingWrites, mutate } from '@/features/pendingWrites/store'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureFolders, fixtureLabels, fixtureOwner, fixturePayees, fixtureTags } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useUiStore, type ImportQueuedPrefill } from '@/app/uiStore'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { RecurringDto } from '@/api/dto/recurring'
import { TransactionDialog } from './TransactionDialog'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const importsCounted = () => vi.mocked(trackEvent).mock.calls.filter(([event]) => event === METRICS.IMPORT_QUEUE_IMPORT).length

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderDialog({ categories = true }: { categories?: boolean } = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false, networkMode: 'always' } } })
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  queryClient.setQueryData(queryKeys.folders, fixtureFolders)
  if (categories) queryClient.setQueryData(queryKeys.categories, fixtureCategories)
  queryClient.setQueryData(queryKeys.payees, fixturePayees)
  queryClient.setQueryData(queryKeys.tags, fixtureTags)
  queryClient.setQueryData(queryKeys.labels, fixtureLabels)
  const router = createMemoryRouter([{ path: '/', element: <TransactionDialog /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
      <Toaster />
    </QueryClientProvider>,
  )
  return queryClient
}

type Mode = 'ok' | 'lose' | 'drop' | 'refuse' | Promise<'ok' | 'lose' | 'drop' | 'refuse'>

interface Post {
  key: string
  body: Record<string, unknown>
}

type Flow = 'post' | 'import'
const route: Record<Flow, string> = {
  post: '*/api/v1/recurring/post-recurring-transaction',
  import: '*/api/v1/import/import-queued-event',
}

// The server in miniature, for one of the two creates: a write commits under
// its key and then answers as the next mode says ('lose' commits and loses the
// answer, 'drop' loses it without committing, 'refuse' answers a refusal
// without committing); a key seen before answers the replay with the
// committed transaction's id.
function serveCreates(flow: Flow, ...modes: Mode[]) {
  const rows = new Map<string, Record<string, unknown>>()
  const byKey = new Map<string, string>()
  const posts: Post[] = []
  const updates: Post[] = []
  let replays = 0
  let readsSinceReplay = 0
  let listReply: (() => Promise<Response> | Response) | null = null
  const liveList = () =>
    HttpResponse.json({
      success: true, message: '',
      data: { revisions: {}, items: [...rows.values()].map((r) => ({ ...r, authorId: 'u1' })), authors: [fixtureOwner] },
    })
  server.use(
    http.post(route[flow], async ({ request }) => {
      const key = request.headers.get('Idempotency-Key') ?? ''
      const body = (await request.json()) as Record<string, unknown>
      posts.push({ key, body })
      const committed = byKey.get(key)
      if (committed) {
        replays++
        readsSinceReplay = 0
        return HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {}, resourceId: committed }, { status: 409 })
      }
      const next = modes.shift() ?? 'ok'
      const mode = typeof next === 'string' ? next : await next
      if (mode === 'drop') return HttpResponse.error()
      if (mode === 'refuse') {
        return flow === 'post'
          ? HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { expectedNextPaymentAt: ['This payment was already posted or skipped.'] } }, { status: 400 })
          : HttpResponse.json({ success: false, message: 'This bank transaction is no longer waiting.', code: 400, errors: {} }, { status: 400 })
      }
      const tx = (flow === 'post' ? body : body.transaction) as Record<string, unknown>
      const id = `t-saved-${rows.size + 1}`
      const row = {
        id, ...tx, labelIds: tx.labelIds ?? [], recurringId: flow === 'post' ? body.recurringId : null,
        isImported: flow === 'import' ? 1 : 0, isAiAssigned: 0,
      }
      rows.set(id, row)
      byKey.set(key, id)
      if (mode === 'lose') return HttpResponse.error()
      const item = { ...row, author: fixtureOwner }
      return HttpResponse.json({ success: true, message: '', data: flow === 'post' ? { item, accounts: fixtureAccounts, nextPaymentAt: '2031-02-15 00:00:00' } : { item, accounts: fixtureAccounts } })
    }),
    http.post('*/api/v1/transaction/update-transaction', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      updates.push({ key: request.headers.get('Idempotency-Key') ?? '', body })
      return HttpResponse.json({ success: true, message: '', data: { item: { ...body, author: fixtureOwner }, accounts: fixtureAccounts } })
    }),
    http.get('*/api/v1/transaction/get-account-transaction-list', () => {
      readsSinceReplay++
      return listReply ? listReply() : liveList()
    }),
  )
  return {
    posts,
    updates,
    rows,
    liveList,
    get replays() {
      return replays
    },
    get readsSinceReplay() {
      return readsSinceReplay
    },
    answerLists(reply: (() => Promise<Response> | Response) | null) {
      listReply = reply
    },
    /** a change made elsewhere to the committed transaction */
    change(over: Record<string, unknown>) {
      const [id, row] = [...rows.entries()][0]
      rows.set(id, { ...row, ...over })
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

const template = (over: Partial<RecurringDto> = {}): RecurringDto => ({
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '42.5', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'rent',
  schedule: 'monthly', nextPaymentAt: '2031-01-15 00:00:00', endsAt: null, completedAt: null, ...over,
})

const queuedRow = (over: Partial<ImportQueuedPrefill> = {}): ImportQueuedPrefill => ({
  linkId: 'l1', type: 'expense', accountId: 'a1', amount: '12.5', currency: 'USD', payee: 'Blue Bottle', date: '2030-08-20 10:42:03', pull: false, ...over,
})

function open(flow: Flow, over: Record<string, unknown> = {}) {
  if (flow === 'post') useUiStore.getState().openTransactionModal({ postRecurring: template(over as Partial<RecurringDto>) })
  else useUiStore.getState().openTransactionModal({ importQueued: queuedRow(over as Partial<ImportQueuedPrefill>) })
}

type User = ReturnType<typeof userEvent.setup>

const add = () => screen.getByRole('button', { name: 'Add' })
const notes = () => screen.getByLabelText('Notes')
const amount = () => screen.getByLabelText('Amount')

async function retype(user: User, el: HTMLElement, text: string) {
  await user.clear(el)
  if (text) await user.type(el, text)
}

// Opens the form and loses the first Save's answer.
async function lostSave(user: User, flow: Flow, over: Record<string, unknown> = {}) {
  open(flow, over)
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(add())
  await waitFor(() => expect(add()).toBeEnabled())
}

const reopenedToast = 'An earlier save went through. Check your latest changes and save again.'
const retryToast = 'Something went wrong. Please try again.'
// the lost answer's own no-response toast reads the same, so count them
const retryToasts = () => screen.queryAllByText(retryToast).length
const otherUserToast = "Another account has signed in, so this form can't be saved here."
const otherUserToasts = () => screen.queryAllByText(otherUserToast).length

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('eco_ses_test', 'u1')
  server.use(...coreHandlers())
  // the analytics identity probe a signed-in session fires
  server.use(http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
  mockMatchMedia()
  useUiStore.setState({ transactionModal: null, switchAccountPrompt: null, rulePrompt: null })
  toast.dismiss()
  vi.mocked(trackEvent).mockClear()
  await loadPendingWrites('u1')
})

afterEach(async () => {
  await mutate(() => [])
})

describe.each<Flow>(['post', 'import'])('%s dialog', (flow) => {
  it('after a lost answer the next Save sends the current form under the same key', async () => {
    const srv = serveCreates(flow, 'drop')
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    await retype(user, notes(), 'groceries')
    await user.click(add())

    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
    expect(srv.posts).toHaveLength(2)
    expect(srv.posts[1].key).toBe(srv.posts[0].key)
    const sent = (flow === 'post' ? srv.posts[1].body : srv.posts[1].body.transaction) as Record<string, unknown>
    expect(sent.description).toBe('groceries')
  })

  it('a replay whose saved row already holds the edits closes as saved and refreshes', async () => {
    const srv = serveCreates(flow, 'lose')
    const user = userEvent.setup()
    const queryClient = renderDialog()
    queryClient.setQueryData(queryKeys.importSuggestions, [])
    await lostSave(user, flow)
    const sent = (amount() as HTMLInputElement).value
    await retype(user, amount(), '99')
    await retype(user, amount(), sent)
    await user.click(add())

    await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
    expect(srv.rows.size).toBe(1)
    expect(queryClient.getQueryState(queryKeys.importSuggestions)?.isInvalidated).toBe(true)
  })

  it('a replay that differs on an edit reopens the saved row for update with only the edits on top', async () => {
    const srv = serveCreates(flow, 'lose')
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    await retype(user, notes(), 'groceries')
    // classified elsewhere meanwhile
    srv.change({ payeeId: 'p1' })
    await user.click(add())

    expect(await screen.findByText(reopenedToast)).toBeInTheDocument()
    await screen.findByRole('heading', { name: 'Edit transaction' })
    expect(useUiStore.getState().transactionModal?.transaction?.id).toBe('t-saved-1')
    expect(notes()).toHaveValue('groceries')
    expect(screen.getByRole('combobox', { name: 'Recipient' })).toHaveValue(fixturePayees[0].name)
    expect(srv.posts).toHaveLength(2)
    expect(srv.updates).toHaveLength(0)

    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(srv.updates).toHaveLength(1))
    expect(srv.updates[0].key).not.toBe(srv.posts[0].key)
    expect(srv.updates[0].body).toMatchObject({ id: 't-saved-1', description: 'groceries', payeeId: 'p1' })
  })

  it('a label toggled while the Save was pending survives with the server-side change', async () => {
    const answer = deferred<'lose'>()
    const srv = serveCreates(flow, answer.promise)
    const user = userEvent.setup()
    renderDialog()
    open(flow)
    await screen.findByRole('heading', { name: 'Add transaction' })
    await user.click(add())
    await waitFor(() => expect(srv.posts).toHaveLength(1))
    await user.click(screen.getByRole('checkbox', { name: /^health\b/ }))
    answer.resolve('lose')
    await waitFor(() => expect(add()).toBeEnabled())
    srv.change({ payeeId: 'p1' })
    await user.click(add())

    await screen.findByRole('heading', { name: 'Edit transaction' })
    expect(screen.getByRole('checkbox', { name: /^health\b/ })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByRole('combobox', { name: 'Recipient' })).toHaveValue(fixturePayees[0].name)
  })

  it('a note typed while the check runs is kept; the saved classification stays', async () => {
    const srv = serveCreates(flow, 'lose')
    const held = deferred()
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    srv.change({ categoryId: 'cat-food', payeeId: 'p1' })
    srv.answerLists(async () => {
      await held.promise
      return srv.liveList()
    })
    await user.click(add())
    await waitFor(() => expect(srv.replays).toBe(1))
    await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
    expect(add()).toBeDisabled()
    await retype(user, notes(), 'typed while checking')
    held.resolve()

    await screen.findByRole('heading', { name: 'Edit transaction' })
    expect(notes()).toHaveValue('typed while checking')
    expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue('Food')
    expect(screen.getByRole('combobox', { name: 'Recipient' })).toHaveValue(fixturePayees[0].name)
  })

  it('an account in a hidden folder is found and reopened with the edit', async () => {
    const srv = serveCreates(flow, 'lose')
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow, { accountId: 'a-hidden' })
    expect(srv.posts).toHaveLength(1)
    await retype(user, notes(), 'groceries')
    srv.change({ payeeId: 'p1' })
    await user.click(add())

    await screen.findByRole('heading', { name: 'Edit transaction' })
    expect(notes()).toHaveValue('groceries')
    expect(useUiStore.getState().transactionModal?.transaction?.accountId).toBe('a-hidden')
  })

  it('a replay whose row is gone says so and keeps the values and the key; a failed check asks to retry', async () => {
    const srv = serveCreates(flow, 'lose')
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    await retype(user, notes(), 'groceries')

    srv.answerLists(() => HttpResponse.json({ success: true, message: '', data: { revisions: {}, items: [], authors: [] } }))
    await user.click(add())
    expect(await screen.findByText('An earlier save went through, but it is no longer available.')).toBeInTheDocument()
    await waitFor(() => expect(add()).toBeEnabled())
    expect(notes()).toHaveValue('groceries')

    srv.answerLists(() => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))
    const shown = retryToasts()
    await user.click(add())
    await waitFor(() => expect(retryToasts()).toBeGreaterThan(shown))
    await waitFor(() => expect(add()).toBeEnabled())
    expect(notes()).toHaveValue('groceries')
    expect(srv.posts).toHaveLength(3)
    expect(new Set(srv.posts.map((p) => p.key)).size).toBe(1)
  })

  it('an amount typed invalid while the check runs reopens with the raw text', async () => {
    const srv = serveCreates(flow, 'lose')
    const held = deferred()
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow, { amount: '12' })
    srv.answerLists(async () => {
      await held.promise
      return srv.liveList()
    })
    await user.click(add())
    await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
    await retype(user, amount(), '12abc')
    held.resolve()

    await screen.findByRole('heading', { name: 'Edit transaction' })
    expect(amount()).toHaveValue('12abc')
  })

  it('after another user signs in, Save sends nothing and a late replay result is not applied', async () => {
    const srv = serveCreates(flow, 'lose')
    const held = deferred()
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    await retype(user, notes(), 'groceries')
    srv.answerLists(async () => {
      await held.promise
      return srv.liveList()
    })
    await user.click(add())
    await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
    setToken('eco_ses_other', 'u2')
    held.resolve()
    await waitFor(() => expect(otherUserToasts()).toBe(1))
    expect(screen.queryByRole('heading', { name: 'Edit transaction' })).toBeNull()
    await waitFor(() => expect(add()).toBeEnabled())

    toast.dismiss()
    await waitFor(() => expect(otherUserToasts()).toBe(0))
    await user.click(add())
    await waitFor(() => expect(otherUserToasts()).toBe(1))
    expect(srv.posts).toHaveLength(2)
  })

  it('a late check after Cancel leaves the form opened since alone', async () => {
    const srv = serveCreates(flow, 'lose')
    const held = deferred()
    const user = userEvent.setup()
    renderDialog()
    await lostSave(user, flow)
    await retype(user, notes(), 'groceries')
    srv.answerLists(async () => {
      await held.promise
      return srv.liveList()
    })
    await user.click(add())
    await waitFor(() => expect(srv.readsSinceReplay).toBeGreaterThan(0))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    useUiStore.getState().openTransactionModal({ type: 'expense', accountId: 'a2' })
    await screen.findByRole('heading', { name: 'Add transaction' })
    await user.type(amount(), '33')
    const second = useUiStore.getState().transactionModal
    held.resolve()
    await act(async () => {
      await new Promise((r) => setTimeout(r, 50))
    })
    expect(useUiStore.getState().transactionModal).toBe(second)
    expect(amount()).toHaveValue('33')
  })

  it('a late same-key resend that saves leaves a second form of the same dialog open with its edits', async () => {
    const resend = deferred<'ok'>()
    const srv = serveCreates(flow, 'drop', 'refuse', resend.promise)
    const user = userEvent.setup()
    const queryClient = renderDialog()
    await lostSave(user, flow)
    await user.click(add())
    await waitFor(() => expect(srv.posts).toHaveLength(3))
    // fresh again after whatever the refusal refreshed
    queryClient.setQueryData(queryKeys.budget, { fresh: true })
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    open(flow, flow === 'post' ? { id: 'r2', description: 'gym' } : { linkId: 'l2', payee: 'Corner Shop' })
    await screen.findByRole('heading', { name: 'Add transaction' })
    await retype(user, notes(), 'second')
    const second = useUiStore.getState().transactionModal
    resend.resolve('ok')
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.budget)?.isInvalidated).toBe(true))
    expect(useUiStore.getState().transactionModal).toBe(second)
    expect(notes()).toHaveValue('second')
    expect(new Set(srv.posts.map((p) => p.key)).size).toBe(1)
  })
})

it('post dialog: classification cleared by data loading is not an edit', async () => {
  // a template on a category the account owner does not own: the form clears
  // it once the category list arrives, which here is after the lost answer
  const categories = deferred()
  server.use(
    http.get('*/api/v1/category/get-category-list', async () => {
      await categories.promise
      return HttpResponse.json({
        success: true, message: '',
        data: { items: [...fixtureCategories, { ...fixtureCategories[0], id: 'cat-foreign', ownerUserId: 'u2', name: 'Theirs' }] },
      })
    }),
  )
  const srv = serveCreates('post', 'lose')
  const user = userEvent.setup()
  renderDialog({ categories: false })
  await lostSave(user, 'post', { categoryId: 'cat-foreign' })
  expect((srv.posts[0].body as { categoryId: string }).categoryId).toBe('cat-foreign')
  categories.resolve()
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue(''))

  await user.click(add())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(srv.rows.size).toBe(1)
  expect(srv.posts.map((p) => p.key)).toEqual([srv.posts[0].key, srv.posts[0].key])
})

it('queued import: classification cleared by data loading is not an edit', async () => {
  const srv = serveCreates('import', 'lose')
  const user = userEvent.setup()
  const queryClient = renderDialog()
  open('import')
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByRole('option', { name: 'Food' }))
  await user.click(add())
  await waitFor(() => expect(add()).toBeEnabled())
  expect((srv.posts[0].body.transaction as { categoryId: string }).categoryId).toBe('cat-food')
  // the category turns out to be someone else's, so the form drops it on its own
  act(() => {
    queryClient.setQueryData(queryKeys.categories, fixtureCategories.map((c) => (c.id === 'cat-food' ? { ...c, ownerUserId: 'u2' } : c)))
  })
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue(''))

  await user.click(add())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(srv.rows.size).toBe(1)
  expect(srv.posts.map((p) => p.key)).toEqual([srv.posts[0].key, srv.posts[0].key])
})

it('queued import: an import shown by a replay is counted once per key', async () => {
  const srv = serveCreates('import', 'lose')
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'import')
  expect(importsCounted()).toBe(0)

  srv.answerLists(() => HttpResponse.json({ success: true, message: '', data: { revisions: {}, items: [], authors: [] } }))
  await user.click(add())
  expect(await screen.findByText('An earlier save went through, but it is no longer available.')).toBeInTheDocument()
  expect(importsCounted()).toBe(1)

  await waitFor(() => expect(add()).toBeEnabled())
  await user.click(add())
  await waitFor(() => expect(srv.replays).toBe(2))
  await waitFor(() => expect(add()).toBeEnabled())
  expect(importsCounted()).toBe(1)
})

it('queued import: a replay that confirms the save counts the import like a direct answer', async () => {
  serveCreates('import', 'lose')
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'import')
  await user.click(add())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(importsCounted()).toBe(1)
})

it('queued import: a direct answer is counted once', async () => {
  serveCreates('import', 'ok')
  const user = userEvent.setup()
  renderDialog()
  open('import')
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(add())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(importsCounted()).toBe(1)
})

it('post dialog: a lost answer says the save did not go through', async () => {
  const srv = serveCreates('post', 'drop')
  const user = userEvent.setup()
  renderDialog()
  open('post')
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(add())
  expect(await screen.findByText(retryToast)).toBeInTheDocument()
  await waitFor(() => expect(add()).toBeEnabled())
  expect(srv.posts).toHaveLength(1)
  expect(useUiStore.getState().transactionModal).not.toBeNull()
})

it('post dialog: a stale occurrence is shown in the form, not as a toast', async () => {
  const srv = serveCreates('post', 'refuse')
  const user = userEvent.setup()
  renderDialog()
  open('post')
  await screen.findByRole('heading', { name: 'Add transaction' })
  await user.click(add())

  expect(await screen.findByRole('alert')).toHaveTextContent('This payment was already posted or skipped.')
  expect(screen.getAllByText('This payment was already posted or skipped.')).toHaveLength(1)
  expect(useUiStore.getState().transactionModal).not.toBeNull()
  expect(srv.posts).toHaveLength(1)
})

it('post dialog: a cross-currency edit of the amount alone keeps the server recipient amount', async () => {
  const srv = serveCreates('post', 'lose')
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'post', { type: 'transfer', accountRecipientId: 'a3', categoryId: null, amount: '100' })
  expect(srv.posts[0].body).toMatchObject({ amount: '100' })
  await retype(user, amount(), '110')
  // corrected elsewhere meanwhile
  srv.change({ amountRecipient: '95' })
  await user.click(add())

  await screen.findByRole('heading', { name: 'Edit transaction' })
  expect(amount()).toHaveValue('110')
  expect(screen.getByLabelText('Amount in EUR')).toHaveValue('95.00')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].body).toMatchObject({ amount: '110', amountRecipient: '95' })
})

it('post dialog: a calculator amount equal to the saved one closes', async () => {
  const srv = serveCreates('post', 'lose')
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'post', { amount: '10' })
  await retype(user, amount(), '5+5')
  await user.click(add())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toBeNull())
  expect(srv.rows.size).toBe(1)
  expect(srv.posts.map((p) => p.key)).toEqual([srv.posts[0].key, srv.posts[0].key])
})

it('post dialog: a same-currency transfer reopened after an amount edit sends the recipient amount along', async () => {
  const srv = serveCreates('post', 'lose')
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'post', { type: 'transfer', accountRecipientId: 'a2', categoryId: null, amount: '100' })
  expect(srv.posts[0].body).toMatchObject({ amount: '100', amountRecipient: '100' })
  await retype(user, amount(), '110')
  await user.click(add())

  await screen.findByRole('heading', { name: 'Edit transaction' })
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].body).toMatchObject({ amount: '110', amountRecipient: '110' })
})

it('queued import: a different calculator amount reopens with the formula; a recovered category still prompts for a rule', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  const srv = serveCreates('import', 'lose')
  const importLink = {
    id: 'l1', sourceId: 's1', runId: 'run1', provider: 'apple-wallet', sourceName: 'iPhone', externalAccountId: 'wallet',
    externalTransactionId: 'tap-1', externalPayee: 'BLUE BOTTLE', externalDescription: '', externalAmount: '9',
    externalCurrency: 'USD', externalPostedAt: '2030-08-20 10:42:03', status: 'created', importedAt: '2030-08-20 10:42:05',
    appliedCategoryId: '', appliedPayeeId: '', appliedTagId: '', appliedLabelIds: [], appliedRuleId: '',
  }
  server.use(http.get('*/api/v1/import/get-transaction-import-list', () => HttpResponse.json({ success: true, message: '', data: { items: [importLink] } })))
  const user = userEvent.setup()
  renderDialog()
  await lostSave(user, 'import', { amount: '9' })
  await retype(user, amount(), '5+5')
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByRole('option', { name: 'Food' }))
  await user.click(add())

  await screen.findByRole('heading', { name: 'Edit transaction' })
  expect(amount()).toHaveValue('5+5')
  expect(screen.getByRole('combobox', { name: 'Category' })).toHaveValue('Food')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(srv.updates).toHaveLength(1))
  expect(srv.updates[0].body).toMatchObject({ id: 't-saved-1', amount: '10', categoryId: 'cat-food' })
  await waitFor(() => expect(useUiStore.getState().rulePrompt).toMatchObject({ kind: 'edit', diff: { categoryId: 'cat-food' } }))
})




