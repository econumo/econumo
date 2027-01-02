import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { IsRestoringProvider, onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { toast } from 'sonner'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { coreHandlers } from '@/test/fixtures'
import { importKey } from '@/test/importKey'
import { server } from '@/test/msw'
import { InstitutionsPage } from './InstitutionsPage'
import { runSession } from './runSession'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))
vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn(), warning: vi.fn() } }))
vi.mock('./runSession', async (importOriginal) => ({ ...(await importOriginal<typeof import('./runSession')>()), runSession: vi.fn() }))
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const source = (over: Record<string, unknown> = {}) => ({
  id: 's1', provider: 'ebridge:hub:northwind', name: 'Northwind Bank', status: 'active', createdAt: '2026-12-01 00:00:00',
  lastSyncedAt: '', lastRunStatus: '', credentialCiphertext: '', cards: [], connectionId: 's1.0', connected: true, via: '', background: true, ...over,
})
const item = (over: Record<string, unknown> = {}) => ({
  provider: 'ebridge:hub:lakeside', name: 'Lakeside Bank', via: '', logo: '', needsNewerVersion: false, signupUrl: '', ...over,
})
const union = item({ provider: 'ebridge:hub:gather', name: 'Lakeside Credit Union', via: 'Gather', signupUrl: 'https://gather.example/signup' })

const MORE = 'There are more banks. Type the name of yours to find it.'

let key: unknown
let searches: { query: string; remote: boolean }[]

function renderPage({ local = [] as unknown[], remote = [] as unknown[], services = local, moreBanks = [] as unknown[], ...data }: Record<string, unknown[]> = {}, restoring = false) {
  server.use(
    http.get('*/api/v1/import/search-bank-list', ({ request }) => {
      const params = new URL(request.url).searchParams
      const query = params.get('query') ?? ''
      const isRemote = params.get('remote') === '1'
      searches.push({ query, remote: isRemote })
      return HttpResponse.json({ success: true, message: '', data: { items: query === '' ? services : isRemote ? remote : local, moreBanks: moreBanks.length > 0 } })
    }),
    ...coreHandlers({ importCredentialKey: key, ...data }),
  )
  const router = createMemoryRouter(
    [{ path: '/settings/institutions', element: <InstitutionsPage /> }, { path: '*', element: <p>elsewhere</p> }],
    { initialEntries: ['/settings/institutions'] },
  )
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <IsRestoringProvider value={restoring}><RouterProvider router={router} /></IsRestoringProvider>
    </QueryClientProvider>,
  )
  return { router, client, user: userEvent.setup() }
}
const field = () => screen.findByRole('textbox', { name: 'Type the name of your bank or institution' })

beforeEach(async () => {
  key = await importKey()
  searches = []
  window.econumoConfig = { IMPORT_SIMPLEFIN: true, IMPORT_APPLE_WALLET: false }
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  vi.mocked(runSession).mockReset()
  vi.mocked(trackEvent).mockClear()
  vi.mocked(toast.success).mockClear()
})

it('without a search it offers what can be connected, whichever kind of bridge it is', async () => {
  renderPage({ services: [item(), item({ provider: 'ebridge:hub:northwind', name: 'Northwind Bank' })], importSources: [source()], importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] })
  await userEvent.click(await screen.findByRole('button', { name: 'Show' }))
  const connect = await screen.findByRole('region', { name: 'Available connectors' })
  expect(await within(connect).findByRole('button', { name: 'Lakeside Bank' })).toBeInTheDocument()
  expect(await within(connect).findByRole('link', { name: 'Monobank' })).toHaveAttribute('href', '/settings/bridges/monobank')
  expect(within(connect).queryByText('Northwind Bank')).toBeNull()
})

