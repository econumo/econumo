import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { delay, http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { appRow } from '@/test/sidebarRows'
import { setToken } from '@/lib/storage'
import { usePendingInvites } from '@/features/connections/pendingInvites'
import { SharingSection } from './SharingSection'

const owner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }

const pendingAccount = {
  id: 'a-pending', owner, folderId: null, name: 'Shared cash', position: 0,
  currency: { id: 'cur-usd', code: 'USD', name: 'US Dollar', symbol: '$', fractionDigits: 2 },
  balance: '0', type: 1, icon: 'wallet',
  sharedAccess: [{ user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'user', isAccepted: 0 }],
}

const pendingBudget = {
  id: 'b-pending', ownerUserId: 'u2', name: 'Shared budget', startedAt: '2026-01-01 00:00:00', currencyId: 'cur-usd',
  access: [
    { user: owner, role: 'owner', isAccepted: 1 },
    { user: { id: 'u1', avatar: 'face:emerald', name: 'Ada' }, role: 'admin', isAccepted: 0 },
  ],
}

const testFolders = [
  { id: 'f1', name: 'General', position: 0, isVisible: 1 },
  { id: 'f2', name: 'Savings', position: 1, isVisible: 1 },
]

function Section() {
  const { invites } = usePendingInvites()
  return <SharingSection invites={invites} />
}

function renderSection() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/', element: <Section /> },
      { path: '/account/:id', element: <div>ACCOUNT PAGE</div> },
      { path: '/budget', element: <div>BUDGET PAGE</div> },
    ],
    { initialEntries: ['/'] },
  )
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
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('lists pending account and budget invites with owner, kind and role', async () => {
  server.use(...coreHandlers({ accounts: [pendingAccount], budgets: [pendingBudget], folders: testFolders }))
  renderSection()
  // the accounts and the budgets arrive by separate requests
  await waitFor(() => expect(screen.getAllByText('Partner invited you')).toHaveLength(2))
  expect(screen.getByText('Shared cash')).toBeInTheDocument()
  expect(screen.getByText('Shared budget')).toBeInTheDocument()
  expect(screen.getByText('Manage transactions')).toBeInTheDocument()
  expect(screen.getByText('Full control')).toBeInTheDocument()
})

it('account row shows the folder select immediately, preselected to the first folder, and accept posts accountId+folderId', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ accounts: [pendingAccount], folders: testFolders }),
    http.post('*/api/v1/account/accept-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared cash')
  expect(await screen.findByText('Choose a folder for this account')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('combobox')).toHaveValue('General'))
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  await waitFor(() => expect(body).toEqual({ accountId: 'a-pending', folderId: 'f1' }))
  expect(await screen.findByText('ACCOUNT PAGE')).toBeInTheDocument()
})

describe('beside a folder that holds only apps', () => {
  const appsFolder = { id: 'f-apps', name: 'Apps', position: 0, isVisible: 1 }

  // The app list answers last, as it can on a first load.
  async function acceptWith(folders: unknown[], preselected: string, answer: () => Response = () => HttpResponse.json({ success: true, message: '', data: [appRow({ folderId: 'f-apps' })] })) {
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    let body: unknown
    let release = () => {}
    const listed = new Promise<void>((resolve) => { release = resolve })
    server.use(
      ...coreHandlers({ accounts: [pendingAccount], folders: folders as typeof testFolders }),
      http.get('*/api/v1/apps/get-app-list', async () => {
        await listed
        return answer() as HttpResponse<null>
      }),
      http.post('*/api/v1/account/accept-access', async ({ request }) => {
        body = await request.json()
        return HttpResponse.json({ success: true, message: '', data: {} })
      }),
    )
    const user = userEvent.setup()
    renderSection()
    await screen.findByText('Shared cash')
    await user.click(screen.getByRole('combobox'))
    expect(await screen.findByRole('option', { name: 'Apps' })).toBeInTheDocument()
    await user.keyboard('{Escape}')
    // no folder is offered, and none is sent, before it is known which one holds only apps
    expect(screen.getByRole('combobox')).toHaveValue('')
    expect(screen.getByRole('button', { name: 'Accept' })).toBeDisabled()
    release()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Accept' })).toBeEnabled())
    expect(screen.getByRole('combobox')).toHaveValue(preselected)
    await user.click(screen.getByRole('button', { name: 'Accept' }))
    await waitFor(() => expect(body).toBeDefined())
    return body
  }

  it('the next folder is preselected', async () => {
    expect(await acceptWith([appsFolder, { id: 'f1', name: 'General', position: 1, isVisible: 1 }], 'General')).toEqual({ accountId: 'a-pending', folderId: 'f1' })
  })

  it('with no other folder it is preselected itself', async () => {
    expect(await acceptWith([appsFolder], 'Apps')).toEqual({ accountId: 'a-pending', folderId: 'f-apps' })
  })

  it('an app list that fails does not hold the invite', async () => {
    expect(await acceptWith([appsFolder], 'Apps', () => new HttpResponse(null, { status: 500 }))).toEqual({ accountId: 'a-pending', folderId: 'f-apps' })
  })

  it('a folder the user picked is sent without waiting for the app list', async () => {
    window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    let body: unknown
    server.use(
      ...coreHandlers({ accounts: [pendingAccount], folders: testFolders }),
      http.get('*/api/v1/apps/get-app-list', () => delay('infinite')),
      http.post('*/api/v1/account/accept-access', async ({ request }) => {
        body = await request.json()
        return HttpResponse.json({ success: true, message: '', data: {} })
      }),
    )
    const user = userEvent.setup()
    renderSection()
    await user.click(await screen.findByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'Savings' }))
    await user.click(screen.getByRole('button', { name: 'Accept' }))
    await waitFor(() => expect(body).toEqual({ accountId: 'a-pending', folderId: 'f2' }))
  })
})

