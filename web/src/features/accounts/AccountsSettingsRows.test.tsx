import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { toast } from 'sonner'
import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { FolderDto } from '@/api/dto/folder'
import { resetAppKeysForTests } from '@/features/apps/appKeys'
import i18n from '@/app/i18n'
import { useMoveRowStore } from '@/features/sidebar/useMoveRow'
import { removeToken, setToken } from '@/lib/storage'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { server } from '@/test/msw'
import { accountRow, appRow, folderRow } from '@/test/sidebarRows'
import { AccountsSettingsPage } from './AccountsSettingsPage'

const wallet = accountRow({ id: 'wallet', name: 'Wallet', position: 0, sortKey: 'a0' })
const notes = appRow({ id: 'notes', name: 'Notes', sortKey: 'a1' })
const bank = accountRow({ id: 'bank', name: 'Bank', position: 1, sortKey: 'a2' })
const meals = appRow({ id: 'meals', name: 'Meals', folderId: 'f2', sortKey: 'a3' })
const everyday = folderRow({ id: 'f1', name: 'Everyday', position: 0 })
const tools = folderRow({ id: 'f2', name: 'Tools', position: 1 })

const HEADER = 40
const ROW = 50
const GAP = 12

// jsdom has no layout: every section is a header over its rows.
function mockLayout() {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const section = this.closest('section')
    const row = this.closest('li')
    if (!section?.dataset.testid) {
      // dnd-kit's copy of the held row or folder, placed by its styles
      const { left, top, width, height } = (section?.parentElement ?? this).style
      return new DOMRect(...[left, top, width, height].map((v) => parseFloat(v) || 0))
    }
    let top = 0
    for (let el = section.previousElementSibling; el; el = el.previousElementSibling) {
      top += HEADER + el.querySelectorAll('li').length * ROW + GAP
    }
    const rows = [...section.querySelectorAll('li')]
    return row ? new DOMRect(0, top + HEADER + rows.indexOf(row) * ROW, 300, ROW) : new DOMRect(0, top, 300, HEADER + rows.length * ROW)
  })
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

interface Sent { path: string; body: unknown }
interface Options { accounts?: AccountDto[]; apps?: AppDto[] | null; folders?: FolderDto[]; user?: object }

