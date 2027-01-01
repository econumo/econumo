import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureCategories, fixtureEur, fixtureUser, fixtureUsd, fixtureWireBudget } from '@/test/fixtures'
import { HomePage } from '@/features/home/HomePage'
import { isStandalone } from '@/features/install/installPrompt'
import type { StepBodyProps } from './OnboardingPage'
import { OnboardingPage } from './OnboardingPage'
import { resetImportFinalizeMemory } from './importFinalize'
import type { NotificationsStepStatus } from './useNotificationsStep'
import { METRICS, trackEvent } from '@/lib/metrics'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

// The notifications step's checks and screens have their own tests; here only its status and answers matter.
const notifications = vi.hoisted(() => {
  let status: NotificationsStepStatus = 'hidden'
  const listeners = new Set<() => void>()
  return {
    get: () => status,
    set: (next: NotificationsStepStatus) => {
      status = next
      listeners.forEach((l) => l())
    },
    subscribe: (l: () => void) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
  }
})
vi.mock('./useNotificationsStep', async () => {
  const { useSyncExternalStore } = await import('react')
  return { useNotificationsStep: () => ({ status: useSyncExternalStore(notifications.subscribe, notifications.get) }) }
})
vi.mock('./NotificationsStep', () => ({
  NotificationsStep: ({ onSkip }: StepBodyProps) => (
    <section>
      <h2>Get a daily reminder</h2>
      <button type="button" onClick={() => void onSkip()}>
        stub skip
      </button>
    </section>
  ),
}))
vi.mock('@/features/install/installPrompt', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/install/installPrompt')>()),
  isStandalone: vi.fn(() => false),
}))

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'
const WAITING = "Open Econumo from your phone's Home Screen to continue, or complete setup here."

// the onboarding option: "completed", else the answered steps ("" = none yet, stored as "started")
const userWith = (steps: string, completed = false, budget: string | null = null) => ({
  ...fixtureUser,
  options: fixtureUser.options.map((o) =>
    o.name === 'onboarding' ? { ...o, value: completed ? 'completed' : steps || 'started' } : o.name === 'budget' ? { ...o, value: budget } : o,
  ),
})

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/onboarding', element: <OnboardingPage /> },
      { path: '/', element: <div>HOME ROUTE</div> },
      { path: '/plan', element: <div>PLAN ROUTE</div> },
      { path: '/settings/categories', element: <div>CATEGORIES SETTINGS</div> },
      { path: '/settings/apple-wallet', element: <div>WALLET SETTINGS</div> },
      { path: '/settings/institutions', element: <div>BANK SETTINGS</div> },
    ],
    { initialEntries: ['/onboarding'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

const ok = (data: unknown = {}) => HttpResponse.json({ success: true, message: '', data })

let posts: { path: string; value?: string; body?: unknown }[]

const markStep = (stored: string, step: string) =>
  [...stored.split(',').filter((k) => k !== '' && k !== 'started' && k !== step && k !== `!${step}`), step].join(',')

// get-user-data serves the stored option, an update-onboarding POST replaces it
function serve(initial: string) {
  posts = []
  // refuseHandoff: a phone started the install hand-off after this tab last read the user
  const state = { stored: initial, completed: false, failComplete: false, refuseHandoff: false, defaultBudget: null as string | null, completeBodies: [] as unknown[], budgets: [fixtureWireBudget.meta] as { id: string }[], categoryListCalls: 0, imported: false }
  server.use(...coreHandlers({ budgets: [], categories: [] }))
  // added later, so these answer ahead of the core handlers
  server.use(
    http.get('*/api/v1/budget/get-budget-list', () => ok({ items: state.budgets })),
    // the step routes mark their step server-side and answer with the user
    ...(['categories', 'accounts', 'plan'] as const).map((step) =>
      http.post(`*/api/v1/onboarding/save-${step}`, async ({ request }) => {
        const body = (await request.json()) as Record<string, unknown>
        posts.push({ path: `save-${step}`, body })
        state.stored = markStep(state.stored, step)
        return ok({ user: userWith(state.stored), budgetId: 'b1', ...(step === 'plan' ? {} : { [step]: {} }) })
      }),
    ),
    // finish-import as the server answers it: only `import` is marked, the budget is the existing one
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      const body = await request.json()
      posts.push({ path: 'finish-import', body })
      state.stored = markStep(state.stored, 'import')
      state.imported = true
      return ok({ user: userWith(state.stored), budgetId: fixtureWireBudget.meta.id })
    }),
    // the CSV import brought these categories in
    http.get('*/api/v1/category/get-category-list', () => {
      state.categoryListCalls++
      return ok({ items: state.imported ? fixtureCategories : [] })
    }),
    http.get('*/api/v1/budget/get-budget', () => ok({ item: fixtureWireBudget })),
    http.get('*/api/v1/user/get-user-data', () => ok({ user: userWith(state.stored, state.completed) })),
    // the server keeps its stored notifications entry whatever the body says
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const { value } = (await request.json()) as { value: string }
      posts.push({ path: 'update-onboarding', value })
      const kept = state.stored.split(',').filter((k) => ['notifications', '!notifications', '~notifications'].includes(k))
      state.stored = [...value.split(','), ...kept].join(',')
      return ok({ user: userWith(state.stored) })
    }),
    http.post('*/api/v1/user/complete-onboarding', async ({ request }) => {
      const body = (await request.json()) as { skipHandoff?: boolean }
      state.completeBodies.push(body)
      if (state.failComplete) {
        state.failComplete = false
        return HttpResponse.json({ success: false, message: 'Try again', code: 400, errors: {} }, { status: 400 })
      }
      if (state.refuseHandoff && !body.skipHandoff) {
        state.refuseHandoff = false
        state.stored = `${state.stored},~notifications`
        return HttpResponse.json({ success: false, message: 'Finish setting up on your phone, or skip it.', code: 400, errors: {} }, { status: 400 })
      }
      posts.push({ path: 'complete-onboarding' })
      state.completed = true
      return ok({ user: userWith(state.stored, true, state.defaultBudget) })
    }),
  )
  return state
}

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023') ? compact : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

