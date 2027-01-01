import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { IDBFactory } from 'fake-indexeddb'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { queryKeys } from '@/app/queryKeys'
import { resetDbForTests } from '@/lib/db'
import { METRICS, trackEvent } from '@/lib/metrics'
import { setToken } from '@/lib/storage'
import { coreHandlers } from '@/test/fixtures'
import { server } from '@/test/msw'
import { importKey, PASSPHRASE } from '@/test/importKey'
import { InstitutionRoute } from './InstitutionPage'
import { runSession } from './runSession'
import { sessionMarks } from './sessionMarks'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn(), warning: vi.fn() } }))
vi.mock('./runSession', async (importOriginal) => ({ ...(await importOriginal<typeof import('./runSession')>()), runSession: vi.fn() }))
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const source = {
  id: 's1', provider: 'ebridge:hub:northwind', name: 'Northwind Bank', status: 'active', createdAt: '2026-12-01 00:00:00',
  lastSyncedAt: '2026-12-22 09:12:00', lastRunStatus: 'completed', credentialCiphertext: '', connectionId: 's1.0', connected: true, via: '', background: true, pendingEnabled: true,
  cards: [{ externalAccountId: 'a1', externalName: 'Everyday 1234', externalCurrency: 'EUR', state: 'ignored', accountId: '', queuedCount: 0, tapCount: 3, lastSeenAt: '' }],
}
const run = {
  id: 'r1', sourceId: 's1', provider: 'ebridge:hub:northwind', status: 'completed', trigger: 'manual', importedCount: 6, matchedCount: 0,
  amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0, errors: [], startedAt: '2026-12-22 09:12:00', finishedAt: '2026-12-22 09:12:02',
}
const answer = { kind: 'accounts' as const, ask: null, error: '' as const, retryAfter: 0, noAnswer: false, revision: 2, connection: 'c2', answerKey: '', accounts: [], run: null, pendingCount: 0 }
const SYNC = { name: 'Sync now' }

async function renderPage({ unlocked = true, path = '/settings/institutions/s1', sources = [source] as unknown[], runs = [run] as unknown[] } = {}) {
  server.use(...coreHandlers({ importSources: sources, importRuns: runs, importCredentialKey: await importKey(unlocked) }))
  const router = createMemoryRouter(
    [
      { path: '/settings/institutions/:source', element: <InstitutionRoute screen="page" /> },
      { path: '/settings/institutions/:source/history', element: <InstitutionRoute screen="history" /> },
      { path: '*', element: <p>elsewhere</p> },
    ],
    { initialEntries: [path] },
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  return { router, queryClient, user: userEvent.setup() }
}

beforeEach(() => {
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  localStorage.clear()
  setToken('tok', 'u1')
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  vi.mocked(runSession).mockReset()
  vi.mocked(trackEvent).mockClear()
})

it('shows accounts, the last run, history and the pending switch', async () => {
  await renderPage()
  expect(await screen.findByRole('button', SYNC)).toBeEnabled()
  expect(screen.getByText('Everyday 1234')).toBeInTheDocument()
  expect(await screen.findByRole('link', { name: 'Import history' })).toHaveAttribute('href', '/settings/institutions/s1/history')
  expect(screen.getByRole('switch', { name: 'Show pending transactions' })).toBeChecked()
})

it('tells what the last sync did, without the counts that are zero', async () => {
  await renderPage({ runs: [{ ...run, queuedCount: 2 }] })
  expect(await screen.findByText('6 imported · 2 queued')).toBeInTheDocument()
  expect(screen.queryByText('Completed')).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Import history' })).toHaveTextContent(/^Import history$/)
})

it.each([
  ['nothing new', { importedCount: 0 }, ['No new transactions']],
  ['a failure', { importedCount: 0, status: 'failed', errors: [{ externalAccountId: '', message: 'x', code: 'import.provider_unavailable' }] }, [/^Failed · 2026-12-22 \d\d:12:00$/, /^Northwind Bank could not be reached\./]],
  ['problems', { status: 'partial', errors: [{ externalAccountId: 'a1', message: 'unsupported currency', code: '' }] }, ['Completed with errors', '6 imported', 'Everyday 1234: unsupported currency']],
])('the last sync: %s', async (_, change, texts) => {
  await renderPage({ runs: [{ ...run, ...change }] })
  for (const text of texts) expect(await screen.findByText(text)).toBeInTheDocument()
})

it('a locked device still has one way to the history', async () => {
  await renderPage({ unlocked: false })
  expect(await screen.findAllByRole('link', { name: 'Import history' })).toHaveLength(1)
  expect(screen.queryByRole('button', SYNC)).not.toBeInTheDocument()
})

it('the settings come before the accounts, which may be many', async () => {
  await renderPage()
  const accounts = await screen.findByRole('heading', { name: 'Accounts' })
  for (const control of [screen.getByRole('combobox', { name: 'How often to sync' }), screen.getByRole('switch', { name: 'Show pending transactions' })]) {
    expect(control.compareDocumentPosition(accounts) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  }
})

it('the user chooses how often the connection syncs', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/update-source-sync-interval', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { ...source, syncIntervalHours: 168 } } })
  }))
  const { user } = await renderPage()
  const select = await screen.findByRole('combobox', { name: 'How often to sync' })
  expect(select).toHaveTextContent('Once a day')
  await user.click(select)
  expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['Every hour', 'Every 3 hours', 'Every 6 hours', 'Every 12 hours', 'Once a day', 'Once a week', 'Once a month'])
  await user.click(screen.getByRole('option', { name: 'Once a week' }))
  await waitFor(() => expect(body).toEqual({ id: 's1', hours: 168 }))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.IMPORT_SYNC_INTERVAL, { provider: expect.any(String), hours: 168 })
})

