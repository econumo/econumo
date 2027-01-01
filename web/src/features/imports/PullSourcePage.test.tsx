import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { IDBFactory } from 'fake-indexeddb'
import { formatDateTime, parseUtcDateTime } from '@/lib/datetime'
import { resetDbForTests } from '@/lib/db'
import { http, HttpResponse, type RequestHandler } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { createKey, encryptCredential, forgetKey, loadStoredKey, prepareKey } from '@/lib/importCrypto'
import { bridgeDescriptor, simplefinDescriptor, type PullProviderDescriptor } from './providers'
import { credentialBinding } from './usePullCredential'
import { PullSourcePage } from './PullSourcePage'

// the server's times are UTC, the page shows the reader's
const lastSynced = (utc: string) => `Last synced ${formatDateTime(parseUtcDateTime(utc))}`

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn(), warning: vi.fn() } }))

const ACCESS_URL = 'https://u:p@bridge.example/simplefin'
const source = (over: Record<string, unknown> = {}) => ({
  id: 's2', provider: 'simplefin', name: 'SimpleFIN', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '', credentialCiphertext: '', cards: [], ...over,
})
const run = (over: Record<string, unknown> = {}) => ({
  id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'completed', trigger: 'manual',
  importedCount: 2, matchedCount: 1, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0,
  errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02', ...over,
})

const monobank = bridgeDescriptor({ provider: 'bridge:monobank', name: 'Monobank' })
const citybank = bridgeDescriptor({ provider: 'bridge:citybank', name: 'Citybank' })

// handlers override the core ones; retryDelay 0 keeps the key read's own bounded retries quick
function renderPage(data: Record<string, unknown>, descriptor: PullProviderDescriptor = simplefinDescriptor, handlers: RequestHandler[] = [], seed?: (queryClient: QueryClient) => void) {
  server.use(...coreHandlers(data))
  // a later use() is matched first
  server.use(...handlers)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
  seed?.(queryClient)
  const router = createMemoryRouter([{ path: descriptor.page, element: <PullSourcePage descriptor={descriptor} /> }], { initialEntries: [descriptor.page] })
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  return queryClient
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const refused = (message: string, status = 400) => HttpResponse.json({ success: false, message, code: status, errors: {} }, { status })

function deferred() {
  let resolve!: () => void
  const promise = new Promise<void>((res) => { resolve = res })
  return { promise, resolve }
}

// the server's source list follows what the test last put there, so a refetch after a sync
// does not bring back a ciphertext the test already replaced
function sourceList(get: () => unknown[]) {
  return http.get('*/api/v1/import/get-source-list', () => ok({ items: get() }))
}

// keys made on "another device": this one keeps what it held before
async function serverKeyFromAnotherDevice(passphrase: string) {
  const thisDevice = globalThis.indexedDB
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  const wrapped = await createKey(passphrase)
  globalThis.indexedDB = thisDevice
  resetDbForTests()
  return wrapped
}

// a {name} the call site forgot to fill renders literally
function expectNoPlaceholder() {
  expect(document.body.textContent).not.toContain('{name}')
}

function listByAccessUrl(names: Record<string, string>) {
  return http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
    const { accessUrl } = (await request.json()) as { accessUrl: string }
    const name = names[accessUrl]
    return HttpResponse.json({ success: true, message: '', data: { items: name ? [
      { externalAccountId: `ACT-${name}`, externalName: name, externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' },
    ] : [] } })
  })
}

// The default sync window depends on today; pin the date (only Date, so timers
// and userEvent keep running) so the expected "since" dates never drift.
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 11, 13, 12, 0, 0), shouldAdvanceTime: true })
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
})

afterEach(() => {
  vi.useRealTimers()
})

it('first connect: creates a key, claims the token, and stores only ciphertext', async () => {
  const posted: Record<string, unknown> = {}
  server.use(
    http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
      posted.key = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { ...(posted.key as object), updatedAt: '2026-09-07 10:00:00' } })
    }),
    http.post('*/api/v1/import/claim-setup-token', async ({ request }) => {
      posted.claim = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { accessUrl: ACCESS_URL } })
    }),
    http.post('*/api/v1/import/create-source', async ({ request }) => {
      posted.source = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { item: source({ credentialCiphertext: (posted.source as { credentialCiphertext: string }).credentialCiphertext }) } })
    }),
    http.post('*/api/v1/import/list-external-accounts', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
  )
  renderPage({ importSources: [] })
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
  await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
  await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
  await user.click(screen.getByRole('button', { name: 'Connect' }))
  await waitFor(() => expect(posted.source).toBeDefined(), { timeout: 15_000 })
  expect(posted.claim).toEqual({ setupToken: 'tok-1' })
  expect((posted.key as { kdf: string }).kdf).toContain('PBKDF2-SHA256')
  const src = posted.source as Record<string, string>
  expect(src.provider).toBe('simplefin')
  expect(src.credentialCiphertext).toMatch(/^v1:/)
  expect(JSON.stringify(posted)).not.toContain(ACCESS_URL)
  expect(await screen.findByRole('button', { name: 'Sync now' })).toBeInTheDocument()
  // before the first sync the date is a picker right away
  expect(screen.getByRole('button', { name: 'From' })).toBeInTheDocument()
}, 20_000)

it('the setup token help links to SimpleFIN Bridge in a new tab', async () => {
  renderPage({ importSources: [] })
  const link = await screen.findByRole('link', { name: 'SimpleFIN Bridge' })
  expect(link).toHaveAttribute('href', 'https://bridge.simplefin.org/')
  expect(link).toHaveAttribute('target', '_blank')
  expect(link.parentElement).toHaveTextContent('SimpleFIN Bridge → New connection → copy the setup token. A token can be used once.')
  expect(screen.getByText(/^Set up syncing through SimpleFIN Bridge\. Your SimpleFIN credentials/)).toBeInTheDocument()
  expect(screen.getAllByText(/^Econumo is not affiliated with SimpleFIN\./)).toHaveLength(1)
  expect(screen.getByLabelText('Setup token')).toHaveAttribute('placeholder', 'aHR0cHM6Ly9…')
  expectNoPlaceholder()
})

