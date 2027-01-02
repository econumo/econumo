import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import type { ReactNode } from 'react'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureUser } from '@/test/fixtures'
import { formatDateTime } from '@/lib/datetime'
import { addChange } from '@/features/pendingWrites/queue'
import { loadPendingWrites, mutate, resetPendingWritesForTests } from '@/features/pendingWrites/store'
import { delayTransactionCompletion } from '@/test/idbDelay'
import { STORE_TIMEOUT_MS } from '@/lib/transactionStore'
import { endAppsSession, useDismissAppNotification } from '@/features/apps/queries'
import { installAppsSessionListener, uninstallAppsSessionListenerForTests } from '@/features/apps/session'
import { removeToken, setToken } from '@/lib/storage'
import { formatInboxCount, isDueRecurring, isSyncProblem, useInbox } from './useInbox'

const owner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }

const pendingAccount = {
  id: 'a-pending', owner, folderId: null, name: 'Shared cash', position: 0,
  currency: { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 },
  balance: '0', type: 1, icon: 'wallet',
  sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'user', isAccepted: 0 }],
}

function makeWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return wrapper
}

const src = (over: Record<string, unknown> = {}) => ({
  id: 's1', provider: 'simplefin', name: 'Bank', status: 'active', createdAt: '2026-08-01 00:00:00',
  lastSyncedAt: '', lastRunStatus: '', lastRunAt: '', lastRunError: '', lastRunErrorAccountId: '', credentialCiphertext: '', cards: [], ...over,
})
const q = (linkId: string) => ({ linkId, sourceId: 's1', externalAccountId: 'Apple Card', accountId: '', payee: 'P', amount: '1',
  currency: 'USD', type: 'expense', postedAt: '2026-08-20 10:42:03', reason: 'unmapped' })
const f = (eventId: string) => ({ eventId, sourceId: 's1', receivedAt: '2026-08-21 08:00:00', error: 'x', payload: '{}' })

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
})

it.each([
  ['failed', true], ['partial', true], ['running', false], ['completed', false], ['', false],
])('isSyncProblem(simplefin, %s) = %s', (status, expected) => {
  expect(isSyncProblem(src({ lastRunStatus: status }) as never)).toBe(expected)
})

it.each([
  ['partial', false], ['failed', false],
])('isSyncProblem(apple-wallet, %s) = %s', (status, expected) => {
  expect(isSyncProblem(src({ provider: 'apple-wallet', lastRunStatus: status }) as never)).toBe(expected)
})

it('a failed bridge sync is a sync problem', () => {
  expect(isSyncProblem(src({ provider: 'bridge:monobank', lastRunStatus: 'failed' }) as never)).toBe(true)
  expect(isSyncProblem(src({ provider: 'bridge:monobank', lastRunStatus: 'partial' }) as never)).toBe(true)
  expect(isSyncProblem(src({ provider: 'bridge:monobank', lastRunStatus: 'completed' }) as never)).toBe(false)
})

it('a failed sync of a bank connected through a bridge is a sync problem', () => {
  expect(isSyncProblem(src({ provider: 'ebridge:example:citybank', lastRunStatus: 'failed' }) as never)).toBe(true)
})

it('an Apple Wallet partial run is still not a sync problem', () => {
  expect(isSyncProblem(src({ provider: 'apple-wallet', lastRunStatus: 'partial' }) as never)).toBe(false)
})

it('formats the badge count', () => {
  expect(formatInboxCount(1)).toBe('1')
  expect(formatInboxCount(99)).toBe('99')
  expect(formatInboxCount(100)).toBe('99+')
})

it('counts invites + sync problems + failed + queued, never skipped', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({
    accounts: [pendingAccount],
    importSources: [src({ lastRunStatus: 'failed' }), src({ id: 's2', lastRunStatus: 'completed' })],
    importQueue: { queued: [q('l1'), q('l2')], skipped: [q('l3')], failed: [f('e1')] },
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.invites).toHaveLength(1))
  expect(result.current.syncProblems.map((s) => s.id)).toEqual(['s1'])
  expect(result.current.skipped).toHaveLength(1)
  expect(result.current.count).toBe(1 + 1 + 1 + 2)
})

