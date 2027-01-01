import { render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureOwner, fixtureUsd } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { useSidebarStore, useUiStore } from '@/app/uiStore'
import { removeToken, setToken } from '@/lib/storage'
import type { AppDto } from '@/api/dto/apps'
import { appRow } from '@/test/sidebarRows'
import userEvent from '@testing-library/user-event'
import { SidebarTree } from './SidebarTree'

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('1023') ? compact : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function account(id: string, name: string, overrides: Record<string, unknown>) {
  return {
    id, owner: fixtureOwner, folderId: 'f1', name, position: 0,
    currency: fixtureUsd, balance: '0', type: 0, kind: 'none', negativeLimit: null, icon: 'wallet', sharedAccess: [], transactionsRevision: 1,
    ...overrides,
  }
}

const friend = { id: 'u2', avatar: 'face:blue', name: 'Bob' }

const accounts = [
  account('card', 'Visa', { kind: 'credit_card', balance: '-300', negativeLimit: '1000', position: 0 }),
  account('card90', 'Amex', { kind: 'credit_card', balance: '-900', negativeLimit: '1000', position: 1 }),
  account('cardFull', 'Store', { kind: 'credit_card', balance: '-1000', negativeLimit: '1000', position: 2 }),
  account('cardOver', 'Gas card', { kind: 'credit_card', balance: '-1050', negativeLimit: '1000', position: 3 }),
  account('check', 'Bank', { kind: 'checking', balance: '2340.5', negativeLimit: '500', position: 4 }),
  account('checkIn', 'Overdraft', { kind: 'checking', balance: '-200', negativeLimit: '500', position: 8 }),
  account('cardNoLimit', 'Debit', { kind: 'credit_card', balance: '-20', negativeLimit: null, position: 5 }),
  account('plain', 'Cash', { kind: 'none', balance: '10', position: 6 }),
  account('shared', 'Family', {
    kind: 'none', balance: '5', position: 7,
    sharedAccess: [{ user: friend, role: 'user', isAccepted: 1 }],
  }),
]