// `apps: null`: the server does not answer with the app list. `answer` ends the write under way.
async function open({ accounts = [wallet, bank], apps = [notes, meals], folders = [everyday, tools], user = fixtureUser }: Options = {}) {
  const sent: Sent[] = []
  let answer: (response: Response) => void = () => {}
  const write = (path: string) => http.post(`*/api/v1/${path}`, async ({ request }) => {
    sent.push({ path, body: await request.json() })
    return new Promise<Response>((resolve) => { answer = resolve }) as Promise<HttpResponse<null>>
  })
  server.use(
    ...coreHandlers({ accounts, folders, user }),
    http.get('*/api/v1/apps/get-app-list', () => (apps ? ok(apps) : new HttpResponse(null, { status: 500 }))),
    http.get('*/api/v1/oauth/get-identity-list', () => ok([])),
    write('apps/move-app'),
    write('account/move-account'),
    write('account/replace-folder'),
    write('account/move-folder'),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/settings/accounts', element: <AccountsSettingsPage /> },
    ],
    { initialEntries: ['/settings/accounts'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await screen.findByTestId('folder-Everyday')
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  mockLayout()
  return { sent, router, queryClient, answer: (response: Response) => answer(response) }
}

const grip = (name: string) => screen.getByRole('button', { name: `drag ${name}` })
const grips = (section: HTMLElement) => within(section).queryAllByRole('button', { name: /^drag (?!folder)/ }).map((b) => b.getAttribute('aria-label')!.slice('drag '.length))
const rowsOf = (folder: string) => grips(screen.getByTestId(`folder-${folder}`))
const press = async (code: string, target: Element | Document = document) => {
  fireEvent.keyDown(target, { code, key: code })
  await act(() => new Promise((r) => setTimeout(r, 20)))
}

// Lifts a row by the keyboard, steps with the arrows and drops it.
async function carry(name: string, ...steps: ('ArrowUp' | 'ArrowDown')[]) {
  grip(name).focus()
  await press('Space', grip(name))
  for (const step of steps) {
    await press(step)
  }
  const shown = { everyday: rowsOf('Everyday'), tools: rowsOf('Tools') }
  await press('Space')
  return shown
}

beforeEach(() => {
  localStorage.clear()
  resetAppKeysForTests()
  useMoveRowStore.setState({ current: null })
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  setToken('tok', 'u1')
  vi.spyOn(toast, 'error').mockImplementation(() => '')
})

afterEach(() => {
  vi.restoreAllMocks()
  onlineManager.setOnline(true)
  removeToken()
})

it('an app stands in its folder with a grip, and opens its settings', async () => {
  const { router } = await open({ apps: [notes, meals, appRow({ id: 'gone', name: 'Gone', isInstalled: false })] })
  expect(rowsOf('Everyday')).toEqual(['Wallet', 'Notes', 'Bank'])
  expect(rowsOf('Tools')).toEqual(['Meals'])
  expect(grip('Notes')).toBeEnabled()
  await userEvent.click(grip('Notes'))
  expect(router.state.location.pathname).toBe('/settings/accounts')
  await userEvent.click(screen.getByRole('button', { name: 'Notes' }))
  const popup = await screen.findByRole('dialog')
  expect(within(popup).getByText('Notes')).toBeInTheDocument()
  // over this page, which stays as it is
  expect(router.state.location.pathname).toBe('/settings/accounts')
  expect(screen.getByTestId('folder-Everyday')).toBeInTheDocument()
  expect(router.state.location.search).toBe('?app=notes')
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(router.state.location.search).toBe('')
  expect(router.state.historyAction).toBe('POP')
})

it('the keyboard moves an app, and the preview stays until the move is done', async () => {
  const { sent, answer } = await open()
  const shown = await carry('Notes', 'ArrowUp')
  expect(shown.everyday).toEqual(['Notes', 'Wallet', 'Bank'])
  await waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'notes', afterId: null, folderId: 'f1' } }]))
  expect(rowsOf('Everyday')).toEqual(['Notes', 'Wallet', 'Bank'])
  // no row lifts meanwhile; the grips stay enabled, so the focus is not lost
  for (const name of ['Notes', 'Wallet', 'Bank', 'Meals']) {
    expect(grip(name)).toHaveAttribute('aria-disabled', 'true')
    expect(grip(name)).toBeEnabled()
  }

  // the new keys arrive with the app list; the accounts are still on their way
  let accounts: (response: Response) => void = () => {}
  const moved = { ...notes, sortKey: 'Zz' }
  server.use(
    http.get('*/api/v1/apps/get-app-list', () => ok([moved, meals])),
    http.get('*/api/v1/account/get-account-list', () => new Promise<Response>((resolve) => { accounts = resolve }) as Promise<HttpResponse<null>>),
  )
  answer(ok(moved))
  await act(() => new Promise((r) => setTimeout(r, 50)))
  expect(grip('Notes')).toHaveAttribute('aria-disabled', 'true')
  expect(rowsOf('Everyday')).toEqual(['Notes', 'Wallet', 'Bank'])
  accounts(ok({ items: [wallet, bank] }))
  await waitFor(() => expect(grip('Notes')).toHaveAttribute('aria-disabled', 'false'))
  expect(rowsOf('Everyday')).toEqual(['Notes', 'Wallet', 'Bank'])
})

it('an account dropped after an app is sent with the app as its anchor; a refusal puts it back', async () => {
  const { sent, answer } = await open()
  const shown = await carry('Wallet', 'ArrowDown')
  expect(shown.everyday).toEqual(['Notes', 'Wallet', 'Bank'])
  await waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'wallet', afterId: 'notes', folderId: 'f1' } }]))
  answer(HttpResponse.json({ success: false, message: 'No such folder', code: 0, errors: {} }, { status: 400 }))
  await waitFor(() => expect(rowsOf('Everyday')).toEqual(['Wallet', 'Notes', 'Bank']))
  expect(toast.error).toHaveBeenCalledWith('No such folder')
})