it('is not loaded until the queue and sources resolve, and flags a failed queue fetch', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({ importSources: [] }))
  // registered after the coreHandlers call above, so it wins the override
  server.use(http.get('*/api/v1/import/get-queued-event-list', () => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  expect(result.current.isLoaded).toBe(false)
  await waitFor(() => expect(result.current.importsError).toBe(true))
  // sources resolved (empty list) and the queue resolved to an error: both
  // queries are settled, so the page has enough information to render.
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
})

it('flags importsError and still loads when the source list fails, even with an empty queue', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] } }))
  server.use(http.get('*/api/v1/import/get-source-list', () => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.importsError).toBe(true)
})

it('retryImports refetches both the queue and the source list', async () => {
  const wrapper = makeWrapper()
  let queueCalls = 0
  let sourceCalls = 0
  server.use(...coreHandlers())
  server.use(
    http.get('*/api/v1/import/get-queued-event-list', () => {
      queueCalls += 1
      return HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })
    }),
    http.get('*/api/v1/import/get-source-list', () => {
      sourceCalls += 1
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  const queueCallsBefore = queueCalls
  const sourceCallsBefore = sourceCalls
  result.current.retryImports()
  await waitFor(() => expect(queueCalls).toBeGreaterThan(queueCallsBefore))
  await waitFor(() => expect(sourceCalls).toBeGreaterThan(sourceCallsBefore))
})

const daysFromNow = (days: number) => formatDateTime(new Date(Date.now() + days * 24 * 3600 * 1000))
const template = (over: Record<string, unknown> = {}) => ({
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '50', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'rent',
  schedule: 'monthly', nextPaymentAt: daysFromNow(-3), ...over,
})
const startOfToday = () => {
  const d = new Date()
  d.setHours(0, 0, 0, 0)
  return formatDateTime(d)
}
const sharedWith = (role: string, isAccepted = 1) => ({
  ...fixtureAccounts[0], id: 'a-shared', owner,
  sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role, isAccepted }],
})

it('leaves a due payment on a hidden-folder account out of the Inbox', async () => {
  server.use(...coreHandlers({ recurring: [template(), template({ id: 'r-hidden', accountId: 'a-hidden' })] }))
  const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await waitFor(() => expect(result.current.dueRecurring.map((rt) => rt.id)).toEqual(['r1']))
})

it('waits for the folder list before showing due payments', async () => {
  server.use(...coreHandlers({ recurring: [template({ id: 'r-hidden', accountId: 'a-hidden' })] }))
  server.use(http.get('*/api/v1/account/get-folder-list', async () => {
    await delay('infinite')
    return HttpResponse.json({})
  }))
  const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await new Promise((resolve) => setTimeout(resolve, 200))
  expect(result.current.dueRecurring).toEqual([])
  expect(result.current.isLoaded).toBe(false)
})

describe('isDueRecurring', () => {
  const accounts = [...fixtureAccounts, sharedWith('user'), { ...sharedWith('guest'), id: 'a-readonly' }] as never

  it.each([
    ['overdue', daysFromNow(-3), true],
    ['due at the start of today', startOfToday(), true],
    ['due tomorrow', daysFromNow(1), false],
    ['due next year', daysFromNow(365), false],
  ])('%s on my own account', (_name, nextPaymentAt, expected) => {
    expect(isDueRecurring(template({ nextPaymentAt }) as never, accounts, 'u1')).toBe(expected)
  })

  it('includes a template on an account shared with me for writing, whoever created it', () => {
    expect(isDueRecurring(template({ accountId: 'a-shared', ownerUserId: 'u2' }) as never, accounts, 'u1')).toBe(true)
  })

  it('leaves out a template on an account shared with me read-only', () => {
    expect(isDueRecurring(template({ accountId: 'a-readonly', ownerUserId: 'u2' }) as never, accounts, 'u1')).toBe(false)
  })

  it('leaves out a template whose account is not in my account list', () => {
    expect(isDueRecurring(template({ accountId: 'a-gone' }) as never, accounts, 'u1')).toBe(false)
  })

  it('leaves everything out before the user is known', () => {
    expect(isDueRecurring(template() as never, accounts, undefined)).toBe(false)
  })
})