it('accept posts the folder chosen in the select', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ accounts: [pendingAccount], folders: testFolders }),
    http.post('*/api/v1/account/accept-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared cash')
  await waitFor(() => expect(screen.getByRole('combobox')).toHaveValue('General'))
  await user.click(screen.getByRole('combobox'))
  await user.click(await screen.findByRole('option', { name: 'Savings' }))
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  await waitFor(() => expect(body).toEqual({ accountId: 'a-pending', folderId: 'f2' }))
})

it('marks hidden folders in the folder select', async () => {
  server.use(
    ...coreHandlers({
      accounts: [pendingAccount],
      folders: [...testFolders, { id: 'f3', name: 'Archive', position: 2, isVisible: 0 }],
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared cash')
  await waitFor(() => expect(screen.getByRole('combobox')).toHaveValue('General'))
  await user.click(screen.getByRole('combobox'))
  const hidden = await screen.findByRole('option', { name: 'Archive, Hidden folder' })
  expect(hidden).toHaveTextContent('visibility_off')
  const visible = screen.getByRole('option', { name: /General/ })
  expect(visible).not.toHaveTextContent('visibility_off')
})

it('account accept with zero folders shows a disabled general-folder option and omits folderId', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ accounts: [pendingAccount], folders: [] }),
    http.post('*/api/v1/account/accept-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared cash')
  expect(await screen.findByText('Choose a folder for this account')).toBeInTheDocument()
  await user.click(screen.getByRole('combobox'))
  expect(await screen.findByRole('option', { name: 'General (will be created)' })).toHaveAttribute('aria-disabled', 'true')
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  await waitFor(() => expect(body).toEqual({ accountId: 'a-pending', folderId: '' }))
})

it('budget accept posts immediately, sets the default budget and switches to it', async () => {
  let body: unknown
  let defaultBody: unknown
  server.use(
    ...coreHandlers({ budgets: [pendingBudget] }),
    http.post('*/api/v1/budget/accept-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { items: [] } })
    }),
    http.post('*/api/v1/user/update-budget', async ({ request }) => {
      defaultBody = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { user: { id: 'u1', name: 'Ada', avatar: 'face:emerald', options: [] } } })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared budget')
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  await waitFor(() => expect(body).toEqual({ budgetId: 'b-pending' }))
  await waitFor(() => expect(defaultBody).toEqual({ value: 'b-pending' }))
  expect(await screen.findByText('BUDGET PAGE')).toBeInTheDocument()
})

it('account decline confirms then posts accountId', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ accounts: [pendingAccount] }),
    http.post('*/api/v1/account/decline-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared cash')
  await user.click(screen.getByRole('button', { name: 'Decline' }))
  expect(await screen.findByText('Decline access to "Shared cash"?')).toBeInTheDocument()
  await user.click(screen.getAllByRole('button', { name: 'Decline' }).slice(-1)[0])
  await waitFor(() => expect(body).toEqual({ accountId: 'a-pending' }))
})

it('budget decline confirms then posts budgetId', async () => {
  let body: unknown
  server.use(
    ...coreHandlers({ budgets: [pendingBudget] }),
    http.post('*/api/v1/budget/decline-access', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
  const user = userEvent.setup()
  renderSection()
  await screen.findByText('Shared budget')
  await user.click(screen.getByRole('button', { name: 'Decline' }))
  expect(await screen.findByText('Decline access to "Shared budget"?')).toBeInTheDocument()
  await user.click(screen.getAllByRole('button', { name: 'Decline' }).slice(-1)[0])
  await waitFor(() => expect(body).toEqual({ budgetId: 'b-pending' }))
})

it('offline: accepting and declining an invite are disabled', async () => {
  server.use(...coreHandlers({ accounts: [pendingAccount], folders: testFolders }))
  renderSection()
  const accept = await screen.findByRole('button', { name: 'Accept' })
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Accept' })).toBeDisabled())
  expect(screen.getByRole('button', { name: 'Decline' })).toBeDisabled()
  expect(accept).toBeTruthy()
})