it('a bank that needs the user for every sync has no interval', async () => {
  await renderPage({ sources: [{ ...source, background: false }] })
  expect(await screen.findByRole('button', SYNC)).toBeEnabled()
  expect(screen.queryByRole('combobox', { name: 'How often to sync' })).toBeNull()
})

it('an ignored account says what to do with it', async () => {
  await renderPage()
  expect(await screen.findByText(/^Nothing is imported from an ignored account\./)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Map to account Everyday 1234' })).toBeEnabled()
})

it('the history lists the runs of this connection only', async () => {
  await renderPage({ path: '/settings/institutions/s1/history' })
  expect(await screen.findByRole('link', { name: /Completed/ })).toHaveAttribute('href', '/settings/institutions/s1/history/r1')
})

it('Sync asks for the default period and shows what the bank asks', async () => {
  let answers: unknown
  vi.mocked(runSession).mockImplementation(async (_options, handlers) => {
    answers = await handlers.onAsk!({ id: 'q1', title: '', text: 'We sent a code.', error: '', fields: [{ id: 'code', type: 'code', label: 'Code', hint: '', options: [] }], ok: false, image: '', resend: false, link: null })
    return { kind: 'accounts', answer: { ...answer, run: run as never } }
  })
  const { user, queryClient } = await renderPage()
  await user.click(await screen.findByRole('button', SYNC))
  await user.type(await screen.findByLabelText('Code'), '004217{Enter}')
  await waitFor(() => expect(answers).toEqual({ code: '004217' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(vi.mocked(runSession).mock.calls[0][0]).toMatchObject({ sourceId: 's1', connectionId: 's1.0', interactive: true, period: { startDate: expect.any(String), endDate: expect.any(String) } })
  expect(vi.mocked(trackEvent).mock.calls.some(([m]) => m === METRICS.BRIDGE_SYNC)).toBe(true)
  const cached = JSON.stringify(queryClient.getQueryCache().getAll().map((q) => [q.queryKey, q.state.data]))
  expect(cached).not.toContain('004217')
  expect(JSON.stringify({ ...localStorage })).not.toContain('004217')
})

it('a sign-in the bank no longer takes leads to a new one', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's1', connectionId: 's1.1', answerKey: 'key' } })))
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'error', error: 'sign_in_again', retryAfter: 0 }).mockResolvedValueOnce({ kind: 'accounts', answer })
  const { user } = await renderPage()
  await user.click(await screen.findByRole('button', SYNC))
  expect(await screen.findByText('You need to sign in to Northwind Bank again.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await waitFor(() => expect(runSession).toHaveBeenCalledTimes(2))
  expect(vi.mocked(runSession).mock.calls[1][0].period).toBeUndefined()
})

it('an account the bank has not named here yet is never shown by its id', async () => {
  const cards = [...source.cards, { ...source.cards[0], externalAccountId: '01S0qJK', externalName: '01S0qJK', state: 'unmapped', queuedCount: 2 }]
  const { queryClient } = await renderPage({ sources: [{ ...source, cards }] })
  expect(await screen.findByText('Everyday 1234')).toBeInTheDocument()
  expect(screen.getByText('Unnamed account 0qJK')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Map to account Unnamed account 0qJK' })).toBeEnabled()
  expect(screen.queryByText(/01S0qJK/)).toBeNull()
  const named = [{ externalAccountId: '01S0qJK', externalName: 'Savings', externalCurrency: 'EUR', state: 'unmapped', accountId: '' }]
  act(() => void queryClient.setQueryData(queryKeys.importExternalAccounts('s1', 's1.0'), named))
  expect(await screen.findByText('Savings')).toBeInTheDocument()
})

it('a bank that is signed out offers to sign in', async () => {
  vi.mocked(runSession).mockImplementation(async () => {
    server.use(...coreHandlers({ importSources: [source], importRuns: [run], importCredentialKey: await importKey() }))
    return { kind: 'accounts', answer }
  })
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's1', connectionId: 's1.1', answerKey: 'key' } })))
  const { user } = await renderPage({ sources: [{ ...source, connected: false, connectionId: 's1.1' }] })
  expect(await screen.findByText('You are signed out of Northwind Bank. Sign in to sync again.')).toBeInTheDocument()
  expect(screen.queryByRole('button', SYNC)).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByRole('button', SYNC)).toBeInTheDocument()
  expect(vi.mocked(runSession).mock.calls[0][0]).toMatchObject({ sourceId: 's1', connectionId: 's1.1', answerKey: 'key', period: undefined })
})