it('locked device: wrong passphrase is rejected, right one unlocks and lists bridge accounts', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  globalThis.indexedDB = new IDBFactory()  // "another device": server has the key, this one does not
  resetDbForTests()
  let listBody: unknown
  server.use(http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
    listBody = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { items: [
      { externalAccountId: 'ACT-CHK', externalName: 'Checking', externalCurrency: 'USD', balance: '100', orgName: 'Bank', state: 'unmapped', accountId: '' },
    ] } })
  }))
  renderPage({ importSources: [source({ credentialCiphertext: ciphertext })], importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' } })
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Passphrase'), 'nope')
  await user.click(screen.getByRole('button', { name: 'Unlock' }))
  expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Wrong passphrase.')
  expect(screen.getByText('Enter your passphrase to use SimpleFIN on this device.')).toBeInTheDocument()
  expectNoPlaceholder()
  await user.clear(screen.getByLabelText('Passphrase'))
  await user.type(screen.getByLabelText('Passphrase'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Unlock' }))
  expect(await screen.findByText('Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
  expect(listBody).toEqual({ sourceId: 's2', accessUrl: ACCESS_URL })
}, 40_000)

it('stale device: a key reset elsewhere asks for the new passphrase instead of a reconnect', async () => {
  await createKey('old')  // this device unlocked under the previous passphrase
  const thisDevice = globalThis.indexedDB
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  const replacement = await createKey('new')  // ...then another device reset the key
  const ciphertext = await encryptCredential(ACCESS_URL)
  globalThis.indexedDB = thisDevice
  resetDbForTests()
  renderPage({ importSources: [source({ credentialCiphertext: ciphertext })], importCredentialKey: { ...replacement, updatedAt: '2026-09-08 10:00:00' } })
  expect(await screen.findByText('Your passphrase was changed on another device. Enter the new passphrase to keep using SimpleFIN here.')).toBeInTheDocument()
  expectNoPlaceholder()
  expect(screen.queryByPlaceholderText('aHR0cHM6Ly9…')).not.toBeInTheDocument()
  const user = userEvent.setup()
  await user.type(screen.getByLabelText('Passphrase'), 'new')
  await user.click(screen.getByRole('button', { name: 'Unlock' }))
  expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
}, 40_000)

it('unlocked device: Sync now posts the decrypted access URL and shows the run summary', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  let syncBody: unknown
  server.use(
    http.post('*/api/v1/import/list-external-accounts', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
    http.post('*/api/v1/import/sync-source', async ({ request }) => {
      syncBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { run: run({ status: 'partial', failedCount: 1, errors: [{ externalAccountId: 'ACT-SAV', message: 'unsupported currency' }] }), accounts: [] } })
    }),
  )
  renderPage({
    importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  })
  // register AFTER renderPage's own coreHandlers() call so this overrides its
  // default empty run list (msw resolves the most recently added handler first)
  server.use(http.get('*/api/v1/import/get-run-list', () => HttpResponse.json({ success: true, message: '', data: { items: [
    run({ status: 'partial', failedCount: 1, errors: [{ externalAccountId: 'ACT-SAV', message: 'unsupported currency' }] }),
  ] } })))
  const user = userEvent.setup()
  expect(await screen.findByText(lastSynced('2026-09-05 08:00:00'))).toBeInTheDocument()
  // after a first sync the window is the default one, shown as text; Change opens the picker
  expect(screen.getByText(/Syncs transactions since 2026-09-02/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'From' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Change' }))
  expect(screen.getByRole('button', { name: 'From' })).toHaveTextContent('2026-09-02')
  const syncButton = await screen.findByRole('button', { name: 'Sync now' })
  // the button stays disabled until the stored credential is decrypted, which
  // finishes after first paint; a click before that is a no-op
  await waitFor(() => expect(syncButton).toBeEnabled())
  await user.click(syncButton)
  await waitFor(() => expect(syncBody).toEqual({ sourceId: 's2', accessUrl: ACCESS_URL, startDate: '2026-09-02' }))
  expect(await screen.findByText('Completed with errors')).toBeInTheDocument()
  expect(screen.getByText(/Unnamed account -SAV: unsupported currency/)).toBeInTheDocument()
})

it('a sync with warnings that stored holds warns, and says what it brought', async () => {
  const { toast } = await import('sonner')
  vi.mocked(toast.warning).mockClear()
  vi.mocked(toast.success).mockClear()
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  server.use(
    http.post('*/api/v1/import/list-external-accounts', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
    http.post('*/api/v1/import/sync-source', () =>
      HttpResponse.json({ success: true, message: '', data: { run: run({ status: 'partial', failedCount: 1 }), accounts: [], pendingCount: 3 } })),
  )
  renderPage({
    importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  })
  const syncButton = await screen.findByRole('button', { name: 'Sync now' })
  await waitFor(() => expect(syncButton).toBeEnabled())
  await userEvent.setup().click(syncButton)
  await waitFor(() => expect(toast.warning).toHaveBeenCalledTimes(1))
  expect(vi.mocked(toast.warning).mock.calls[0][0]).toMatch(/3 pending/)
  expect(toast.success).not.toHaveBeenCalled()
}, 20_000)

it('a failed sync keeps the sync window where it was', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  server.use(
    http.post('*/api/v1/import/list-external-accounts', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
    http.post('*/api/v1/import/sync-source', () =>
      HttpResponse.json({ success: true, message: '', data: { run: run({ status: 'failed', finishedAt: '2026-09-07 10:00:02' }), accounts: [] } })),
  )
  renderPage({
    importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  })
  const user = userEvent.setup()
  const syncButton = await screen.findByRole('button', { name: 'Sync now' })
  await waitFor(() => expect(syncButton).toBeEnabled())
  await user.click(syncButton)
  await waitFor(() => expect(syncButton).toBeEnabled())
  // the failed run finished on 09-07; the window still starts 3 days before the last good sync
  expect(screen.getByText(/Syncs transactions since 2026-09-02/)).toBeInTheDocument()
}, 20_000)

it('connected page: Reconnect can be cancelled, Disconnect asks first and a refusal says so', async () => {
  const { toast } = await import('sonner')
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  let deleted = 0
  server.use(
    http.post('*/api/v1/import/list-external-accounts', () => HttpResponse.json({ success: true, message: '', data: { items: [] } })),
    http.post('*/api/v1/import/delete-source', () => {
      deleted += 1
      return HttpResponse.json({ success: false, message: 'Source not found', code: 400, errors: {} }, { status: 400 })
    }),
  )
  renderPage({
    importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  })
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Reconnect' }))
  expect(screen.getByLabelText('Setup token')).toBeInTheDocument()
  expect(screen.getByText(/^Paste a new setup token from SimpleFIN Bridge\./)).toBeInTheDocument()
  expectNoPlaceholder()
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(await screen.findByRole('button', { name: 'Sync now' })).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Disconnect SimpleFIN' }))
  expect(screen.getByText('Disconnect SimpleFIN?')).toBeInTheDocument()
  expect(screen.getByText('Account links, import history and items waiting for review for SimpleFIN will be removed. Transactions already in Econumo stay, but lose their import details.')).toBeInTheDocument()
  expect(screen.getByText('SimpleFIN has not reported any accounts yet.')).toBeInTheDocument()
  expectNoPlaceholder()
  expect(deleted).toBe(0)
  await user.click(screen.getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Source not found'))
  expect(deleted).toBe(1)
}, 20_000)

it('on a plain-http page it explains that SimpleFIN needs https instead of showing the form', async () => {
  Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  onTestFinished(() => { Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true }) })
  renderPage({ importSources: [], importCredentialKey: null, importRuns: [] })
  expect(await screen.findByRole('alert')).toHaveTextContent('SimpleFIN needs Econumo opened over https (or on localhost): the browser only encrypts your SimpleFIN credentials on a secure page.')
  expect(screen.getByRole('heading', { level: 1, name: 'SimpleFIN (legacy)' })).toBeInTheDocument()
  expectNoPlaceholder()
  expect(screen.queryByLabelText('Setup token')).not.toBeInTheDocument()
})

it('a SimpleFIN source keeps its stored name in the heading', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  server.use(listByAccessUrl({}))
  renderPage({ importSources: [source({ name: 'Bank 2', credentialCiphertext: ciphertext })], importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' } })
  expect(await screen.findByRole('heading', { level: 2, name: 'Bank 2' })).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 1, name: 'SimpleFIN (legacy)' })).toBeInTheDocument()
})

it('a bridge source is headed by the bridge name it has now', async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  server.use(listByAccessUrl({}))
  renderPage({
    importSources: [source({ id: 'sm', provider: 'bridge:monobank', name: 'Mono old', credentialCiphertext: ciphertext })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
  }, monobank)
  expect(await screen.findByRole('heading', { level: 2, name: 'Monobank' })).toBeInTheDocument()
  expect(screen.queryByText('Mono old')).toBeNull()
})

it("a bridge page shows the bridge's name in every text and the bridge token help", async () => {
  Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  onTestFinished(() => { Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true }) })
  renderPage({ importSources: [], importCredentialKey: null, importRuns: [] }, monobank)
  expect(await screen.findByRole('alert')).toHaveTextContent('Monobank needs Econumo opened over https (or on localhost): the browser only encrypts your Monobank credentials on a secure page.')
  expectNoPlaceholder()
  cleanup()
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })

  renderPage({ importSources: [] }, monobank)
  expect(await screen.findByLabelText('Setup token')).toBeInTheDocument()
  expect(screen.getByRole('heading', { level: 1, name: 'Monobank' })).toBeInTheDocument()
  expect(screen.getByText(/^Set up syncing through Monobank Bridge\. Your Monobank credentials/)).toBeInTheDocument()
  expect(screen.getByText('Paste the token set for Monobank. If someone else runs it, ask them for the token.')).toBeInTheDocument()
  // a bridge takes a bare token, not SimpleFIN's Base64 setup token
  expect(screen.getByLabelText('Setup token')).not.toHaveAttribute('placeholder')
  expect(screen.getByText(/^Econumo is not affiliated with Monobank\. Monobank Bridge is a third-party service/)).toBeInTheDocument()
  expect(screen.queryAllByRole('link').map((a) => new URL(a.getAttribute('href') ?? '', window.location.href).host)).not.toContain('bridge.simplefin.org')
  expect(document.body.textContent).not.toContain('SimpleFIN')
  expectNoPlaceholder()
  cleanup()

  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  server.use(listByAccessUrl({}))
  const connected = { importSources: [source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: ciphertext })], importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' }, importRuns: [] }
  renderPage(connected, monobank)
  const user = userEvent.setup()
  expect(await screen.findByText('Monobank has not reported any accounts yet.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Disconnect Monobank' }))
  expect(screen.getByText('Disconnect Monobank?')).toBeInTheDocument()
  expect(screen.getByText(/^Account links, import history and items waiting for review for Monobank will be removed\./)).toBeInTheDocument()
  expectNoPlaceholder()
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  await user.click(screen.getByRole('button', { name: 'Reconnect' }))
  expect(screen.getByText(/^Paste a new setup token from Monobank Bridge\./)).toBeInTheDocument()
  expect(document.body.textContent).not.toContain('SimpleFIN')
  expectNoPlaceholder()
  cleanup()

  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  renderPage(connected, monobank)
  expect(await screen.findByText('Enter your passphrase to use Monobank on this device.')).toBeInTheDocument()
  expectNoPlaceholder()
}, 30_000)

