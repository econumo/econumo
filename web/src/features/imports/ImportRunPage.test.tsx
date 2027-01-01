import { onlineManager } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { backendHost } from '@/lib/config'
import { retryPolicy } from '@/lib/appQueryClient'
import type { ImportBridgeDto } from '@/api/dto/imports'
import { SimpleFINRoute } from './PullProviderRoute'
import { BridgeRoute } from './PullProviderRoute'

// the bridge-list error row says what failed, whatever the server's message
const LIST_FAILED = 'The list of bank connections could not be refreshed.'

const compact = vi.hoisted(() => ({ value: false }))
vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => compact.value }))

const run = {
  id: 'r1', sourceId: 's2', provider: 'simplefin', status: 'partial', trigger: 'manual',
  importedCount: 1, matchedCount: 0, amountsUpdatedCount: 0, queuedCount: 1, skippedCount: 0, failedCount: 1,
  errors: [{ externalAccountId: 'ACT-SAV', message: 'unsupported currency' }], startedAt: '2026-09-07 10:00:00', finishedAt: '2026-09-07 10:00:02',
}
const bank = { id: 's2', provider: 'simplefin', name: 'Bank', status: 'active', createdAt: '2026-09-01 00:00:00', cards: [] }
const links = [
  { id: 'l1', externalAccountId: 'ACT-CHK', externalTransactionId: 'chk-1', transactionId: 't1', status: 'linked', externalPayee: 'Blue Bottle', externalAmount: '-12.5', externalCurrency: 'USD', externalPostedAt: '2026-09-06 09:00:00' },
  { id: 'l2', externalAccountId: 'ACT-CHK', externalTransactionId: 'chk-2', transactionId: '', status: 'linked', externalPayee: 'Payroll', externalAmount: '2500', externalCurrency: 'USD', externalPostedAt: '2026-09-05 09:00:00' },
  { id: 'l3', externalAccountId: 'ACT-SAV', externalTransactionId: 'sav-1', transactionId: '', status: 'queued', externalPayee: 'Transfer', externalAmount: '-100', externalCurrency: 'USD', externalPostedAt: '2026-09-04 09:00:00' },
]
const monobank: ImportBridgeDto = { provider: 'bridge:monobank', name: 'Monobank' }
const citybank: ImportBridgeDto = { provider: 'bridge:citybank', name: 'Citybank' }
const LONG_AGO = Date.now() - 60 * 60_000

function renderAt(path: string, opts: { runProvider?: string; bridges?: ImportBridgeDto[]; restored?: ImportBridgeDto[]; bridgeListFails?: boolean; item?: Record<string, unknown>; links?: unknown[]; seed?: (qc: QueryClient) => void; appRetry?: boolean } = {}) {
  const item = { ...run, provider: opts.runProvider ?? 'simplefin', ...opts.item }
  const runLinks = opts.links ?? links
  server.use(
    ...coreHandlers({ importRuns: [item], importSources: [bank, { ...bank, id: 'sm', provider: 'bridge:monobank', name: 'Monobank' }], importBridges: opts.bridges ?? [] }),
    http.get('*/api/v1/import/get-run', ({ request }) =>
      new URL(request.url).searchParams.get('id') === 'r1'
        ? HttpResponse.json({ success: true, message: '', data: { item, links: runLinks } })
        : HttpResponse.json({ success: false, message: 'Run not found', code: 400, errors: {} }, { status: 400 })),
  )
  if (opts.bridgeListFails) {
    server.use(http.get('*/api/v1/import/get-bridge-list', () => HttpResponse.json({ success: false, message: 'Bridges are down', code: 0, errors: {} }, { status: 500 })))
  }
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: opts.appRetry ? retryPolicy : false, retryDelay: 0 } } })
  opts.seed?.(queryClient)
  if (opts.restored) {
    queryClient.setQueryData(queryKeys.importBridges(backendHost()), opts.restored, { updatedAt: LONG_AGO })
  }
  const router = createMemoryRouter(
    [
      { path: '/settings', element: <div>SETTINGS PAGE</div> },
      { path: '/settings/apple-wallet', element: <div>WALLET PAGE</div> },
      { path: '/settings/simplefin/history', element: <SimpleFINRoute screen="history" /> },
      { path: '/settings/simplefin/history/:id', element: <SimpleFINRoute screen="run" /> },
      { path: '/settings/bridges/:bridge/history', element: <BridgeRoute screen="history" /> },
      { path: '/settings/bridges/:bridge/history/:id', element: <BridgeRoute screen="run" /> },
    ],
    { initialEntries: [path] },
  )
  render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  return router
}