it('counts due recurring templates, oldest first, and leaves future ones out', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({
    recurring: [
      template({ id: 'r-recent', nextPaymentAt: daysFromNow(-1) }),
      template({ id: 'r-future', nextPaymentAt: daysFromNow(30) }),
      template({ id: 'r-old', nextPaymentAt: daysFromNow(-20) }),
    ],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.dueRecurring.map((r) => r.id)).toEqual(['r-old', 'r-recent']))
  expect(result.current.count).toBe(2)
})

it('leaves an overdue completed template out of the Due section and the count', async () => {
  server.use(...coreHandlers({
    recurring: [
      template({ id: 'r-active', nextPaymentAt: daysFromNow(-2), completedAt: null }),
      template({ id: 'r-done', nextPaymentAt: daysFromNow(-5), completedAt: daysFromNow(-1) }),
    ],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await waitFor(() => expect(result.current.dueRecurring.map((r) => r.id)).toEqual(['r-active']))
  expect(result.current.count).toBe(1)
})

it('is not loaded until the recurring list resolves', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/recurring/get-recurring-transaction-list', () => new Promise(() => {})))
  const { result } = renderHook(() => useInbox(), { wrapper })
  // the import queries settle, the recurring one never does
  await new Promise((r) => setTimeout(r, 50))
  expect(result.current.isLoaded).toBe(false)
})

it('is not loaded until the connection list resolves', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/connection/get-connection-list', () => new Promise(() => {})))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await new Promise((r) => setTimeout(r, 50))
  expect(result.current.isLoaded).toBe(false)
})

it('a failed connection list settles like the other lists: loaded, no notice', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/connection/get-connection-list', () =>
    HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'x' }, { status: 500 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.markedConnections).toEqual([])
  expect(result.current.importsError).toBe(false)
})

it('counts refused changes made on this device, and not the ones still waiting', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  resetPendingWritesForTests()
  await loadPendingWrites('u1')
  await mutate((ops) => {
    const refused = addChange(ops, { kind: 'limit', budgetId: 'b1', elementId: 'e1', period: '2026-07-01', amount: '5' }, { key: 'k1', seq: 1 })
    const both = addChange(refused, { kind: 'tx-delete', txId: 't1', previous: null }, { key: 'k2', seq: 2 })
    return both.map((op) => (op.key === 'k1' ? { ...op, status: 'failed' as const, error: 'no' } : op))
  })
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.failedWrites.map((op) => op.key)).toEqual(['k1'])
  expect(result.current.count).toBe(1)
})

describe('isLoaded and the stored queue', () => {
  const refused = (ops: Parameters<Parameters<typeof mutate>[0]>[0]) =>
    addChange(ops, { kind: 'limit', budgetId: 'b', elementId: 'e', period: '2026-07-01', amount: '1' }, { key: 'k1', seq: 1 }).map((o) => ({ ...o, status: 'failed' as const, error: 'No' }))

  async function storedAndReopened() {
    localStorage.setItem('token', 'tok')
    localStorage.setItem('sessionUserId', 'u1')
    server.use(...coreHandlers())
    await loadPendingWrites('u1')
    await mutate(refused)
    resetPendingWritesForTests()
  }

  it('waits for the refused changes on the disk, so "all caught up" cannot show before them', async () => {
    await storedAndReopened()
    const restore = delayTransactionCompletion(600)
    const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
    await waitFor(() => expect(result.current.isLoaded).toBe(true), { timeout: STORE_TIMEOUT_MS * 2 })
    restore()
    expect(result.current.failedWrites).toHaveLength(1)
  })

  it('stops waiting when the database stalls', async () => {
    await storedAndReopened()
    const restore = delayTransactionCompletion(null)
    const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
    await waitFor(() => expect(result.current.isLoaded).toBe(true), { timeout: STORE_TIMEOUT_MS * 3 })
    restore()
    expect(result.current.failedWrites).toHaveLength(0)
  })
})