it('names the bridge of every row, once', async () => {
  renderPage({
    services: [
      item({ bridge: 'ZenHub' }), item({ provider: 'ebridge:gather:gather', name: 'Gather', bridge: 'gather' }),
      item({ provider: 'ebridge:hub:old', name: 'Old Bank', bridge: 'ZenHub', needsNewerVersion: true }), item({ ...union, bridge: 'Gather' }),
      item({ ...union, name: 'River Bank', bridge: 'My bridge' }),
    ],
  })
  const list = await screen.findByRole('region', { name: 'Available connectors' })
  await within(list).findAllByRole('listitem')
  expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual([
    'LLakeside Bankvia ZenHub', 'GGather', expect.stringMatching(/^OOld Bankvia ZenHub/), 'LLakeside Credit Unionvia Gather', 'RRiver Bankvia Gather, My bridge',
  ])
})

it('what reaches many banks stays above the banks, whatever is typed', async () => {
  const sf = { provider: 'ebridge:hub:simplefin', bridge: 'SimpleFIN' }
  const { user } = renderPage({ services: [item({ ...sf, name: 'SimpleFIN', hub: true }), item({ name: 'Alpha Bank' })], local: [item({ ...sf, name: 'SimpleFIN', hub: true }), item({ ...sf, name: 'River Bank', via: 'SimpleFIN' })], importBridges: [{ provider: 'bridge:own', name: 'SimpleFIN at home' }] })
  await user.type(await field(), 'simplefin')
  const list = screen.getByRole('region', { name: 'Available connectors' })
  await waitFor(() => expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual(['SSimpleFIN', 'SSimpleFIN at home', 'RRiver Bankvia SimpleFIN']))
  await user.clear(await field())
  await waitFor(() => expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual(['SSimpleFIN', 'SSimpleFIN at home', 'AAlpha Bank']))
  expect(within(list).getByRole('heading', { name: 'Find your bank' })).toBeInTheDocument()
})

it.each([
  [['US', 'CA'], 'US and Canada'],
  [['GB'], 'UK'],
  [['GB', 'IE', 'FR'], '3 countries'],
])('the tile of a connector says where it works: %j', async (countries, text) => {
  renderPage({ services: [item({ provider: 'ebridge:hub:gather', name: 'Gather', bridge: 'Example', hub: true, countries }), item({ countries })] })
  const tile = await screen.findByRole('button', { name: /Gather/ })
  expect(tile).toHaveTextContent('via Example' + text)
  expect(screen.getByRole('button', { name: /Lakeside Bank/ })).not.toHaveTextContent(text)
})

it.each([[3, false], [4, true]])('with %i connectors the row scrolls sideways on a phone: %s', async (count, scrolls) => {
  renderPage({ services: Array.from({ length: count }, (_, i) => item({ provider: 'ebridge:hub:g' + i, name: 'Gather ' + i, hub: true })) })
  const row = (await screen.findByRole('button', { name: 'Gather 0' })).closest('ul')!
  expect(row.classList.contains('max-md:overflow-x-auto')).toBe(scrolls)
})

it('does not offer the built-in SimpleFIN', async () => {
  renderPage({ services: [item({ provider: 'ebridge:hub:simplefin', name: 'SimpleFIN', hub: true }), item()], importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] })
  const list = await screen.findByRole('region', { name: 'Available connectors' })
  await waitFor(() => expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual(['SSimpleFIN', 'MMonobank', 'LLakeside Bank']))
  expect(screen.queryByRole('button', { name: /^Show all/ })).toBeNull()
})

it('says so when there is nothing left to connect', async () => {
  const { user } = renderPage({ importSources: [source({ provider: 'bridge:monobank', name: 'Monobank' })], importBridges: [{ provider: 'bridge:monobank', name: 'Monobank' }] })
  await user.click(await screen.findByRole('button', { name: 'Show' }))
  expect(await screen.findByText('There is nothing more to connect right now.')).toBeInTheDocument()
  expect(within(screen.getByRole('region', { name: 'Available connectors' })).queryByRole('listitem')).toBeNull()
  expect(screen.queryByRole('textbox')).toBeNull()
})

