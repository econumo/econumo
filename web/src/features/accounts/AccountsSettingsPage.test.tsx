import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts as fixtureAccountsForAccess, fixtureFolders, fixtureUsd } from '@/test/fixtures'
import { useUiStore } from '@/app/uiStore'
import { useMoveRowStore } from '@/features/sidebar/useMoveRow'
import { AccountsSettingsPage } from './AccountsSettingsPage'

function mockViewport(compact = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023') ? compact : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter([{ path: '/settings/accounts', element: <AccountsSettingsPage /> }], {
    initialEntries: ['/settings/accounts'],
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockViewport()
  useUiStore.setState({ accountModal: null })
})

it('renders all folders (hidden marked) with their accounts', async () => {
  renderPage()
  expect(await screen.findByTestId('folder-General')).toBeInTheDocument()
  expect(screen.getByTestId('folder-Savings')).toBeInTheDocument()
  const hidden = screen.getByTestId('folder-Hidden')
  expect(within(hidden).getByLabelText('hidden')).toBeInTheDocument()
  expect(within(hidden).getByText('Under the mattress')).toBeInTheDocument()
  expect(within(screen.getByTestId('folder-General')).getByText('Cash')).toBeInTheDocument()
})

it('creates and renames folders via the prompt dialog', async () => {
  let created: unknown
  let updated: unknown
  server.use(
    http.post('*/api/v1/account/create-folder', async ({ request }) => {
      created = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'f-new', name: 'Investments', position: 3, isVisible: 1 } } })
    }),
    http.post('*/api/v1/account/update-folder', async ({ request }) => {
      updated = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureFolders[0], name: 'Renamed' } } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')

  await user.click(screen.getByRole('button', { name: /Create folder/ }))
  // Vue quirk kept: the validator allows 2-64 even though the message says 3-64,
  // so only a 1-char name trips the client-side error
  await user.type(await screen.findByLabelText('Name'), 'a')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  expect(await screen.findByText('Folder name must be 3-64 characters')).toBeInTheDocument()
  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'Investments')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  await waitFor(() => expect(created).toEqual({ name: 'Investments' }))

  await user.click(screen.getByRole('button', { name: 'folder actions General' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  const input = await screen.findByLabelText('Name')
  expect(input).toHaveValue('General')
  await user.clear(input)
  await user.type(input, 'Renamed')
  await user.click(screen.getByRole('button', { name: 'Update' }))
  await waitFor(() => expect(updated).toEqual({ id: 'f1', name: 'Renamed' }))
})

it('move down posts the relative move', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/account/move-folder', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { items: fixtureFolders } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'folder actions General' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Move down' }))
  // General (f1) swaps with Savings (f2), so it now sits directly after it.
  await waitFor(() =>
    expect(body).toEqual({ id: 'f1', afterId: 'f2' }),
  )
})

