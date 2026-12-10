import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureWireBudget } from '@/test/fixtures'
import { ImportsDataPage } from '@/features/imports/ImportsDataPage'
import { setToken } from '@/lib/storage'
import { AI_REFRESH_DELAYS_MS, cancelAiRefresh } from './finishImport'
import { resetImportFinalizeMemory } from './importFinalize'
import { OnboardingPage } from './OnboardingPage'
import { userWith } from './onboardingRoutes.test-utils'

// The real import wizard opened from the steps' Import a file link: its success path is what
// finalises the import during onboarding.

// Cash is one of the user's accounts; Travel is made by the import
const CSV = 'Account,Date,Amount,Category,Description\nCash,2026-01-02,-5.5,Food,coffee\nTravel,2026-01-03,100,Salary,pay\n'
const SECOND_CSV = 'Account,Date,Amount,Category,Description\nTrip,2026-02-02,-7,Food,tea\nCash,2026-02-03,-3,Food,bun\n'
const SETUP_FAILED = "Your transactions are in, but setting them up didn't finish."
const ok = (data: unknown = {}) => HttpResponse.json({ success: true, message: '', data })
const fail = () => HttpResponse.json({ success: false, message: 'Server down', code: 0, exceptionType: 'x' }, { status: 500 })
const accountNamed = (id: string, name: string) => ({ ...fixtureAccounts[0], id, name })

type Serve = {
  option: string
  // answers finish-import; the default marks `import` and answers with the user
  finish?: (state: State) => Response | undefined
  chunk?: (call: number) => Response
  create?: (call: number, name: string, key: string) => Response | undefined
}
type State = {
  option: string
  completed: boolean
  imported: boolean
  accounts: ReturnType<typeof accountNamed>[]
  finishes: { key: string; body: { accountIds: string[] } }[]
  writes: { path: string; body: unknown }[]
  categoryListCalls: number
}

function serve({ option, finish, chunk, create }: Serve): State {
  const state: State = { option, completed: false, imported: false, accounts: [...fixtureAccounts], finishes: [], writes: [], categoryListCalls: 0 }
  let chunks = 0
  let creates = 0
  const createdKeys = new Map<string, string>()
  server.use(...coreHandlers({ user: userWith(option), budgets: [], categories: [] }))
  // added later, so these answer ahead of the core handlers
  server.use(
    http.get('*/api/v1/user/get-user-data', () => ok({ user: userWith(state.completed ? 'completed' : state.option) })),
    http.get('*/api/v1/budget/get-budget-list', () => ok({ items: [fixtureWireBudget.meta] })),
    http.get('*/api/v1/account/get-account-list', () => ok({ items: state.accounts })),
    http.get('*/api/v1/category/get-category-list', () => {
      state.categoryListCalls++
      return ok({ items: state.imported ? fixtureCategories : [] })
    }),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      const { name } = (await request.json()) as { name: string }
      const key = request.headers.get('Idempotency-Key') ?? ''
      const call = ++creates
      const seen = createdKeys.get(key)
      if (seen) return HttpResponse.json({ success: false, message: 'Operation is locked', code: 409, errors: {}, resourceId: seen }, { status: 409 })
      const id = `acc-${name.toLowerCase()}`
      createdKeys.set(key, id)
      state.accounts = [...state.accounts, accountNamed(id, name)]
      return create?.(call, name, key) ?? ok({ item: { id, folderId: 'f1' }, transaction: null })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () => {
      const answer = chunk?.(++chunks) ?? ok({ imported: 2, skipped: 0, errors: {} })
      if (answer.status === 200) state.imported = true
      return answer
    }),
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const body = (await request.json()) as { value: string }
      state.writes.push({ path: 'update-onboarding', body })
      state.option = body.value
      return ok({ user: userWith(state.option) })
    }),
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      const body = (await request.json()) as { accountIds: string[] }
      state.finishes.push({ key: request.headers.get('Idempotency-Key') ?? '', body })
      const answer = finish?.(state)
      if (answer) return answer
      if (!state.option.split(',').includes('import')) state.option = ['import', ...state.option.split(',').filter((k) => k && k !== 'started')].join(',')
      return ok({ user: userWith(state.option), budgetId: fixtureWireBudget.meta.id })
    }),
    http.post('*/api/v1/user/complete-onboarding', () => {
      state.completed = true
      return ok({ user: userWith('completed') })
    }),
  )
  return state
}