it('a connected service stays on offer only where another bank is another connection', async () => {
  const hub = (name: string, signupUrl: string) => item({ provider: 'ebridge:hub:' + name.toLowerCase(), name, hub: true, signupUrl })
  renderPage({
    services: [hub('Gather', 'https://gather.example/signup'), hub('Plait', ''), item()],
    importSources: [source({ id: 's8', provider: 'ebridge:hub:gather', name: 'Gather' }), source({ id: 's9', provider: 'ebridge:hub:plait', name: 'Plait' })],
  })
  await userEvent.click(await screen.findByRole('button', { name: 'Show' }))
  const list = screen.getByRole('region', { name: 'Available connectors' })
  await waitFor(() => expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual(['PPlait', 'LLakeside Bank']))
})

it('names the banks of an intermediary below the connectors, connected or not', async () => {
  const river = { ...union, name: 'River Bank' }
  renderPage({ services: [item(), item({ provider: 'ebridge:hub:gather', name: 'Gather' }), river, union], importSources: [source({ id: 's9', provider: 'ebridge:hub:gather', name: 'Gather' })] })
  await userEvent.click(await screen.findByRole('button', { name: 'Show' }))
  const list = await screen.findByRole('region', { name: 'Available connectors' })
  await waitFor(() => expect(within(list).getAllByRole('listitem').map((r) => r.textContent)).toEqual([
    'LLakeside Bank', 'RRiver Bankvia Gather', 'LLakeside Credit Unionvia Gather',
  ]))
  expect(screen.queryByText(MORE)).toBeNull()
})