beforeEach(() => {
  compact.value = false
  localStorage.clear()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
})

it('SimpleFIN history lists its runs with status, counts and per-account errors, linking to the run', async () => {
  renderAt('/settings/simplefin/history')
  expect(await screen.findByText('Completed with errors')).toBeInTheDocument()
  expect(screen.getByText(/1 imported · 0 matched/)).toBeInTheDocument()
  expect(screen.getByText(/Unnamed account -SAV: unsupported currency/)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /Completed with errors/ })).toHaveAttribute('href', '/settings/simplefin/history/r1')
})

it('run detail shows imported, tombstone and queued rows; only the tombstone opens', async () => {
  renderAt('/settings/simplefin/history/r1')
  expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
  expect(screen.getByText(/Unnamed account -CHK · .* · Imported$/)).toBeInTheDocument()
  expect(screen.getByText('Payroll')).toHaveClass('line-through')
  expect(screen.getByText(/Deleted since$/)).toBeInTheDocument()
  expect(screen.getByText(/Waiting for review$/)).toBeInTheDocument()
  expect(screen.getByText('\u2212USD 12.5')).toBeInTheDocument()
  expect(screen.getAllByRole('button')).toHaveLength(1)
  expect(screen.getByRole('button', { name: /Payroll/ })).toBeInTheDocument()
})

it('a deleted row can be imported again', async () => {
  let sent: unknown
  server.use(http.post('*/api/v1/import/reimport-link', async ({ request }) => {
    sent = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { status: 'matched', eventId: 'e2' } })
  }))
  renderAt('/settings/simplefin/history/r1')
  await userEvent.click(await screen.findByRole('button', { name: /Payroll/ }))
  expect(await screen.findByText(/imported and deleted later. Import it again/)).toBeInTheDocument()
  expect(screen.getByText('Account')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Import again' }))
  await waitFor(() => expect(sent).toEqual({ linkId: 'l2' }))
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Import again' })).toBeNull())
})

it('Close waits while Import again is running', async () => {
  let release: () => void = () => {}
  server.use(http.post('*/api/v1/import/reimport-link', async () => {
    await new Promise<void>((r) => { release = r })
    return HttpResponse.json({ success: true, message: '', data: { status: 'created', eventId: 'e2' } })
  }))
  renderAt('/settings/simplefin/history/r1')
  await userEvent.click(await screen.findByRole('button', { name: /Payroll/ }))
  await userEvent.click(await screen.findByRole('button', { name: 'Import again' }))
  // the dialog's own X refuses too (close() returns while pending); the text button shows it
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Close' }).find((b) => b.textContent === 'Close')).toBeDisabled())
  await userEvent.keyboard('{Escape}')
  expect(screen.getByRole('button', { name: 'Import again' })).toBeInTheDocument()
  release()
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Import again' })).toBeNull())
})

it('a refused reimport shows the server message and keeps the dialog open', async () => {
  server.use(http.post('*/api/v1/import/reimport-link', () =>
    HttpResponse.json({ success: false, message: 'This transaction was not deleted.', code: 400, errors: {} }, { status: 400 })))
  renderAt('/settings/simplefin/history/r1')
  await userEvent.click(await screen.findByRole('button', { name: /Payroll/ }))
  await userEvent.click(await screen.findByRole('button', { name: 'Import again' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('This transaction was not deleted.')
  expect(screen.getByRole('button', { name: 'Import again' })).toBeEnabled()
})

it('an unknown run id says the run no longer exists and links back to the source page', async () => {
  renderAt('/settings/simplefin/history/nope')
  expect(await screen.findByText('This import run no longer exists.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Back to SimpleFIN' })).toHaveAttribute('href', '/settings/simplefin')
})

it('a run deleted since it was cached (its source disconnected) shows only that it no longer exists', async () => {
  const router = renderAt('/settings/bridges/monobank/history/gone', {
    bridges: [monobank],
    seed: (qc) => qc.setQueryData(queryKeys.importRun('gone'), { item: { ...run, id: 'gone', sourceId: 'sm', provider: 'bridge:monobank' }, links }, { updatedAt: LONG_AGO }),
  })
  expect(await screen.findByText('This import run no longer exists.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Back to Monobank' })).toHaveAttribute('href', '/settings/bridges/monobank')
  expect(screen.queryByText('Blue Bottle')).toBeNull()
  expect(screen.queryByText('Completed with errors')).toBeNull()
  expect(screen.queryByText(/imported · /)).toBeNull()
  expect(router.state.location.pathname).toBe('/settings/bridges/monobank/history/gone')
})

it('a run cached moments ago is checked again on open, and a 400 replaces it at once, without retries', async () => {
  let reads = 0
  const count = ({ request }: { request: Request }) => {
    if (new URL(request.url).pathname.endsWith('/get-run')) reads += 1
  }
  server.events.on('request:start', count)
  onTestFinished(() => server.events.removeListener('request:start', count))
  renderAt('/settings/bridges/monobank/history/gone', {
    bridges: [monobank],
    appRetry: true,
    seed: (qc) => qc.setQueryData(queryKeys.importRun('gone'), { item: { ...run, id: 'gone', sourceId: 'sm', provider: 'bridge:monobank' }, links }),
  })
  expect(await screen.findByText('This import run no longer exists.')).toBeInTheDocument()
  expect(screen.queryByText('Blue Bottle')).toBeNull()
  expect(reads).toBe(1)
})

it('offline with nothing loaded on this device, a run says so instead of an empty or loading page', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderAt('/settings/simplefin/history/r1')
  expect(await screen.findByTestId('offline-unavailable')).toHaveTextContent('Not available offline')
})