it('a bridge connect claims and saves under its own provider', async () => {
  const SAVED_URL = 'https://u:p@mono-bridge.example/simplefin'
  const posted: Record<string, unknown> = {}
  server.use(
    http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
      posted.key = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { ...(posted.key as object), updatedAt: '2026-09-07 10:00:00' } })
    }),
    http.post('*/api/v1/import/claim-setup-token', async ({ request }) => {
      posted.claim = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { accessUrl: ACCESS_URL } })
    }),
    // what the server acknowledged, not what the form posted, is where the page reads the URL from
    http.post('*/api/v1/import/create-source', async ({ request }) => {
      posted.source = await request.json()
      const saved = await encryptCredential(SAVED_URL)
      return HttpResponse.json({ success: true, message: '', data: { item: source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: saved }) } })
    }),
    http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
      posted.list = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  renderPage({ importSources: [] }, monobank)
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
  await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
  await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
  await user.click(screen.getByRole('button', { name: 'Connect' }))
  await waitFor(() => expect(posted.list).toBeDefined(), { timeout: 15_000 })
  expect(posted.claim).toEqual({ setupToken: 'tok-1', provider: 'bridge:monobank' })
  const src = posted.source as Record<string, string>
  expect(src.provider).toBe('bridge:monobank')
  expect(src.name).toBe('Monobank')
  expect(posted.list).toEqual({ sourceId: 'sm', accessUrl: SAVED_URL })
}, 20_000)