it('ends with one line about a bank that is not in the list', async () => {
  const { user } = renderPage({ services: [item({ provider: 'ebridge:hub:gather', name: 'Gather', hub: true, banksUrl: 'https://gather.example/banks' }), item()], local: [], moreBanks: [true] })
  expect(await screen.findByText(/It may still work with one of the connectors above/)).toBeInTheDocument()
  expect(screen.queryByText(MORE)).toBeNull()
  expect(within(screen.getByRole('region', { name: 'Available connectors' })).queryByRole('link')).toBeNull()
  await user.type(await field(), 'zzz')
  expect(await screen.findByText('Nothing found for this name.')).toBeInTheDocument()
  expect(screen.getByText(/It may still work with one of the connectors above/)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Gather' })).toBeEnabled()
})

it('says that there are more banks only when a search finds them', async () => {
  const { user } = renderPage({ services: [item()], local: [item()], moreBanks: [true] })
  expect(await screen.findByText(MORE)).toBeInTheDocument()
  await user.type(await field(), 'lake')
  await waitFor(() => expect(screen.queryByText(MORE)).toBeNull())
})

it('shows no row that a slower list would push down', async () => {
  let release!: () => void
  const held = new Promise<void>((resolve) => { release = resolve })
  renderPage()
  server.use(http.get('*/api/v1/import/search-bank-list', async () => {
    await held
    return HttpResponse.json({ success: true, message: '', data: { items: [item()] } })
  }))
  await act(() => new Promise((r) => { setTimeout(r, 100) }))
  expect(screen.queryByRole('listitem')).toBeNull()
  release()
  await waitFor(() => expect(screen.getAllByRole('listitem').map((r) => r.textContent)).toEqual(['LLakeside Bank']))
})

it('Retry on one failed list keeps the rows of the others', async () => {
  const failure = () => HttpResponse.json({ success: false, message: 'down', code: 0, errors: {} }, { status: 500 })
  const { user } = renderPage({ services: [item()] })
  server.use(http.get('*/api/v1/import/get-bridge-list', failure))
  const retry = await screen.findByRole('button', { name: 'Retry' }, { timeout: 15_000 })
  let asked = false
  server.use(http.get('*/api/v1/import/get-bridge-list', () => {
    asked = true
    return new Promise<never>(() => {})
  }))
  await user.click(retry)
  await waitFor(() => expect(asked).toBe(true))
  expect(screen.getByRole('button', { name: 'Lakeside Bank' })).toBeInTheDocument()
}, 20_000)

it('shows no row while the saved lists are being read', async () => {
  renderPage({ services: [item()] }, true)
  await act(() => new Promise((r) => { setTimeout(r, 100) }))
  expect(screen.queryByRole('listitem')).toBeNull()
})

it('folds the search and the list once something is connected', async () => {
  const { user } = renderPage({ services: [item()], local: [item()], importSources: [source({ provider: 'simplefin', name: 'SimpleFIN' })] })
  const show = await screen.findByRole('button', { name: 'Show' })
  expect(show).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByRole('textbox')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Lakeside Bank' })).toBeNull()
  await user.click(show)
  await user.type(await field(), 'lake')
  await user.click(screen.getByRole('button', { name: 'Hide' }))
  expect(screen.queryByRole('textbox')).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Show' }))
  expect(await field()).toHaveValue('')
})

it('a connection that arrives later does not fold what is in use', async () => {
  const { user, client } = renderPage({ services: [item()], local: [item()] })
  await user.type(await field(), 'lake')
  server.use(...coreHandlers({ importSources: [source({ provider: 'simplefin', name: 'SimpleFIN' })] }))
  await act(() => client.invalidateQueries({ queryKey: queryKeys.importSources }))
  const hide = await screen.findByRole('button', { name: 'Hide' })
  expect(await field()).toHaveValue('lake')
  await user.click(hide)
  expect(screen.queryByRole('textbox')).toBeNull()
})

it('with nothing connected there is nothing to fold', async () => {
  renderPage({ services: [item()] })
  expect(await screen.findByRole('button', { name: 'Lakeside Bank' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Hide' })).toBeNull()
})

describe('Apple Wallet', () => {
  const rows = async () => within(await screen.findByRole('region', { name: 'Available connectors' })).getAllByRole('listitem').map((r) => r.textContent)
  const wallet = source({ id: 'w1', provider: 'apple-wallet', name: 'Apple Wallet' })
  beforeEach(() => { window.econumoConfig = {} })

  it('is always first, whatever is typed', async () => {
    const { user } = renderPage({ services: [item({ name: 'Aardvark Bank' })], local: [item({ name: 'Wallet Bank' })], remote: [item({ name: 'Wall Bank' })] })
    await waitFor(async () => expect(await rows()).toEqual(['Apple WalletOn your iPhone', 'AAardvark Bank']))
    expect(screen.getByRole('link', { name: /^Apple Wallet/ })).toHaveAttribute('href', '/settings/apple-wallet')
    await user.type(await field(), 'wall')
    await waitFor(async () => expect(await rows()).toEqual(['Apple WalletOn your iPhone', 'WWallet Bank', 'WWall Bank']))
  })

  it('is all there is without a bridge, with no search for banks', async () => {
    renderPage()
    await waitFor(async () => expect(await rows()).toEqual(['Apple WalletOn your iPhone']))
    expect(screen.queryByRole('textbox')).toBeNull()
  })

  it('leaves the list once it is set up, and does not fold the banks', async () => {
    renderPage({ services: [item()], importSources: [wallet] })
    await waitFor(async () => expect(await rows()).toEqual(['LLakeside Bank']))
    expect(screen.queryByRole('button', { name: 'Hide' })).toBeNull()
  })
})

it('a long list is cut until asked for, and a search is not', async () => {
  const many = Array.from({ length: 70 }, (_, n) => item({ provider: `ebridge:hub:b${n}`, name: `Lakeside ${n}` }))
  const { user } = renderPage({ services: many, local: many })
  const all = await screen.findByRole('button', { name: 'Show all 70' })
  expect(screen.getAllByRole('listitem')).toHaveLength(5)
  await user.type(await field(), 'lake')
  await waitFor(() => expect(screen.getAllByRole('listitem')).toHaveLength(70))
  expect(all).not.toBeInTheDocument()
  await user.clear(await field())
  await user.click(await screen.findByRole('button', { name: 'Show all 70' }))
  expect(screen.getAllByRole('listitem')).toHaveLength(70)
})

it('offers the built-in SimpleFIN to nobody, but keeps it for who has it', async () => {
  const { user } = renderPage({ local: [item({ provider: 'ebridge:simplefin:simplefin', name: 'SimpleFIN' })], importSources: [source({ provider: 'simplefin', name: 'SimpleFIN' })] })
  const connected = await screen.findByRole('region', { name: 'Connected' })
  expect(await within(connected).findByRole('link', { name: /^SimpleFIN \(legacy\)/ })).toHaveAttribute('href', '/settings/simplefin')
  await user.click(await screen.findByRole('button', { name: 'Show' }))
  await user.type(await field(), 'simplefin')
  expect(await screen.findByRole('button', { name: 'SimpleFIN' })).toBeInTheDocument()
  expect(within(screen.getByRole('region', { name: 'Available connectors' })).queryByText('SimpleFIN (legacy)')).toBeNull()
})

it('one search goes through all bridges, and what they find elsewhere is added below', async () => {
  const { user } = renderPage({ local: [item()], remote: [union], importBridges: [{ provider: 'bridge:lakes', name: 'Lakes Direct' }] })
  await user.type(await field(), 'lake')
  await screen.findByRole('button', { name: /Lakeside Credit Union/ })
  const connect = screen.getByRole('region', { name: 'Available connectors' })
  expect(within(connect).getAllByRole('listitem').map((r) => r.textContent)).toEqual(['LLakes Direct', 'LLakeside Bank', 'LLakeside Credit Unionvia Gather'])
  expect(searches.filter((s) => s.remote)).toEqual([{ query: 'lake', remote: true }])
})

it('two letters are never sent to a bridge', async () => {
  const { user } = renderPage({ local: [item()] })
  await user.type(await field(), 'la')
  await screen.findByRole('button', { name: 'Lakeside Bank' })
  await act(() => new Promise((r) => { setTimeout(r, 600) }))
  expect(searches.some((s) => s.remote)).toBe(false)
})

it('says when only the search at the bridges failed, below what Econumo found itself', async () => {
  const { user } = renderPage({ local: [item()] })
  server.use(http.get('*/api/v1/import/search-bank-list', ({ request }) => new URL(request.url).searchParams.get('remote') === '1'
    ? HttpResponse.json({ success: false, message: 'down', code: 0, errors: {} }, { status: 500 })
    : HttpResponse.json({ success: true, message: '', data: { items: [item()] } })))
  await user.type(await field(), 'lake')
  expect(await screen.findByRole('alert')).toHaveTextContent(/\S/)
  expect(screen.getByRole('button', { name: 'Lakeside Bank' })).toBeInTheDocument()
})

it('says when nothing was found', async () => {
  const { user } = renderPage({ services: [item()] })
  await user.type(await field(), 'zzz')
  expect(await screen.findByText('Nothing found for this name.')).toBeInTheDocument()
})

it('does not say so when what was found is a connector above, under another of its names', async () => {
  const hub = item({ provider: 'ebridge:hub:gather', name: 'Bank Hub', hub: true })
  const { user } = renderPage({ services: [hub], local: [hub] })
  await user.type(await field(), 'hub bank')
  await waitFor(() => expect(searches).toContainEqual({ query: 'hub bank', remote: true }))
  await act(() => new Promise((r) => { setTimeout(r, 200) }))
  expect(screen.queryByText('Nothing found for this name.')).toBeNull()
  expect(screen.getAllByRole('listitem')).toHaveLength(1)
})

it('a bank through an intermediary first says what is needed', async () => {
  const { user } = renderPage({ local: [union] })
  await user.type(await field(), 'union')
  await user.click(await screen.findByRole('button', { name: /Lakeside Credit Union/ }))
  expect(await screen.findByText('Lakeside Credit Union connects through Gather. You need a Gather account with this institution added to it.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Get a Gather account' })).toHaveAttribute('href', 'https://gather.example/signup')
  expect(runSession).not.toHaveBeenCalled()
})

it('an intermediary picked by its own name says what is needed too', async () => {
  const { user } = renderPage({ services: [item({ name: 'Gather', signupUrl: 'https://gather.example/signup', banksUrl: 'https://gather.example/banks' })] })
  await user.click(await screen.findByRole('button', { name: /Gather/ }))
  expect(await screen.findByText('You need a Gather account with your institutions added to it.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Get a Gather account' })).toHaveAttribute('href', 'https://gather.example/signup')
  expect(screen.getByRole('link', { name: 'See which banks Gather supports' })).toHaveAttribute('href', 'https://gather.example/banks')
  expect(runSession).not.toHaveBeenCalled()
})

it.each([
  ['', 'Gather', 'https://gather.example/banks'],
  ['Gather', 'Lakeside Bank', null],
])('the first question of a service that connects at once links to its banks, unless a bank was picked (via "%s")', async (via, name, href) => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: 'key' } })))
  const question = { id: 'q1', title: '', text: 'Choose your bank on the page.', error: '' as const, fields: [], ok: false, image: '', resend: false, link: { url: 'https://gather.example/go', returns: false } }
  vi.mocked(runSession).mockImplementation((_, handlers) => {
    handlers.onWait?.(question)
    return new Promise(() => {})
  })
  const { user } = renderPage({ services: [item({ name, via, banksUrl: 'https://gather.example/banks' })] })
  await user.click(await screen.findByRole('button', { name: new RegExp(name) }))
  expect(await screen.findByText('Choose your bank on the page.')).toBeInTheDocument()
  const link = screen.queryByRole('link', { name: 'See which banks Gather supports' })
  expect(link?.getAttribute('href') ?? null).toBe(href)
})