it('counts suggestions in the badge', async () => {
  const wrapper = makeWrapper()
  const sg = (id: string) => ({ id, matchField: 'external_payee', matchText: 'X', categoryId: 'cat-food', payeeId: '', transactions: [] })
  server.use(...coreHandlers({
    importQueue: { queued: [q('l1')], skipped: [], failed: [] },
    importSuggestions: [sg('sg1'), sg('sg2')],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.suggestions.map((s) => s.id)).toEqual(['sg1', 'sg2'])
  expect(result.current.count).toBe(1 + 2)
})

it('hides suggestions from a readonly user, who cannot accept or dismiss them', async () => {
  const wrapper = makeWrapper()
  const sg = { id: 'sg1', matchField: 'external_payee', matchText: 'X', type: 'expense', categoryId: 'cat-food', payeeId: '', transactions: [] }
  server.use(...coreHandlers({
    user: { ...fixtureUser, accessLevel: 'readonly' },
    importQueue: { queued: [q('l1')], skipped: [], failed: [] },
    importSuggestions: [sg],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.count).toBe(1))
  expect(result.current.suggestions).toEqual([])
})

it('hides suggestions from a user who opted out of AI', async () => {
  const wrapper = makeWrapper()
  const sg = { id: 'sg1', matchField: 'external_payee', matchText: 'X', type: 'expense', categoryId: 'cat-food', payeeId: '', transactions: [] }
  server.use(...coreHandlers({
    user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai', value: '0' }] },
    importQueue: { queued: [q('l1')], skipped: [], failed: [] },
    importSuggestions: [sg],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.count).toBe(1))
  expect(result.current.suggestions).toEqual([])
})

it('offline, suggestions never loaded on this device read as unavailable rather than loading forever', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(queryKeys.importQueue, { queued: [], skipped: [], failed: [] })
  queryClient.setQueryData(queryKeys.importSources, [])
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  server.use(...coreHandlers())
  act(() => onlineManager.setOnline(false))
  try {
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(result.current.importsOffline).toBe(true))
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})

it('flags importsError when the suggestion list fails, and retryImports refetches it', async () => {
  const wrapper = makeWrapper()
  let calls = 0
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] }, importSources: [] }))
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => {
    calls += 1
    return HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.importsError).toBe(true))
  const before = calls
  result.current.retryImports()
  await waitFor(() => expect(calls).toBeGreaterThan(before))
})

it('an older server without the suggestion route is no failure', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] }, importSources: [] }))
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.importsError).toBe(false)
  expect(result.current.suggestions).toEqual([])
})

// a cached (or restored) list from before the downgrade must not linger: the server has no suggestions
it('a 404 from the suggestion route hides suggestions cached before it', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const sg = { id: 'sg1', matchField: 'external_payee', matchText: 'X', type: 'expense', categoryId: 'cat-food', payeeId: '', transactions: [] }
  queryClient.setQueryData(queryKeys.importSuggestions, [sg], { updatedAt: 0 })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  server.use(...coreHandlers({ importQueue: { queued: [], skipped: [], failed: [] }, importSources: [] }))
  server.use(http.get('*/api/v1/import/get-suggestion-list', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.importSuggestions)?.status).toBe('error'))
  expect(result.current.suggestions).toEqual([])
  expect(result.current.importsError).toBe(false)
  expect(result.current.count).toBe(0)
})

it('offline, a readonly user\'s never-loaded suggestion list does not raise the offline notice', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(queryKeys.importQueue, { queued: [], skipped: [], failed: [] })
  queryClient.setQueryData(queryKeys.importSources, [])
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, accessLevel: 'readonly' })
  queryClient.setQueryData(queryKeys.notifications, [])
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly' } }))
  act(() => onlineManager.setOnline(false))
  try {
    const { result } = renderHook(() => useInbox(), { wrapper })
    await new Promise((r) => setTimeout(r, 50))
    expect(result.current.importsOffline).toBe(false)
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})

