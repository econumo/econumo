import { render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { IDBFactory } from 'fake-indexeddb'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { resetDbForTests } from '@/lib/db'
import { setToken } from '@/lib/storage'
import { coreHandlers } from '@/test/fixtures'
import { server } from '@/test/msw'
import { importKey } from '@/test/importKey'
import { InstitutionsPage } from './InstitutionsPage'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))

const card = (state: string) => ({ externalAccountId: 'a1', externalName: 'Checking', externalCurrency: 'EUR', state, accountId: state === 'mapped' ? 'acc1' : '', queuedCount: 0, tapCount: 0, lastSeenAt: '' })
const source = (over: Record<string, unknown> = {}) => ({
  id: 's1', provider: 'ebridge:hub:northwind', name: 'Northwind Bank', status: 'active', createdAt: '2026-12-01 00:00:00',
  lastSyncedAt: '2026-12-02 10:00:00', lastRunStatus: 'completed', credentialCiphertext: '', cards: [card('mapped')], connectionId: 's1.0', connected: true, via: '', background: true, ...over,
})

function renderPage(data: Record<string, unknown> = {}) {
  server.use(
    http.get('*/api/v1/import/search-bank-list', () => HttpResponse.json({ success: true, message: '', data: { items: [], links: [] } })),
    ...coreHandlers(data),
  )
  const router = createMemoryRouter([{ path: '/settings/institutions', element: <InstitutionsPage /> }], { initialEntries: ['/settings/institutions'] })
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  setToken('t', 'u1')
})

it('lists every connected provider and links each to its own page', async () => {
  renderPage({
    importSources: [source(), source({ id: 's2', provider: 'simplefin', name: 'SimpleFIN' }), source({ id: 's3', provider: 'bridge:monobank', name: 'old name' }), source({ id: 's4', provider: 'apple-wallet', name: 'Apple Wallet' })],
    importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }],
  })
  const connected = within(await screen.findByRole('region', { name: 'Connected' }))
  await waitFor(() => expect(connected.getAllByRole('listitem').map((li) => li.querySelector('a')?.getAttribute('href'))).toEqual([
    '/settings/apple-wallet', '/settings/institutions/s1', '/settings/simplefin', '/settings/bridges/monobank',
  ]))
  expect(screen.getByText('Monobank')).toBeInTheDocument()
  expect(screen.getByText('SimpleFIN (legacy)')).toBeInTheDocument()
  expect(screen.queryByText(/^Let your transactions come in/)).toBeNull()
})

it.each([
  ['No payments yet', []],
  ['Needs mapping', [{ ...card('mapped'), lastSeenAt: '2026-12-02 10:00:00' }, card('unmapped')]],
  [/^Last payment 2026-12-0/, [{ ...card('mapped'), lastSeenAt: '2026-12-02 10:00:00' }, { ...card('ignored'), lastSeenAt: '2026-12-01 10:00:00' }]],
])('the Apple Wallet row says "%s"', async (text, cards) => {
  renderPage({ importSources: [source({ provider: 'apple-wallet', name: 'Apple Wallet', cards })] })
  const row = within(await screen.findByRole('region', { name: 'Connected' })).getByRole('link', { name: /^Apple Wallet ?On your iPhone/ })
  expect(within(row).getByText(text)).toBeInTheDocument()
})

it('with nothing connected it says what this is for', async () => {
  renderPage()
  expect(await screen.findByText(/^Let your transactions come in/)).toBeInTheDocument()
})

it('a connection whose bridge is gone does not count as one', async () => {
  renderPage({ importSources: [source({ provider: 'bridge:gone', name: 'Gone' })] })
  expect(await screen.findByText(/^Let your transactions come in/)).toBeInTheDocument()
})

it('a list that did not load is not taken for an empty one', async () => {
  renderPage()
  server.use(http.get('*/api/v1/import/get-source-list', () => HttpResponse.json({ success: false, message: 'down', code: 0, errors: {} }, { status: 500 })))
  expect(await screen.findByRole('alert')).toBeInTheDocument()
  expect(screen.queryByText(/^Let your transactions come in/)).toBeNull()
})

it.each([
  ['a sign-in before anything else', { connected: false, lastRunStatus: 'failed' }, true, 'Sign in'],
  ['the passphrase before what it hides', { lastRunStatus: 'failed' }, false, 'Enter your passphrase'],
  ['a sync problem', { lastRunStatus: 'failed', cards: [] }, true, 'The last sync had a problem'],
  ['accounts nobody has chosen a place for', { cards: [card('unmapped')] }, true, 'Choose where its accounts go'],
  ['only ignored accounts', { cards: [card('ignored')], lastSyncedAt: '' }, true, 'Choose where its accounts go'],
  ['nothing to do', { cards: [card('mapped'), card('ignored')], lastSyncedAt: '' }, true, 'Never synced'],
])('a row says %s', async (_name, over, unlocked, text) => {
  renderPage({ importSources: [source(over)], importCredentialKey: await importKey(unlocked) })
  expect(await screen.findByText(text)).toBeInTheDocument()
})

it('the built-in SimpleFIN is never signed out', async () => {
  renderPage({ importSources: [source({ provider: 'simplefin', name: 'SimpleFIN' })] })
  expect(await screen.findByText(/^Last synced/)).toBeInTheDocument()
  expect(screen.queryByText('Sign in')).toBeNull()
})

it('a row names the service behind the bank, and two logins at one service are two rows', async () => {
  renderPage({ importSources: [source({ via: 'Gather' }), source({ id: 's2', name: 'River Bank', bridge: 'ZenHub' })], importCredentialKey: await importKey() })
  const rows = within(await screen.findByRole('region', { name: 'Connected' })).getAllByRole('link')
  expect(rows.map((a) => a.getAttribute('href'))).toEqual(['/settings/institutions/s1', '/settings/institutions/s2'])
  expect(rows[0]).toHaveTextContent('via Gather')
  expect(rows[1]).toHaveTextContent('via ZenHub')
})