it('a row goes on into the next folder', async () => {
  const { sent } = await open()
  const shown = await carry('Bank', 'ArrowDown')
  expect(shown).toEqual({ everyday: ['Wallet', 'Notes'], tools: ['Bank', 'Meals'] })
  await waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'bank', afterId: null, folderId: 'f2' } }]))
})

it('the pointer moves an app before the row it is dropped on', async () => {
  const { sent } = await open()
  const at = (name: string) => ({ clientX: 10, clientY: grip(name).closest('li')!.getBoundingClientRect().top + 25, isPrimary: true, button: 0 })
  const step = async (name: string) => {
    fireEvent.pointerMove(document, at(name))
    await act(() => new Promise((r) => setTimeout(r, 20)))
  }
  fireEvent.pointerDown(grip('Meals'), at('Meals'))
  await step('Bank')
  await step('Notes')
  expect(rowsOf('Everyday')).toEqual(['Wallet', 'Meals', 'Notes', 'Bank'])
  fireEvent.pointerUp(document)
  expect(rowsOf('Everyday')).toEqual(['Wallet', 'Meals', 'Notes', 'Bank'])
  await waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'meals', afterId: 'wallet', folderId: 'f1' } }]))
})

it('the first ArrowUp on the first row of a folder goes to the end of the folder above', async () => {
  const { sent } = await open({ accounts: [wallet, bank, accountRow({ id: 'cash', name: 'Cash', folderId: 'f2', position: 2, sortKey: 'a4' })] })
  const shown = await carry('Meals', 'ArrowUp')
  expect(shown).toEqual({ everyday: ['Wallet', 'Notes', 'Bank', 'Meals'], tools: ['Cash'] })
  await waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'meals', afterId: 'bank', folderId: 'f1' } }]))
})

it('each press is one place, also across a folder', async () => {
  const { sent } = await open()
  const shown = await carry('Bank', 'ArrowDown', 'ArrowDown')
  expect(shown).toEqual({ everyday: ['Wallet', 'Notes'], tools: ['Meals', 'Bank'] })
  await waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'bank', afterId: 'meals', folderId: 'f2' } }]))
})

it('the very first and the very last row have no place further on', async () => {
  const { sent } = await open()
  expect((await carry('Wallet', 'ArrowUp')).everyday).toEqual(['Wallet', 'Notes', 'Bank'])
  expect((await carry('Meals', 'ArrowDown')).tools).toEqual(['Meals'])
  expect(sent).toEqual([])
})

it('the whole row of an app opens its settings, as the row of an account does', async () => {
  const { router } = await open()
  const row = screen.getByRole('button', { name: 'Notes' }).parentElement!
  expect(row.className).toBe(grip('Wallet').parentElement!.className)
  await userEvent.click(row)
  expect(await screen.findByRole('dialog')).toBeInTheDocument()
  await act(() => router.navigate(-1))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(router.state.location.pathname).toBe('/settings/accounts')
})

describe('without the folders', () => {
  const rows = () => screen.queryAllByRole('button', { name: /^drag / })

  it.each([
    ['unanswered', () => new Promise<never>(() => {})],
    ['failed', () => new HttpResponse(null, { status: 500 })],
  ] as const)('no row shows while the folder request is %s', async (state, respond) => {
    server.use(
      http.get('*/api/v1/account/get-folder-list', respond),
      ...coreHandlers({ accounts: [wallet, bank], folders: [everyday], user: fixtureUser }),
      http.get('*/api/v1/apps/get-app-list', () => ok([notes])),
      http.get('*/api/v1/oauth/get-identity-list', () => ok([])),
    )
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={createMemoryRouter([{ path: '*', element: <AccountsSettingsPage /> }])} />
      </QueryClientProvider>,
    )
    await waitFor(() => {
      expect(queryClient.getQueryData(['accounts'])).toBeDefined()
      expect(queryClient.getQueryData(['apps'])).toBeDefined()
      expect(queryClient.getQueryState(['folders'])?.status).toBe(state === 'failed' ? 'error' : 'pending')
    })
    await act(() => new Promise((r) => setTimeout(r, 20)))
    expect(rows()).toEqual([])
    expect(screen.queryByTestId('loose-rows')).toBeNull()
  })
})