it('lists connections marked for deletion without counting them', async () => {
  const wrapper = makeWrapper()
  const conn = (id: string, deletionMarkedAt: string) => ({
    user: { id, avatar: 'pets:sky', name: id }, accessLevel: 'full', accessUntil: '', createdAt: '', sharedAccounts: [], deletionMarkedAt,
  })
  server.use(...coreHandlers({ connections: [conn('u2', '2026-11-20 09:30:15'), conn('u3', '')] }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.markedConnections.map((c) => c.user.id)).toEqual(['u2']))
  expect(result.current.count).toBe(0)
})

const ruleSg = { id: 'sg1', matchField: 'external_payee', matchText: 'X', type: 'expense', categoryId: 'cat-food', payeeId: '', transactions: [] }
const withOption = (name: string, value: string) => ({ ...fixtureUser, options: [...fixtureUser.options, { name, value }] })

it('useInbox counts rule suggestions and hides them when ai_suggest_rules is 0', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true, AI_ENABLED: true }
  server.use(...coreHandlers({ importSuggestions: [ruleSg] }))
  const shown = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await waitFor(() => expect(shown.result.current.suggestions.map((s) => s.id)).toEqual(['sg1']))
  expect(shown.result.current.count).toBe(1)
  shown.unmount()

  server.use(...coreHandlers({ user: withOption('ai_suggest_rules', '0'), importSuggestions: [ruleSg] }))
  const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.suggestions).toEqual([])
  expect(result.current.count).toBe(0)
})

it('hides rule suggestions from a user who opted out of AI', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true, AI_ENABLED: true }
  server.use(...coreHandlers({ user: withOption('ai', '0'), importSuggestions: [ruleSg] }))
  const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.suggestions).toEqual([])
  expect(result.current.count).toBe(0)
})

const lowBalance = (id: string) => ({
  id, kind: 'low_balance', accountId: 'a1', accountName: 'Cash', currencyId: 'cur-usd', paymentKind: 'transaction',
  paymentId: 't1', paymentDate: '2099-12-12', nameKind: 'payment', name: 'Rent', amount: '120.00', needed: '40.00',
})

it('low balance rows count in the badge', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers({
    importQueue: { queued: [q('l1')], skipped: [], failed: [] },
    notifications: [lowBalance('n1'), lowBalance('n2')],
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.lowBalance.items.map((n) => n.id)).toEqual(['n1', 'n2'])
  expect(result.current.count).toBe(1 + 2)
})

it('is not loaded until the low balance list resolves', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/notification/get-notification-list', async () => {
    await delay('infinite')
    return HttpResponse.json({})
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await new Promise((r) => setTimeout(r, 50))
  expect(result.current.isLoaded).toBe(false)
})

it('retry refetches notifications', async () => {
  const wrapper = makeWrapper()
  let calls = 0
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/notification/get-notification-list', () => {
    calls += 1
    return HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })
  }))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  await waitFor(() => expect(result.current.importsError).toBe(true))
  const before = calls
  result.current.retryImports()
  await waitFor(() => expect(calls).toBeGreaterThan(before))
})

it('an older server without the notification route is no failure', async () => {
  const wrapper = makeWrapper()
  server.use(...coreHandlers())
  server.use(http.get('*/api/v1/notification/get-notification-list', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })))
  const { result } = renderHook(() => useInbox(), { wrapper })
  await waitFor(() => expect(result.current.isLoaded).toBe(true))
  expect(result.current.importsError).toBe(false)
  expect(result.current.lowBalance).toEqual({ items: [], reminder: null, numberFormat: null })
})

it('offline, a low balance list never loaded on this device reads as unavailable', async () => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(queryKeys.importQueue, { queued: [], skipped: [], failed: [] })
  queryClient.setQueryData(queryKeys.importSources, [])
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, accessLevel: 'readonly' })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly' } }))
  act(() => onlineManager.setOnline(false))
  try {
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(result.current.importsOffline).toBe(true))
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})