it('deleting a folder posts replace with the first other visible folder', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/account/replace-folder', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-Savings')
  await user.click(screen.getByRole('button', { name: 'folder actions Savings' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  expect(await screen.findByText('Are you sure you want to delete the folder “Savings”?')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(body).toEqual({ id: 'f2', replaceId: 'f1' }))
})

it('first folder has no move-up, and no delete while it holds an account', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'folder actions General' }))
  expect(await screen.findByRole('menuitem', { name: 'Move down' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Move up' })).not.toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument()
})

it('account delete confirm posts and removes; edit opens the account modal', async () => {
  let deleted: unknown
  server.use(
    http.post('*/api/v1/account/delete-account', async ({ request }) => {
      deleted = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'account actions Cash' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
  expect(await screen.findByText('Are you sure you want to delete the account “Cash”?')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  await waitFor(() => expect(deleted).toEqual({ id: 'a1' }))
  await waitFor(() => expect(screen.queryByText('Cash')).not.toBeInTheDocument())

  await user.click(screen.getByRole('button', { name: 'account actions Bank' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  expect(useUiStore.getState().accountModal?.account?.id).toBe('a2')
})

it('shared-with-me account row offers Decline instead of Delete; confirming posts delete-account', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const foreign = {
    id: 'a-foreign', owner: partner, folderId: 'f1', name: 'Shared wallet', position: 5,
    currency: fixtureUsd, balance: '10', type: 1, icon: 'wallet',
    sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'user' }],
  }
  let posted: unknown
  server.use(
    ...coreHandlers({
      accounts: [...fixtureAccountsForAccess, foreign],
      connections: [{ user: partner, sharedAccounts: [] }],
    }),
    http.post('*/api/v1/account/delete-account', async ({ request }) => {
      posted = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'account actions Shared wallet' }))
  expect(await screen.findByRole('menuitem', { name: 'Decline' })).toBeInTheDocument()
  expect(screen.queryByRole('menuitem', { name: 'Delete' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('menuitem', { name: 'Decline' }))
  expect(await screen.findByText('Are you sure you want to decline access to the account “Shared wallet”?')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Decline' }))
  await waitFor(() => expect(posted).toEqual({ id: 'a-foreign' }))
  await waitFor(() => expect(screen.queryByText('Shared wallet')).not.toBeInTheDocument())
})

it('access control: shared avatars, grant and revoke through the dialogs', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const sharedAccounts = [
    { ...fixtureAccountsForAccess[0], sharedAccess: [{ user: partner, role: 'user', isAccepted: 1 }] },
    ...fixtureAccountsForAccess.slice(1),
  ]
  let granted: unknown
  let revoked: unknown
  server.use(
    ...coreHandlers({
      accounts: sharedAccounts,
      connections: [{ user: partner, sharedAccounts: [] }],
    }),
    http.post('*/api/v1/account/grant-access', async ({ request }) => {
      granted = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
    http.post('*/api/v1/account/revoke-access', async ({ request }) => {
      revoked = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  const cluster = screen.getByTestId('shared-avatars-Cash')
  // each avatar in the cluster still names its user (title on the wrapper)
  expect(within(cluster).getByTitle('Ada')).toBeInTheDocument()
  expect(within(cluster).getByTitle('Partner')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'account actions Cash' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Access control' }))
  await user.click(await screen.findByRole('button', { name: /Partner/ }))
  await user.click(await screen.findByRole('button', { name: 'Full control' }))
  await waitFor(() => expect(granted).toEqual({ accountId: 'a1', userId: 'u2', role: 'admin' }))

  // the optimistic cache update relabels the row; revoke through the same path
  await user.click(await screen.findByRole('button', { name: /Partner/ }))
  await user.click(await screen.findByRole('button', { name: 'Revoke access' }))
  const revokeConfirm = await screen.findByRole('dialog', { name: 'Revoke access?' })
  await user.click(within(revokeConfirm).getByRole('button', { name: 'Revoke access' }))
  await waitFor(() => expect(revoked).toEqual({ accountId: 'a1', userId: 'u2' }))
})

it('clicking an account row opens its context menu (desktop)', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByText('Cash'))
  await user.click(await screen.findByRole('menuitem', { name: 'Edit' }))
  expect(useUiStore.getState().accountModal?.account?.id).toBe('a1')
  // the click on the portaled menu item must not bubble back to the row and reopen the menu
  await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
})

it('clicking a folder header opens the folder menu (desktop)', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-Savings')
  await user.click(screen.getByText('Savings'))
  expect(await screen.findByRole('menuitem', { name: 'Move up' })).toBeInTheDocument()
  expect(screen.getByRole('menuitem', { name: 'Hide' })).toBeInTheDocument()
})

it('hidden folders are visually distinct', async () => {
  renderPage()
  const hidden = await screen.findByTestId('folder-Hidden')
  expect(hidden).toHaveClass('border-dashed')
  expect(screen.getByTestId('folder-General')).not.toHaveClass('border-dashed')
})

it('folder reorder applies optimistically before the server responds', async () => {
  server.use(
    http.post('*/api/v1/account/move-folder', async () => {
      await delay('infinite')
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'folder actions General' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Move down' }))
  await waitFor(() => {
    const order = screen.getAllByTestId(/^folder-/).map((el) => el.dataset.testid)
    expect(order).toEqual(['folder-Savings', 'folder-General', 'folder-Hidden'])
  })
  await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
})

it('hiding a folder marks it immediately, before the server responds', async () => {
  server.use(
    http.post('*/api/v1/account/hide-folder', async () => {
      await delay('infinite')
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'folder actions General' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Hide' }))
  await waitFor(() => {
    const general = screen.getByTestId('folder-General')
    expect(within(general).getByLabelText('hidden')).toBeInTheDocument()
    expect(general).toHaveClass('border-dashed')
  })
})

it('shows the folders info box', async () => {
  renderPage()
  await screen.findByTestId('folder-General')
  expect(screen.getByText(/Accounts are organized into folders.*Press and hold a row in the menu to move it\./)).toBeInTheDocument()
})

it('collapses and expands a folder, persisting the choice', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  expect(screen.getByText('Cash')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'toggle folder General' }))
  expect(screen.queryByText('Cash')).not.toBeInTheDocument()
  // collapsed header shows the account count instead of the list
  expect(screen.getByTestId('folder-count-General')).toHaveTextContent('1')
  expect(JSON.parse(localStorage.getItem('settings.accounts.collapsedFolders') ?? '[]')).toEqual(['f1'])

  await user.click(screen.getByRole('button', { name: 'toggle folder General' }))
  expect(screen.getByText('Cash')).toBeInTheDocument()
  expect(JSON.parse(localStorage.getItem('settings.accounts.collapsedFolders') ?? '[]')).toEqual([])
})

it('starts collapsed for folders remembered in localStorage', async () => {
  localStorage.setItem('settings.accounts.collapsedFolders', JSON.stringify(['f2']))
  renderPage()
  await screen.findByTestId('folder-Savings')
  expect(screen.queryByText('Bank')).not.toBeInTheDocument()
  expect(screen.getByText('Cash')).toBeInTheDocument()
})

it('each folder header offers an add-account button preset to that folder', async () => {
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByRole('button', { name: 'add account to Savings' }))
  expect(useUiStore.getState().accountModal?.folderId).toBe('f2')
})

it('compact: the preview sheet lists connections and grants access in place', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  let granted: unknown
  server.use(
    ...coreHandlers({ connections: [{ user: partner, sharedAccounts: [] }] }),
    http.post('*/api/v1/account/grant-access', async ({ request }) => {
      granted = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  mockViewport(true)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByText('Cash'))
  await screen.findByText('Account details')
  await user.click(await screen.findByRole('button', { name: /Partner/ }))
  await user.click(await screen.findByRole('button', { name: 'Full control' }))
  await waitFor(() => expect(granted).toEqual({ accountId: 'a1', userId: 'u2', role: 'admin' }))
})

it('compact: the preview sheet shows the empty hint when the owner has no connections', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByText('Cash'))
  await screen.findByText('Account details')
  expect(await screen.findByText('No connections found')).toBeInTheDocument()
})

it('compact: the preview sheet shows a read-only access list to a non-admin member', async () => {
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const foreign = {
    id: 'a-foreign', owner: partner, folderId: 'f1', name: 'Shared wallet', position: 5,
    currency: fixtureUsd, balance: '10', type: 1, icon: 'wallet',
    sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'user', isAccepted: 1 }],
  }
  server.use(...coreHandlers({
    accounts: [...fixtureAccountsForAccess, foreign],
    connections: [{ user: partner, sharedAccounts: [] }],
  }))
  mockViewport(true)
  const user = userEvent.setup()
  renderPage()
  await screen.findByTestId('folder-General')
  await user.click(screen.getByText('Shared wallet'))
  await screen.findByText('Account details')
  expect(await screen.findByText('Owner')).toBeInTheDocument()
  expect(screen.getByText('Manage transactions')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Partner/ })).toBeNull()
  expect(screen.getByRole('button', { name: 'Decline' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
})

describe('moving a row with the keyboard', () => {
  const inFolder = (folder: string) =>
    within(screen.getByTestId(`folder-${folder}`)).queryAllByRole('button', { name: /^drag (?!folder)/ }).map((b) => b.getAttribute('aria-label')!.slice(5))

  async function press(code: string) {
    await act(async () => {
      fireEvent.keyDown(document.activeElement!, { code })
      // the sensor listens from the next task on
      await delay(0)
    })
  }

  async function grab(name: string) {
    screen.getByRole('button', { name: `drag ${name}` }).focus()
    await press('Space')
  }

  let moves: unknown[]
  beforeEach(() => {
    moves = []
    useMoveRowStore.setState({ current: null })
    server.use(
      http.post('*/api/v1/account/move-account', async ({ request }) => {
        moves.push(await request.json())
        return HttpResponse.json({ success: true, message: '', data: { items: fixtureAccountsForAccess } })
      }),
    )
  })

  it('the grip keeps the focus after a drop, and lifts nothing while the move is under way', async () => {
    const grip = () => screen.getByRole('button', { name: 'drag Bank' })
    let answer = () => {}
    server.use(http.post('*/api/v1/account/move-account', async () => {
      await new Promise<void>((resolve) => { answer = resolve })
      return HttpResponse.json({ success: true, message: '', data: { items: fixtureAccountsForAccess } })
    }))
    renderPage()
    await screen.findByTestId('folder-General')
    await grab('Bank')
    await press('ArrowDown')
    await press('Space')
    await waitFor(() => expect(useMoveRowStore.getState().current).not.toBeNull())
    expect(grip()).toBeEnabled()
    expect(grip()).toHaveFocus()
    await press('Space')
    await press('ArrowUp')
    expect(grip().closest('li')).not.toHaveClass('opacity-60')
    answer()
    await waitFor(() => expect(useMoveRowStore.getState().current).toBeNull())
    expect(grip()).toHaveFocus()
  })

  it('Escape after several steps puts the row back and sends nothing', async () => {
    renderPage()
    await screen.findByTestId('folder-General')
    await grab('Cash')
    await press('ArrowDown')
    expect(inFolder('Savings')).toEqual(['Cash', 'Bank', 'Euro Stash'])
    await press('ArrowDown')
    expect(inFolder('Savings')).toEqual(['Bank', 'Cash', 'Euro Stash'])
    await press('Escape')
    expect(inFolder('General')).toEqual(['Cash'])
    expect(inFolder('Savings')).toEqual(['Bank', 'Euro Stash'])
    expect(moves).toEqual([])
  })

  it.each([
    ['with rows', fixtureAccountsForAccess],
    ['empty', fixtureAccountsForAccess.filter((a) => a.folderId !== 'f2')],
  ])('passes over a folded folder %s', async (_name, accounts) => {
    server.use(...coreHandlers({ accounts }))
    localStorage.setItem('settings.accounts.collapsedFolders', JSON.stringify(['f2']))
    renderPage()
    await screen.findByTestId('folder-General')
    await grab('Cash')
    await press('ArrowDown')
    expect(inFolder('Hidden')).toEqual(['Cash', 'Under the mattress'])
    await press('Space')
    await waitFor(() => expect(moves).toEqual([{ id: 'a1', afterId: null, folderId: 'f-hidden' }]))
  })
})

it('offline: creating a folder and dragging are disabled', async () => {
  renderPage()
  await screen.findByTestId('folder-General')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('button', { name: 'Create folder' })).toBeDisabled()
  await waitFor(() => expect(screen.getAllByRole('button', { name: /^drag / })[0]).toBeDisabled())
})

describe('secondary line shows the limit or the type', () => {
  const base = fixtureAccountsForAccess[0]
  const accounts = [
    { ...base, id: 'k1', name: 'Visa', folderId: 'f1', balance: '-300', kind: 'credit_card', negativeLimit: '1000' },
    { ...base, id: 'k2', name: 'Current', folderId: 'f1', balance: '50', kind: 'checking', negativeLimit: '500' },
    { ...base, id: 'k3', name: 'Plain', folderId: 'f1', balance: '7', kind: 'none', negativeLimit: null },
    { ...base, id: 'k4', name: 'Zero card', folderId: 'f1', balance: '0', kind: 'credit_card', negativeLimit: '0' },
    { ...base, id: 'k5', name: 'Rainy day', folderId: 'f1', balance: '900', kind: 'savings', negativeLimit: null },
    { ...base, id: 'k6', name: 'Amex', folderId: 'f1', balance: '-20', kind: 'credit_card', negativeLimit: null },
  ]

  // amounts keep their symbol on the number's line (a no-break space); compare with plain spaces
  function rowText(name: string) {
    return screen.getByText(name).closest('li')!.textContent!.replace(/\u00a0/g, ' ')
  }

  it('reads balance, then the limit when one is set, else the type', async () => {
    server.use(...coreHandlers({ accounts }))
    renderPage()
    await screen.findByText('Visa')
    expect(rowText('Visa')).toContain('\u2212$300.00·limit 1K')
    expect(rowText('Visa')).not.toContain('Credit card')
    expect(rowText('Current')).toContain('$50.00·overdraft 500')
    expect(rowText('Current')).not.toContain('Checking')
    expect(rowText('Plain')).toContain('$7.00')
    expect(rowText('Plain')).not.toContain('·')
    expect(rowText('Zero card')).toContain('limit 0')
    expect(rowText('Rainy day')).toContain('$900.00·Savings')
    expect(rowText('Amex')).toContain('\u2212$20.00·Credit card')
    expect(rowText('Amex')).not.toContain('limit')
  })

  it('keeps the limit, not how far over it, for a card past its limit', async () => {
    server.use(...coreHandlers({ accounts: [{ ...accounts[0], balance: '-1200' }] }))
    renderPage()
    await screen.findByText('Visa')
    expect(rowText('Visa')).toContain('\u2212$1,200.00·limit 1K')
    expect(rowText('Visa')).not.toContain('over')
  })
})