it('an intermediary without a signup link connects at once, because the user needs no account there', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: 'key' } })))
  vi.mocked(runSession).mockReturnValue(new Promise(() => {}))
  const { user } = renderPage({ local: [item({ ...union, signupUrl: '' })] })
  await user.type(await field(), 'union')
  await user.click(await screen.findByRole('button', { name: /Lakeside Credit Union/ }))
  await waitFor(() => expect(runSession).toHaveBeenCalled())
  expect(screen.queryByText(/You need a Gather account/)).toBeNull()
})

it('an intermediary already in use lists its connections, and takes another login', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/import/start-bridge-connection', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: 'key' } })
  }))
  vi.mocked(runSession).mockReturnValue(new Promise(() => {}))
  const connected = [source({ id: 's9', provider: 'ebridge:hub:gather', name: 'River Bank', via: 'Gather' }), source({ id: 's10', provider: 'ebridge:hub:gather', name: 'Gather' })]
  const { user } = renderPage({ local: [union], importSources: connected })
  await user.click(await screen.findByRole('button', { name: 'Show' }))
  await user.type(await field(), 'union')
  await user.click(await screen.findByRole('button', { name: /Lakeside Credit Union/ }))
  const dialog = within(await screen.findByRole('dialog'))
  expect(dialog.getByText(/You already use Gather/)).toBeInTheDocument()
  expect(dialog.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/settings/institutions/s9', '/settings/institutions/s10'])
  await user.click(dialog.getByRole('button', { name: 'Connect another login' }))
  await waitFor(() => expect(runSession).toHaveBeenCalled())
  expect(body).toEqual({ provider: 'ebridge:hub:gather' })
})