function renderTree(route = '/', collapsed = false) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/', element: <SidebarTree collapsed={collapsed} /> },
      { path: '/account/:id', element: <SidebarTree collapsed={collapsed} /> },
    ],
    { initialEntries: [route] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

async function tile(name: string) {
  return screen.findByRole('button', { name: new RegExp(`^${name}`) })
}

function stripFill(button: HTMLElement) {
  return within(button).queryByTestId('credit-strip-fill')
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(
    ...coreHandlers({ accounts }),
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
  mockViewport(true)
})

it('a credit card tile names its limit in the footer instead of the type, at the fixed height', async () => {
  renderTree()
  const button = await tile('Visa')
  expect(button).toHaveAccessibleName(expect.stringContaining('limit 1K'))
  expect(button).not.toHaveAccessibleName(expect.stringContaining('left'))
  expect(button).not.toHaveAccessibleName(expect.stringContaining('Credit card'))
  expect(button).toHaveClass('h-[108px]')
  const fill = stripFill(button)
  expect(fill).toHaveStyle({ width: '30%' })
  expect(fill).toHaveClass('bg-muted-foreground/60')
})

it('the strip turns amber at 90% used and stays full at the limit', async () => {
  renderTree()
  const fill90 = stripFill(await tile('Amex'))
  expect(fill90).toHaveStyle({ width: '90%' })
  expect(fill90).toHaveClass('bg-amber-500')
  const fillFull = stripFill(await tile('Store'))
  expect(fillFull).toHaveStyle({ width: '100%' })
  expect(fillFull).toHaveClass('bg-amber-500')
})

it('over the limit says so in words and fills the strip red', async () => {
  renderTree()
  const button = await tile('Gas card')
  expect(button).toHaveTextContent('50.00 over limit')
  expect(button).not.toHaveTextContent('$50.00')
  const fill = stripFill(button)
  expect(fill).toHaveStyle({ width: '100%' })
  expect(fill).toHaveClass('bg-destructive')
})

it('a checking account in the black shows its type but no left line or strip', async () => {
  renderTree()
  const button = await tile('Bank')
  expect(button).toHaveTextContent('Checking')
  expect(button).not.toHaveTextContent(/left/)
  expect(stripFill(button)).toBeNull()
})

it('a checking account below 0 shows its overdraft and its strip', async () => {
  renderTree()
  const button = await tile('Overdraft')
  expect(button).toHaveTextContent('overdraft 500')
  expect(stripFill(button)).toHaveStyle({ width: '40%' })
})

it('a credit card without a limit shows its type only', async () => {
  renderTree()
  const button = await tile('Debit')
  expect(button).toHaveTextContent('Credit card')
  expect(button).not.toHaveTextContent(/left/)
  expect(stripFill(button)).toBeNull()
})

it('an account of kind none shows no type', async () => {
  renderTree()
  const button = await tile('Cash')
  expect(button).not.toHaveTextContent(/Checking|Savings|Credit card/)
  expect(stripFill(button)).toBeNull()
})

it('a shared account tile is named as shared', async () => {
  renderTree()
  const button = await tile('Family')
  expect(button).toHaveAccessibleName(expect.stringContaining('Shared account'))
  expect(await tile('Cash')).not.toHaveAccessibleName(expect.stringContaining('Shared account'))
})

describe('desktop sidebar row', () => {
  beforeEach(() => mockViewport(false))

  const row = (name: string) => screen.findByRole('button', { name: new RegExp(`^${name}`) })
  const leftSpan = (button: HTMLElement, text: string) => within(button).getByText(new RegExp(text)).closest('span.tabular-nums') as HTMLElement

  it('a card row names its limit after the balance in a faint grey, as the tile does', async () => {
    renderTree()
    const button = await row('Visa')
    expect(button).toHaveTextContent('limit 1K')
    expect(button).not.toHaveTextContent(/left/)
    expect(button).toHaveTextContent('·')
    expect(leftSpan(button, 'limit 1K')).toHaveClass('text-muted-foreground/40')
    expect(button).toHaveAttribute('title', expect.stringContaining('· limit 1K'))
  })

  it('a checking row in its overdraft names the overdraft', async () => {
    renderTree()
    expect(await row('Overdraft')).toHaveTextContent('overdraft 500')
  })

  it('over the limit says so in a stronger grey', async () => {
    renderTree()
    const button = await row('Gas card')
    expect(button).toHaveTextContent('50.00 over limit')
    expect(button).not.toHaveTextContent('$50.00 over limit')
    expect(leftSpan(button, 'over limit')).toHaveClass('text-muted-foreground/70')
  })

  it('the selected row uses white tones', async () => {
    renderTree('/account/card')
    expect(leftSpan(await row('Visa'), 'limit')).toHaveClass('text-white/45')
  })

  it('the selected row over the limit uses the stronger white', async () => {
    renderTree('/account/cardOver')
    expect(leftSpan(await row('Gas card'), 'over limit')).toHaveClass('text-white/70')
  })

  it('a checking account in the black names its type instead of the overdraft', async () => {
    renderTree()
    const button = await row('Bank')
    expect(button).toHaveTextContent('Checking')
    expect(button).not.toHaveTextContent('overdraft')
    expect(leftSpan(button, 'Checking')).toHaveClass('text-muted-foreground/40')
    expect(button).toHaveAttribute('title', expect.stringContaining('· Checking'))
  })

  it('a card without a limit names its type; an account of kind none shows only the balance', async () => {
    renderTree()
    expect(await row('Debit')).toHaveTextContent('Credit card')
    const cash = await row('Cash')
    expect(cash).not.toHaveTextContent('·')
  })

  it('shows no strip, and no type beside a limit', async () => {
    renderTree()
    const button = await row('Visa')
    expect(stripFill(button)).toBeNull()
    expect(button).not.toHaveTextContent('Credit card')
    expect(screen.queryByTestId('credit-strip-fill')).toBeNull()
  })
})

describe('pending bank mark', () => {
  const hold = {
    id: 'p1', accountId: 'plain', sourceId: 's1', sourceName: 'Bank Bridge', payee: 'Corner Coffee', description: '',
    amount: '-4.50', currency: 'USD', date: '2026-07-14 09:30:00', checkedAt: '2026-07-14 10:00:00',
  }
  const mark = 'Pending bank transactions'
  const usePending = (rows: unknown[]) => server.use(...coreHandlers({ accounts, importPending: rows }))
  const row = (name: string) => screen.findByRole('button', { name: new RegExp(`^${name}`) })

  it('the desktop row of an account with holds carries the mark, others do not', async () => {
    mockViewport(false)
    usePending([hold])
    renderTree()
    const cash = await row('Cash')
    expect(await within(cash).findByRole('img', { name: mark })).toHaveAttribute('title', mark)
    expect(within(await row('Bank')).queryByRole('img', { name: mark })).toBeNull()
    expect(screen.getAllByRole('img', { name: mark })).toHaveLength(1)
  })

  it('the phone tile of an account with holds carries the mark', async () => {
    usePending([hold])
    renderTree()
    const cash = await tile('Cash')
    expect(await within(cash).findByRole('img', { name: mark })).toBeInTheDocument()
    expect(screen.getAllByRole('img', { name: mark })).toHaveLength(1)
  })

  it('the collapsed rail marks the account and names the state on its button', async () => {
    mockViewport(false)
    usePending([hold])
    renderTree('/', true)
    const cash = await screen.findByRole('button', { name: /Pending bank transactions/ })
    expect(cash).toHaveAccessibleName(`Cash · ${mark}`)
    expect(cash).toHaveAttribute('title', expect.stringContaining(`· ${mark}`))
    expect(within(cash).getByRole('img', { name: mark })).toBeInTheDocument()
    expect(screen.getAllByRole('img', { name: mark })).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Bank' })).toBeInTheDocument()
  })

  it('no holds, no mark anywhere', async () => {
    mockViewport(false)
    usePending([])
    const queryClient = renderTree()
    await row('Cash')
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.importPending)?.status).toBe('success'))
    expect(screen.queryByRole('img', { name: mark })).toBeNull()
  })
})