it('offline with nothing loaded on this device, the SimpleFIN history says so instead of an empty or loading page', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderAt('/settings/simplefin/history')
  expect(await screen.findByTestId('offline-unavailable')).toHaveTextContent('Not available offline')
})

describe('a run opened under the wrong provider redirects to its own page', () => {
  it('a bridge run under the SimpleFIN URL goes to its bridge', async () => {
    const router = renderAt('/settings/simplefin/history/r1', { runProvider: 'bridge:monobank', bridges: [monobank] })
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/bridges/monobank/history/r1'))
    expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
  })

  it('a SimpleFIN run under a bridge URL goes to SimpleFIN', async () => {
    const router = renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'simplefin', bridges: [monobank] })
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/simplefin/history/r1'))
    expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
  })

  it('a SimpleFIN run goes to Settings while SimpleFIN is off', async () => {
    window.econumoConfig = {}
    const router = renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'simplefin', bridges: [monobank] })
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
  })

  it('an Apple Wallet run goes to Apple Wallet, or to Settings while Apple Wallet is off', async () => {
    const router = renderAt('/settings/simplefin/history/r1', { runProvider: 'apple-wallet' })
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/apple-wallet'))
    window.econumoConfig = { IMPORT_SIMPLEFIN: true, IMPORT_APPLE_WALLET: false }
    const second = renderAt('/settings/simplefin/history/r1', { runProvider: 'apple-wallet' })
    await waitFor(() => expect(second.state.location.pathname).toBe('/settings'))
  })

  it('a run of a bridge that a confirmed list lacks goes to Settings', async () => {
    const router = renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'bridge:citybank', bridges: [monobank] })
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings'))
  })

  it('a run of a bridge that a restored list lacks, with the refresh failed, shows the error with retry', async () => {
    const router = renderAt('/settings/simplefin/history/r1', { runProvider: 'bridge:citybank', restored: [monobank], bridgeListFails: true })
    expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/simplefin/history/r1')
    server.use(http.get('*/api/v1/import/get-bridge-list', () => HttpResponse.json({ success: true, message: '', data: { items: [monobank, citybank] } })))
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/settings/bridges/citybank/history/r1'))
  })

  it('on a listed bridge\'s route, a failed refresh and a run of an unlisted bridge show one error row', async () => {
    const router = renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'bridge:citybank', restored: [monobank], bridgeListFails: true })
    expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Loading your data')).toBeNull())
    expect(screen.getAllByText(LIST_FAILED)).toHaveLength(1)
    expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1)
    expect(router.state.location.pathname).toBe('/settings/bridges/monobank/history/r1')
  })

  it('with the bridge list failed and nothing held it does not redirect', async () => {
    const router = renderAt('/settings/simplefin/history/r1', { runProvider: 'bridge:citybank', bridgeListFails: true })
    expect(await screen.findByText(LIST_FAILED)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/simplefin/history/r1')
  })
})