it('one unlock serves SimpleFIN and two bridges', async () => {
  const urls = { s: 'https://u:p@s.example/simplefin', m: 'https://u:p@m.example/simplefin', c: 'https://u:p@c.example/simplefin' }
  const wrapped = await createKey('pw')
  const sources = [
    source({ credentialCiphertext: await encryptCredential(urls.s) }),
    source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: await encryptCredential(urls.m) }),
    source({ id: 'sc', provider: 'bridge:citybank', name: 'Citybank', credentialCiphertext: await encryptCredential(urls.c) }),
  ]
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  server.use(listByAccessUrl({ [urls.s]: 'Simple Checking', [urls.m]: 'Mono Checking', [urls.c]: 'City Checking' }))
  const data = { importSources: sources, importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' }, importRuns: [] }
  renderPage(data)
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Passphrase'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Unlock' }))
  expect(await screen.findByText('Simple Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
  cleanup()

  renderPage(data, monobank)
  expect(await screen.findByText('Mono Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
  expect(screen.queryByLabelText('Passphrase')).toBeNull()
  expect(screen.queryByText('Simple Checking')).toBeNull()
  cleanup()

  renderPage(data, citybank)
  expect(await screen.findByText('City Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
  expect(screen.queryByLabelText('Passphrase')).toBeNull()
}, 40_000)

it('a reconnect reads the access URL from the source the server saved', async () => {
  const NEW_URL = 'https://u:p@bridge.example/simplefin-new'
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  const listed: string[] = []
  let syncBody: unknown
  server.use(
    http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
      listed.push(((await request.json()) as { accessUrl: string }).accessUrl)
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
    http.post('*/api/v1/import/claim-setup-token', () => HttpResponse.json({ success: true, message: '', data: { accessUrl: 'https://u:p@claimed.example/simplefin' } })),
    http.post('*/api/v1/import/create-source', async () =>
      HttpResponse.json({ success: true, message: '', data: { item: source({ credentialCiphertext: await encryptCredential(NEW_URL), lastSyncedAt: '2026-09-05 08:00:00' }) } })),
    http.post('*/api/v1/import/sync-source', async ({ request }) => {
      syncBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { run: run(), accounts: [] } })
    }),
  )
  renderPage({
    importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  })
  const user = userEvent.setup()
  await waitFor(() => expect(listed).toEqual([ACCESS_URL]))
  await user.click(await screen.findByRole('button', { name: 'Reconnect' }))
  await user.type(screen.getByLabelText('Setup token'), 'tok-2')
  await user.click(screen.getByRole('button', { name: 'Reconnect' }))
  await waitFor(() => expect(listed.at(-1)).toBe(NEW_URL), { timeout: 15_000 })
  const syncButton = await screen.findByRole('button', { name: 'Sync now' })
  await waitFor(() => expect(syncButton).toBeEnabled())
  await user.click(syncButton)
  await waitFor(() => expect(syncBody).toMatchObject({ sourceId: 's2', accessUrl: NEW_URL }))
}, 20_000)

it('a bridge named SimpleFIN keeps its own page and source', async () => {
  const lookalike = bridgeDescriptor({ provider: 'bridge:simplefin', name: 'SimpleFIN' })
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  const synced: string[] = []
  server.use(
    listByAccessUrl({}),
    http.post('*/api/v1/import/sync-source', async ({ request }) => {
      synced.push(((await request.json()) as { sourceId: string }).sourceId)
      return HttpResponse.json({ success: true, message: '', data: { run: run(), accounts: [] } })
    }),
  )
  const data = {
    importSources: [
      source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' }),
      source({ id: 's3', provider: 'bridge:simplefin', name: 'SimpleFIN', credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-06 08:00:00' }),
    ],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  }
  const user = userEvent.setup()
  for (const [descriptor, day, id] of [[simplefinDescriptor, '2026-09-05', 's2'], [lookalike, '2026-09-06', 's3']] as const) {
    renderPage(data, descriptor)
    expect(await screen.findByText(lastSynced(`${day} 08:00:00`))).toBeInTheDocument()
    const syncButton = screen.getByRole('button', { name: 'Sync now' })
    await waitFor(() => expect(syncButton).toBeEnabled())
    await user.click(syncButton)
    await waitFor(() => expect(synced.at(-1)).toBe(id))
    cleanup()
  }
  expect(synced).toEqual(['s2', 's3'])
}, 20_000)

describe('offline', () => {
  function renderCached(seed: (qc: QueryClient) => void) {
    onlineManager.setOnline(false)
    onTestFinished(() => onlineManager.setOnline(true))
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    seed(queryClient)
    const router = createMemoryRouter([{ path: '/settings/simplefin', element: <PullSourcePage descriptor={simplefinDescriptor} /> }], { initialEntries: ['/settings/simplefin'] })
    render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  }

  it('with the source and key cached, reading the device key never flashes the offline state', async () => {
    const wrapped = await createKey('pw')
    const ciphertext = await encryptCredential(ACCESS_URL)
    renderCached((qc) => {
      qc.setQueryData(queryKeys.importSources, [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })])
      qc.setQueryData(queryKeys.importCredentialKey, { ...wrapped, updatedAt: '2026-09-07 10:00:00' })
    })
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
    expect(screen.getByText('Loading your data')).toBeInTheDocument()
    expect(await screen.findByText(lastSynced('2026-09-05 08:00:00'))).toBeInTheDocument()
    expect(screen.queryByTestId('offline-unavailable')).toBeNull()
  })

  it('with nothing cached, it says the page is not available offline', async () => {
    renderCached(() => {})
    expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
  })

  it('with the sources cached but the remote key never loaded, it says so', async () => {
    renderCached((qc) => {
      qc.setQueryData(queryKeys.importSources, [source({ credentialCiphertext: 'v1:x' })])
    })
    expect(await screen.findByTestId('offline-unavailable')).toBeInTheDocument()
  })
})

describe('key and credential safety', () => {
  const NEW_URL = 'https://u:p@bridge.example/simplefin-new'
  const account = (name: string) => ({ externalAccountId: `ACT-${name}`, externalName: name, externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' })

  it('a failed key read offers retry and no passphrase fields', async () => {
    let fail = true
    renderPage({ importSources: [] }, simplefinDescriptor, [
      http.get('*/api/v1/import/get-credential-key', () => (fail ? refused('Key read failed', 500) : ok({ wrappedDataKey: '', kdf: '', updatedAt: '' }))),
    ])
    expect(await screen.findByRole('alert')).toHaveTextContent('Key read failed')
    expect(screen.queryByLabelText('Setup token')).toBeNull()
    expect(screen.queryByLabelText('Passphrase')).toBeNull()
    fail = false
    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByLabelText('Repeat passphrase')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('a source under an old key shows the reconnect form', async () => {
    await createKey('old')
    const ciphertext = await encryptCredential(ACCESS_URL)
    const current = await createKey('new')  // this device holds the new key; the source is still under the old one
    renderPage({ importSources: [source({ credentialCiphertext: ciphertext })], importCredentialKey: { ...current, updatedAt: '2026-09-08 10:00:00' } })
    expect(await screen.findByText(/^Paste a new setup token from SimpleFIN Bridge\./, {}, { timeout: 15_000 })).toBeInTheDocument()
    expect(screen.getByLabelText('Setup token')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
  }, 20_000)

  it('a source under an old key can be disconnected from the reconnect form', async () => {
    await createKey('old')
    const ciphertext = await encryptCredential(ACCESS_URL)
    const current = await createKey('new')
    let items: unknown[] = [source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: ciphertext })]
    const deleted: unknown[] = []
    renderPage({ importCredentialKey: { ...current, updatedAt: '2026-09-08 10:00:00' } }, monobank, [
      sourceList(() => items),
      http.post('*/api/v1/import/delete-source', async ({ request }) => {
        deleted.push(await request.json())
        items = []
        return ok({ items })
      }),
    ])
    const user = userEvent.setup()
    expect(await screen.findByLabelText('Setup token', {}, { timeout: 15_000 })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Disconnect Monobank' }))
    expect(screen.getByText('Disconnect Monobank?')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Disconnect' }))
    await waitFor(() => expect(deleted).toEqual([{ id: 'sm' }]))
    // the first-connect form: no reconnect wording left
    expect(await screen.findByRole('button', { name: 'Connect' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Disconnect Monobank' })).toBeNull()
  }, 20_000)

  it('offline the reconnect form\'s Disconnect is disabled', async () => {
    await createKey('old')
    const ciphertext = await encryptCredential(ACCESS_URL)
    const current = await createKey('new')
    renderPage({ importSources: [source({ credentialCiphertext: ciphertext })], importCredentialKey: { ...current, updatedAt: '2026-09-08 10:00:00' } })
    // the connected view shows its own Disconnect until the decrypt fails
    expect(await screen.findByLabelText('Setup token', {}, { timeout: 15_000 })).toBeInTheDocument()
    const button = screen.getByRole('button', { name: 'Disconnect SimpleFIN' })
    expect(button).toBeEnabled()
    onlineManager.setOnline(false)
    onTestFinished(() => onlineManager.setOnline(true))
    await waitFor(() => expect(button).toBeDisabled())
  }, 20_000)

  it('a provider with a site links to it by the provider\'s own name', async () => {
    renderPage({ importSources: [] }, { ...monobank, site: 'https://bridge.example/' })
    const link = await screen.findByRole('link', { name: 'Monobank Bridge' })
    expect(link).toHaveAttribute('href', 'https://bridge.example/')
    expect(screen.queryByText(/SimpleFIN/)).toBeNull()
  })

  it('a first connect goes straight to the account list', async () => {
    const listed: string[] = []
    renderPage({ importSources: [] }, simplefinDescriptor, [
      http.post('*/api/v1/import/set-credential-key', async ({ request }) => ok({ ...((await request.json()) as object), updatedAt: '2026-09-07 10:00:00' })),
      http.post('*/api/v1/import/claim-setup-token', () => ok({ accessUrl: ACCESS_URL })),
      http.post('*/api/v1/import/create-source', async ({ request }) =>
        ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })),
      http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
        listed.push(((await request.json()) as { accessUrl: string }).accessUrl)
        return ok({ items: [account('Checking')] })
      }),
    ])
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
    await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByText('Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
    expect(listed).toEqual([ACCESS_URL])
    expect(screen.queryByRole('button', { name: 'Unlock' })).toBeNull()
  }, 20_000)

  it('connect claims before replacing the key', async () => {
    const old = await createKey('old')
    const serverKey = await serverKeyFromAnotherDevice('pw')
    let keySaves = 0
    renderPage({ importSources: [], importCredentialKey: { ...serverKey, updatedAt: '2026-09-07 10:00:00' } }, simplefinDescriptor, [
      http.post('*/api/v1/import/set-credential-key', () => {
        keySaves += 1
        return refused('unexpected')
      }),
      http.post('*/api/v1/import/claim-setup-token', () => refused('Setup token rejected', 403)),
    ])
    const user = userEvent.setup()
    await user.click(await screen.findByRole('checkbox'))
    await user.type(screen.getByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
    await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Set new passphrase and connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Setup token rejected')
    expect(keySaves).toBe(0)
    expect((await loadStoredKey())?.tag).toBe(old.wrappedDataKey)
  }, 20_000)

  it('a wrong passphrase does not spend the setup token', async () => {
    const serverKey = await serverKeyFromAnotherDevice('pw')
    let claims = 0
    renderPage({ importSources: [], importCredentialKey: { ...serverKey, updatedAt: '2026-09-07 10:00:00' } }, simplefinDescriptor, [
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
    ])
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Your passphrase'), 'not the passphrase')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Wrong passphrase.')
    expect(claims).toBe(0)
  }, 20_000)

  // an unlocked device connecting one more provider: only the token is asked
  async function unlockedConnect(handlers: RequestHandler[]) {
    const wrapped = await createKey('pw')
    renderPage({ importSources: [], importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' } }, simplefinDescriptor, [
      http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [] })),
      ...handlers,
    ])
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
    expect(screen.queryByLabelText('Your passphrase')).toBeNull()
    return user
  }

  function saveFailingOnce(counter: { creates: number }) {
    return http.post('*/api/v1/import/create-source', async ({ request }) => {
      counter.creates += 1
      if (counter.creates === 1) {
        return refused('Save failed')
      }
      return ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })
    })
  }

  it('a claimed access URL survives a failed save', async () => {
    const claims: unknown[] = []
    const counter = { creates: 0 }
    const user = await unlockedConnect([
      http.post('*/api/v1/import/claim-setup-token', async ({ request }) => {
        claims.push(await request.json())
        return ok({ accessUrl: ACCESS_URL })
      }),
      saveFailingOnce(counter),
    ])
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Save failed')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' })).toBeInTheDocument()
    expect(counter.creates).toBe(2)
    expect(claims).toEqual([{ setupToken: 'tok-1' }])
  })

  it('changing the token after a failed save claims again', async () => {
    const claims: unknown[] = []
    const counter = { creates: 0 }
    const user = await unlockedConnect([
      http.post('*/api/v1/import/claim-setup-token', async ({ request }) => {
        claims.push(await request.json())
        return ok({ accessUrl: ACCESS_URL })
      }),
      saveFailingOnce(counter),
    ])
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Save failed')
    await user.clear(screen.getByLabelText('Setup token'))
    await user.type(screen.getByLabelText('Setup token'), 'tok-2')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' })).toBeInTheDocument()
    expect(claims).toEqual([{ setupToken: 'tok-1' }, { setupToken: 'tok-2' }])
  })

  async function firstConnect(handlers: RequestHandler[]) {
    renderPage({ importSources: [] }, simplefinDescriptor, [
      http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [] })),
      ...handlers,
    ])
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
    await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
    return user
  }

  it('a failed key save is retried with the same key', async () => {
    const keys: { wrappedDataKey: string }[] = []
    let claims = 0
    const user = await firstConnect([
      http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
        const body = (await request.json()) as { wrappedDataKey: string }
        keys.push(body)
        return keys.length === 1 ? refused('Key save failed') : ok({ ...body, updatedAt: '2026-09-07 10:00:00' })
      }),
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
      http.post('*/api/v1/import/create-source', async ({ request }) =>
        ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })),
    ])
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Key save failed')
    expect(await loadStoredKey()).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
    expect(keys).toHaveLength(2)
    expect(keys[1].wrappedDataKey).toBe(keys[0].wrappedDataKey)
    expect(claims).toBe(1)
    expect((await loadStoredKey())?.tag).toBe(keys[0].wrappedDataKey)
  }, 30_000)

  it('a passphrase set on another device meanwhile is asked for, and the claimed token is kept', async () => {
    let claims = 0
    let theirs: unknown = { wrappedDataKey: '' }
    const { wrapped } = await prepareKey('their passphrase')
    const user = await firstConnect([
      http.get('*/api/v1/import/get-credential-key', () => ok(theirs)),
      http.post('*/api/v1/import/set-credential-key', () => {
        theirs = { ...wrapped, revision: 1, updatedAt: '2026-09-07 10:00:00' }
        return refused('Changed')
      }),
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
      http.post('*/api/v1/import/create-source', async ({ request }) =>
        ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })),
    ])
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('set or changed on another device')
    await user.type(await screen.findByLabelText('Your passphrase'), 'their passphrase')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
    expect(claims).toBe(1)
  }, 30_000)

  it('a failed save after a new key does not rotate the key again', async () => {
    let keySaves = 0
    const counter = { creates: 0 }
    const user = await firstConnect([
      http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
        keySaves += 1
        return ok({ ...((await request.json()) as object), updatedAt: '2026-09-07 10:00:00' })
      }),
      http.post('*/api/v1/import/claim-setup-token', () => ok({ accessUrl: ACCESS_URL })),
      saveFailingOnce(counter),
    ])
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Save failed')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
    expect(counter.creates).toBe(2)
    expect(keySaves).toBe(1)
  }, 30_000)

  it('an account list that arrives after a reconnect is not shown', async () => {
    const wrapped = await createKey('pw')
    const ciphertext = await encryptCredential(ACCESS_URL)
    const held = deferred()
    let oldDelivered = false
    let saved: string | undefined
    const queryClient = renderPage({
      importSources: [source({ credentialCiphertext: ciphertext, lastSyncedAt: '2026-09-05 08:00:00' })],
      importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
      importRuns: [],
    }, simplefinDescriptor, [
      http.post('*/api/v1/import/list-external-accounts', async ({ request }) => {
        const { accessUrl } = (await request.json()) as { accessUrl: string }
        if (accessUrl === ACCESS_URL) {
          await held.promise
          oldDelivered = true
          return ok({ items: [account('Old Checking')] })
        }
        return ok({ items: [account('New Checking')] })
      }),
      http.post('*/api/v1/import/claim-setup-token', () => ok({ accessUrl: 'https://u:p@claimed.example/simplefin' })),
      http.post('*/api/v1/import/create-source', async () => {
        saved = await encryptCredential(NEW_URL)
        return ok({ item: source({ credentialCiphertext: saved, lastSyncedAt: '2026-09-05 08:00:00' }) })
      }),
    ])
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Reconnect' }))
    await user.type(screen.getByLabelText('Setup token'), 'tok-2')
    await user.click(screen.getByRole('button', { name: 'Reconnect' }))
    expect(await screen.findByText('New Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
    // the reconnect removed the old credential's list, the held request's query with it: its
    // answer has no query to land in, and the page reads only the new credential's list
    const lists = () => queryClient.getQueryCache().findAll({ queryKey: ['importExternalAccounts', 's2'] })
    expect(lists().map((q) => q.queryKey[2])).toEqual([credentialBinding({ credentialCiphertext: saved! }, wrapped.wrappedDataKey)])
    held.resolve()
    await waitFor(() => expect(oldDelivered).toBe(true))
    expect(lists().map((q) => q.state.data)).toEqual([[account('New Checking')]])
    expect(screen.queryByText('Old Checking')).toBeNull()
    expect(screen.getByText('New Checking')).toBeInTheDocument()
  }, 20_000)

  it('a sync that finishes after a reconnect does not put the old accounts back', async () => {
    const wrapped = await createKey('pw')
    const oldCiphertext = await encryptCredential(ACCESS_URL)
    let sources = [source({ credentialCiphertext: oldCiphertext, lastSyncedAt: '2026-09-05 08:00:00' })]
    const held = deferred()
    let synced = false
    const queryClient = renderPage({ importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' }, importRuns: [] }, simplefinDescriptor, [
      sourceList(() => sources),
      listByAccessUrl({ [ACCESS_URL]: 'Old Checking', [NEW_URL]: 'New Checking' }),
      http.post('*/api/v1/import/sync-source', async () => {
        await held.promise
        synced = true
        return ok({ run: run(), accounts: [account('Old Checking')] })
      }),
    ])
    const user = userEvent.setup()
    expect(await screen.findByText('Old Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
    const syncButton = screen.getByRole('button', { name: 'Sync now' })
    await waitFor(() => expect(syncButton).toBeEnabled())
    const { toast } = await import('sonner')
    vi.mocked(toast.success).mockClear()
    await user.click(syncButton)
    expect(await screen.findByRole('button', { name: 'Syncing…' })).toBeInTheDocument()
    sources = [source({ credentialCiphertext: await encryptCredential(NEW_URL), lastSyncedAt: '2026-09-05 08:00:00' })]
    queryClient.setQueryData(queryKeys.importSources, sources)
    expect(await screen.findByText('New Checking', {}, { timeout: 15_000 })).toBeInTheDocument()
    held.resolve()
    await waitFor(() => expect(synced).toBe(true))
    // the per-call success toast runs after the mutation's own onSuccess, which wrote the accounts
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(queryClient.getQueryData(queryKeys.importExternalAccounts('s2', credentialBinding({ credentialCiphertext: oldCiphertext }, wrapped.wrappedDataKey))))
      .toEqual([account('Old Checking')])
    expect(queryClient.getQueryData(queryKeys.importExternalAccounts('s2', credentialBinding(sources[0], wrapped.wrappedDataKey))))
      .toEqual([account('New Checking')])
    expect(await screen.findByRole('button', { name: 'Sync now' })).toBeInTheDocument()
    expect(screen.queryByText('Old Checking')).toBeNull()
    expect(screen.getByText('New Checking')).toBeInTheDocument()
  }, 20_000)

  it('the forgot-passphrase choice can be undone, and warns and renames the button only while ticked', async () => {
    const serverKey = await serverKeyFromAnotherDevice('pw')
    renderPage({ importSources: [], importCredentialKey: { ...serverKey, updatedAt: '2026-09-07 10:00:00' } })
    const note = 'This sets a new passphrase for all your bank connections. The others will need to be connected again.'
    const checkbox = await screen.findByRole('checkbox', { name: 'I forgot my passphrase, set a new one' })
    const unticked = () => {
      expect(checkbox).not.toBeChecked()
      expect(screen.queryByText(note)).toBeNull()
      expect(screen.getByLabelText('Your passphrase')).toBeInTheDocument()
      expect(screen.queryByLabelText('Repeat passphrase')).toBeNull()
      expect(screen.getByRole('button', { name: 'Connect' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Set new passphrase and connect' })).toBeNull()
    }
    unticked()
    const user = userEvent.setup()
    await user.click(checkbox)
    expect(screen.getByRole('checkbox', { name: 'I forgot my passphrase, set a new one' })).toBeChecked()
    expect(screen.getByText(note)).toBeInTheDocument()
    expect(screen.getByLabelText('Passphrase')).toBeInTheDocument()
    expect(screen.getByLabelText('Repeat passphrase')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Set new passphrase and connect' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull()
    await user.click(checkbox)
    unticked()
  })

  it('unticking after a failed key save unlocks with the old passphrase and sends no new key', async () => {
    const serverKey = await serverKeyFromAnotherDevice('existing pw')
    const keys: unknown[] = []
    let claims = 0
    renderPage({ importSources: [], importCredentialKey: { ...serverKey, updatedAt: '2026-09-07 10:00:00' } }, simplefinDescriptor, [
      http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
        keys.push(await request.json())
        return refused('Key save failed')
      }),
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
      http.post('*/api/v1/import/create-source', async ({ request }) =>
        ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })),
      http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [] })),
    ])
    const user = userEvent.setup()
    const checkbox = await screen.findByRole('checkbox', { name: 'I forgot my passphrase, set a new one' })
    await user.click(checkbox)
    await user.type(screen.getByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
    await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Set new passphrase and connect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Key save failed')
    expect(keys).toHaveLength(1)
    await user.click(checkbox)
    // the new passphrase typed for the reset is not offered as the old one
    expect(screen.getByLabelText('Your passphrase')).toHaveValue('')
    await user.type(screen.getByLabelText('Your passphrase'), 'existing pw')
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
    expect(keys).toHaveLength(1)
    expect(claims).toBe(1)
    expect((await loadStoredKey())?.tag).toBe(serverKey.wrappedDataKey)
  }, 30_000)
})

