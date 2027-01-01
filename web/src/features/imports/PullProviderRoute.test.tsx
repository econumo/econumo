import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { PersistQueryClientProvider } from '@tanstack/react-query-persist-client'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { IDBFactory } from 'fake-indexeddb'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { appRoutes } from '@/app/routes'
import { formatDateTime, parseUtcDateTime } from '@/lib/datetime'
import { backendHost } from '@/lib/config'
import { resetDbForTests } from '@/lib/db'
import { QUERY_CACHE_KEY, createPersistOptions, refreshRestoredQueries } from '@/lib/queryPersist'
import { createKey, encryptCredential } from '@/lib/importCrypto'
import type { ImportBridgeDto } from '@/api/dto/imports'
import { bridgeListFailed } from './bridgeGate'

// the bridge-list error row says what failed, whatever the server's message
const LIST_FAILED = 'The list of bank connections could not be refreshed.'

// the server's times are UTC, the page shows the reader's
const lastSynced = (utc: string) => `Last synced ${formatDateTime(parseUtcDateTime(utc))}`

vi.mock('@/features/imports/sidebarSync', () => ({ syncPullSourcesIfDue: vi.fn(async () => null) }))

const monobank: ImportBridgeDto = { provider: 'bridge:monobank', name: 'Monobank' }
const citybank: ImportBridgeDto = { provider: 'bridge:citybank', name: 'Citybank' }
const LONG_AGO = Date.now() - 60 * 60_000
const ACCESS_URL = 'https://u:p@mono-bridge.example/simplefin'
const bridgeSource = (over: Record<string, unknown> = {}) => ({
  id: 'sm', provider: 'bridge:monobank', name: 'Monobank', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '2026-09-05 08:00:00', credentialCiphertext: '', cards: [], ...over,
})

let bridgeRequests = 0

// held until the test releases it, so a state before the answer can be seen
function holdBridgeList(respond: () => Response) {
  let release: () => void = () => {}
  const released = new Promise<void>((r) => { release = r })
  const handler = http.get('*/api/v1/import/get-bridge-list', async () => {
    bridgeRequests += 1
    await released
    return respond()
  })
  return [release, handler] as const
}

const answer = (items: ImportBridgeDto[]) => () => HttpResponse.json({ success: true, message: '', data: { items } })
const failure = () => HttpResponse.json({ success: false, message: 'Bridges are down', code: 0, errors: {} }, { status: 500 })

function renderApp(path: string, { data = {}, seed, bridgeList }: { data?: Record<string, unknown>; seed?: (qc: QueryClient) => void; bridgeList?: ReturnType<typeof http.get> } = {}) {
  server.use(...coreHandlers(data))
  // added on its own so it comes before coreHandlers' answer
  server.use(bridgeList ?? http.get('*/api/v1/import/get-bridge-list', () => {
    bridgeRequests += 1
    return HttpResponse.json({ success: true, message: '', data: { items: (data.importBridges as unknown[]) ?? [] } })
  }))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
  seed?.(queryClient)
  const router = createMemoryRouter(appRoutes(), { initialEntries: [path] })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  return router
}

// a page load on the app's own persisted cache: a fresh client restores what the last one wrote
function renderPersisted(path: string, bridgeList: ReturnType<typeof http.get>) {
  server.use(...coreHandlers())
  server.use(bridgeList)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
  const router = createMemoryRouter(appRoutes(), { initialEntries: [path] })
  render(
    <PersistQueryClientProvider client={queryClient} persistOptions={createPersistOptions({ throttleTime: 0 })} onSuccess={() => refreshRestoredQueries(queryClient)}>
      <RouterProvider router={router} />
    </PersistQueryClientProvider>,
  )
  return { router, queryClient }
}

const restore = (items: ImportBridgeDto[], updatedAt = LONG_AGO) => (qc: QueryClient) =>
  qc.setQueryData(queryKeys.importBridges(backendHost()), items, { updatedAt })

// the app shell has a first-load overlay with the same words
const pageLoadingLines = () => screen.queryAllByText('Loading your data').filter((el) => !el.closest('[role=dialog]'))

const pageTitle = (name: string) => screen.findByRole('heading', { level: 1, name })

beforeEach(() => {
  bridgeRequests = 0
  localStorage.clear()
  localStorage.setItem('token', 'eco_ses_test')
  localStorage.setItem('sessionUserId', fixtureUser.id)
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn() }))
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
})

it('a restored list without the bridge waits for the refresh and redirects after a successful answer', async () => {
  const [release, bridgeList] = holdBridgeList(answer([citybank]))
  const router = renderApp('/settings/bridges/monobank', { seed: restore([citybank]), bridgeList })
  await waitFor(() => expect(pageLoadingLines()).toHaveLength(1))
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank')
  release()
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it('a restored list without the bridge shows the error with retry when the refresh fails, and stays', async () => {
  const [release, bridgeList] = holdBridgeList(failure)
  const router = renderApp('/settings/bridges/monobank', { seed: restore([citybank]), bridgeList })
  await waitFor(() => expect(pageLoadingLines()).toHaveLength(1))
  release()
  expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: 'Retry' })).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank')
})