it('a row put down where it was sends nothing', async () => {
  const { sent } = await open()
  await carry('Notes')
  await act(() => new Promise((r) => setTimeout(r, 50)))
  expect(sent).toEqual([])
  expect(grip('Notes')).toBeEnabled()
})

it('a row held when the connection goes stays where it was', async () => {
  const { sent } = await open()
  grip('Notes').focus()
  await press('Space', grip('Notes'))
  await press('ArrowUp')
  act(() => onlineManager.setOnline(false))
  await press('Space')
  expect(rowsOf('Everyday')).toEqual(['Wallet', 'Notes', 'Bank'])
  expect(sent).toEqual([])
  for (const name of ['Notes', 'Wallet']) {
    expect(grip(name)).toBeDisabled()
  }
})

it('a read-only user moves apps past accounts, but no account', async () => {
  const { sent } = await open({ user: { ...fixtureUser, accessLevel: 'readonly' } })
  await waitFor(() => expect(grip('Wallet')).toBeDisabled())
  expect(grip('Notes')).toBeEnabled()
  const shown = await carry('Notes', 'ArrowDown')
  expect(shown.everyday).toEqual(['Wallet', 'Bank', 'Notes'])
  await waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'notes', afterId: 'bank', folderId: 'f1' } }]))
})

it('apps of a list the server did not send now cannot be moved and are no anchor', async () => {
  const { sent, queryClient } = await open({ apps: null })
  act(() => void queryClient.setQueryData(['apps'], [notes, meals]))
  await waitFor(() => expect(rowsOf('Everyday')).toEqual(['Wallet', 'Notes', 'Bank']))
  expect(grip('Notes')).toBeDisabled()
  const shown = await carry('Bank', 'ArrowUp')
  expect(shown.everyday).toEqual(['Wallet', 'Bank', 'Notes'])
  await waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'bank', afterId: 'wallet', folderId: 'f1' } }]))
})

it('rows without a folder stand in trailing groups; the one of accounts takes no drops', async () => {
  const loose = accountRow({ id: 'loose', name: 'Loose', folderId: null, position: 2, sortKey: 'a9' })
  const unplaced = appRow({ id: 'unplaced', name: 'Unplaced', folderId: null, sortKey: '' })
  const { sent } = await open({ accounts: [wallet, bank, loose], apps: [notes, meals, unplaced] })
  const [accounts, apps] = screen.getAllByTestId('loose-rows')
  expect(accounts).toHaveTextContent('All accounts')
  expect(grips(accounts)).toEqual(['Loose'])
  expect(apps).toHaveTextContent('Apps')
  expect(grips(apps)).toEqual(['Unplaced'])

  // nothing below the last folder takes an account
  expect((await carry('Bank', 'ArrowDown', 'ArrowDown', 'ArrowDown', 'ArrowUp', 'ArrowUp')).everyday).toEqual(['Wallet', 'Notes', 'Bank'])
  expect(sent).toEqual([])
  const shown = await carry('Loose', 'ArrowUp')
  expect(shown.tools).toContain('Loose')
  await waitFor(() => expect(sent).toMatchObject([{ path: 'account/move-account', body: { id: 'loose', folderId: 'f2' } }]))
})