afterEach(() => vi.restoreAllMocks())

beforeEach(() => {
  notifications.set('hidden')
  vi.mocked(isStandalone).mockReturnValue(false)
  localStorage.clear()
  resetImportFinalizeMemory()
  window.econumoConfig = {}
  mockViewport(false)
})

// the categories and accounts steps wait for their lists, which a loaded machine can take a while to serve
const heading = (name: string) => screen.findByRole('heading', { name }, { timeout: 5000 })

it('opens on the first open step with the stepper above it, offering neither Import nor Install', async () => {
  serve('')
  renderPage()
  expect(await heading('What do you spend on?')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Categories/ })).toHaveAttribute('aria-current', 'step')
  const stepper = within(screen.getByRole('navigation'))
  expect(stepper.queryByRole('button', { name: /Import/ })).not.toBeInTheDocument()
  expect(stepper.queryByRole('button', { name: /Install/ })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Complete setup' })).toBeInTheDocument()
  // importing is a link on the step instead
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeInTheDocument()
})

it('a user saved on the removed Import step lands on the next open step', async () => {
  serve('!import')
  renderPage()
  expect(await heading('What do you spend on?')).toBeInTheDocument()
  expect(posts).toEqual([])
})

it('skipping a step records it and moves to the next open step', async () => {
  serve('import,categories')
  const user = userEvent.setup()
  renderPage()
  expect(await heading("Where's your money right now?")).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Skip' }))
  expect(await heading('Plan this month')).toBeInTheDocument()
  expect(posts).toEqual([{ path: 'update-onboarding', value: 'import,categories,!accounts' }])
})

it('a revisited step moves on to the next open step after it', async () => {
  serve('')
  const user = userEvent.setup()
  renderPage()
  await heading('What do you spend on?')
  await user.click(screen.getByRole('button', { name: /Accounts/ }))
  expect(await heading("Where's your money right now?")).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Skip' }))
  expect(await heading('Plan this month')).toBeInTheDocument()
  expect(posts).toEqual([{ path: 'update-onboarding', value: '!accounts' }])
})

it('Continue on Categories ticks the step from the user save-categories answers with, writing no option', async () => {
  serve('')
  // a refetched user would still show the step open: the tick can only come from the answer
  server.use(http.get('*/api/v1/user/get-user-data', () => ok({ user: userWith('') })))
  const user = userEvent.setup()
  renderPage()
  await heading('What do you spend on?')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(await heading("Where's your money right now?")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Categories/ })).toHaveAttribute('data-state', 'done')
  expect(posts.map((p) => p.path)).toEqual(['save-categories'])
})

it('a done step cannot be opened again', async () => {
  serve('categories')
  const user = userEvent.setup()
  renderPage()
  await heading("Where's your money right now?")
  await user.click(screen.getByRole('button', { name: /Categories/ }))
  expect(screen.getByRole('heading', { name: "Where's your money right now?" })).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'What do you spend on?' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Accounts/ })).toHaveAttribute('aria-current', 'step')
})