it('a list cached within its stale time is still asked again before the page gives up on a bridge', async () => {
  const [release, bridgeList] = holdBridgeList(answer([citybank]))
  const router = renderApp('/settings/bridges/monobank', { seed: restore([citybank], Date.now()), bridgeList })
  await waitFor(() => expect(pageLoadingLines()).toHaveLength(1))
  await waitFor(() => expect(bridgeRequests).toBe(1))
  release()
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it("both bridges' pages render and switching between them carries nothing over", async () => {
  const router = renderApp('/settings/bridges/monobank', { data: { importBridges: [monobank, citybank], importSources: [] } })
  expect(await pageTitle('Monobank')).toBeInTheDocument()
  await userEvent.type(await screen.findByLabelText('Setup token'), 'mono-token')
  await router.navigate('/settings/bridges/citybank')
  expect(await pageTitle('Citybank')).toBeInTheDocument()
  expect(await screen.findByLabelText('Setup token')).toHaveValue('')
})

it('two connected bridges each show only their own account list', async () => {
  const wrapped = await createKey('pw')
  const urls = { m: 'https://u:p@m.example/simplefin', c: 'https://u:p@c.example/simplefin' }
  const sources = [
    bridgeSource({ credentialCiphertext: await encryptCredential(urls.m) }),
    bridgeSource({ id: 'sc', provider: 'bridge:citybank', name: 'Citybank', credentialCiphertext: await encryptCredential(urls.c) }),
  ]
  server.use(http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
    const { accessUrl } = (await request.json()) as { accessUrl: string }
    const name = accessUrl === urls.m ? 'Mono Checking' : 'City Savings'
    return HttpResponse.json({ success: true, message: '', data: { items: [
      { externalAccountId: `ACT-${name}`, externalName: name, externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' },
    ] } })
  }))
  const router = renderApp('/settings/bridges/monobank', {
    data: { importBridges: [monobank, citybank], importSources: sources, importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' } },
  })
  expect(await screen.findByText('Mono Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
  await router.navigate('/settings/bridges/citybank')
  expect(await screen.findByText('City Savings', {}, { timeout: 15_000 })).toBeInTheDocument()
  expect(screen.queryByText('Mono Checking')).toBeNull()
}, 30_000)

it('shows the loading state while the bridge list loads', async () => {
  const [release, bridgeList] = holdBridgeList(answer([monobank]))
  renderApp('/settings/bridges/monobank', { bridgeList })
  await waitFor(() => expect(pageLoadingLines()).toHaveLength(1))
  expect(screen.queryByLabelText('Setup token')).toBeNull()
  release()
  expect(await pageTitle('Monobank')).toBeInTheDocument()
})

it('offline with nothing cached shows the offline notice', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderApp('/settings/bridges/monobank')
  expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
})

it('offline with a cached list and source the page renders with its write controls disabled', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderApp('/settings/bridges/monobank', {
    seed: (qc) => {
      restore([monobank])(qc)
      qc.setQueryData(queryKeys.importSources, [bridgeSource({ credentialCiphertext: ciphertext })])
      qc.setQueryData(queryKeys.importCredentialKey, { ...wrapped, updatedAt: '2026-09-07 10:00:00' })
    },
  })
  expect(await screen.findByText(lastSynced('2026-09-05 08:00:00'))).toBeInTheDocument()
  // the shell's first-load overlay stays up offline and hides the page from the accessibility tree
  expect(screen.getByRole('button', { name: 'Sync now', hidden: true })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Reconnect', hidden: true })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Disconnect Monobank', hidden: true })).toBeDisabled()
  expect(screen.queryByTestId('offline-unavailable')).toBeNull()
})