describe('the apps group', () => {
  const unplaced = (id: string, name: string) => appRow({ id, name, folderId: null, sortKey: '' })
  const apps = [notes, meals, unplaced('rates', 'Rates'), unplaced('goals', 'Goals')]
  const loose = accountRow({ id: 'loose', name: 'Loose', folderId: null, position: 2, sortKey: 'a9' })
  const groups = () => screen.getAllByTestId('loose-rows').map(grips)
  const inGroup = () => groups().at(-1)
  const at = (clientY: number) => ({ clientX: 10, clientY, isPrimary: true, button: 0 })
  const middle = (name: string) => grip(name).closest('li')!.getBoundingClientRect().top + 25
  const header = () => screen.getAllByTestId('loose-rows').at(-1)!.getBoundingClientRect().top + 10
  const step = async (clientY: number) => {
    fireEvent.pointerMove(document, at(clientY))
    await act(() => new Promise((r) => setTimeout(r, 20)))
  }
  const lift = async (name: string) => {
    fireEvent.pointerDown(grip(name), at(middle(name)))
    await step(middle(name) + 10)
  }
  const toGroup = [{ path: 'apps/move-app', body: { id: 'meals', afterId: null, folderId: null } }]

  it.each([['its header', header], ['a row of it', () => middle('Rates')]])('takes an app by the pointer over %s, always as the last', async (_where, over) => {
    const { sent } = await open({ apps })
    await lift('Meals')
    await step(over())
    expect(inGroup()).toEqual(['Rates', 'Goals', 'Meals'])
    // another row of the group gives no other place
    await step(middle('Goals'))
    expect(inGroup()).toEqual(['Rates', 'Goals', 'Meals'])
    fireEvent.pointerUp(document)
    expect(inGroup()).toEqual(['Rates', 'Goals', 'Meals'])
    await waitFor(() => expect(sent).toEqual(toGroup))
  })

  it('takes an app by the arrow keys past the group of accounts, and gives it back with one press up', async () => {
    const { sent } = await open({ apps, accounts: [wallet, bank, loose] })
    grip('Meals').focus()
    await press('Space', grip('Meals'))
    await press('ArrowDown')
    expect(groups()).toEqual([['Loose'], ['Rates', 'Goals', 'Meals']])
    await press('ArrowDown')
    expect(inGroup()).toEqual(['Rates', 'Goals', 'Meals'])
    await press('ArrowUp')
    expect(groups()).toEqual([['Loose'], ['Rates', 'Goals']])
    expect(rowsOf('Tools')).toEqual(['Meals'])
    await press('ArrowDown')
    await press('Space')
    expect(inGroup()).toEqual(['Rates', 'Goals', 'Meals'])
    await waitFor(() => expect(sent).toEqual(toGroup))
  })

  it('takes no account', async () => {
    const { sent } = await open({ apps })
    await lift('Wallet')
    for (const y of [header(), middle('Rates')]) {
      await step(y)
      expect(inGroup()).toEqual(['Rates', 'Goals'])
    }
    fireEvent.pointerUp(document)
    await act(() => new Promise((r) => setTimeout(r, 50)))
    expect(sent).toEqual([])
    expect(rowsOf('Everyday')).toEqual(['Wallet', 'Notes', 'Bank'])
  })

  it('the group of accounts takes no app', async () => {
    const { sent } = await open({ apps, accounts: [wallet, bank, loose] })
    await lift('Meals')
    await step(middle('Loose'))
    expect(groups()[0]).toEqual(['Loose'])
    fireEvent.pointerUp(document)
    await act(() => new Promise((r) => setTimeout(r, 50)))
    expect(sent).toEqual([])
  })

  it('an app of the group keeps its place there, also when it comes back', async () => {
    const { sent } = await open({ apps })
    await lift('Rates')
    await step(middle('Goals'))
    expect(inGroup()).toEqual(['Rates', 'Goals'])
    await step(middle('Meals'))
    expect(rowsOf('Tools')).toEqual(['Rates', 'Meals'])
    await step(header())
    expect(inGroup()).toEqual(['Rates', 'Goals'])
    fireEvent.pointerUp(document)
    await act(() => new Promise((r) => setTimeout(r, 50)))
    await carry('Rates', 'ArrowUp', 'ArrowDown')
    expect(inGroup()).toEqual(['Rates', 'Goals'])
    expect(sent).toEqual([])
  })

  it('the last app leaves it, and the group goes', async () => {
    const { sent } = await open({ apps: [notes, meals, unplaced('rates', 'Rates')] })
    expect((await carry('Rates', 'ArrowUp')).tools).toEqual(['Meals', 'Rates'])
    expect(rowsOf('Tools')).toEqual(['Meals', 'Rates'])
    expect(screen.queryByTestId('loose-rows')).toBeNull()
    await waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'rates', afterId: 'meals', folderId: 'f2' } }]))
  })
})