describe('on a phone, with no breadcrumbs', () => {
  beforeEach(() => {
    compact.value = true
  })

  it('the history names its source under the title', async () => {
    renderAt('/settings/bridges/monobank/history', { runProvider: 'bridge:monobank', bridges: [monobank, citybank] })
    expect(await screen.findByRole('heading', { level: 1, name: 'Import history' })).toBeInTheDocument()
    expect(await screen.findByText('Monobank')).not.toHaveRole('heading')
    expect(screen.queryByText('Citybank')).toBeNull()
  })

  it('a run page names its source under the title', async () => {
    renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'bridge:monobank', bridges: [monobank] })
    expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: 'Import run' })).toBeInTheDocument()
    expect(screen.getByText('Monobank')).toBeInTheDocument()
  })

  it('SimpleFIN\'s pages are named the same way', async () => {
    renderAt('/settings/simplefin/history')
    expect(await screen.findByRole('heading', { level: 1, name: 'Import history' })).toBeInTheDocument()
    expect(screen.getByText('SimpleFIN (legacy)')).toBeInTheDocument()
  })
})

const crumbs = () => within(screen.getByRole('navigation')).getAllByRole('link').map((link) => link.textContent)

it("breadcrumbs show the provider's name and lead to its pages", async () => {
  renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'bridge:monobank', bridges: [monobank] })
  expect(await screen.findByText('Blue Bottle')).toBeInTheDocument()
  expect(crumbs()).toEqual(['Settings', 'Automatic import', 'Monobank', 'Import history'])
  expect(screen.getByRole('link', { name: 'Automatic import' })).toHaveAttribute('href', '/settings/institutions')
  expect(screen.getByRole('link', { name: 'Monobank' })).toHaveAttribute('href', '/settings/bridges/monobank')
  expect(screen.getByRole('link', { name: 'Import history' })).toHaveAttribute('href', '/settings/bridges/monobank/history')
  expect(document.body.textContent).not.toContain('SimpleFIN')
})

it('a bridge history lists its runs linking under the bridge', async () => {
  renderAt('/settings/bridges/monobank/history', { runProvider: 'bridge:monobank', bridges: [monobank] })
  expect(await screen.findByRole('link', { name: /Completed with errors/ })).toHaveAttribute('href', '/settings/bridges/monobank/history/r1')
  expect(screen.getByRole('link', { name: 'Monobank' })).toHaveAttribute('href', '/settings/bridges/monobank')
  expect(crumbs()).toEqual(['Settings', 'Automatic import', 'Monobank'])
})

describe('a failed run', () => {
  const failed = { status: 'failed', importedCount: 0, queuedCount: 0, failedCount: 0 }
  const unreachable = { externalAccountId: '', message: 'The provider could not be reached', code: 'import.provider_unavailable' }

  it('shows its reason, naming the source, in the history and on its page, as past of this sync', async () => {
    renderAt('/settings/bridges/monobank/history', { runProvider: 'bridge:monobank', bridges: [monobank], item: { ...failed, errors: [unreachable] } })
    expect(await screen.findByText('Monobank could not be reached during this sync.')).toBeInTheDocument()
    expect(screen.queryByText('The provider could not be reached')).toBeNull()
    expect(screen.queryByText(/Try again in a few minutes/)).toBeNull()
    cleanup()
    renderAt('/settings/bridges/monobank/history/r1', { runProvider: 'bridge:monobank', bridges: [monobank], item: { ...failed, errors: [unreachable] }, links: [] })
    expect(await screen.findByText('Monobank could not be reached during this sync.')).toBeInTheDocument()
    expect(screen.queryByText('This run touched no transactions.')).toBeNull()
  })

  it('a rejected credential says so for that sync, without asking for a reconnect', async () => {
    const rejected = { externalAccountId: '', message: 'The saved connection is not valid', code: 'import.access_url_invalid' }
    renderAt('/settings/simplefin/history', { item: { ...failed, errors: [rejected] } })
    expect(await screen.findByText('SimpleFIN rejected the saved connection during this sync.')).toBeInTheDocument()
    expect(screen.queryByText(/Reconnect SimpleFIN/)).toBeNull()
    cleanup()
    renderAt('/settings/simplefin/history/r1', { item: { ...failed, errors: [rejected] }, links: [] })
    expect(await screen.findByText('SimpleFIN rejected the saved connection during this sync.')).toBeInTheDocument()
    expect(screen.queryByText('This run touched no transactions.')).toBeNull()
  })

  it('with no reason kept it still says the sync did not finish', async () => {
    renderAt('/settings/simplefin/history/r1', { item: { ...failed, errors: [] }, links: [] })
    expect(await screen.findByText('Failed')).toBeInTheDocument()
    expect(screen.getByText('The sync did not finish.')).toBeInTheDocument()
  })

  it('a completed run with no rows still says it touched none', async () => {
    renderAt('/settings/simplefin/history/r1', { item: { status: 'completed', errors: [] }, links: [] })
    expect(await screen.findByText('This run touched no transactions.')).toBeInTheDocument()
  })
})