it('a bank connected already opens its page from the search', async () => {
  const { user, router } = renderPage({ local: [item()], importSources: [source({ provider: 'ebridge:hub:lakeside', name: 'Lakeside Bank' })] })
  await user.click(await screen.findByRole('button', { name: 'Show' }))
  await user.type(await field(), 'lake')
  await user.click(await screen.findByRole('button', { name: 'Lakeside Bank' }))
  const dialog = within(await screen.findByRole('dialog'))
  expect(dialog.getByText('You already have a connection to Lakeside Bank. Open it, or connect another login.')).toBeInTheDocument()
  await user.click(dialog.getByRole('link'))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/institutions/s1'))
})

it('where the user needs no account, another bank of the same intermediary connects at once', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: 'key' } })))
  vi.mocked(runSession).mockReturnValue(new Promise(() => {}))
  const { user } = renderPage({ local: [item({ ...union, signupUrl: '' })], importSources: [source({ provider: 'ebridge:hub:gather', name: 'River Bank', via: 'Gather' })] })
  await user.click(await screen.findByRole('button', { name: 'Show' }))
  await user.type(await field(), 'union')
  await user.click(await screen.findByRole('button', { name: /Lakeside Credit Union/ }))
  await waitFor(() => expect(runSession).toHaveBeenCalled())
})