describe('app notifications', () => {
  const APP_ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'
  const notice = (id: string) => ({ id, appId: APP_ID, text: 'Rent is due', path: '/bills/7', expiresAt: '2099-12-20 10:00:00' })
  const noticeList = (...ids: string[]) => ({ items: ids.map(notice), apps: { [APP_ID]: { name: 'Notes', logo: '', icon: 'note' } } })
  const LIST_URL = '*/api/v1/apps/get-app-notification-list'
  const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
  const fail = () => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })

  function setup() {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    return { queryClient, wrapper }
  }

  function heldList() {
    const releases: ((data: unknown) => void)[] = []
    server.use(http.get(LIST_URL, async () => ok(await new Promise((resolve) => { releases.push(resolve) }))))
    return { calls: () => releases.length, answer: (i: number, data: unknown) => releases[i](data) }
  }

  beforeEach(() => {
    window.econumoConfig = { IMPORT_SIMPLEFIN: true, APPS: true, MCP_URL: window.location.origin + '/mcp' }
    setToken('t1', 'u1')
    server.use(...coreHandlers())
  })

  afterEach(() => {
    uninstallAppsSessionListenerForTests()
    act(() => onlineManager.setOnline(true))
    removeToken()
  })

  it('app notifications are counted in the badge', async () => {
    server.use(...coreHandlers({ importQueue: { queued: [q('l1')], skipped: [], failed: [] } }))
    server.use(http.get(LIST_URL, () => ok(noticeList('n1', 'n2'))))
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.appNotifications.items.map((n) => n.id)).toEqual(['n1', 'n2']))
    expect(result.current.count).toBe(1 + 2)
  })

  it('an item whose app is missing from the list is neither listed nor counted', async () => {
    server.use(http.get(LIST_URL, () => ok({ ...noticeList('n1'), items: [notice('n1'), { ...notice('n2'), appId: 'gone' }] })))
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.appNotifications.items.map((n) => n.id)).toEqual(['n1']))
    expect(result.current.count).toBe(1)
  })

  it.each([
    ['failing', () => fail()],
    ['missing', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })],
    ['never answering', async () => { await delay('infinite'); return ok(noticeList('n1')) }],
  ])('a %s app notification list counts as empty and does not block isLoaded', async (_name, answer) => {
    server.use(http.get(LIST_URL, answer))
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.isLoaded).toBe(true))
    await new Promise((r) => setTimeout(r, 50))
    expect(result.current.appNotifications).toEqual({ items: [], apps: {} })
    expect(result.current.count).toBe(0)
    expect(result.current.importsError).toBe(false)
  })

  it('appsSettled: false while the list is held, true once it answers', async () => {
    const list = heldList()
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    await waitFor(() => expect(result.current.isLoaded).toBe(true))
    expect(result.current.appsSettled).toBe(false)
    await act(async () => list.answer(0, noticeList()))
    await waitFor(() => expect(result.current.appsSettled).toBe(true))
  })

  it.each([
    ['the list failed', () => { server.use(http.get(LIST_URL, () => fail())) }],
    ['apps are unavailable', () => { window.econumoConfig = { IMPORT_SIMPLEFIN: true }; heldList() }],
    ['offline', () => { heldList(); onlineManager.setOnline(false) }],
  ])('appsSettled is true when %s', async (_name, arrange) => {
    arrange()
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.appsSettled).toBe(true))
    expect(result.current.appNotifications.items).toEqual([])
  })

  it('appsSettled is true with no one signed in', async () => {
    heldList()
    removeToken()
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    expect(result.current.appsSettled).toBe(true)
  })

  it('the app notice list keeps its identity across renders while its data is unchanged', async () => {
    server.use(http.get(LIST_URL, () => ok(noticeList('n1'))))
    const { result, rerender } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.appNotifications.items).toHaveLength(1))
    const before = result.current.appNotifications
    rerender()
    expect(result.current.appNotifications).toBe(before)
  })

  it('a list fetched successfully and then offline: no Apps items and no badge count from apps', async () => {
    server.use(http.get(LIST_URL, () => ok(noticeList('n1'))))
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(result.current.count).toBe(1))
    act(() => onlineManager.setOnline(false))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
  })

  it('a cached success whose refetch failed: no Apps items and no badge count from apps', async () => {
    const { queryClient, wrapper } = setup()
    queryClient.setQueryData(queryKeys.appNotifications, noticeList('n1'))
    server.use(http.get(LIST_URL, () => fail()))
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.appNotifications)?.status).toBe('error'))
    expect(queryClient.getQueryData(queryKeys.appNotifications)).toEqual(noticeList('n1'))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
  })

  it('a live list whose refetch failed: no Apps items and no badge count from apps', async () => {
    let calls = 0
    server.use(http.get(LIST_URL, () => (++calls === 1 ? ok(noticeList('n1')) : fail())))
    const { queryClient, wrapper } = setup()
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(result.current.count).toBe(1))
    await act(async () => { await queryClient.refetchQueries({ queryKey: queryKeys.appNotifications }) })
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.appNotifications)?.status).toBe('error'))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
  })

  it('a cached success before this mount\'s fetch answers: nothing yet; after it answers: the items', async () => {
    const { queryClient, wrapper } = setup()
    queryClient.setQueryData(queryKeys.appNotifications, noticeList('n1'))
    const list = heldList()
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    await waitFor(() => expect(result.current.isLoaded).toBe(true))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
    await act(async () => list.answer(0, noticeList('n2')))
    await waitFor(() => expect(result.current.appNotifications.items.map((n) => n.id)).toEqual(['n2']))
    expect(result.current.count).toBe(1)
  })

  it('after logout the list is empty, and a list answer of the previous session does not bring it back', async () => {
    server.use(http.get(LIST_URL, () => ok(noticeList('n1'))))
    const first = setup()
    const signedIn = renderHook(() => useInbox(), { wrapper: first.wrapper })
    await waitFor(() => expect(signedIn.result.current.count).toBe(1))
    act(() => {
      removeToken()
      endAppsSession(first.queryClient)
    })
    await waitFor(() => expect(signedIn.result.current.appNotifications.items).toEqual([]))
    expect(signedIn.result.current.count).toBe(0)
    signedIn.unmount()

    setToken('t1', 'u1')
    const list = heldList()
    const { queryClient, wrapper } = setup()
    queryClient.setQueryData(queryKeys.appNotifications, noticeList('n1'))
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    setToken('t2', 'u2')
    await act(async () => list.answer(0, noticeList('n1')))
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.appNotifications)?.fetchStatus).toBe('idle'))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
  })

  it('a session change in another tab empties it', async () => {
    server.use(http.get(LIST_URL, () => ok(noticeList('n1'))))
    const { queryClient, wrapper } = setup()
    installAppsSessionListener(queryClient)
    const { result } = renderHook(() => useInbox(), { wrapper })
    await waitFor(() => expect(result.current.count).toBe(1))
    server.use(http.get(LIST_URL, async () => { await delay('infinite'); return ok(noticeList('n1')) }))
    act(() => {
      localStorage.setItem('token', 't2')
      window.dispatchEvent(new StorageEvent('storage', { key: 'token', oldValue: 't1', newValue: 't2', storageArea: localStorage }))
    })
    await waitFor(() => expect(result.current.appNotifications.items).toEqual([]))
    expect(result.current.count).toBe(0)
  })

  it('a dismissal answer of the previous session does not remove an item of, or refetch, the new session\'s list', async () => {
    let calls = 0
    server.use(http.get(LIST_URL, () => { calls++; return ok(noticeList('n1')) }))
    let releaseDismiss!: () => void
    server.use(http.post('*/api/v1/notification/dismiss-notification', async () => {
      await new Promise<void>((resolve) => { releaseDismiss = resolve })
      return ok({})
    }))
    const { queryClient, wrapper } = setup()
    const { result } = renderHook(() => ({ inbox: useInbox(), dismiss: useDismissAppNotification() }), { wrapper })
    await waitFor(() => expect(result.current.inbox.count).toBe(1))
    act(() => result.current.dismiss.mutate(result.current.inbox.appNotifications.items[0]))
    await waitFor(() => expect(releaseDismiss).toBeDefined())
    act(() => {
      setToken('t2', 'u2')
      endAppsSession(queryClient)
    })
    await waitFor(() => expect(result.current.inbox.appNotifications.items.map((n) => n.id)).toEqual(['n1']))
    const callsBefore = calls
    await act(async () => releaseDismiss())
    await waitFor(() => expect(result.current.dismiss.isPending).toBe(false))
    await new Promise((r) => setTimeout(r, 50))
    expect(result.current.inbox.appNotifications.items.map((n) => n.id)).toEqual(['n1'])
    expect(result.current.inbox.count).toBe(1)
    expect(calls).toBe(callsBefore)
  })

  it('back online, nothing shows until the reconnect refetch succeeds; then its items do', async () => {
    const list = heldList()
    const { result } = renderHook(() => useInbox(), { wrapper: setup().wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    await act(async () => list.answer(0, noticeList('n1')))
    await waitFor(() => expect(result.current.count).toBe(1))
    act(() => onlineManager.setOnline(false))
    expect(result.current.count).toBe(0)
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(list.calls()).toBe(2))
    expect(result.current.appNotifications.items).toEqual([])
    expect(result.current.count).toBe(0)
    await act(async () => list.answer(1, noticeList('n2')))
    await waitFor(() => expect(result.current.appNotifications.items.map((n) => n.id)).toEqual(['n2']))
    expect(result.current.count).toBe(1)
  })
})