function renderPage(element = <OnboardingPage />) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/onboarding', element },
      { path: '/plan', element: <p>plan page</p> },
    ],
    { initialEntries: ['/onboarding'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  resetImportFinalizeMemory()
  setToken('eco_ses_test', 'u1')
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

afterEach(() => cancelAiRefresh())

// without AI the wizard assigns no column: the user points at each one the import needs
async function answerWizard(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('radio', { name: 'Each row says which account' }))
  await user.click(screen.getByRole('radio', { name: /from “Account”/ }))
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  await user.click(screen.getByRole('radio', { name: /from “Date”/ }))
  await user.click(screen.getByRole('button', { name: /^Amount/ }))
  await user.click(screen.getByRole('radio', { name: /from “Amount”/ }))
}

async function importFile(user: ReturnType<typeof userEvent.setup>, text = CSV) {
  await user.click(await screen.findByRole('button', { name: 'Import a file' }, { timeout: 5000 }))
  await user.upload(await screen.findByLabelText('Choose a file'), new File([text], 'bank.csv', { type: 'text/csv' }))
  await answerWizard(user)
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  const button = within(screen.getByRole('dialog')).getByRole('button', { name: 'Import 2 transactions' })
  await waitFor(() => expect(button).toBeEnabled())
  await user.click(button)
}

const categoriesHeading = () => screen.findByRole('heading', { name: 'What do you spend on?' }, { timeout: 5000 })

it('a successful import finalises with the accounts it made, never marks import through update-onboarding, and the step shows the imported rows', { timeout: 20000 }, async () => {
  const state = serve({ option: 'started' })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  await importFile(user)
  await waitFor(() => expect(state.finishes).toHaveLength(1))
  expect(state.finishes[0].body).toEqual({ accountIds: ['acc-travel'] })
  // still on Categories, now reviewing what the import brought in
  expect(await screen.findByRole('button', { name: 'Archive Food' }, { timeout: 5000 })).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'What do you spend on?' })).toBeInTheDocument()
  expect(state.writes.filter((w) => String((w.body as { value: string }).value).split(',').includes('import'))).toEqual([])
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeEnabled()
})

it('an import that left every row out finalises the account it made; Try the rest again sends the rows, not a second finalisation', { timeout: 20000 }, async () => {
  const state = serve({ option: 'started', chunk: (call) => (call === 1 ? fail() : ok({ imported: 2, skipped: 0, errors: {} })) })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  await importFile(user)
  expect(await screen.findByText('Import failed')).toBeInTheDocument()
  // the account it made is in, the rows are not: the account still joins the budget
  await waitFor(() => expect(state.finishes.map((f) => f.body)).toEqual([{ accountIds: ['acc-travel'] }]))
  await user.click(screen.getByRole('button', { name: 'Try the rest again' }))
  expect(await screen.findByText('Import complete')).toBeInTheDocument()
  expect(screen.getByText('2 transactions imported')).toBeInTheDocument()
  await new Promise((resolve) => setTimeout(resolve, 100))
  expect(state.finishes.map((f) => f.body)).toEqual([{ accountIds: ['acc-travel'] }])
  await user.click(screen.getByRole('button', { name: 'OK' }))
  expect(await categoriesHeading()).toBeInTheDocument()
})

it('a partial import keeps its result on screen while the last open step is answered elsewhere, then completes', { timeout: 20000 }, async () => {
  // Accounts is the last open step; the import's refetched user shows it answered on another device
  const state = serve({
    option: 'categories,plan,!connect',
    chunk: () => ok({ imported: 1, skipped: 1, errors: { 'Invalid amount format': [3] } }),
    finish: (s) => {
      s.option = 'import,categories,accounts,plan,!connect'
      return ok({ user: userWith(s.option), budgetId: fixtureWireBudget.meta.id })
    },
  })
  renderPage()
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: "Where's your money right now?" }, { timeout: 5000 })
  await importFile(user)
  expect(await screen.findByText('Import completed with errors')).toBeInTheDocument()
  await waitFor(() => expect(state.finishes).toHaveLength(1))
  await new Promise((resolve) => setTimeout(resolve, 200))
  // the page waits for the dialog
  expect(screen.getByText('Import completed with errors')).toBeInTheDocument()
  expect(screen.queryByText('plan page')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'OK' }))
  expect(await screen.findByText('plan page', {}, { timeout: 5000 })).toBeInTheDocument()
  expect(state.completed).toBe(true)
})

it('a failed finalisation after a chunk retry shows Retry setup on Accounts too, and blocks the link until the retry lands', { timeout: 25000 }, async () => {
  let finishFails = true
  const state = serve({
    option: 'started',
    chunk: (call) => (call === 1 ? fail() : ok({ imported: 2, skipped: 0, errors: {} })),
    finish: () => (finishFails ? fail() : undefined),
  })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  await importFile(user)
  await user.click(await screen.findByRole('button', { name: 'Try the rest again' }))
  expect(await screen.findByText('Import complete')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'OK' }))
  // the rows landed by the retry: the failure copy now says the transactions are in
  expect(await screen.findByText(SETUP_FAILED)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeDisabled()

  await user.click(screen.getByRole('button', { name: /Accounts/ }))
  expect(await screen.findByRole('heading', { name: "Where's your money right now?" }, { timeout: 5000 })).toBeInTheDocument()
  expect(await screen.findByText(SETUP_FAILED)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeDisabled()

  finishFails = false
  await user.click(screen.getByRole('button', { name: 'Retry setup' }))
  await waitFor(() => expect(screen.queryByText(SETUP_FAILED)).not.toBeInTheDocument())
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeEnabled()
  // the zero-row run, the chunk retry and Retry setup all send the same upload's finalisation
  expect(state.finishes).toHaveLength(3)
  expect(state.finishes[1]).toEqual(state.finishes[0])
  expect(state.finishes[2]).toEqual(state.finishes[0])
  expect(state.finishes[0].body).toEqual({ accountIds: ['acc-travel'] })
})