it('a link from Budget & plan to a done Categories step opens the categories settings instead', async () => {
  serve('import,categories,accounts')
  server.use(
    http.get('*/api/v1/budget/get-budget-plan', ({ request }) => {
      const from = new URL(request.url).searchParams.get('from') ?? ''
      return ok({
        item: {
          meta: fixtureWireBudget.meta, months: [from], openingBalances: [], savingsOpeningBalances: [], currencyRates: [{ period: from, rates: [] }], transfers: [{ period: from, items: [] }],
          savingsFlows: [], savingsIncomeExpense: [], structure: { folders: [], savings: [], elements: [] },
        },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await heading('Plan this month')
  await user.click(await screen.findByRole('button', { name: 'Add categories' }, { timeout: 5000 }))
  expect(await screen.findByText('CATEGORIES SETTINGS')).toBeInTheDocument()
})

it('resolving the last open step completes onboarding and lands on the plan', async () => {
  serve('import,!categories,accounts')
  // the user's categories and the plan as the server sends them
  server.use(
    http.get('*/api/v1/category/get-category-list', () => ok({ items: fixtureCategories })),
    http.get('*/api/v1/budget/get-budget-plan', ({ request }) => {
      const from = new URL(request.url).searchParams.get('from') ?? ''
      const cell = [{ actual: '0', planned: '', upcoming: '0' }]
      const el = (id: string, type: number, name: string, position: number) => ({ id, type, name, icon: 'category', currencyId: 'cur-usd', isArchived: 0, folderId: null, position, ownerUserId: 'u1', cells: cell, children: [] })
      return ok({
        item: {
          meta: fixtureWireBudget.meta, months: [from], openingBalances: [], savingsOpeningBalances: [], currencyRates: [{ period: from, rates: [] }], transfers: [{ period: from, items: [] }],
          savingsFlows: [], savingsIncomeExpense: [],
          structure: { folders: [], savings: [], elements: [el('cat-food', 1, 'Food', 0), el('cat-salary', 3, 'Salary', 1), el('uncategorized', 3, 'Uncategorized', 2)] },
        },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await heading('Plan this month')).toBeInTheDocument()
  // the heading shows while the budget loads; Save waits for its rows
  await screen.findByRole('textbox', { name: 'Food' }, { timeout: 5000 })
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))
  expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
  // the server marks the plan step itself: the client writes no option for it
  expect(posts).toEqual([
    { path: 'save-plan', body: { budgetId: 'b1', amounts: [] } },
    { path: 'complete-onboarding' },
  ])
})

it('Complete setup skips every open step, then completes onboarding, ending any hand-off', async () => {
  const state = serve('import')
  const user = userEvent.setup()
  renderPage()
  await heading('What do you spend on?')
  await user.click(screen.getByRole('button', { name: 'Complete setup' }))
  expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
  expect(posts.at(-1)).toEqual({ path: 'complete-onboarding' })
  expect(state.completeBodies).toEqual([{ skipHandoff: true }])
  await waitFor(() => expect(state.stored.split(',').sort()).toEqual(['!accounts', '!categories', '!plan', 'import']))
})

describe('an import still being set up', () => {
  const SETUP_FAILED = 'Transactions imported. Setup is incomplete.'
  const store = (state: 'pending' | 'failed') =>
    localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up1', ids: ['a1'], key: 'key-1', state }]))
  function finishImport(fail: () => boolean) {
    const calls: { key: string | null; body: unknown }[] = []
    server.use(
      http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
        calls.push({ key: request.headers.get('Idempotency-Key'), body: await request.json() })
        if (fail()) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
        return ok({ user: userWith('import,categories,accounts'), budgetId: 'b1' })
      }),
    )
    return calls
  }

  it('a reload on Plan sends again the setup that was under way', async () => {
    serve('categories,accounts')
    const calls = finishImport(() => false)
    store('pending')
    renderPage()
    await heading('Plan this month')
    await waitFor(() => expect(calls).toEqual([{ key: 'key-1', body: { accountIds: ['a1'] } }]))
    expect(localStorage.getItem('econumo-import-finalize:u1')).toBeNull()
  })

  it('a failed setup shows Retry setup on Plan, and the retry sends it under its key', async () => {
    serve('categories,accounts')
    const calls = finishImport(() => false)
    store('failed')
    const user = userEvent.setup()
    renderPage()
    const title = await heading('Plan this month')
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(SETUP_FAILED)
    // below the step's content, above its footer
    expect(title.compareDocumentPosition(alert) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(alert.compareDocumentPosition(screen.getByTestId('step-footer')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByText("If you complete setup now, the accounts from this file won't be added to your budget.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Retry setup' }))
    await waitFor(() => expect(screen.queryByText(SETUP_FAILED)).not.toBeInTheDocument())
    expect(calls).toEqual([{ key: 'key-1', body: { accountIds: ['a1'] } }])
  })

  it('the automatic completion waits for a failed setup, and completes once its retry lands', async () => {
    const state = serve('categories,accounts,plan,!connect')
    let failing = true
    finishImport(() => failing)
    store('failed')
    const user = userEvent.setup()
    renderPage()
    expect(await screen.findByText(SETUP_FAILED)).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
    failing = false
    await user.click(screen.getByRole('button', { name: 'Retry setup' }))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{}])
  })

  it('an explicit Complete setup goes ahead', async () => {
    const state = serve('categories,accounts')
    finishImport(() => true)
    store('failed')
    const user = userEvent.setup()
    renderPage()
    await screen.findByText(SETUP_FAILED)
    await user.click(screen.getByRole('button', { name: 'Complete setup' }))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{ skipHandoff: true }])
  })

  it('a refused Complete setup lends its bypass only to its own Finish retry, not to a later step answer', async () => {
    const state = serve('categories,accounts')
    finishImport(() => true)
    store('failed')
    state.failComplete = true
    // the skip Complete setup writes is lost too, so the Plan step comes back open
    let failSkip = true
    server.use(
      http.post('*/api/v1/user/update-onboarding', () => {
        if (!failSkip) return undefined
        failSkip = false
        return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await heading('Plan this month')
    await user.click(screen.getByRole('button', { name: 'Complete setup' }))
    await waitFor(() => expect(state.completeBodies).toEqual([{ skipHandoff: true }]))
    await user.click(await screen.findByRole('button', { name: 'Skip' }))
    await waitFor(() => expect(state.stored).toContain('!plan'))
    await new Promise((r) => setTimeout(r, 100))
    // the automatic completion after the last answer waits for the failed setup again
    expect(state.completeBodies).toEqual([{ skipHandoff: true }])
    await user.click(screen.getByRole('button', { name: 'Finish' }))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{ skipHandoff: true }, { skipHandoff: true }])
  })
})

describe('install hand-off', () => {
  it('on a desktop, a pending hand-off lists no step for it, does not auto-complete and waits; Complete setup ends it', async () => {
    const state = serve('categories,accounts,plan,~notifications')
    const user = userEvent.setup()
    renderPage()
    expect(await screen.findByText(WAITING)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Notifications/ })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent('Finish on your phone')
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
    vi.mocked(trackEvent).mockClear()
    // the header keeps its button; the waiting text has its own beside it
    const buttons = screen.getAllByRole('button', { name: 'Complete setup' })
    expect(buttons).toHaveLength(2)
    await user.click(buttons[1])
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{ skipHandoff: true }])
    // no step is on screen, so the skip names none
    expect(vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.ONBOARDING_SKIP)).toEqual([[METRICS.ONBOARDING_SKIP, {}]])
  })

  it('answering the last listed step while the hand-off is pending waits instead of completing', async () => {
    const state = serve('categories,accounts,~notifications')
    const user = userEvent.setup()
    renderPage()
    await heading('Plan this month')
    await user.click(screen.getByRole('button', { name: 'Skip' }))
    expect(await screen.findByText(WAITING)).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
  })

  it('a stale tab refused for a hand-off it had not seen shows the waiting line, no error, and finishes once the phone does', async () => {
    const state = serve('categories,accounts,plan')
    state.refuseHandoff = true
    const queryClient = renderPage()
    expect(await screen.findByText(WAITING)).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText('Finish setting up on your phone, or skip it.')).not.toBeInTheDocument()
    expect(state.completeBodies).toEqual([{}])
    // the phone answers the step; this tab's next user read lets it finish on its own
    state.stored = 'categories,accounts,plan,notifications'
    await act(() => queryClient.invalidateQueries())
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{}, {}])
  })

  it('on a phone, the auto-completion waits for the notifications check to settle', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(IPHONE)
    notifications.set('pending')
    const state = serve('categories,accounts,plan,!connect')
    renderPage()
    await new Promise((r) => setTimeout(r, 150))
    expect(state.completeBodies).toEqual([])
    act(() => notifications.set('hidden'))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{}])
  })

  it('on a phone with push, the notifications step comes before Connect and keeps onboarding open', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(IPHONE)
    notifications.set('shown')
    const state = serve('categories,accounts,plan,~notifications')
    renderPage()
    expect(await heading('Get a daily reminder')).toBeInTheDocument()
    const labels = within(screen.getByRole('navigation')).getAllByRole('button').map((b) => b.textContent)
    expect(labels.findIndex((l) => l?.includes('Notifications'))).toBe(3)
    expect(labels[4]).toContain('Connect')
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
  })

  it('a skipped notifications step cannot be reopened, from the stepper or in the installed app', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(IPHONE)
    vi.mocked(isStandalone).mockReturnValue(true)
    notifications.set('shown')
    const state = serve('categories,accounts,!notifications')
    const user = userEvent.setup()
    renderPage()
    expect(await heading('Plan this month')).toBeInTheDocument()
    const step = screen.getByRole('button', { name: /Notifications/ })
    expect(step).toHaveAttribute('aria-disabled', 'true')
    await user.click(step)
    expect(screen.getByRole('heading', { name: 'Plan this month' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Get a daily reminder' })).not.toBeInTheDocument()
    expect(state.completeBodies).toEqual([])
  })

  it('the installed app with the hand-off pending opens on the notifications step, before earlier open steps', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(IPHONE)
    vi.mocked(isStandalone).mockReturnValue(true)
    notifications.set('shown')
    serve('~notifications')
    const user = userEvent.setup()
    renderPage()
    expect(await heading('Get a daily reminder')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Notifications/ })).toHaveAttribute('aria-current', 'step')
    // an explicit choice still wins
    await user.click(screen.getByRole('button', { name: /Categories/ }))
    expect(await heading('What do you spend on?')).toBeInTheDocument()
  })
})