describe('a source whose key is gone', () => {
  const okSource = async ({ request }: { request: Request }) =>
    ok({ item: source({ credentialCiphertext: ((await request.json()) as { credentialCiphertext: string }).credentialCiphertext }) })

  it('with no key on the server, the reconnect form stays through a new key and a failed save', async () => {
    let claims = 0
    let keySaves = 0
    let creates = 0
    renderPage({ importSources: [source({ credentialCiphertext: 'v1:AAAAAAAAAAAAAAAA:AAAA' })], importCredentialKey: null, importRuns: [] }, simplefinDescriptor, [
      http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
        keySaves += 1
        return ok({ ...((await request.json()) as object), updatedAt: '2026-09-07 10:00:00' })
      }),
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
      http.post('*/api/v1/import/create-source', async (info) => {
        creates += 1
        return creates === 1 ? refused('Save failed') : okSource(info)
      }),
      http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [] })),
    ])
    const user = userEvent.setup()
    expect(await screen.findByText(/^Paste a new setup token from SimpleFIN Bridge\./)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Disconnect SimpleFIN' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
    await user.type(screen.getByLabelText('Setup token'), 'tok-1')
    await user.type(screen.getByLabelText('Passphrase'), 'correct horse')
    await user.type(screen.getByLabelText('Repeat passphrase'), 'correct horse')
    await user.click(screen.getByRole('button', { name: 'Reconnect' }))
    expect(await screen.findByRole('alert', {}, { timeout: 15_000 })).toHaveTextContent('Save failed')
    expect(screen.getByLabelText('Setup token')).toHaveValue('tok-1')
    await user.click(screen.getByRole('button', { name: 'Reconnect' }))
    expect(await screen.findByRole('button', { name: 'Sync now' }, { timeout: 15_000 })).toBeInTheDocument()
    expect({ claims, keySaves, creates }).toEqual({ claims: 1, keySaves: 1, creates: 2 })
  }, 30_000)

  it('with no key on the server, the source can be disconnected from the reconnect form', async () => {
    let items: unknown[] = [source({ credentialCiphertext: 'v1:AAAAAAAAAAAAAAAA:AAAA' })]
    const deleted: unknown[] = []
    renderPage({ importCredentialKey: null, importRuns: [] }, simplefinDescriptor, [
      sourceList(() => items),
      http.post('*/api/v1/import/delete-source', async ({ request }) => {
        deleted.push(await request.json())
        items = []
        return ok({ items })
      }),
    ])
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Disconnect SimpleFIN' }))
    expect(screen.getByText('Disconnect SimpleFIN?')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Disconnect' }))
    await waitFor(() => expect(deleted).toEqual([{ id: 's2' }]))
    expect(await screen.findByRole('button', { name: 'Connect' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Disconnect SimpleFIN' })).toBeNull()
  })

  it('a "no key" cached before another device set one gives way to Unlock once the real key arrives', async () => {
    const wrapped = await serverKeyFromAnotherDevice('pw from device A')
    const keyHeld = deferred()
    let claims = 0
    renderPage({ importSources: [source({ credentialCiphertext: 'v1:AAAAAAAAAAAAAAAA:AAAA' })], importRuns: [] }, simplefinDescriptor, [
      http.get('*/api/v1/import/get-credential-key', async () => {
        await keyHeld.promise
        return ok({ ...wrapped, updatedAt: '2026-09-07 10:00:00' })
      }),
      http.post('*/api/v1/import/claim-setup-token', () => {
        claims += 1
        return ok({ accessUrl: ACCESS_URL })
      }),
    ], (queryClient) => queryClient.setQueryData(queryKeys.importCredentialKey, null, { updatedAt: 1 }))
    // the source list answers first, while this device still reads its old "no key"
    expect(await screen.findByLabelText('Setup token')).toBeInTheDocument()
    keyHeld.resolve()
    expect(await screen.findByText('Enter your passphrase to use SimpleFIN on this device.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Setup token')).toBeNull()
    expect(claims).toBe(0)
  }, 20_000)

  it('a key forgotten elsewhere on this device asks to unlock, not to reconnect', async () => {
    const wrapped = await createKey('pw')
    const first = await encryptCredential(ACCESS_URL)
    const second = await encryptCredential(ACCESS_URL)
    const queryClient = renderPage({
      importSources: [source({ credentialCiphertext: first, lastSyncedAt: '2026-09-05 08:00:00' })],
      importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
      importRuns: [],
    }, simplefinDescriptor, [listByAccessUrl({})])
    const syncButton = await screen.findByRole('button', { name: 'Sync now' })
    await waitFor(() => expect(syncButton).toBeEnabled())
    // another tab forgot the key: this page's cached local-key read still says unlocked
    await forgetKey()
    queryClient.setQueryData(queryKeys.importSources, [source({ credentialCiphertext: second, lastSyncedAt: '2026-09-05 08:00:00' })])
    expect(await screen.findByText('Enter your passphrase to use SimpleFIN on this device.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Setup token')).toBeNull()
  }, 20_000)
})

it('the connect form cannot be edited while a connect runs', async () => {
  const wrapped = await createKey('pw')
  const held = deferred()
  renderPage({ importSources: [], importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' } }, simplefinDescriptor, [
    http.post('*/api/v1/import/claim-setup-token', async () => {
      await held.promise
      return refused('Setup token rejected', 403)
    }),
  ])
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Setup token'), 'tok-1')
  await user.click(screen.getByRole('button', { name: 'Connect' }))
  await waitFor(() => expect(screen.getByLabelText('Setup token')).toBeDisabled())
  held.resolve()
  expect(await screen.findByRole('alert')).toHaveTextContent('Setup token rejected')
  expect(screen.getByLabelText('Setup token')).toBeEnabled()
})

it("a queued account under Needs mapping goes by the bank's name, not its id", async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  const queuedCard = { externalAccountId: 'savings', externalName: 'savings', externalCurrency: '', state: 'unmapped', accountId: '', queuedCount: 2, tapCount: 2, lastSeenAt: '2026-09-06 12:00:00' }
  renderPage({
    importSources: [source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: ciphertext, cards: [queuedCard] })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  }, monobank, [http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [
    { externalAccountId: 'savings', externalName: 'Savings', externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' },
  ] }))])
  expect(await screen.findByText('Savings', {}, { timeout: 15_000 })).toBeInTheDocument()
  expect(screen.queryByText('savings')).toBeNull()
  expect(screen.getByRole('button', { name: 'Map to account Savings' })).toBeInTheDocument()
}, 20_000)

