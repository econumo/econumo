import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse, type RequestHandler } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { ImportsDataPage } from './ImportsDataPage'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))

const simplefinSource = {
  id: 's2', provider: 'simplefin', name: 'My Bank', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '', credentialCiphertext: 'ciphertext', cards: [],
}
const wrappedKey = { wrappedDataKey: 'wrapped', kdf: 'pbkdf2', updatedAt: '2026-09-01 00:00:00' }

function renderPage(overrides: Parameters<typeof coreHandlers>[0] = {}, handlers: RequestHandler[] = []) {
  server.use(...coreHandlers(overrides))
  // a later use() is matched first
  server.use(...handlers)
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/settings/data', element: <ImportsDataPage /> },
      { path: '/settings/simplefin', element: <div>SIMPLEFIN PAGE</div> },
    ],
    { initialEntries: ['/settings/data'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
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
  let sourcesAnswered = false
  renderPage({ importSources: [] }, [
    http.get('*/api/v1/import/get-credential-key', () => {
      keyRequests += 1
      return HttpResponse.json({ success: true, message: '', data: wrappedKey })
    }),
    http.get('*/api/v1/import/get-source-list', () => {
      sourcesAnswered = true
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  ])
  expect(await screen.findByText('Import & export')).toBeInTheDocument()
  await waitFor(() => expect(sourcesAnswered).toBe(true))
  // the page has rendered with the answered (empty) list
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(screen.queryByText('Sync SimpleFIN')).toBeNull()
  expect(keyRequests).toBe(0)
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