it('a collapsed folder counts its apps too', async () => {
  await open()
  await userEvent.click(screen.getByRole('button', { name: 'toggle folder Everyday' }))
  expect(screen.getByTestId('folder-count-Everyday')).toHaveTextContent('3')
})

describe('deleting a folder', () => {
  const remove = async (name: string) => {
    await userEvent.click(screen.getByRole('button', { name: `folder actions ${name}` }))
    await screen.findByRole('menuitem', { name: 'Edit' })
    return screen.queryByRole('menuitem', { name: 'Delete' })
  }

  it('the first folder can go when it holds no account; its rows go to the first visible one', async () => {
    const { sent } = await open({
      accounts: [{ ...wallet, folderId: 'f2' }],
      folders: [everyday, folderRow({ id: 'f0', name: 'Attic', position: 1, isVisible: 0 }), { ...tools, position: 2 }, folderRow({ id: 'f3', name: 'Trips', position: 3 })],
    })
    await userEvent.click((await remove('Everyday'))!)
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(sent).toEqual([{ path: 'account/replace-folder', body: { id: 'f1', replaceId: 'f2' } }]))
  })

  it('without another visible folder the rows go to the first other one', async () => {
    const { sent } = await open({
      folders: [everyday, folderRow({ id: 'f0', name: 'Attic', position: 1 }), { ...tools, position: 2 }].map((f) => ({ ...f, isVisible: 0 })),
    })
    await userEvent.click((await remove('Tools'))!)
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(sent).toEqual([{ path: 'account/replace-folder', body: { id: 'f2', replaceId: 'f1' } }]))
  })

  it('the first folder stays while it holds an account', async () => {
    await open()
    expect(await remove('Everyday')).toBeNull()
  })

  it('the only folder stays', async () => {
    await open({ accounts: [], folders: [everyday] })
    expect(await remove('Everyday')).toBeNull()
  })
})