describe('on a phone', () => {
  beforeEach(() => mockViewport(true))

  it('finishing lands on the account list, not the Plan', async () => {
    serve('')
    const user = userEvent.setup()
    renderPage()
    await heading('What do you spend on?')
    await user.click(screen.getByRole('button', { name: 'Complete setup' }))
    expect(await screen.findByText('HOME ROUTE')).toBeInTheDocument()
  })

  it('finishing with a budget lands on the account list too', async () => {
    const state = serve('!categories,accounts,!plan')
    state.defaultBudget = 'b1'
    renderPage()
    expect(await screen.findByText('HOME ROUTE')).toBeInTheDocument()
  })
})

describe('Connect your accounts', () => {
  const MAC_CHROME = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36'
  beforeEach(() => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(MAC_CHROME)
  })
  afterEach(() => {
    vi.restoreAllMocks()
    window.econumoConfig = {}
  })
  const offerBanks = () => server.use(http.get('*/api/v1/import/search-bank-list', () => ok({
    items: ['Lakeside Bank', 'River Bank', 'Alta Bank', 'Northern Bank'].map((name) => ({ provider: `ebridge:hub:${name.slice(0, 2).toLowerCase()}`, name, via: '', logo: '', needsNewerVersion: false, signupUrl: '' })),
    links: [], moreBanks: false,
  })))
  const connectHeading = () => heading('Connect your accounts')

  it('with Categories and Accounts done, the Apple Wallet link skips the open steps, completes onboarding and opens its settings', async () => {
    const state = serve('import,categories,accounts')
    const user = userEvent.setup()
    renderPage()
    await heading('Plan this month')
    await user.click(screen.getByRole('button', { name: /Connect/ }))
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Set up Apple Wallet' }))
    expect(await screen.findByText('WALLET SETTINGS')).toBeInTheDocument()
    expect(screen.queryByText('PLAN ROUTE')).not.toBeInTheDocument()
    expect(posts.at(-1)).toEqual({ path: 'complete-onboarding' })
    expect(state.stored.split(',').sort()).toEqual(['!plan', 'accounts', 'categories', 'connect', 'import'])
    // a link never ends a hand-off it did not see
    expect(state.completeBodies).toEqual([{}])
  })

  it('a stale tab refused for a hand-off it had not seen still opens the link\'s settings, with Connect done', async () => {
    const state = serve('import,categories,accounts,plan')
    state.refuseHandoff = true
    const user = userEvent.setup()
    renderPage()
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Set up Apple Wallet' }))
    expect(await screen.findByText('WALLET SETTINGS')).toBeInTheDocument()
    expect(state.completeBodies).toEqual([{}])
    expect(state.completed).toBe(false)
    expect(state.stored.split(',')).toContain('connect')
  })

  it('with Categories not done, the link marks Connect done, opens the settings and leaves onboarding open', async () => {
    const state = serve('import,accounts,plan')
    const user = userEvent.setup()
    renderPage()
    await heading('What do you spend on?')
    await user.click(screen.getByRole('button', { name: /Connect/ }))
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Set up Apple Wallet' }))
    expect(await screen.findByText('WALLET SETTINGS')).toBeInTheDocument()
    await waitFor(() => expect(posts).toEqual([{ path: 'update-onboarding', value: 'import,accounts,plan,connect' }]))
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
  })

  it('offline, the Apple Wallet and bank links are disabled and write nothing', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    const state = serve('import,accounts,plan')
    offerBanks()
    const user = userEvent.setup()
    renderPage()
    await heading('What do you spend on?')
    await user.click(screen.getByRole('button', { name: /Connect/ }))
    await connectHeading()
    act(() => onlineManager.setOnline(false))
    try {
      expect(screen.getByRole('button', { name: 'Set up Apple Wallet' })).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Find your bank' })).toBeDisabled()
      await new Promise((r) => setTimeout(r, 50))
      expect(posts).toEqual([])
      expect(state.completeBodies).toEqual([])
    } finally {
      act(() => onlineManager.setOnline(true))
    }
  })

  it('with Categories only skipped, the link that answers the last step still leaves onboarding open', async () => {
    const state = serve('!categories,accounts,plan')
    const user = userEvent.setup()
    renderPage()
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Set up Apple Wallet' }))
    expect(await screen.findByText('WALLET SETTINGS')).toBeInTheDocument()
    await waitFor(() => expect(state.stored).toBe('!categories,accounts,plan,connect'))
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
  })

  it('with the hand-off pending, the bank link marks Connect done and opens its settings without completing', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true }
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    const state = serve('categories,accounts,plan,~notifications')
    offerBanks()
    const user = userEvent.setup()
    renderPage()
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Find your bank' }))
    expect(await screen.findByText('BANK SETTINGS')).toBeInTheDocument()
    // the body never carries the hand-off marker: the server keeps it
    await waitFor(() => expect(posts).toEqual([{ path: 'update-onboarding', value: 'categories,accounts,plan,connect' }]))
    await new Promise((r) => setTimeout(r, 100))
    expect(state.completeBodies).toEqual([])
    Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  })

  it('shows the banks on a secure page and the MCP address, and Complete setup finishes on the plan', async () => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true, MCP_URL: `/mcp` }
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    const state = serve('import,categories,accounts,plan')
    offerBanks()
    const user = userEvent.setup()
    renderPage()
    await connectHeading()
    expect(screen.getByText(`/mcp`)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Find your bank' })).toBeInTheDocument()
    expect(screen.getByText('Lakeside Bank, River Bank, Alta Bank…')).toBeInTheDocument()
    // the page's own Complete setup gives way to the step's
    expect(screen.getAllByRole('button', { name: 'Complete setup' })).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: 'Complete setup' }))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.stored.split(',').sort()).toEqual(['accounts', 'categories', 'connect', 'import', 'plan'])
    expect(state.completeBodies).toEqual([{ skipHandoff: true }])
    Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  })

  it('Complete setup on a reopened skipped Connect marks it done and skips the rest', async () => {
    const state = serve('import,categories,accounts,!apple_wallet')
    const user = userEvent.setup()
    renderPage()
    await heading('Plan this month')
    await user.click(screen.getByRole('button', { name: /Connect/ }))
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Complete setup' }))
    expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
    expect(state.stored.split(',').sort()).toEqual(['!apple_wallet', '!plan', 'accounts', 'categories', 'connect', 'import'])
  })

  it('a failed completion shows the error and stays; Finish then lands on the Wallet settings', async () => {
    const state = serve('import,categories,accounts,plan')
    state.failComplete = true
    const user = userEvent.setup()
    renderPage()
    await connectHeading()
    await user.click(screen.getByRole('button', { name: 'Set up Apple Wallet' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Try again')
    expect(screen.queryByText('WALLET SETTINGS')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Finish' }))
    expect(await screen.findByText('WALLET SETTINGS')).toBeInTheDocument()
  })
})

// HomePage pulls in the whole budget page, which a loaded machine can take a while to render
it('/ renders the getting started page for a not-yet-onboarded user', { timeout: 15000 }, async () => {
  serve('')
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter([{ path: '/', element: <HomePage /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  expect(await heading('What do you spend on?')).toBeInTheDocument()
})

it('completes at once when every step was already answered', async () => {
  serve('import,!categories,accounts,!plan')
  renderPage()
  expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
  expect(posts).toEqual([{ path: 'complete-onboarding' }])
})

it('a failed completion shows the error and a Finish button that retries', async () => {
  const state = serve('import,!categories,accounts,!plan')
  state.failComplete = true
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByRole('alert')).toHaveTextContent('Try again')
  expect(posts).toEqual([])
  await user.click(screen.getByRole('button', { name: 'Finish' }))
  expect(await screen.findByText('PLAN ROUTE')).toBeInTheDocument()
  expect(posts).toEqual([{ path: 'complete-onboarding' }])
})

it('a phone gets a menu button that opens the navigation without finishing', async () => {
  mockViewport(true)
  serve('')
  renderPage()
  await heading('What do you spend on?')
  expect(screen.getByRole('link', { name: 'Menu' })).toHaveAttribute('href', '/?menu=1')
})

// A user exactly as registration leaves them: onboarding "started". Every handler answers in the server's shape and keeps
// its state, so the walk below exercises what a real new user goes through.
function serveRegisteredUser() {
  const log: { path: string; body?: unknown }[] = []
  const owner = { id: 'u1', avatar: 'face:emerald', name: 'Ada' }
  const state = {
    options: fixtureUser.options.filter((o) => o.name !== 'onboarding').concat({ name: 'onboarding', value: 'started' }) as { name: string; value: string | null }[],
    categories: [] as Record<string, unknown>[],
    accounts: [] as Record<string, unknown>[],
    folders: [] as Record<string, unknown>[],
    budgets: [] as Record<string, unknown>[],
    plans: {} as Record<string, string>,
  }
  const user = () => ({ ...fixtureUser, options: state.options })
  const setOption = (name: string, value: string | null) => {
    state.options = state.options.some((o) => o.name === name)
      ? state.options.map((o) => (o.name === name ? { ...o, value } : o))
      : [...state.options, { name, value }]
  }
  let n = 0
  const nextId = (p: string) => `${p}-${++n}`
  const markStep = (step: string) => {
    const value = state.options.find((o) => o.name === 'onboarding')?.value ?? ''
    setOption('onboarding', [...value.split(',').filter((k) => k !== '' && k !== 'started' && k !== step && k !== `!${step}`), step].join(','))
  }
  server.use(...coreHandlers({ user: user(), budgets: [], categories: [], accounts: [], folders: [] }))
  server.use(
    http.get('*/api/v1/user/get-user-data', () => ok({ user: user() })),
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const { value } = (await request.json()) as { value: string }
      log.push({ path: 'update-onboarding', body: value })
      setOption('onboarding', value)
      return ok({ user: user() })
    }),
    http.post('*/api/v1/user/complete-onboarding', () => {
      log.push({ path: 'complete-onboarding' })
      setOption('onboarding', 'completed')
      return ok({ user: user() })
    }),
    http.get('*/api/v1/category/get-category-list', () => ok({ items: state.categories })),
    http.get('*/api/v1/account/get-folder-list', () => ok({ items: state.folders })),
    http.get('*/api/v1/account/get-account-list', () => ok({ items: state.accounts })),
    http.get('*/api/v1/budget/get-budget-list', () => ok({ items: state.budgets })),
    // save-categories as the server answers it: the rows created in one transaction, the step marked
    http.post('*/api/v1/onboarding/save-categories', async ({ request }) => {
      const body = (await request.json()) as { id: string; categories: { key: string; name: string; type: string; icon: string }[] }
      log.push({ path: 'save-categories', body: body.categories.length })
      const ids: Record<string, string> = {}
      for (const row of body.categories) {
        const item = { id: nextId('cat'), ownerUserId: 'u1', name: row.name, position: state.categories.length, type: row.type, icon: row.icon, isArchived: 0, createdAt: '2026-11-08 21:56:10', updatedAt: '2026-11-08 21:56:10' }
        state.categories.push(item)
        ids[row.key] = item.id
      }
      markStep('categories')
      return ok({ user: user(), categories: ids, budgetId: '' })
    }),
    // save-accounts creates the accounts, the "General" folder and, with no budget yet, the budget over them
    http.post('*/api/v1/onboarding/save-accounts', async ({ request }) => {
      const body = (await request.json()) as { accounts: { key: string; name: string; currencyId: string; balance: string; icon: string }[]; currencyIds: string[]; mainCurrencyId: string }
      log.push({ path: 'save-accounts', body: { accounts: body.accounts.map((a) => [a.name, a.balance]), currencyIds: body.currencyIds, main: body.mainCurrencyId } })
      if (state.folders.length === 0) state.folders.push({ id: 'folder-general', name: 'General', position: 0, isVisible: 1 })
      const ids: Record<string, string> = {}
      for (const row of body.accounts) {
        const id = nextId('acc')
        state.accounts.push({
          id, owner, folderId: 'folder-general', name: row.name, position: state.accounts.length,
          currency: row.currencyId === 'cur-eur' ? fixtureEur : fixtureUsd, balance: row.balance, type: 2, icon: row.icon,
          sharedAccess: [], transactionsRevision: 1, transactionsCount: 1,
        })
        ids[row.key] = id
      }
      const budgetId = 'b-onb'
      state.budgets.push({ id: budgetId, ownerUserId: 'u1', name: 'My budget', startedAt: '2026-11-01 00:00:00', endedAt: '', currencyId: body.mainCurrencyId, isArchived: 0, periodStartDay: 1, access: [{ user: owner, role: 'owner', isAccepted: 1 }] })
      // the server makes a new budget the user's default
      setOption('budget', budgetId)
      markStep('accounts')
      return ok({ user: user(), accounts: ids, budgetId })
    }),
    http.post('*/api/v1/onboarding/save-plan', async ({ request }) => {
      const body = (await request.json()) as { budgetId: string; amounts: { categoryId: string; amount: string }[] }
      log.push({ path: 'save-plan', body: [body.budgetId, body.amounts.map((a) => [a.categoryId, a.amount])] })
      for (const a of body.amounts) state.plans[a.categoryId] = a.amount
      markStep('plan')
      return ok({ user: user(), budgetId: body.budgetId })
    }),
    // get-budget-plan lists both kinds of categories, planned "" when unset
    http.get('*/api/v1/budget/get-budget-plan', ({ request }) => {
      const url = new URL(request.url)
      const meta = state.budgets.find((b) => b.id === url.searchParams.get('id'))
      const from = url.searchParams.get('from') ?? ''
      const elements = state.categories.map((c, i) => ({
        id: c.id, type: c.type === 'income' ? 3 : 1, name: c.name, icon: c.icon, currencyId: 'cur-usd', isArchived: 0, folderId: null, position: i, ownerUserId: 'u1',
        cells: [{ actual: '0', planned: state.plans[c.id as string] ?? '', upcoming: '0' }], children: [],
      }))
      return ok({
        item: {
          meta, months: [from], openingBalances: [], savingsOpeningBalances: [], currencyRates: [{ period: from, rates: [] }], transfers: [{ period: from, items: [] }],
          savingsFlows: [], savingsIncomeExpense: [], structure: { folders: [], savings: [], elements },
        },
      })
    }),
  )
  return { log, state }
}

it('a registered user without the option walks every step and the answers and completion are stored', { timeout: 20000 }, async () => {
  const { log, state } = serveRegisteredUser()
  const user = userEvent.setup()
  renderPage()
  expect(await heading('What do you spend on?')).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 1, name: 'Getting started' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))

  expect(await heading("Where's your money right now?")).toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'Account name' })).toHaveValue('Cash')
  await user.type(screen.getByRole('textbox', { name: 'Balance' }), '100')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))

  expect(await heading('Plan this month')).toBeInTheDocument()
  const salary = await screen.findByRole('textbox', { name: 'Salary' }, { timeout: 5000 })
  expect(within(screen.getByTestId('group-income')).getAllByRole('textbox').map((i) => i.getAttribute('aria-label'))).toEqual(['Salary', 'Bonus', 'Other income'])
  expect(salary).toHaveValue('')
  expect(screen.getByRole('textbox', { name: 'Groceries' })).toHaveValue('')
  await user.type(salary, '3000')
  await user.type(screen.getByRole('textbox', { name: 'Groceries' }), '400')
  await user.click(screen.getByRole('button', { name: 'Save and continue' }))

  expect(await screen.findByText('PLAN ROUTE', {}, { timeout: 5000 })).toBeInTheDocument()
  const salaryId = state.categories.find((c) => c.name === 'Salary')?.id
  const groceriesId = state.categories.find((c) => c.name === 'Groceries')?.id
  // each done step is marked by its own route, never written again by the client
  expect(log).toEqual([
    { path: 'save-categories', body: 14 },
    { path: 'save-accounts', body: { accounts: [['Cash', '100']], currencyIds: ['cur-usd'], main: 'cur-usd' } },
    { path: 'save-plan', body: ['b-onb', [[salaryId, '3000'], [groceriesId, '400']]] },
    { path: 'complete-onboarding' },
  ])
  expect(state.options.find((o) => o.name === 'onboarding')?.value).toBe('completed')
})
