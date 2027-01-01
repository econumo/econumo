import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { ImportsDataPage } from './ImportsDataPage'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))

const simplefinSource = {
  id: 's2', provider: 'simplefin', name: 'My Bank', status: 'active', createdAt: '2026-09-01 00:00:00',
  lastSyncedAt: '', credentialCiphertext: 'ciphertext', cards: [],
}
const monobankSource = { ...simplefinSource, id: 'sm', provider: 'bridge:monobank', name: 'Monobank' }

function renderPage(overrides: Parameters<typeof coreHandlers>[0] = {}) {
  server.use(...coreHandlers(overrides))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/settings/data', element: <ImportsDataPage /> }],
    { initialEntries: ['/settings/data'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('renders the CSV rows and opens the import dialog', async () => {
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Import & export files')).toBeInTheDocument()
  expect(screen.getByText('Export CSV')).toBeInTheDocument()
  await user.click(screen.getByText('Import file'))
  expect(await screen.findByText('A CSV or Excel (.xlsx) file, up to 10 MB')).toBeInTheDocument()
})

it('holds only Import file and Export CSV, even with connected pull sources', async () => {
  renderPage({ importSources: [simplefinSource, monobankSource], importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] })
  await screen.findByText('Import & export files')
  const rows = screen.getAllByRole('button').filter((b) => b.closest('.max-w-xl'))
  expect(rows.map((b) => b.textContent)).toEqual(['Import file', 'Export CSV'])
  expect(screen.queryByText(/^Sync /)).toBeNull()
  expect(screen.queryByText('Apple Wallet')).not.toBeInTheDocument()
  expect(screen.queryByText('Import rules')).not.toBeInTheDocument()
  expect(screen.queryByText('Import history')).not.toBeInTheDocument()
})

it('offline: Import and Export CSV are disabled (both need the server)', async () => {
  renderPage()
  await screen.findByText('Import & export files')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('button', { name: 'Import file' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Export CSV' })).toBeDisabled()
})