it('a new device asks for the passphrase once, then syncs', { timeout: 20_000 }, async () => {
  const { user } = await renderPage({ unlocked: false })
  expect(await screen.findByText('Enter your passphrase to use your bank connections on this device.')).toBeInTheDocument()
  expect(screen.queryByRole('button', SYNC)).toBeNull()
  await user.type(screen.getByLabelText('Your passphrase'), PASSPHRASE)
  await user.keyboard('{Enter}')
  expect(await screen.findByRole('button', SYNC, { timeout: 15_000 })).toBeEnabled()
})

it('names the service behind the bank', async () => {
  await renderPage({ sources: [{ ...source, via: 'Gather' }] })
  expect(await screen.findByText('via Gather')).toBeInTheDocument()
  cleanup()
  await renderPage({ sources: [{ ...source, bridge: 'ZenHub' }] })
  expect(await screen.findByText('via ZenHub')).toBeInTheDocument()
})

it('Sign out ends the connection for every device', async () => {
  let body: unknown
  sessionMarks.put('s1', { id: 'x', provider: 'ebridge:hub:northwind', connectionId: 's1.0', key: 'k', at: Date.now() })
  server.use(http.post('*/api/v1/import/sign-out-bridge', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { ...source, connected: false, connectionId: 's1.1' } } })
  }))
  const { user, queryClient } = await renderPage()
  await user.click(await screen.findByRole('button', { name: 'Sign out all devices' }))
  await user.click(await screen.findByRole('button', { name: 'Sign out' }))
  expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
  expect(body).toEqual({ sourceId: 's1' })
  expect(sessionMarks.get('s1')).toBeNull()
  expect(queryClient.getQueryData<{ connectionId: string }[]>(queryKeys.importSources)?.[0].connectionId).toBe('s1.1')
  expect(vi.mocked(trackEvent).mock.calls).toContainEqual([METRICS.BRIDGE_SIGN_OUT])
})

it('Disconnect removes the sign-in and leaves the page', async () => {
  server.use(http.post('*/api/v1/import/delete-source', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })))
  const { user, router, queryClient } = await renderPage()
  queryClient.setQueryData(queryKeys.bridgeServices, { items: [], links: [] })
  await user.click(await screen.findByRole('button', { name: 'Disconnect Northwind Bank' }))
  await user.click(await screen.findByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/institutions'))
  expect(sessionMarks.get('s1')).toBeNull()
  // the bank can be connected again at once
  expect(queryClient.getQueryState(queryKeys.bridgeServices)?.isInvalidated).toBe(true)
})

it('offline nothing starts', async () => {
  await renderPage()
  const sync = await screen.findByRole('button', SYNC)
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => onlineManager.setOnline(true))
  expect(sync).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Sign out all devices' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Disconnect Northwind Bank' })).toBeDisabled()
})

it('an address of nothing connected goes to the list', async () => {
  const { router } = await renderPage({ sources: [] })
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/institutions'))
})

it('offers the start date while a mapped account has brought nothing yet', async () => {
  const fresh = { ...source.cards[0], externalAccountId: 'a2', state: 'mapped', accountId: 'x', tapCount: 0 }
  await renderPage({ sources: [{ ...source, cards: [...source.cards, fresh] }] })
  expect(await screen.findByText('From')).toBeInTheDocument()
  expect(screen.queryByText(/^Syncs transactions since/)).not.toBeInTheDocument()
})

it('the result of the last sync stays in place during the next one', async () => {
  vi.mocked(runSession).mockReturnValue(new Promise(() => {}))
  const { user } = await renderPage()
  await screen.findByText('6 imported')
  const button = await screen.findByRole('button', SYNC)
  await waitFor(() => expect(button).toBeEnabled())
  await user.click(button)
  expect(await screen.findByRole('button', { name: 'Syncing…' })).toBeDisabled()
  expect(screen.getByText('6 imported')).toBeInTheDocument()
})
