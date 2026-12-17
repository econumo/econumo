import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import type { CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { scheduleIconRefresh } from '@/features/iconSuggestion/refresh'
import { placeholderIcon } from '@/lib/icons'
import { setToken } from '@/lib/storage'
import { useDay0 } from './useDay0'
import { finishDraft, loadDraft, saveDraft, emptyDraft, type AccountRow, type CategoriesForm, type CategoryRow } from './draft'
import { stepRoutes, userWith, type StepServer } from './onboardingRoutes.test-utils'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))
vi.mock('@/features/iconSuggestion/refresh', () => ({ scheduleIconRefresh: vi.fn() }))

const rows: AccountRow[] = [
  { key: 'r1', name: 'Cash', balance: '0', currencyId: 'cur-usd', icon: 'payments' },
  { key: 'r2', name: 'Savings', balance: '100', currencyId: 'cur-eur', icon: 'savings' },
]
const cats: CategoryRow[] = [
  { key: 'c1', name: 'Food', type: 'expense', icon: 'restaurant', labelKey: 'onboarding.categories.food', defaultKey: 'food' },
  { key: 'c2', name: 'Salary', type: 'income', icon: 'work' },
]

let srv: StepServer
let routes: ReturnType<typeof stepRoutes>
let queryClient: QueryClient
let legacyCalls: string[]

function setup(option = '') {
  routes = stepRoutes({ option })
  srv = routes.srv
  legacyCalls = []
  server.use(
    // before coreHandlers: the user as the steps committed it, not the fixed fixture
    routes.userHandler,
    ...coreHandlers({ user: userWith(option) }),
    ...routes.handlers,
    // none of the per-row writes the step routes replaced may be called any more
    ...['category/create-category', 'category/sort-category-list', 'account/create-account', 'currency/hide-all-currencies', 'currency/show-currency', 'user/update-currency', 'budget/create-budget', 'budget/add-account', 'budget/set-limit', 'user/update-onboarding'].map((p) =>
      http.post(`*/api/v1/${p}`, () => {
        legacyCalls.push(p)
        return new Response(null, { status: 500 })
      }),
    ),
  )
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  return renderHook(() => useDay0(), { wrapper })
}

const ready = async (option = '') => {
  const hook = setup(option)
  await waitFor(() => expect(hook.result.current.ready).toBe(true))
  return hook
}
const calledTimes = (event: string) => vi.mocked(trackEvent).mock.calls.filter(([name]) => name === event).length
const onboardingOf = () => queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.options.find((o) => o.name === 'onboarding')?.value

beforeEach(() => {
  localStorage.clear()
  vi.mocked(trackEvent).mockClear()
  vi.mocked(scheduleIconRefresh).mockClear()
})

afterEach(() => expect(legacyCalls).toEqual([]))