describe('the daily reminder', () => {
  const reminderAt = (expiresAt: string) => ({ id: 'r1', date: '2026-12-10', expiresAt })
  const farFuture = '2099-01-01 00:00:00'
  const listWith = (reminder: unknown) => http.get('*/api/v1/notification/get-notification-list', () =>
    HttpResponse.json({ success: true, message: '', data: { items: [], reminder, numberFormat: null } }))

  afterEach(() => {
    vi.useRealTimers()
    onlineManager.setOnline(true)
  })

  it('reaches the card and the badge from the real query', async () => {
    server.use(listWith(reminderAt(farFuture)), ...coreHandlers())
    const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
    await waitFor(() => expect(result.current.isLoaded).toBe(true))
    expect(result.current.reminder).toEqual(reminderAt(farFuture))
    expect(result.current.count).toBe(1)
  })

  it('is absent when the list has none', async () => {
    server.use(listWith(null), ...coreHandlers())
    const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
    await waitFor(() => expect(result.current.isLoaded).toBe(true))
    expect(result.current.reminder).toBeNull()
    expect(result.current.count).toBe(0)
  })

  it('is hidden while an add waits to be sent', async () => {
    server.use(listWith(reminderAt(farFuture)), ...coreHandlers())
    await loadPendingWrites('u1')
    const { result } = renderHook(() => useInbox(), { wrapper: makeWrapper() })
    await waitFor(() => expect(result.current.reminder).not.toBeNull())
    await act(async () => {
      await mutate((ops) => addChange(ops, { kind: 'tx-create', txId: 't1', payload: {} as never }, { key: 'k1', seq: 1 }))
    })
    expect(result.current.reminder).toBeNull()
    expect(result.current.count).toBe(0)
    resetPendingWritesForTests()
  })

  it('offline, hides at expiresAt without a refetch', async () => {
    onlineManager.setOnline(false)
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'], now: new Date('2026-12-10T20:00:00Z') })
    queryClient.setQueryData(queryKeys.notifications, { items: [], reminder: reminderAt('2026-12-10 21:00:00'), numberFormat: null })
    const { result } = renderHook(() => useInbox(), { wrapper })
    expect(result.current.reminder).not.toBeNull()
    await act(async () => { vi.advanceTimersByTime(59 * 60 * 1000) })
    expect(result.current.reminder).not.toBeNull()
    await act(async () => { vi.advanceTimersByTime(2 * 60 * 1000) })
    expect(result.current.reminder).toBeNull()
    expect(result.current.count).toBe(0)
  })
})