it('an unknown bridge id goes back to Settings', async () => {
  const router = renderApp('/settings/bridges/nope', { data: { importBridges: [monobank] } })
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it('a restored bridge that the server no longer lists returns to Settings after the refetch', async () => {
  const [release, bridgeList] = holdBridgeList(answer([]))
  const router = renderApp('/settings/bridges/monobank', { seed: restore([monobank]), bridgeList })
  expect(await pageTitle('Monobank')).toBeInTheDocument()
  release()
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it('a restored bridge that the server renamed shows the new name after the refetch', async () => {
  const [release, bridgeList] = holdBridgeList(answer([{ provider: 'bridge:monobank', name: 'Mono Bank' }]))
  renderApp('/settings/bridges/monobank', { seed: restore([monobank]), bridgeList })
  expect(await pageTitle('Monobank')).toBeInTheDocument()
  release()
  expect(await pageTitle('Mono Bank')).toBeInTheDocument()
})

it('a failed bridge list offers retry and does not leave the page', async () => {
  const [release, bridgeList] = holdBridgeList(failure)
  const router = renderApp('/settings/bridges/monobank', { data: { importSources: [] }, seed: restore([monobank]), bridgeList })
  await userEvent.type(await screen.findByLabelText('Setup token'), 'mono-token')
  release()
  expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
  expect(screen.getByLabelText('Setup token')).toHaveValue('mono-token')
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank')
  server.use(http.get('*/api/v1/import/get-bridge-list', answer([monobank])))
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryByText(LIST_FAILED)).toBeNull())
  expect(screen.getByLabelText('Setup token')).toHaveValue('mono-token')
})

it('a list that ended with nothing and no error (its server address changed) counts as failed', () => {
  expect(bridgeListFailed({ data: undefined, fetchStatus: 'idle', isError: false })).toBe(true)
  expect(bridgeListFailed({ data: undefined, fetchStatus: 'fetching', isError: false })).toBe(false)
  expect(bridgeListFailed({ data: [], fetchStatus: 'idle', isError: false })).toBe(false)
  expect(bridgeListFailed({ data: [], fetchStatus: 'idle', isError: true })).toBe(true)
})

it('a bridge in a list cached within its stale time is asked again, and its page closes once the server drops it', async () => {
  const [release, bridgeList] = holdBridgeList(answer([]))
  const router = renderApp('/settings/bridges/monobank', { seed: restore([monobank], Date.now()), bridgeList })
  expect(await pageTitle('Monobank')).toBeInTheDocument()
  await waitFor(() => expect(bridgeRequests).toBe(1))
  release()
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it('after a page load the persisted list neither fails nor closes the page before the server answers', async () => {
  const { router: first } = renderPersisted('/settings', http.get('*/api/v1/import/get-bridge-list', answer([citybank])))
  await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('Citybank'), { timeout: 3000 })
  expect(first.state.location.pathname).toBe('/settings')
  cleanup()

  const [release, bridgeList] = holdBridgeList(answer([citybank]))
  const { router } = renderPersisted('/settings/bridges/monobank', bridgeList)
  await waitFor(() => expect(bridgeRequests).toBe(1))
  await waitFor(() => expect(pageLoadingLines()).toHaveLength(1))
  expect(screen.queryByText(LIST_FAILED)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Retry', hidden: true })).toBeNull()
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank')
  release()
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
})

it('a list that failed to refresh survives the next page loads: Automatic import keeps the rows and the page its title', async () => {
  const { queryClient } = renderPersisted('/settings/institutions', http.get('*/api/v1/import/get-bridge-list', answer([monobank])))
  expect(await screen.findByRole('link', { name: 'Monobank', hidden: true })).toBeInTheDocument()
  await waitFor(() => expect(localStorage.getItem(QUERY_CACHE_KEY) ?? '').toContain('Monobank'), { timeout: 3000 })
  server.use(http.get('*/api/v1/import/get-bridge-list', failure))
  await queryClient.refetchQueries({ queryKey: ['importBridges'] })
  expect(await screen.findByText(LIST_FAILED, {}, { timeout: 3000 })).toBeInTheDocument()
  // the snapshot written after the failure still holds the list
  const persistedList = () => (JSON.parse(localStorage.getItem(QUERY_CACHE_KEY) ?? '{}') as { clientState?: { queries: { queryKey: unknown[]; state: { errorUpdateCount: number; data?: unknown } }[] } })
    .clientState?.queries.find((q) => q.queryKey[0] === 'importBridges')?.state
  await waitFor(() => expect(persistedList()).toMatchObject({ errorUpdateCount: 1, data: [monobank] }), { timeout: 3000 })
  cleanup()

  const [release, bridgeList] = holdBridgeList(failure)
  renderPersisted('/settings/institutions', bridgeList)
  expect(await screen.findByRole('link', { name: 'Monobank', hidden: true })).toBeInTheDocument()
  await waitFor(() => expect(bridgeRequests).toBe(1))
  expect(screen.queryByRole('button', { name: 'Retry', hidden: true })).toBeNull()
  release()
  expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Retry', hidden: true })).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Monobank', hidden: true })).toHaveAttribute('href', '/settings/bridges/monobank')
  cleanup()

  bridgeRequests = 0
  const { router } = renderPersisted('/settings/bridges/monobank', http.get('*/api/v1/import/get-bridge-list', () => {
    bridgeRequests += 1
    return failure()
  }))
  expect(await screen.findByRole('heading', { level: 1, name: 'Monobank', hidden: true })).toBeInTheDocument()
  expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank')
})
