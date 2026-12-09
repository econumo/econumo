import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse, type RequestHandler } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { toast } from 'sonner'
import { decryptCredential, loadStoredKey } from '@/lib/importCrypto'
import { setToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import { backendHost } from '@/lib/config'
import { ImportsDataPage } from './ImportsDataPage'
import { useImportSources } from './queries'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))
vi.mock('@/lib/importCrypto', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/importCrypto')>()),
  loadStoredKey: vi.fn(async () => null),
  decryptCredential: vi.fn(async (ct: string) => `https://u:p@bridge.example/${ct}`),
}))

const simplefinSource = {
  id: 's2', provider: 'simplefin', name: 'My Bank', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '', credentialCiphertext: 'ciphertext', cards: [],
}
const wrappedKey = { wrappedDataKey: 'wrapped', kdf: 'pbkdf2', updatedAt: '2026-09-01 00:00:00' }
const bankSource = { ...simplefinSource, name: 'Bank', credentialCiphertext: 'ct-bank' }
const monobankSource = { ...simplefinSource, id: 'sm', provider: 'bridge:monobank', name: 'Old Monobank', credentialCiphertext: 'ct-mono' }
const citybankSource = { ...simplefinSource, id: 'sc', provider: 'bridge:citybank', name: 'Citybank', credentialCiphertext: 'ct-city' }
const monobank = { provider: 'bridge:monobank', name: 'Monobank' }
const run = { id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'completed', trigger: 'manual', importedCount: 3, matchedCount: 1, amountsUpdatedCount: 0, queuedCount: 0, skippedCount: 0, failedCount: 0, errors: [], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02' }
const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

function unlocked() {
  vi.mocked(loadStoredKey).mockResolvedValue({ tag: 'wrapped' } as never)
}

function syncRecorder() {
  const synced: { sourceId: string; accessUrl: string; auth: string | null }[] = []
  const handler = http.post('*/api/v1/import/sync-source', async ({ request }) => {
    const body = (await request.json()) as { sourceId: string; accessUrl: string }
    synced.push({ sourceId: body.sourceId, accessUrl: body.accessUrl, auth: request.headers.get('authorization') })
    return ok({ run: { ...run, sourceId: body.sourceId }, accounts: [] })
  })
  return { synced, handler }
}

// Observes the page's own source list: it renders in the same commit as the page's reaction to it.
function SourcesProbe() {
  const { data } = useImportSources()
  return data ? <span data-testid="sources-ready" /> : null
}

function renderPage(overrides: Parameters<typeof coreHandlers>[0] = {}, handlers: RequestHandler[] = [], probe = false) {
  server.use(...coreHandlers(overrides))
  // a later use() is matched first
  server.use(...handlers)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/settings/data', element: <><ImportsDataPage />{probe ? <SourcesProbe /> : null}</> },
      { path: '/settings/simplefin', element: <div>SIMPLEFIN PAGE</div> },
      { path: '/settings/bridges/:bridge', element: <div>BRIDGE PAGE</div> },
    ],
    { initialEntries: ['/settings/data'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

// A click before both halves of the key are read would open the page instead of syncing.
async function keySettled(queryClient: QueryClient, remote: 'success' | 'error' = 'success') {
  await waitFor(() => {
    expect(queryClient.getQueryState(queryKeys.importCredentialKey)?.status).toBe(remote)
    expect(queryClient.getQueryState(queryKeys.importLocalKey)?.status).toBe('success')
  })
  await act(async () => {})
}

beforeEach(() => {
  localStorage.clear()
  vi.mocked(loadStoredKey).mockReset().mockResolvedValue(null)
  vi.mocked(decryptCredential).mockReset().mockImplementation(async (ct: string) => `https://u:p@bridge.example/${ct}`)
  vi.mocked(toast.error).mockClear()
  vi.mocked(toast.success).mockClear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('renders the CSV rows and opens the import dialog', async () => {
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Import & export')).toBeInTheDocument()
  expect(screen.getByText('Export CSV')).toBeInTheDocument()
  await user.click(screen.getByText('Import file'))
  expect(await screen.findByText('A CSV or Excel (.xlsx) file, up to 10 MB')).toBeInTheDocument()
})

it('holds no Apple Wallet section, import history or import rules — they have their own pages', async () => {
  renderPage()
  await screen.findByText('Import & export')
  expect(screen.queryByText('Apple Wallet')).not.toBeInTheDocument()
  expect(screen.queryByText('Import rules')).not.toBeInTheDocument()
  expect(screen.queryByText('Import history')).not.toBeInTheDocument()
})

it('Sync all is hidden without a pull source and routes to SimpleFIN settings while the device is locked', async () => {
  renderPage()
  expect(await screen.findByText('Import & export')).toBeInTheDocument()
  expect(screen.queryByText('Sync SimpleFIN')).toBeNull()
})

it('with no pull source the key is never requested', async () => {
  let keyRequests = 0
  const queryClient = renderPage({ importSources: [] }, [
    http.get('*/api/v1/import/get-credential-key', () => {
      keyRequests += 1
      return HttpResponse.json({ success: true, message: '', data: wrappedKey })
    }),
  ], true)
  expect(await screen.findByTestId('sources-ready')).toBeInTheDocument()
  // a key read starts in the render that reacts to the list, so the query would exist by now
  expect(queryClient.getQueryCache().find({ queryKey: queryKeys.importCredentialKey })).toBeUndefined()
  expect(keyRequests).toBe(0)
  expect(screen.queryByText('Sync SimpleFIN')).toBeNull()
})

it('with a pull source the key is requested', async () => {
  let keyRequests = 0
  renderPage({ importSources: [simplefinSource] }, [http.get('*/api/v1/import/get-credential-key', () => {
    keyRequests += 1
    return HttpResponse.json({ success: true, message: '', data: wrappedKey })
  })])
  expect(await screen.findByText('Sync SimpleFIN')).toBeInTheDocument()
  await waitFor(() => expect(keyRequests).toBe(1))
})

it('Sync all navigates to SimpleFIN settings when the device key is locked', async () => {
  const user = userEvent.setup()
  renderPage({ importSources: [simplefinSource], importCredentialKey: wrappedKey })
  await user.click(await screen.findByText('Sync SimpleFIN'))
  expect(await screen.findByText('SIMPLEFIN PAGE')).toBeInTheDocument()
})


it('offline: Import and Export CSV are disabled (both need the server)', async () => {
  renderPage()
  await screen.findByText('Import & export')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('button', { name: 'Import file' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Export CSV' })).toBeDisabled()
})

it('offers no SimpleFIN sync when the server turned SimpleFIN off, even with a cached source', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: false }
  renderPage({ importSources: [simplefinSource] })
  expect(await screen.findByText('Import file')).toBeInTheDocument()
  expect(screen.queryByText('Sync SimpleFIN')).toBeNull()
})

describe('one Sync button per pull source', () => {
  it('one Sync button per connected pull source, named by its provider', async () => {
    renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey })
    expect(await screen.findByRole('button', { name: 'Sync Monobank' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sync SimpleFIN' })).toBeInTheDocument()
    expect(screen.queryByText(/Sync Bank/)).toBeNull()
    expect(document.body.textContent).not.toContain('{name}')
  })

  it('a button syncs only its source', async () => {
    unlocked()
    const { synced, handler } = syncRecorder()
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [handler])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc)
    await user.click(button)
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith('3 imported, 1 matched, 0 failed'))
    expect(synced.map((s) => [s.sourceId, s.accessUrl])).toEqual([['sm', 'https://u:p@bridge.example/ct-mono']])
  })

  it('with the key locked a button opens its own source\'s page', async () => {
    const { synced, handler } = syncRecorder()
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [handler])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc)
    await user.click(button)
    expect(await screen.findByText('BRIDGE PAGE')).toBeInTheDocument()
    expect(synced).toEqual([])
  })

  it('with the key read failed a button opens its own source\'s page', async () => {
    const { synced, handler } = syncRecorder()
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank] }, [
      handler,
      http.get('*/api/v1/import/get-credential-key', () => HttpResponse.json({ success: false, message: 'Key store down', code: 500, errors: {} }, { status: 500 })),
    ])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc, 'error')
    await user.click(button)
    expect(await screen.findByText('BRIDGE PAGE')).toBeInTheDocument()
    expect(synced).toEqual([])
  })

  it('a source under an old key opens its page instead of syncing', async () => {
    unlocked()
    vi.mocked(decryptCredential).mockRejectedValue(new Error('OperationError'))
    const { synced, handler } = syncRecorder()
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [handler])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc)
    await user.click(button)
    expect(await screen.findByText('BRIDGE PAGE')).toBeInTheDocument()
    expect(decryptCredential).toHaveBeenCalledWith('ct-mono')
    expect(synced).toEqual([])
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('a source whose bridge is not listed has no button', async () => {
    renderPage({ importSources: [bankSource, monobankSource, citybankSource], importBridges: [monobank], importCredentialKey: wrappedKey })
    expect(await screen.findByRole('button', { name: 'Sync Monobank' })).toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /^Sync / })).toHaveLength(2)
    expect(screen.queryByText(/Citybank/)).toBeNull()
  })

  it('a failed sync\'s toast starts with the source\'s name', async () => {
    unlocked()
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [
      http.post('*/api/v1/import/sync-source', () => HttpResponse.json({ success: false, message: 'Bridge is down', code: 400, errors: {} }, { status: 400 })),
    ])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync SimpleFIN' })
    await keySettled(qc)
    await user.click(button)
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Bank: Bridge is down'))
    const monobankButton = screen.getByRole('button', { name: 'Sync Monobank' })
    await waitFor(() => expect(monobankButton).toBeEnabled())
    await user.click(monobankButton)
    // a bridge goes by the name its operator gives it now
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Monobank: Bridge is down'))
  })

  it("a failed sync's toast names the source once when the message already does", async () => {
    unlocked()
    const qc = renderPage({ importSources: [monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [
      http.post('*/api/v1/import/sync-source', () => HttpResponse.json({ success: false, message: 'Monobank could not be reached. Try again in a few minutes.', code: 400, errors: {} }, { status: 400 })),
    ])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc)
    await user.click(button)
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Monobank could not be reached. Try again in a few minutes.'))
  })

  it("a rejected saved connection's toast names the source once", async () => {
    unlocked()
    const message = 'The saved Monobank connection is not valid. Reconnect Monobank with a new setup token.'
    const qc = renderPage({ importSources: [monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey }, [
      http.post('*/api/v1/import/sync-source', () => HttpResponse.json({ success: false, message, code: 400, errors: {} }, { status: 400 })),
    ])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync Monobank' })
    await keySettled(qc)
    await user.click(button)
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(message))
  })

  it('no buttons on a plain-http page', async () => {
    Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
    onTestFinished(() => {
      Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    })
    const qc = renderPage({ importSources: [bankSource, monobankSource], importBridges: [monobank], importCredentialKey: wrappedKey })
    expect(await screen.findByText('Import file')).toBeInTheDocument()
    await waitFor(() => {
      expect(qc.getQueryState(queryKeys.importSources)?.status).toBe('success')
      expect(qc.getQueryState(queryKeys.importBridges(backendHost()))?.status).toBe('success')
    })
    await act(async () => {})
    expect(screen.queryByRole('button', { name: /^Sync / })).toBeNull()
  })

  it('with the timer storage throwing a sync request still carries the bearer token', async () => {
    unlocked()
    setToken('eco_ses_test-token')
    const proto = Object.getPrototypeOf(localStorage) as Storage
    const realGet = proto.getItem
    const realSet = proto.setItem
    let throws = 0
    const deny = (key: string) => {
      if (key.startsWith('econumo.pullSyncAt.')) {
        throws += 1
        throw new Error('denied')
      }
    }
    const getSpy = vi.spyOn(proto, 'getItem').mockImplementation(function (this: Storage, key: string) {
      deny(key)
      return realGet.call(this, key)
    })
    const setSpy = vi.spyOn(proto, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      deny(key)
      realSet.call(this, key, value)
    })
    onTestFinished(() => {
      getSpy.mockRestore()
      setSpy.mockRestore()
    })
    const { synced, handler } = syncRecorder()
    const qc = renderPage({ importSources: [bankSource], importCredentialKey: wrappedKey }, [handler])
    const user = userEvent.setup()
    const button = await screen.findByRole('button', { name: 'Sync SimpleFIN' })
    await keySettled(qc)
    await user.click(button)
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(synced).toEqual([{ sourceId: 's2', accessUrl: 'https://u:p@bridge.example/ct-bank', auth: 'Bearer eco_ses_test-token' }])
    expect(throws).toBeGreaterThan(0)
  })
})