describe('what a screen reader hears of a row or a folder that is moved', () => {
  const heard = () => screen.getByTestId('drag-status').textContent
  // dnd-kit has a region of its own, with raw ids in English by default
  const heardFromLibrary = () => document.querySelector('[id^="DndLiveRegion"]')!.textContent
  const lift = async (name: string) => {
    grip(name).focus()
    await press('Space', grip(name))
  }

  it('the name, the folder and the place on lift, on each step and on drop', async () => {
    const { answer } = await open()
    expect(heard()).toBe('')
    await lift('Notes')
    expect(heard()).toBe('Lifted: Notes, folder Everyday, position 2 of 3')
    await press('ArrowDown')
    expect(heard()).toBe('Notes, folder Everyday, position 3 of 3')
    await press('ArrowDown')
    expect(heard()).toBe('Notes, folder Tools, position 1 of 2')
    await press('ArrowDown')
    expect(heard()).toBe('Notes, folder Tools, position 2 of 2')
    await press('Space')
    expect(heard()).toBe('Dropped: Notes, folder Tools, position 2 of 2')
    expect(heardFromLibrary()).toBe('')
    // the lists fetched after the move say nothing more
    answer(ok([]) as Response)
    await waitFor(() => expect(useMoveRowStore.getState().current).toBeNull())
    expect(heard()).toBe('Dropped: Notes, folder Tools, position 2 of 2')
  })

  it('on cancel, the place the row is back at', async () => {
    await open()
    await lift('Wallet')
    await press('ArrowDown')
    await press('ArrowDown')
    expect(heard()).toBe('Wallet, folder Everyday, position 3 of 3')
    await press('Escape')
    expect(heard()).toBe('Move cancelled: Wallet, folder Everyday, position 1 of 3')
    expect(heardFromLibrary()).toBe('')
  })

  it('a step back to where it was lifted is a step like any other', async () => {
    await open()
    await lift('Notes')
    await press('ArrowDown')
    await press('ArrowUp')
    expect(heard()).toBe('Notes, folder Everyday, position 2 of 3')
  })

  it('the apps group is not called a folder', async () => {
    await open({ apps: [notes, appRow({ id: 'chart', name: 'Chart', folderId: null })] })
    await lift('Chart')
    expect(heard()).toBe('Lifted: Chart, Apps, position 1 of 1')
  })

  it('a drop that the lost connection undoes is a cancelled move', async () => {
    const { sent } = await open()
    await lift('Notes')
    await press('ArrowUp')
    act(() => onlineManager.setOnline(false))
    await press('Space')
    expect(heard()).toBe('Move cancelled: Notes, folder Everyday, position 2 of 3')
    expect(sent).toEqual([])
  })

  it('without app anchors the drop tells where the row lands, not where it was let go', async () => {
    await open({ apps: null })
    await lift('Wallet')
    await press('ArrowDown')
    await press('Space')
    expect(heard()).toBe('Dropped: Wallet, folder Everyday, position 2 of 2')
  })

  describe('a folder', () => {
    const trips = folderRow({ id: 'f3', name: 'Trips', position: 2 })
    const liftFolder = async (name: string) => {
      const folderGrip = screen.getByRole('button', { name: `drag folder ${name}` })
      folderGrip.focus()
      await press('Space', folderGrip)
    }

    it('the name and the place on lift, on each step and on drop', async () => {
      const { sent, queryClient, answer } = await open({ folders: [everyday, tools, trips] })
      await liftFolder('Everyday')
      expect(heard()).toBe('Lifted: Everyday, position 1 of 3')
      await press('ArrowDown')
      expect(heard()).toBe('Everyday, position 2 of 3')
      await press('ArrowDown')
      expect(heard()).toBe('Everyday, position 3 of 3')
      await press('ArrowUp')
      expect(heard()).toBe('Everyday, position 2 of 3')
      await press('Space')
      expect(heard()).toBe('Dropped: Everyday, position 2 of 3')
      expect(heardFromLibrary()).toBe('')
      await waitFor(() => expect(sent).toEqual([{ path: 'account/move-folder', body: { id: 'f1', afterId: 'f2' } }]))
      answer(ok({ items: [tools, everyday, trips] }))
      await waitFor(() => expect(queryClient.isMutating()).toBe(0))
      expect(heard()).toBe('Dropped: Everyday, position 2 of 3')
    })

    it('on cancel, the place it is back at', async () => {
      const { sent } = await open({ folders: [everyday, tools, trips] })
      await liftFolder('Trips')
      await press('ArrowUp')
      expect(heard()).toBe('Trips, position 2 of 3')
      await press('Escape')
      expect(heard()).toBe('Move cancelled: Trips, position 3 of 3')
      expect(heardFromLibrary()).toBe('')
      expect(sent).toEqual([])
    })

    it('a step back to where it was lifted is a step like any other', async () => {
      await open({ folders: [everyday, tools, trips] })
      await liftFolder('Tools')
      await press('ArrowDown')
      await press('ArrowUp')
      expect(heard()).toBe('Tools, position 2 of 3')
      await press('Space')
      expect(heard()).toBe('Dropped: Tools, position 2 of 3')
    })

    it('a drop that the lost connection undoes is a cancelled move', async () => {
      const { sent } = await open({ folders: [everyday, tools, trips] })
      await liftFolder('Everyday')
      await press('ArrowDown')
      act(() => onlineManager.setOnline(false))
      await press('Space')
      expect(heard()).toBe('Move cancelled: Everyday, position 1 of 3')
      // nor is it sent once the connection is back
      act(() => onlineManager.setOnline(true))
      await act(() => new Promise((r) => setTimeout(r, 50)))
      expect(sent).toEqual([])
    })
  })

  it('every grip is described in the language of the app', async () => {
    await open()
    const described = (name: string) => document.getElementById(grip(name).getAttribute('aria-describedby')!)!.textContent
    for (const name of ['Wallet', 'Notes', 'folder Everyday']) {
      expect(described(name)).toMatch(/^To move an item, press the space bar\./)
    }
    await act(() => i18n.changeLanguage('de'))
    try {
      for (const name of ['Wallet', 'Notes', 'folder Everyday']) {
        expect(described(name)).toMatch(/Leertaste/)
      }
    } finally {
      await act(() => i18n.changeLanguage('en'))
    }
  })
})