describe('useDay0', () => {
  it('saveCategories posts one save-categories with the rows and the order, and takes the user it answers with', async () => {
    const { result } = await ready()
    const order = ['c1', 'old-1', 'c2']
    await act(() => result.current.saveCategories(cats, order, ['food', 'rent']))
    expect(srv.calls).toHaveLength(1)
    expect(srv.calls[0].path).toBe('save-categories')
    expect(srv.calls[0].body).toEqual({
      categories: [
        { key: 'c1', name: 'Food', type: 'expense', icon: 'restaurant' },
        { key: 'c2', name: 'Salary', type: 'income', icon: 'work' },
      ],
      order,
    })
    expect(onboardingOf()).toBe('categories')
    const draft = loadDraft('u1')!
    expect(draft.budgetId).toBe('b-onb')
    expect(draft.keys.categories).toBeUndefined()
    expect(draft.categoryOrder).toEqual(order)
  })

  it('rows saved on the placeholder look for the server’s icons later; rows with icons do not', async () => {
    const { result } = await ready()
    await act(() => result.current.saveCategories(cats))
    expect(scheduleIconRefresh).not.toHaveBeenCalled()
    await act(() => result.current.saveAccounts([{ ...rows[0], icon: placeholderIcon }, rows[1]], [], 'cur-usd'))
    expect(scheduleIconRefresh).toHaveBeenCalledWith(queryClient, 'account', placeholderIcon)
  })

  it('a category row saved on the placeholder looks for the server’s icon later', async () => {
    const { result } = await ready()
    await act(() => result.current.saveCategories([{ ...cats[1], icon: placeholderIcon }]))
    expect(scheduleIconRefresh).toHaveBeenCalledWith(queryClient, 'category', placeholderIcon)
  })

  it('saveCategories sends no order when the list was not reordered, and works with no new rows', async () => {
    const { result } = await ready()
    await act(() => result.current.saveCategories([]))
    expect(srv.calls[0].body).toEqual({ categories: [] })
  })

  it('saveCategories fires the analytics events after the route succeeds', async () => {
    const { result } = await ready()
    await act(() => result.current.saveCategories(cats, undefined, ['food', 'rent']))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORY_REMOVED, { category: 'rent' })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, { renamed: '', custom: 1, offered: 2, archived: 0, restored: 0, iconChanged: 0 })
    expect(calledTimes(METRICS.ONBOARDING_CATEGORIES_COMPLETE)).toBe(1)
    expect(calledTimes(METRICS.ONBOARDING_CATEGORY_REMOVED)).toBe(1)
  })

  it('a failed save-categories fires nothing, and the retry re-sends the same key', async () => {
    const { result } = await ready()
    srv.failNext.categories = 'http500'
    await act(async () => {
      await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
    })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, expect.anything())
    const first = loadDraft('u1')!
    expect(first.keys.categories).toBe(srv.calls[0].key)
    expect(first.categoryRows).toEqual(cats)
    await act(() => result.current.saveCategories(cats))
    expect(srv.calls.map((c) => c.key)).toEqual([first.keys.categories, first.keys.categories])
    expect(loadDraft('u1')!.keys.categories).toBeUndefined()
  })

  it('a commit whose answer was lost: the same-key resend replays, the user is read, then a fresh key brings the mappings', async () => {
    const { result } = await ready()
    srv.failNext.categories = 'lost'
    await act(async () => {
      await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
    })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, expect.anything())
    // the failed save's refetch of everything settles first, so the read counted below is the replay's
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    let release!: () => void
    routes.holdUser(new Promise<void>((r) => (release = r)))
    const readsBefore = routes.userReads.count
    let saved: Promise<void> | undefined
    act(() => {
      saved = result.current.saveCategories(cats)
    })
    await waitFor(() => expect(routes.userReads.count).toBe(readsBefore + 1))
    // the replay came in and the user read is held: the mappings call waits for it
    expect(srv.calls).toHaveLength(2)
    expect(srv.calls[1].key).toBe(srv.calls[0].key)
    await new Promise((r) => setTimeout(r, 50))
    expect(srv.calls).toHaveLength(2)
    routes.holdUser(null)
    release()
    await act(() => saved!)
    expect(srv.calls).toHaveLength(3)
    expect(srv.calls[2].key).not.toBe(srv.calls[0].key)
    expect(srv.calls.every((c) => !('id' in c.body))).toBe(true)
    expect(onboardingOf()).toBe('categories')
    const draft = loadDraft('u1')!
    expect(draft.keys.categories).toBeUndefined()
    expect(draft.budgetId).toBe('b-onb')
    expect(calledTimes(METRICS.ONBOARDING_CATEGORIES_COMPLETE)).toBe(1)
  })

  it('a replay the user read does not show done is an error, and the key is kept', async () => {
    const { result } = await ready()
    server.use(http.post('*/api/v1/onboarding/save-categories', async ({ request }) => {
      srv.calls.push({ path: 'save-categories', body: await request.json(), key: request.headers.get('Idempotency-Key') ?? '' })
      return HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })
    }, { once: true }))
    await act(async () => {
      await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
    })
    expect(srv.calls).toHaveLength(1)
    expect(loadDraft('u1')!.keys.categories).toBe(srv.calls[0].key)
  })

  it('a failed save refetches every query: the step may have committed with its answer lost', async () => {
    const { result } = await ready()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    srv.failNext.categories = 'lost'
    await act(async () => {
      await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
    })
    expect(invalidate).toHaveBeenCalledWith({ predicate: expect.any(Function) })
    // every query but the app list during its recovery, which the recovery schedule alone fetches
    const { predicate } = invalidate.mock.calls.at(-1)![0] as { predicate: (q: unknown) => boolean }
    expect(predicate({ queryKey: ['accounts'] })).toBe(true)
    expect(predicate({ queryKey: ['apps'] })).toBe(true)
  })

  it('a refused save keeps the key: the server releases a refused key', async () => {
    const { result } = await ready()
    server.use(
      http.post('*/api/v1/onboarding/save-categories', async ({ request }) => {
        srv.calls.push({ path: 'save-categories', body: await request.json(), key: request.headers.get('Idempotency-Key') ?? '' })
        return HttpResponse.json({ success: false, message: 'Validation failed', code: 400, errors: { categories: ['Too many'] } }, { status: 400 })
      }, { once: true }),
    )
    await act(async () => {
      await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
    })
    await act(() => result.current.saveCategories(cats))
    expect(srv.calls).toHaveLength(2)
    expect(srv.calls[1].key).toBe(srv.calls[0].key)
    expect(onboardingOf()).toBe('categories')
  })

  it('a reloaded hook resends the key persisted by the failed submit', async () => {
    saveDraft('u1', { ...emptyDraft(), keys: { categories: 'key-cats' }, categoryRows: cats })
    const { result } = await ready()
    await act(() => result.current.saveCategories(cats))
    expect(srv.calls[0].key).toBe('key-cats')
    expect('id' in srv.calls[0].body).toBe(false)
  })

  it('a remount keeps an independent key per step', async () => {
    const first = await ready()
    srv.failNext.accounts = 'http500'
    srv.failNext.categories = 'http500'
    await act(() => expect(first.result.current.saveAccounts(rows, [], 'cur-usd')).rejects.toBeDefined())
    await act(() => expect(first.result.current.saveCategories(cats)).rejects.toBeDefined())
    first.unmount()
    const stored = loadDraft('u1')!.keys
    expect(stored.accounts).toEqual(expect.any(String))
    expect(stored.categories).toEqual(expect.any(String))
    expect(stored.accounts).not.toBe(stored.categories)
    const { result } = renderHook(() => useDay0(), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
    })
    await waitFor(() => expect(result.current.ready).toBe(true))
    await act(() => result.current.saveCategories(cats))
    expect(srv.calls.at(-1)!.key).toBe(stored.categories)
    expect(loadDraft('u1')!.keys).toEqual({ accounts: stored.accounts })
  })

  it('a draft holding the removed import step\'s key loads without it', async () => {
    localStorage.setItem('econumo-day0:u1', JSON.stringify({ keys: { import: 'key-imp', categories: 'key-cats' } }))
    expect(loadDraft('u1')!.keys).toEqual({ categories: 'key-cats' })
  })

  it('a draft written before the keys loads, its operation ids dropped', async () => {
    localStorage.setItem('econumo-day0:u1', JSON.stringify({ ops: { categories: 'op-cats', 'category:c1': 'op-c1' }, categoryRows: cats, budgetId: 'b-old' }))
    const draft = loadDraft('u1')!
    expect(draft.keys).toEqual({})
    expect(draft.categoryRows).toEqual(cats)
    expect(draft.budgetId).toBe('b-old')
    expect('ops' in draft).toBe(false)
    const { result } = await ready()
    await act(() => result.current.saveCategories(cats))
    expect(srv.calls[0].key).not.toBe('op-cats')
    expect('id' in srv.calls[0].body).toBe(false)
  })

  it('saveAccounts posts the new rows with every visible currency and the main one', async () => {
    const { result } = await ready('categories')
    const existing: AccountRow = { key: 'e1', name: 'Imported', balance: '', currencyId: 'cur-chf', icon: 'savings', accountId: 'acc-imp' }
    await act(() => result.current.saveAccounts([existing, ...rows], ['cur-gbp'], 'cur-usd'))
    expect(srv.calls).toHaveLength(1)
    expect(srv.calls[0]).toEqual({
      path: 'save-accounts',
      key: expect.any(String),
      body: {
        accounts: [
          { key: 'r1', name: 'Cash', balance: '0', currencyId: 'cur-usd', icon: 'payments' },
          { key: 'r2', name: 'Savings', balance: '100', currencyId: 'cur-eur', icon: 'savings' },
        ],
        currencyIds: ['cur-gbp', 'cur-chf', 'cur-usd', 'cur-eur'],
        mainCurrencyId: 'cur-usd',
      },
    })
    expect(onboardingOf()).toBe('categories,accounts')
    const draft = loadDraft('u1')!
    expect(draft.rows).toHaveLength(3)
    expect(draft.mainCurrencyId).toBe('cur-usd')
    expect(draft.budgetId).toBe('b-onb')
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_ACCOUNTS_COMPLETE, { accounts: 2, currencies: 4, hidden: 0, shown: 0, currencyChanged: 0, balanceChanged: 0, iconChanged: 0 })
    expect(calledTimes(METRICS.ONBOARDING_ACCOUNTS_COMPLETE)).toBe(1)
  })

  it('a lost save-accounts answer: the same key replays, then a fresh key answers with the original mappings', async () => {
    const { result } = await ready()
    srv.failNext.accounts = 'lost'
    await act(async () => {
      await expect(result.current.saveAccounts(rows, [], 'cur-usd')).rejects.toBeTruthy()
    })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_ACCOUNTS_COMPLETE, expect.anything())
    await act(() => result.current.saveAccounts(rows, [], 'cur-usd'))
    expect(srv.answers.at(-1)!.data.accounts).toEqual({ r1: 'acc-1', r2: 'acc-2' })
    expect(srv.calls.map((c) => c.path)).toEqual(['save-accounts', 'save-accounts', 'save-accounts'])
    expect(srv.calls[1].key).toBe(srv.calls[0].key)
    expect(srv.calls[2].key).not.toBe(srv.calls[0].key)
    expect(loadDraft('u1')!.keys.accounts).toBeUndefined()
    expect(calledTimes(METRICS.ONBOARDING_ACCOUNTS_COMPLETE)).toBe(1)
  })

  it('savePlan posts the amounts for the budget and takes the user it answers with', async () => {
    const { result } = await ready('categories,accounts')
    await act(() => result.current.savePlan('b1', [{ categoryId: 'cat-1', amount: '300' }]))
    expect(srv.calls).toEqual([{ path: 'save-plan', key: expect.any(String), body: { budgetId: 'b1', amounts: [{ categoryId: 'cat-1', amount: '300' }] } }])
    expect(onboardingOf()).toBe('categories,accounts,plan')
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_PLAN_COMPLETE, { rows: 1 })
    expect(calledTimes(METRICS.ONBOARDING_PLAN_COMPLETE)).toBe(1)
  })

  it('a step the server already marked answers with the current state and changes nothing', async () => {
    const { result } = await ready('categories')
    await act(() => result.current.saveCategories(cats))
    expect(onboardingOf()).toBe('categories')
    expect(loadDraft('u1')!.budgetId).toBeNull()
  })

  it('saveCategories and saveAccounts send the review diffs and count them', async () => {
    const { result } = await ready('import')
    await act(() => result.current.saveCategories([], undefined, [], { archive: ['cat-1', 'cat-2'], restore: ['cat-3'] }))
    await act(() => result.current.saveAccounts([], [], 'cur-usd', { hide: ['a1'], unhide: [] }))
    expect(srv.calls[0].body).toMatchObject({ categories: [], archive: ['cat-1', 'cat-2'], restore: ['cat-3'] })
    expect(srv.calls[1].body).toMatchObject({ accounts: [], hide: ['a1'] })
    expect(srv.calls[1].body.unhide).toBeUndefined()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, expect.objectContaining({ archived: 2, restored: 1 }))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_ACCOUNTS_COMPLETE, expect.objectContaining({ hidden: 1, shown: 0 }))
  })

  it('sends the icons picked for existing categories and accounts, keeps the picks only until the save lands', async () => {
    const { result } = await ready('import')
    srv.failNext.categories = 'lost'
    const review = { archive: [], restore: [], icons: [{ id: 'cat-1', icon: 'savings' }] }
    await act(() => expect(result.current.saveCategories([], undefined, [], review)).rejects.toBeDefined())
    expect(loadDraft('u1')!.categoryIcons).toEqual({ 'cat-1': 'savings' })
    await act(() => result.current.saveCategories([], undefined, [], review))
    expect(loadDraft('u1')!.categoryIcons).toBeUndefined()
    srv.failNext.accounts = 'lost'
    const accountReview = { hide: [], unhide: [], icons: [{ id: 'a1', icon: 'payments' }] }
    await act(() => expect(result.current.saveAccounts([], [], 'cur-usd', accountReview)).rejects.toBeDefined())
    expect(loadDraft('u1')!.accountIcons).toEqual({ a1: 'payments' })
    await act(() => result.current.saveAccounts([], [], 'cur-usd', accountReview))
    expect(loadDraft('u1')!.accountIcons).toBeUndefined()
    expect(srv.calls.find((c) => c.path === 'save-categories')!.body).toMatchObject({ icons: [{ id: 'cat-1', icon: 'savings' }] })
    expect(srv.calls.at(-1)!.body).toMatchObject({ icons: [{ id: 'a1', icon: 'payments' }] })
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_CATEGORIES_COMPLETE, expect.objectContaining({ iconChanged: 1 }))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_ACCOUNTS_COMPLETE, expect.objectContaining({ iconChanged: 1 }))
  })

  it('ready waits for the accounts query', async () => {
    const hook = setup()
    expect(hook.result.current.ready).toBe(false)
    await waitFor(() => expect(hook.result.current.ready).toBe(true))
  })

  describe('unsaved forms', () => {
    beforeEach(() => setToken('tok', 'u1'))
    const form: CategoriesForm = {
      rows: cats,
      order: ['c2', 'c1'],
      reordered: true,
      icons: {},
      archived: { 'cat-9': true },
      adding: { expense: 'Gi', income: '' },
      offered: ['food'],
      fromDefaults: true,
    }

    it('a form is written into the stored draft, keeping the step key and everything else', async () => {
      const { result } = await ready()
      saveDraft('u1', { ...emptyDraft(), keys: { categories: 'key-cats' }, budgetId: 'b-1' })
      act(() => result.current.saveForm('categories', form))
      const draft = loadDraft('u1')!
      expect(draft.keys.categories).toBe('key-cats')
      expect(draft.budgetId).toBe('b-1')
      expect(draft.forms?.categories).toEqual(form)
    })

    it('a failed save keeps the form and its key for the retry; the answered save drops the form only', async () => {
      const { result } = await ready()
      act(() => result.current.saveForm('categories', form))
      act(() => result.current.saveForm('plan', { budgetId: 'b-1', amounts: { c1: '10' } }))
      srv.failNext.categories = 'http500'
      await act(async () => {
        await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
      })
      expect(loadDraft('u1')!.forms?.categories).toEqual(form)
      await act(() => result.current.saveCategories(cats))
      expect(srv.calls[0].key).toBe(srv.calls[1].key)
      const draft = loadDraft('u1')!
      expect(draft.forms?.categories).toBeUndefined()
      expect(draft.forms?.plan).toEqual({ budgetId: 'b-1', amounts: { c1: '10' } })
    })

    it('a step already answered, or a completed onboarding, keeps no form', async () => {
      const { result } = await ready('categories')
      act(() => result.current.saveForm('categories', form))
      expect(loadDraft('u1')?.forms?.categories).toBeUndefined()
      act(() => result.current.saveForm('plan', { budgetId: 'b-1', amounts: {} }))
      expect(loadDraft('u1')!.forms?.plan).toEqual({ budgetId: 'b-1', amounts: {} })
      localStorage.clear()
      const done = await ready('completed')
      act(() => done.result.current.saveForm('plan', { budgetId: 'b-1', amounts: {} }))
      expect(loadDraft('u1')).toBeNull()
    })

    it('a form kept for a step already done is not handed to the step', async () => {
      saveDraft('u1', { ...emptyDraft(), forms: { categories: form, plan: { budgetId: 'b-1', amounts: {} } } })
      const { result } = await ready('categories')
      expect(result.current.draft?.forms).toEqual({ plan: { budgetId: 'b-1', amounts: {} } })
    })

    it('a tab still open after onboarding was completed elsewhere writes no form back', async () => {
      const { result } = await ready()
      finishDraft('u1')
      act(() => result.current.saveForm('plan', { budgetId: 'b-1', amounts: {} }))
      expect(loadDraft('u1')).toBeNull()
    })

    it('a tab whose session now belongs to another user neither writes the form nor sends the step', async () => {
      const { result } = await ready()
      setToken('tok2', 'u2')
      await act(async () => {
        await expect(result.current.saveCategories(cats)).rejects.toBeTruthy()
      })
      expect(srv.calls).toEqual([])
      expect(loadDraft('u1')).toBeNull()
    })

    it('a stored slot of the wrong shape is dropped, the rest of the draft kept', () => {
      localStorage.setItem('econumo-day0:u1', JSON.stringify({ keys: { plan: 'k' }, forms: { categories: { rows: 'x' }, accounts: 3, plan: { budgetId: 'b', amounts: { c: 1, d: '2' } } } }))
      const draft = loadDraft('u1')!
      expect(draft.keys.plan).toBe('k')
      expect(draft.forms).toEqual({ plan: { budgetId: 'b', amounts: { d: '2' } } })
    })
  })
})