it('a lost account-create answer still counts the account, and a second import finalises separately with only its own', { timeout: 30000 }, async () => {
  const state = serve({ option: 'started', create: (call) => (call === 1 ? HttpResponse.error() : undefined) })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  await importFile(user)
  // the create committed, its answer was lost: the import stops before any row is sent
  const dialog = screen.getByRole('dialog')
  expect(await within(dialog).findByRole('alert')).toBeInTheDocument()
  expect(state.accounts.map((a) => a.name)).toContain('Travel')
  // Import again: the refetched list shows Travel, yet the create is replayed under its key
  const again = within(dialog).getByRole('button', { name: 'Import 2 transactions' })
  await waitFor(() => expect(again).toBeEnabled())
  await user.click(again)
  await waitFor(() => expect(state.finishes).toHaveLength(1))
  expect(state.finishes[0].body).toEqual({ accountIds: ['acc-travel'] })

  await importFile(user, SECOND_CSV)
  await waitFor(() => expect(state.finishes).toHaveLength(2))
  expect(state.finishes[1].body).toEqual({ accountIds: ['acc-trip'] })
  expect(state.finishes[1].key).not.toBe(state.finishes[0].key)
})

it('rows typed on Categories survive an import', { timeout: 20000 }, async () => {
  const state = serve({ option: 'started' })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  const rename = screen.getAllByRole('textbox')[0]
  await user.clear(rename)
  await user.type(rename, 'Coffee beans')
  await importFile(user)
  await waitFor(() => expect(state.finishes).toHaveLength(1))
  await screen.findByRole('button', { name: 'Archive Food' }, { timeout: 5000 })
  expect(screen.getByDisplayValue('Coffee beans')).toBeInTheDocument()
})

it('an import that brought no rows in still finalises the account it made', { timeout: 20000 }, async () => {
  const state = serve({ option: 'started', chunk: () => ok({ imported: 0, skipped: 2, errors: { 'Invalid amount format': [2, 3] } }) })
  renderPage()
  const user = userEvent.setup()
  await categoriesHeading()
  await importFile(user)
  expect(await screen.findByText('Import failed')).toBeInTheDocument()
  await waitFor(() => expect(state.finishes.map((f) => f.body)).toEqual([{ accountIds: ['acc-travel'] }]))
  expect(state.writes).toEqual([])
})

it('an import from Settings → Data during onboarding finalises too', { timeout: 20000 }, async () => {
  const state = serve({ option: 'categories' })
  renderPage(<ImportsDataPage />)
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Import file' }))
  await user.upload(await screen.findByLabelText('Choose a file'), new File([CSV], 'bank.csv', { type: 'text/csv' }))
  await answerWizard(user)
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  const button = within(screen.getByRole('dialog')).getByRole('button', { name: 'Import 2 transactions' })
  await waitFor(() => expect(button).toBeEnabled())
  await user.click(button)
  await waitFor(() => expect(state.finishes).toHaveLength(1))
  expect(state.finishes[0].body).toEqual({ accountIds: ['acc-travel'] })
})

describe('AI refresh after an import', () => {
  async function importAndCount(ai: boolean) {
    window.econumoConfig = { AI_DECISIONS_ENABLED: ai }
    const state = serve({ option: 'started' })
    renderPage()
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    await categoriesHeading()
    await importFile(user)
    await waitFor(() => expect(state.finishes).toHaveLength(1))
    await screen.findByRole('button', { name: 'Archive Food' }, { timeout: 5000 })
    return state
  }

  it('with AI, refetches the categories at each AI refresh delay, and no more', { timeout: 30000 }, async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const state = await importAndCount(true)
      // the wizard's own refetch of everything may still be landing
      await new Promise((resolve) => setTimeout(resolve, 100))
      const before = state.categoryListCalls
      let elapsed = 0
      for (const [i, delay] of AI_REFRESH_DELAYS_MS.entries()) {
        await vi.advanceTimersByTimeAsync(delay - elapsed)
        elapsed = delay
        await waitFor(() => expect(state.categoryListCalls).toBe(before + i + 1))
      }
      await vi.advanceTimersByTimeAsync(120_000)
      expect(state.categoryListCalls).toBe(before + AI_REFRESH_DELAYS_MS.length)
    } finally {
      vi.useRealTimers()
    }
  })

  it('without AI, schedules no extra refetches', { timeout: 30000 }, async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const state = await importAndCount(false)
      await new Promise((resolve) => setTimeout(resolve, 100))
      const before = state.categoryListCalls
      await vi.advanceTimersByTimeAsync(120_000)
      expect(state.categoryListCalls).toBe(before)
    } finally {
      vi.useRealTimers()
    }
  })
})