it("an account saved before its first sync takes the bank's currency, so mapping it elsewhere warns", async () => {
  const wrapped = await createKey('pw')
  const ciphertext = await encryptCredential(ACCESS_URL)
  const ignoredCard = { externalAccountId: 'ACT-EUR', externalName: 'Euro Checking', externalCurrency: '', state: 'ignored', accountId: '', queuedCount: 0, tapCount: 0, lastSeenAt: '' }
  renderPage({
    importSources: [source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: ciphertext, cards: [ignoredCard] })],
    importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
    importRuns: [],
  }, monobank, [http.post('*/api/v1/import/list-external-accounts', () => ok({ items: [
    { externalAccountId: 'ACT-EUR', externalName: 'Euro Checking', externalCurrency: 'EUR', balance: '1', orgName: 'Bank', state: 'ignored', accountId: '' },
    { externalAccountId: 'ACT-NEW', externalName: 'Brokerage', externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' },
  ] }))])
  // the bank's list has arrived once its other account shows
  expect(await screen.findByText('Brokerage', {}, { timeout: 15_000 })).toBeInTheDocument()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Map to account Euro Checking' }))
  await user.click(await screen.findByRole('combobox', { name: 'Account' }))
  await user.click(await screen.findByRole('option', { name: /Cash$/ }))
  expect(screen.getByText(/This bank account is in EUR\. Its amounts will be converted to USD/)).toBeInTheDocument()
}, 20_000)