it('a service that needs a newer Econumo cannot be chosen', async () => {
  renderPage({ services: [item({ needsNewerVersion: true })] })
  expect(await screen.findByRole('button', { name: /Lakeside Bank/ })).toBeDisabled()
  expect(screen.getByText('Needs a newer version of Econumo')).toBeInTheDocument()
})

it('connecting ends on the page of the new connection, with no name in analytics', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: 'key' } })))
  vi.mocked(runSession).mockResolvedValue({ kind: 'accounts', answer: { kind: 'accounts', ask: null, error: '', retryAfter: 0, noAnswer: false, revision: 1, connection: 'c', answerKey: 'key', accounts: [], run: null, pendingCount: 0 } })
  const { user, router } = renderPage({ services: [item()] })
  await user.click(await screen.findByRole('button', { name: 'Lakeside Bank' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/settings/institutions/s5'))
  expect(vi.mocked(runSession).mock.calls[0][0]).toEqual({ sourceId: 's5', connectionId: 's5.0', answerKey: 'key', provider: 'ebridge:hub:lakeside', key, interactive: true, period: undefined, skipIfBusy: false })
  expect(vi.mocked(trackEvent).mock.calls).toContainEqual([METRICS.BRIDGE_CONNECT])
})

it('accounts that arrive after Cancel show up in the list without a jump to their page', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: true, message: '', data: { sourceId: 's5', connectionId: 's5.0', answerKey: '' } })))
  let arrive!: () => void
  vi.mocked(runSession).mockReturnValue(new Promise((resolve) => {
    arrive = () => resolve({ kind: 'accounts', answer: { kind: 'accounts', ask: null, error: '', retryAfter: 0, noAnswer: false, revision: 1, connection: 'c', answerKey: '', accounts: [], run: null, pendingCount: 0 } })
  }))
  const { user, router } = renderPage({ services: [item()] })
  await user.click(await screen.findByRole('button', { name: 'Lakeside Bank' }))
  await waitFor(() => expect(runSession).toHaveBeenCalled())
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  server.use(...coreHandlers({ importSources: [source({ id: 's5', provider: 'ebridge:hub:lakeside', name: 'Lakeside Bank' })] }))
  arrive()
  expect(await within(await screen.findByRole('region', { name: 'Connected' })).findByText('Lakeside Bank')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/settings/institutions')
  expect(toast.success).not.toHaveBeenCalled()
})

it('a refused start is said in the dialog and can be tried again', async () => {
  server.use(http.post('*/api/v1/import/start-bridge-connection', () => HttpResponse.json({ success: false, message: 'Not now', code: 0, errors: {} }, { status: 400 })))
  const { user } = renderPage({ services: [item()] })
  await user.click(await screen.findByRole('button', { name: 'Lakeside Bank' }))
  expect(await screen.findByText('Not now')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Try again' })).toBeEnabled()
})

it('nothing can be searched or connected offline', async () => {
  renderPage({ services: [item()] })
  const row = await screen.findByRole('button', { name: 'Lakeside Bank' })
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => onlineManager.setOnline(true))
  expect(row).toBeDisabled()
  expect(await field()).toBeDisabled()
})

it('a page that is not secure says so instead of connecting', async () => {
  Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  renderPage({ services: [item()] })
  expect(await screen.findByRole('button', { name: 'Lakeside Bank' })).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent('https')
})

it('a failed list of services shows the error row, and Retry loads it', async () => {
  let down = true
  renderPage()
  server.use(http.get('*/api/v1/import/search-bank-list', () => down
    ? HttpResponse.json({ success: false, message: 'down', code: 0, errors: {} }, { status: 500 })
    : HttpResponse.json({ success: true, message: '', data: { items: [item()] } })))
  const retry = await screen.findByRole('button', { name: 'Retry' }, { timeout: 15_000 })
  expect(screen.getByRole('alert')).toHaveTextContent('The list of bank connections could not be refreshed.')
  down = false
  await userEvent.click(retry)
  expect(await screen.findByRole('button', { name: /Lakeside Bank/ })).toBeInTheDocument()
}, 20_000)