it('the prompt for a first account names no apps-only folder and leaves the choice to the dialog', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  server.use(
    ...coreHandlers({ accounts: [], folders: [{ id: 'f-apps', name: 'Tools', position: 0, isVisible: 1 }, { id: 'f1', name: 'Everyday', position: 1, isVisible: 1 }] }),
    http.get('*/api/v1/apps/get-app-list', () => HttpResponse.json({ success: true, message: '', data: [appRow({ folderId: 'f-apps' })] })),
  )
  renderTree()
  expect(await screen.findByText('Everyday')).toBeInTheDocument()
  await userEvent.setup().click(screen.getByRole('button', { name: /^Add account/ }))
  expect(useUiStore.getState().accountModal).toEqual({})
  useUiStore.setState({ accountModal: null })
})

describe('apps among the accounts', () => {
  const wallet = account('a-1', 'Wallet', { position: 0, sortKey: 'a0', balance: '12' })
  const bank = account('a-2', 'Bank', { position: 1, sortKey: 'a2', balance: '30' })
  const folders = [{ id: 'f1', name: 'Everyday', position: 0, isVisible: 1 }, { id: 'f2', name: 'Tools', position: 1, isVisible: 1 }]
  const notes = (over: Partial<AppDto> = {}) => appRow({ id: 'p-1', name: 'Notes', sortKey: 'a1', ...over })

  function serve(apps: AppDto[] | 'never' | 'fails', rows: unknown[] = [wallet, bank], inFolders: unknown[] = folders) {
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    server.use(
      ...coreHandlers({ accounts: rows, folders: inFolders }),
      http.get('*/api/v1/apps/get-app-list', async () => {
        if (apps === 'never') await delay('infinite')
        return apps === 'fails'
          ? new HttpResponse(null, { status: 500 })
          : HttpResponse.json({ success: true, message: '', data: apps })
      }),
    )
  }

  const rowNames = () => screen.getAllByRole('button')
    .filter((b) => b.getAttribute('aria-expanded') === null)
    .map((b) => /Wallet|Bank|Notes|Meals|Add account/.exec(b.getAttribute('aria-label') ?? b.textContent ?? '')?.[0])

  beforeEach(() => useSidebarStore.setState({ folderOpen: {}, appsOpen: true }))
  afterEach(removeToken)

  it.each(['row', 'tile', 'rail'] as const)('an app keyed between two accounts stands between them (%s)', async (layout) => {
    mockViewport(layout === 'tile')
    serve([notes()])
    renderTree('/', layout === 'rail')
    await screen.findByRole('button', { name: /^Notes/ })
    expect(rowNames()).toEqual(['Wallet', 'Notes', 'Bank'])
  })

  it('the rail is one flat list across the folders, without a separator', async () => {
    mockViewport(false)
    serve([notes({ id: 'p-2', name: 'Meals', folderId: 'f2' }), notes()])
    renderTree('/', true)
    await screen.findByRole('button', { name: 'Notes' })
    expect(rowNames()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals'])
    const rail = screen.getByRole('navigation')
    expect([...rail.children].map((el) => el.tagName)).toEqual(['BUTTON', 'BUTTON', 'BUTTON', 'BUTTON'])
  })

  it('an account tile and an app tile are as tall', async () => {
    serve([notes()])
    renderTree()
    expect(await screen.findByRole('button', { name: /^Notes/ })).toHaveClass('h-[108px]')
    expect(await tile('Wallet')).toHaveClass('h-[108px]')
  })

  it.each([['row', false], ['tile', true]] as const)('a folder of apps only shows no amount, one with accounts counts them only (%s)', async (_layout, compact) => {
    mockViewport(compact)
    serve([notes(), notes({ id: 'p-2', name: 'Meals', folderId: 'f2' })])
    renderTree()
    const tools = await screen.findByRole('button', { name: /^Tools/ })
    expect(tools).toHaveTextContent(/^Tools$/)
    expect(screen.getByRole('button', { name: /^Everyday/ })).toHaveTextContent(/42/)
  })

  it.each(['never', 'fails'] as const)('accounts show while the app list is missing (%s)', async (apps) => {
    mockViewport(false)
    serve(apps)
    renderTree()
    expect(await screen.findByRole('button', { name: /^Wallet/ })).toBeInTheDocument()
    expect(rowNames()).toEqual(['Wallet', 'Bank'])
    expect(screen.queryByText('Apps')).toBeNull()
  })

  it.each([['row', false], ['rail', true]] as const)('without an account both the prompt for the first one and the app show (%s)', async (_layout, collapsed) => {
    mockViewport(false)
    serve([notes({ folderId: 'f2' })], [])
    renderTree('/', collapsed)
    expect(await screen.findByRole('button', { name: 'Notes' })).toBeInTheDocument()
    expect(rowNames()).toEqual(['Add account', 'Notes'])
    expect(screen.getByText('Everyday')).toBeInTheDocument()
  })

  it.each([['no app', [], ['Add account']], ['a visible app', [notes({ folderId: 'f2' })], ['Add account', 'Notes']]] as const)(
    'with every account in a hidden folder the prompt shows beside %s', async (_case, apps, expected) => {
      mockViewport(false)
      serve([...apps], [{ ...wallet, folderId: 'f-hidden' }], [...folders, { id: 'f-hidden', name: 'Old', position: 2, isVisible: 0 }])
      renderTree()
      await waitFor(() => expect(rowNames()).toEqual(expected))
    },
  )

  it.each(['account/get-account-list', 'account/get-folder-list'])('no prompt while %s is loading', async (path) => {
    mockViewport(false)
    serve([], [])
    let answer = () => {}
    const held = new Promise<void>((resolve) => { answer = resolve })
    const list = path.includes('folder') ? folders : []
    server.use(http.get(`*/api/v1/${path}`, async () => {
      await held
      return HttpResponse.json({ success: true, message: '', data: { items: list } })
    }))
    const queryClient = renderTree()
    const loaded = path.includes('folder') ? queryKeys.accounts : queryKeys.folders
    await waitFor(() => expect(queryClient.getQueryState(loaded)?.status).toBe('success'))
    expect(screen.queryByRole('button', { name: /^Add account/ })).toBeNull()
    answer()
    expect(await screen.findByRole('button', { name: /^Add account/ })).toBeInTheDocument()
  })

  it('an account without a folder counts as shown: no prompt', async () => {
    mockViewport(false)
    serve([], [{ ...wallet, folderId: null }])
    renderTree()
    await screen.findByRole('button', { name: /^Wallet/ })
    expect(rowNames()).toEqual(['Wallet'])
  })

  it('apps without a place stand last in an Apps group with its own open state', async () => {
    mockViewport(false)
    serve([notes({ folderId: null, sortKey: '' })], [wallet, { ...bank, folderId: null }])
    renderTree()
    await screen.findByRole('button', { name: 'Notes' })
    expect(rowNames()).toEqual(['Wallet', 'Bank', 'Notes'])
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Apps' }))
    expect(rowNames()).toEqual(['Wallet', 'Bank'])
    expect(useSidebarStore.getState()).toMatchObject({ appsOpen: false, folderOpen: {} })
    await user.click(screen.getByRole('button', { name: /^Everyday/ }))
    expect(rowNames()).toEqual(['Bank'])
    expect(useSidebarStore.getState()).toMatchObject({ appsOpen: false, folderOpen: { f1: false } })
  })
})