describe('Show pending transactions', () => {
  const label = 'Show pending transactions'
  async function connectedBridge(over: Record<string, unknown> = {}, handlers: (bridgeSource: Record<string, unknown>) => RequestHandler[] = () => []) {
    const wrapped = await createKey('pw')
    const ciphertext = await encryptCredential(ACCESS_URL)
    const bridgeSource = source({ id: 'sm', provider: 'bridge:monobank', name: 'Monobank', credentialCiphertext: ciphertext, pendingEnabled: true, ...over })
    return renderPage({
      importSources: [bridgeSource],
      importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
      importRuns: [],
    }, monobank, [listByAccessUrl({}), ...handlers(bridgeSource)])
  }

  it("a bridge page shows the switch with its note and the stored state; SimpleFIN's does not", async () => {
    await connectedBridge({ pendingEnabled: false })
    const toggle = await screen.findByRole('switch', { name: label })
    expect(toggle).not.toBeChecked()
    expect(screen.getByText('Purchases your bank has not booked yet. They are shown on the account and not counted.')).toBeInTheDocument()
    cleanup()

    const wrapped = await createKey('pw')
    renderPage({
      importSources: [source({ credentialCiphertext: await encryptCredential(ACCESS_URL), lastSyncedAt: '2026-09-05 08:00:00' })],
      importCredentialKey: { ...wrapped, updatedAt: '2026-09-07 10:00:00' },
      importRuns: [],
    }, simplefinDescriptor, [listByAccessUrl({})])
    expect(await screen.findByText(lastSynced('2026-09-05 08:00:00'))).toBeInTheDocument()
    expect(screen.queryByRole('switch', { name: label })).toBeNull()
  })

  it('turning it off posts the new state, refreshes the sources and the holds, and counts the change', async () => {
    const metrics = await import('@/lib/metrics')
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    onTestFinished(() => track.mockRestore())
    let posted: unknown
    let stored: Record<string, unknown> = {}
    const queryClient = await connectedBridge({}, (bridgeSource) => {
      stored = bridgeSource
      return [
        sourceList(() => [stored]),
        http.post('*/api/v1/import/update-source-pending', async ({ request }) => {
          posted = await request.json()
          stored = { ...stored, pendingEnabled: false }
          return ok({ item: stored })
        }),
      ]
    })
    const toggle = await screen.findByRole('switch', { name: label })
    expect(toggle).toBeChecked()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    await userEvent.setup().click(toggle)
    await waitFor(() => expect(posted).toEqual({ id: 'sm', enabled: false }))
    await waitFor(() => expect(track).toHaveBeenCalledWith('appImportPendingToggle', { enabled: false }))
    expect(invalidate).toHaveBeenCalledWith(expect.objectContaining({ queryKey: queryKeys.importSources }))
    expect(invalidate).toHaveBeenCalledWith(expect.objectContaining({ queryKey: queryKeys.importPending }))
    expect(screen.getByRole('switch', { name: label })).not.toBeChecked()
  })

  it('a refusal shows the error and the switch goes back to the stored state', async () => {
    const { toast } = await import('sonner')
    vi.mocked(toast.error).mockClear()
    const held = deferred()
    await connectedBridge({}, () => [
      http.post('*/api/v1/import/update-source-pending', async () => {
        await held.promise
        return refused('This import provider is not supported.')
      }),
    ])
    const toggle = await screen.findByRole('switch', { name: label })
    await userEvent.setup().click(toggle)
    await waitFor(() => expect(toggle).not.toBeChecked())
    held.resolve()
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('This import provider is not supported.'))
    expect(toast.error).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(toggle).toBeChecked())
  })

  it('offline the switch is disabled', async () => {
    await connectedBridge()
    const toggle = await screen.findByRole('switch', { name: label })
    expect(toggle).toBeEnabled()
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    expect(toggle).toBeDisabled()
  })
})
