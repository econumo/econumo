import { act, render, screen, waitFor } from '@testing-library/react'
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
import { connectionStore } from './connectionStore'
import { InstitutionRoute } from './InstitutionPage'
import { runSession } from './runSession'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn(), warning: vi.fn() } }))
vi.mock('./runSession', async (importOriginal) => ({ ...(await importOriginal<typeof import('./runSession')>()), runSession: vi.fn() }))
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const source = {
  id: 's1', provider: 'ebridge:hub:northwind', name: 'Northwind Bank', status: 'active', createdAt: '2026-12-01 00:00:00',
  lastSyncedAt: '2026-12-22 09:12:00', lastRunStatus: 'completed', credentialCiphertext: '', connectionId: 's1.0', background: true, pendingEnabled: true,
  cards: [{ externalAccountId: 'a1', externalName: 'Everyday 1234', externalCurrency: 'EUR', state: 'ignored', accountId: '', queuedCount: 0, tapCount: 3, lastSeenAt: '' }],
}
const run = {
  id: 'r1', sourceId: 's1', provider: 'ebridge:hub:northwind', status: 'completed', trigger: 'manual', importedCount: 6, matchedCount: 0,
  amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0, errors: [], startedAt: '2026-12-22 09:12:00', finishedAt: '2026-12-22 09:12:02',
}
const answer = { kind: 'accounts' as const, ask: null, error: '' as const, retryAfter: 0, noAnswer: false, connection: 'c2', answerKey: '', accounts: [], run: null, pendingCount: 0 }
const SYNC = { name: 'Sync now' }

async function renderPage({ copy = true, path = '/settings/institutions/hub/northwind', sources = [source] as unknown[] } = {}) {
  if (copy) {
    await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l1', connection: 'c1' })
  }
  server.use(...coreHandlers({ importSources: sources, importRuns: [run] }))
  const router = createMemoryRouter(
    [
      { path: '/settings/institutions/:bridge/:service', element: <InstitutionRoute screen="page" /> },
      { path: '/settings/institutions/:bridge/:service/history', element: <InstitutionRoute screen="history" /> },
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
  expect(await screen.findByRole('link', { name: 'Import history' })).toHaveAttribute('href', '/settings/institutions/hub/northwind/history')
  expect(screen.getByRole('switch', { name: 'Show pending transactions' })).toBeChecked()
})

it('the history lists the runs of this connection only', async () => {
  await renderPage({ path: '/settings/institutions/hub/northwind/history' })
  expect(await screen.findByRole('link', { name: /Completed/ })).toHaveAttribute('href', '/settings/institutions/hub/northwind/history/r1')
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
  vi.mocked(runSession).mockResolvedValueOnce({ kind: 'error', error: 'sign_in_again', retryAfter: 0 }).mockResolvedValueOnce({ kind: 'accounts', answer })
  const { user } = await renderPage()
  await user.click(await screen.findByRole('button', SYNC))
  expect(await screen.findByText('You need to sign in to Northwind Bank again.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await waitFor(() => expect(runSession).toHaveBeenCalledTimes(2))
  expect(vi.mocked(runSession).mock.calls[1][0].period).toBeUndefined()
})

it('a device without the sign-in offers to sign in here', async () => {
  vi.mocked(runSession).mockImplementation(async () => {
    await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l2', connection: 'c2' })
    return { kind: 'accounts', answer }
  })
  const { user } = await renderPage({ copy: false })
  await user.click(await screen.findByRole('button', { name: 'Sign in on this device' }))
  expect(await screen.findByRole('button', SYNC)).toBeInTheDocument()
  expect(vi.mocked(runSession).mock.calls[0][0].period).toBeUndefined()
})

it('a sign-in of before "Sign out all devices" does not count', async () => {
  await renderPage({ sources: [{ ...source, connectionId: 's1.1' }] })
  expect(await screen.findByRole('button', { name: 'Sign in on this device' })).toBeInTheDocument()
})

it('Sign out all devices removes the sign-in here too', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/sign-out-bridge', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { item: { ...source, connectionId: 's1.1' } } })
  }))
  const { user, queryClient } = await renderPage()
  await user.click(await screen.findByRole('button', { name: 'Sign out all devices' }))
  await user.click(await screen.findByRole('button', { name: 'Sign out' }))
  expect(await screen.findByRole('button', { name: 'Sign in on this device' })).toBeInTheDocument()
  expect(body).toEqual({ sourceId: 's1' })
  expect(await connectionStore.get('s1')).toBeNull()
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
  expect(await connectionStore.get('s1')).toBeNull()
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
  const { router } = await renderPage({ copy: false, sources: [] })
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/institutions'))
})
