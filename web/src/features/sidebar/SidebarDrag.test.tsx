import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { useSidebarStore } from '@/app/uiStore'
import { resetAppKeysForTests } from '@/features/apps/appKeys'
import { useOfflineLaunchers } from '@/features/apps/useOfflineRecord'
import { HOLD_MS } from '@/features/accounts/HistoryDrag'
import { removeToken, setToken } from '@/lib/storage'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { server } from '@/test/msw'
import { accountRow, appRow, folderRow } from '@/test/sidebarRows'
import { SidebarTree } from './SidebarTree'
import { useMoveRowStore } from './useMoveRow'
import { type GroupRects, targetAt } from './useSidebarDrag'

vi.mock('@/features/apps/useOfflineRecord', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/apps/useOfflineRecord')>()
  const { useAppList } = await import('@/features/apps/queries')
  const useOfflineLaunchers = vi.fn((): AppDto[] => [])
  return {
    ...actual,
    useOfflineLaunchers,
    useLauncherApps: () => [...(useAppList().data?.filter((a) => a.isInstalled) ?? []), ...useOfflineLaunchers()],
  }
})

const box = (left: number, top: number, right: number, bottom: number) => ({ left, top, right, bottom })

describe('targetAt', () => {
  describe('list', () => {
    const rects: GroupRects[] = [
      { folderId: 'f1', synthetic: false, box: box(0, 0, 300, 142), rows: [{ id: 'a', box: box(0, 40, 300, 90) }, { id: 'b', box: box(0, 92, 300, 142) }] },
      { folderId: 'folded', synthetic: false, box: box(0, 146, 300, 186), rows: [] },
      { folderId: 'apps', synthetic: true, box: box(0, 190, 300, 290), rows: [{ id: 'z', box: box(0, 230, 300, 280) }] },
    ]
    const at = (x: number, y: number) => targetAt(rects, { x, y }, 'list')

    it('the halves of a row are upper and lower, whatever the side', () => {
      expect(at(290, 41)).toEqual({ kind: 'row', id: 'a', side: 'before' })
      expect(at(10, 89)).toEqual({ kind: 'row', id: 'a', side: 'after' })
      expect(at(10, 93)).toEqual({ kind: 'row', id: 'b', side: 'before' })
    })

    it('between two rows the nearer one counts', () => {
      expect(at(10, 90.5)).toEqual({ kind: 'row', id: 'a', side: 'after' })
      expect(at(10, 91.5)).toEqual({ kind: 'row', id: 'b', side: 'before' })
    })

    it('a header and a folded folder mean the end of the folder', () => {
      expect(at(10, 20)).toEqual({ kind: 'folder', folderId: 'f1' })
      expect(at(10, 160)).toEqual({ kind: 'folder', folderId: 'folded' })
    })

    it('a group that is no folder is one target: its header, rows and the rest of it alike', () => {
      for (const y of [200, 231, 250, 279]) {
        expect(at(10, y)).toEqual({ kind: 'folder', folderId: 'apps' })
      }
    })

    it('the space outside takes nothing', () => {
      expect(at(10, 144)).toBeNull()
      expect(at(400, 60)).toBeNull()
    })
  })

  describe.each([2, 3])('a grid of %i columns', (columns) => {
    const tile = (i: number) => {
      const [col, line] = [i % columns, Math.floor(i / columns)]
      return box(col * 108, 50 + line * 116, col * 108 + 100, 50 + line * 116 + 108)
    }
    const count = columns + 1 // the last line holds one tile
    const rects: GroupRects[] = [{
      folderId: 'f1', synthetic: false, box: box(0, 0, columns * 108 - 8, 274),
      rows: Array.from({ length: count }, (_, i) => ({ id: `t${i}`, box: tile(i) })),
    }]
    const at = (x: number, y: number) => targetAt(rects, { x, y }, 'grid')

    it('the halves of a tile are left and right, whatever the height', () => {
      for (let i = 0; i < count; i++) {
        const { left, top, bottom } = tile(i)
        expect(at(left + 5, bottom - 5)).toEqual({ kind: 'row', id: `t${i}`, side: 'before' })
        expect(at(left + 95, top + 5)).toEqual({ kind: 'row', id: `t${i}`, side: 'after' })
      }
    })

    it('between two tiles the nearer one counts', () => {
      expect(at(102, 60)).toEqual({ kind: 'row', id: 't0', side: 'after' })
      expect(at(106, 60)).toEqual({ kind: 'row', id: 't1', side: 'before' })
    })

    it('the gap after the last tile and the header mean the end of the folder', () => {
      expect(at(150, 200)).toEqual({ kind: 'folder', folderId: 'f1', pastLast: true })
      expect(at(10, 20)).toEqual({ kind: 'folder', folderId: 'f1' })
    })
  })
})

const wallet = accountRow({ id: 'wallet', name: 'Wallet', position: 0, sortKey: 'a0' })
const bank = accountRow({ id: 'bank', name: 'Bank', position: 1, sortKey: 'a2' })
const notes = appRow({ id: 'notes', name: 'Notes', sortKey: 'a1' })
const meals = appRow({ id: 'meals', name: 'Meals', folderId: 'f2', sortKey: 'a3' })
const folders = [folderRow({ id: 'f1', name: 'Everyday', position: 0 }), folderRow({ id: 'f2', name: 'Tools', position: 1 })]

const HEADER = 40
const ROW = 50
const GAP = 10
let viewHeight = 1_000

// jsdom has no layout: each folder is a header over its rows, two tiles a line in the grid.
function mockLayout(compact: boolean) {
  const heightOf = (rows: number) => HEADER + Math.ceil(rows / (compact ? 2 : 1)) * ROW
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const rect = (x: number, y: number, width: number, height: number) => new DOMRect(x, y, width, height)
    const group = this.closest<HTMLElement>('nav > [data-slot="collapsible"]')
    if (this.dataset.testid === 'scroller') return rect(0, 0, 300, viewHeight)
    if (!group) return rect(0, 0, 0, 0)
    let top = 0
    for (let el = group.previousElementSibling; el; el = el.previousElementSibling) {
      top += heightOf(el.querySelectorAll('li').length) + GAP
    }
    const rows = [...group.querySelectorAll('li')]
    if (this === group) return rect(0, top, 300, heightOf(rows.length))
    const at = rows.indexOf(this as HTMLLIElement)
    if (at === -1) return rect(0, 0, 0, 0)
    return compact
      ? rect((at % 2) * 150, top + HEADER + Math.floor(at / 2) * ROW, 150, ROW)
      : rect(0, top + HEADER + at * ROW, 300, ROW)
  })
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

interface Sent { path: string; body: unknown }

// `cached`: the app list is the one of an earlier visit, and the server does not answer a new one.
interface Options { cached?: boolean; compact?: boolean; collapsed?: boolean; apps?: AppDto[]; user?: object }

// Opens the sidebar and keeps what the two writes were sent; `answer` ends the held one.
async function open({ cached = false, compact = false, collapsed = false, apps = [notes, meals], user = fixtureUser }: Options = {}) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: compact, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  const sent: Sent[] = []
  let answer: (response: Response) => void = () => {}
  const write = (path: string) => http.post(`*/api/v1/${path}`, async ({ request }) => {
    sent.push({ path, body: await request.json() })
    return new Promise<Response>((resolve) => { answer = resolve }) as Promise<HttpResponse<null>>
  })
  server.use(
    ...coreHandlers({ accounts: [wallet, bank], folders, user }),
    http.get('*/api/v1/apps/get-app-list', () => (cached ? new HttpResponse(null, { status: 500 }) : ok(apps))),
    http.get('*/api/v1/oauth/get-identity-list', () => ok([])),
    write('apps/move-app'),
    write('account/move-account'),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  if (cached) {
    queryClient.setQueryData(queryKeys.apps, apps)
  }
  const element = <div data-testid="scroller" style={{ overflowY: 'auto' }}><SidebarTree collapsed={collapsed} /></div>
  const router = createMemoryRouter([{ path: '*', element }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await row('Notes')
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  mockLayout(compact)
  vi.useFakeTimers({ shouldAdvanceTime: true })
  return { sent, router, queryClient, answer: (response: Response) => answer(response) }
}

const row = (name: string) => screen.findByRole('button', { name: new RegExp(`^${name}`) })
const button = (name: string) => screen.getByRole('button', { name: new RegExp(`^${name}`) })
const item = (name: string) => button(name).closest('li')!
const order = () => screen.getAllByRole('button')
  .filter((b) => b.getAttribute('aria-expanded') === null)
  .map((b) => /Wallet|Bank|Notes|Meals|Rates|Goals|Trips/.exec(b.getAttribute('aria-label') ?? b.textContent ?? '')?.[0])
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
const center = (el: Element) => {
  const r = el.getBoundingClientRect()
  return { clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 }
}

interface Point { clientX: number; clientY: number }

// A click by a pointer counts its clicks; one made by a script or assistive technology has 0.
const click = (name: string, el: Element = button(name)) => fireEvent.click(el, { detail: 1 })

// One press as a browser sends it, by finger or by mouse.
function pointer(kind: 'touch' | 'mouse', name: string) {
  const el = button(name)
  const touch = (p: Point) => ({ touches: [p], changedTouches: [p] })
  const letGo = () => (kind === 'touch' ? fireEvent.touchEnd(el, { touches: [], changedTouches: [] }) : fireEvent.mouseUp(document))
  return {
    press: (p: Point = center(item(name))) => {
      fireEvent.pointerDown(el, p)
      return kind === 'touch' ? fireEvent.touchStart(el, touch(p)) : fireEvent.mouseDown(el, { button: 0, ...p })
    },
    move: (p: Point) => (kind === 'touch' ? fireEvent.touchMove(el, touch(p)) : fireEvent.mouseMove(document, p)),
    cancel: () => fireEvent.touchCancel(el, { touches: [], changedTouches: [] }),
    letGo,
    release: () => {
      letGo()
      click(name, el)
    },
  }
}

const lifted = () => document.querySelectorAll('[data-lifted]').length
const top = (name: string): Point => ({ clientX: 100, clientY: item(name).getBoundingClientRect().top + 5 })
const bottom = (name: string): Point => ({ clientX: 100, clientY: item(name).getBoundingClientRect().bottom - 5 })

beforeEach(() => {
  localStorage.clear()
  viewHeight = 1_000
  resetAppKeysForTests()
  useMoveRowStore.setState({ current: null })
  useSidebarStore.setState({ folderOpen: {}, appsOpen: true })
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  vi.mocked(useOfflineLaunchers).mockReturnValue([])
  vi.spyOn(toast, 'error').mockImplementation(() => '')
})

afterEach(async () => {
  if (vi.isFakeTimers()) {
    // dnd-kit keeps swallowing the document's clicks for a moment after a drag
    await advance(100)
  }
  vi.useRealTimers()
  vi.restoreAllMocks()
  onlineManager.setOnline(true)
  removeToken()
})

it('a held finger moves an app, and the new order shows before the server answers', async () => {
  const { sent, router } = await open()
  const finger = pointer('touch', 'Notes')
  finger.press()
  await advance(HOLD_MS)
  finger.move(top('Wallet'))
  expect(item('Notes')).toHaveAttribute('data-lifted')
  expect(within(item('Wallet')).getByTestId('drop-line')).toHaveAttribute('data-side', 'before')
  // nothing moves while the row is held
  expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals'])
  finger.release()
  expect(order()).toEqual(['Notes', 'Wallet', 'Bank', 'Meals'])
  await vi.waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'notes', afterId: null, folderId: 'f1' } }]))
  expect(router.state.location.pathname).toBe('/')
  expect(lifted()).toBe(0)
  expect(screen.queryByTestId('drop-line')).toBeNull()
})

it('a held mouse moves an account after an app, into another folder', async () => {
  const { sent } = await open()
  const mouse = pointer('mouse', 'Wallet')
  mouse.press()
  await advance(HOLD_MS)
  mouse.move(bottom('Meals'))
  expect(within(item('Meals')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
  mouse.release()
  await vi.waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'wallet', afterId: 'meals', folderId: 'f2' } }]))
  expect(order()).toEqual(['Notes', 'Bank', 'Meals', 'Wallet'])
})

it('in the grid the halves are left and right', async () => {
  const { sent } = await open({ compact: true })
  const finger = pointer('touch', 'Bank')
  finger.press()
  await advance(HOLD_MS)
  const tile = item('Wallet').getBoundingClientRect()
  finger.move({ clientX: tile.right - 10, clientY: tile.top + 5 })
  expect(within(item('Wallet')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
  finger.release()
  await vi.waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'bank', afterId: 'wallet', folderId: 'f1' } }]))
})

it('a pointer over the bar below the list means the last row in view, not the one scrolled under it', async () => {
  await open()
  const finger = pointer('touch', 'Wallet')
  finger.press()
  await advance(HOLD_MS)
  viewHeight = item('Notes').getBoundingClientRect().bottom
  finger.move(top('Bank'))
  expect(within(item('Notes')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
  finger.release()
})

it('while the app list is not from the server, an account lands below the account above it and no app lifts', async () => {
  const { sent } = await open({ cached: true, apps: [notes, { ...meals, folderId: 'f1' }] })
  expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals'])
  const app = pointer('touch', 'Notes')
  app.press()
  await advance(HOLD_MS)
  expect(lifted()).toBe(0)
  app.release()
  const finger = pointer('touch', 'Wallet')
  finger.press()
  await advance(HOLD_MS)
  // below Notes is its own place again: nothing is above it but the app
  finger.move(bottom('Notes'))
  expect(screen.queryByTestId('drop-line')).toBeNull()
  finger.move(bottom('Meals'))
  expect(within(item('Bank')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
  finger.release()
  expect(order()).toEqual(['Notes', 'Bank', 'Wallet', 'Meals'])
  await vi.waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'wallet', afterId: 'bank', folderId: 'f1' } }]))
})

it('the copy of an app carries its dot', async () => {
  await open({ apps: [{ ...notes, hasNotifications: true, permissions: ['read', 'notifications'], granted: ['read', 'notifications'] }] })
  expect(screen.getAllByTestId('app-dot')).toHaveLength(1)
  const finger = pointer('touch', 'Notes')
  finger.press()
  await advance(HOLD_MS)
  expect(screen.getAllByTestId('app-dot')).toHaveLength(2)
  finger.release()
})

// jsdom paints nothing, so the layers are compared by their numbers
const layerOf = (element: Element) => Number(/z-\[(\d+)\]/.exec(element.className)?.[1])

it('the line and the lit header are drawn above the copy, which covers them', async () => {
  useSidebarStore.setState({ folderOpen: { f2: false } })
  await open()
  const mouse = pointer('mouse', 'Notes')
  mouse.press()
  await advance(HOLD_MS)
  mouse.move(bottom('Bank'))
  const copy = Number((document.querySelector('[inert]')!.parentElement as HTMLElement).style.zIndex)
  expect(copy).toBeGreaterThan(0)
  expect(layerOf(screen.getByTestId('drop-line'))).toBeGreaterThan(copy)
  mouse.move(center(button('Tools').closest('[data-slot="collapsible"]')!))
  expect(layerOf(button('Tools'))).toBeGreaterThan(copy)
  mouse.release()
})

it('the copy of the open app is not drawn as open: that colour hides the line', async () => {
  const { router } = await open()
  await act(() => router.navigate('/apps/notes'))
  expect(item('Notes').querySelector('[aria-current]')).not.toBeNull()
  const mouse = pointer('mouse', 'Notes')
  mouse.press()
  await advance(HOLD_MS)
  expect(document.querySelector('[inert]')).toHaveTextContent('Notes')
  expect(document.querySelector('[inert] [aria-current]')).toBeNull()
  mouse.release()
})

describe('the space after the last tile', () => {
  const afterLast: Point = { clientX: 250, clientY: HEADER + ROW + 20 }

  it('marks the end with a line too, as the header may be out of view', async () => {
    const { sent } = await open({ compact: true, apps: [notes] })
    const finger = pointer('touch', 'Wallet')
    finger.press()
    await advance(HOLD_MS)
    finger.move(afterLast)
    expect(button('Everyday')).toHaveClass('bg-accent')
    expect(within(item('Bank')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
    // on the header itself the header alone is the mark
    finger.move({ clientX: 100, clientY: 10 })
    expect(button('Everyday')).toHaveClass('bg-accent')
    expect(screen.queryByTestId('drop-line')).toBeNull()
    finger.move(afterLast)
    finger.release()
    await vi.waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'wallet', afterId: 'bank', folderId: 'f1' } }]))
  })

  it('has no mark while the last row itself is held', async () => {
    const { sent } = await open({ compact: true, apps: [notes] })
    const finger = pointer('touch', 'Bank')
    finger.press()
    await advance(HOLD_MS)
    finger.move(afterLast)
    expect(lifted()).toBe(1)
    expect(button('Everyday')).not.toHaveClass('bg-accent')
    expect(screen.queryByTestId('drop-line')).toBeNull()
    finger.release()
    expect(sent).toEqual([])
  })

  it('without app anchors the line stands below the account the row really follows', async () => {
    const { sent } = await open({ compact: true, cached: true, apps: [{ ...notes, sortKey: 'a4' }] })
    expect(order()).toEqual(['Wallet', 'Bank', 'Notes'])
    const finger = pointer('touch', 'Wallet')
    finger.press()
    await advance(HOLD_MS)
    finger.move(afterLast)
    expect(within(item('Bank')).getByTestId('drop-line')).toHaveAttribute('data-side', 'after')
    finger.release()
    await vi.waitFor(() => expect(sent).toEqual([{ path: 'account/move-account', body: { id: 'wallet', afterId: 'bank', folderId: 'f1' } }]))
  })
})

it('a folded folder lights up and takes the row at its end', async () => {
  useSidebarStore.setState({ folderOpen: { f2: false } })
  const { sent } = await open()
  const mouse = pointer('mouse', 'Notes')
  mouse.press()
  await advance(HOLD_MS)
  const header = button('Tools')
  expect(header).not.toHaveClass('bg-accent')
  const folder = header.closest('[data-slot="collapsible"]')!
  mouse.move(center(folder))
  expect(header).toHaveClass('bg-accent')
  expect(screen.queryByTestId('drop-line')).toBeNull()
  mouse.release()
  expect(header).toHaveAttribute('aria-expanded', 'false')
  await vi.waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'notes', afterId: 'meals', folderId: 'f2' } }]))
})

describe('the apps group', () => {
  const unplaced = (id: string, name: string) => appRow({ id, name, folderId: null, sortKey: '' })
  const apps = [notes, meals, unplaced('rates', 'Rates'), unplaced('goals', 'Goals'), unplaced('trips', 'Trips')]
  const toGroup = [{ path: 'apps/move-app', body: { id: 'notes', afterId: null, folderId: null } }]
  const groupBox = () => button('Apps').closest('[data-slot="collapsible"]')!.getBoundingClientRect()
  const hold = async (name: string) => {
    const mouse = pointer('mouse', name)
    mouse.press()
    await advance(HOLD_MS)
    expect(lifted()).toBe(1)
    return mouse
  }

  it.each([
    ['its header', false, () => ({ clientX: 100, clientY: groupBox().top + 5 })],
    ['the upper half of a row', false, () => top('Rates')],
    ['the lower half of the last row', false, () => bottom('Trips')],
    ['the space after the last tile', true, () => ({ clientX: 250, clientY: groupBox().bottom - 5 })],
  ])('takes an app on %s, as its last one', async (_where, compact, at) => {
    const { sent } = await open({ apps, compact })
    const mouse = await hold('Notes')
    mouse.move(at())
    expect(button('Apps')).toHaveClass('bg-accent')
    expect(screen.queryByTestId('drop-line')).toBeNull()
    mouse.release()
    expect(order()).toEqual(['Wallet', 'Bank', 'Meals', 'Rates', 'Goals', 'Trips', 'Notes'])
    await vi.waitFor(() => expect(sent).toEqual(toGroup))
  })

  it('takes an app while folded', async () => {
    useSidebarStore.setState({ appsOpen: false })
    const { sent } = await open({ apps })
    const mouse = await hold('Notes')
    mouse.move(center(button('Apps').closest('[data-slot="collapsible"]')!))
    expect(button('Apps')).toHaveClass('bg-accent')
    mouse.release()
    expect(button('Apps')).toHaveAttribute('aria-expanded', 'false')
    await vi.waitFor(() => expect(sent).toEqual(toGroup))
  })

  it.each([['an account', 'Wallet'], ['an app of the group', 'Rates']])('does not take %s', async (_what, name) => {
    const { sent } = await open({ apps })
    const before = order()
    const mouse = await hold(name)
    for (const to of [{ clientX: 100, clientY: groupBox().top + 5 }, bottom('Trips')]) {
      mouse.move(to)
      expect(button('Apps')).not.toHaveClass('bg-accent')
      expect(screen.queryByTestId('drop-line')).toBeNull()
    }
    mouse.release()
    await advance(100)
    expect(sent).toEqual([])
    expect(order()).toEqual(before)
  })

  it('goes with its last app', async () => {
    const { sent } = await open({ apps: [notes, meals, unplaced('rates', 'Rates')] })
    const mouse = await hold('Rates')
    mouse.move(bottom('Meals'))
    mouse.release()
    expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals', 'Rates'])
    expect(screen.queryByRole('button', { name: 'Apps' })).toBeNull()
    await vi.waitFor(() => expect(sent).toEqual([{ path: 'apps/move-app', body: { id: 'rates', afterId: 'meals', folderId: 'f2' } }]))
  })
})

it.each(['touch', 'mouse'] as const)('a short press opens (%s)', async (kind) => {
  const { router, sent } = await open()
  const press = pointer(kind, 'Notes')
  press.press()
  await advance(HOLD_MS - 100)
  press.release()
  await advance(HOLD_MS)
  expect(router.state.location.pathname).toBe('/apps/notes')
  expect(lifted()).toBe(0)
  expect(sent).toEqual([])
})

it('a swipe is not a lift', async () => {
  const { sent } = await open()
  const finger = pointer('touch', 'Notes')
  const start = center(item('Notes'))
  finger.press(start)
  await advance(200)
  // not prevented: the browser scrolls
  expect(finger.move({ ...start, clientY: start.clientY + 12 })).toBe(true)
  await advance(HOLD_MS)
  finger.move(top('Wallet'))
  expect(lifted()).toBe(0)
  fireEvent.touchEnd(button('Notes'))
  await advance(100)
  expect(sent).toEqual([])
})

it.each(['touch', 'mouse'] as const)('the click that ends a drag opens nothing, the next press does (%s)', async (kind) => {
  const { router, sent } = await open()
  const held = pointer(kind, 'Notes')
  held.press()
  await advance(HOLD_MS)
  expect(lifted()).toBe(1)
  held.letGo()
  // some browsers send it late
  await advance(100)
  click('Notes')
  expect(router.state.location.pathname).toBe('/')
  expect(sent).toEqual([])
  held.press()
  held.release()
  expect(router.state.location.pathname).toBe('/apps/notes')
})

it('Escape puts the row back, and letting go of it then opens nothing', async () => {
  const { router, sent } = await open()
  const mouse = pointer('mouse', 'Notes')
  mouse.press()
  await advance(HOLD_MS)
  mouse.move(top('Wallet'))
  fireEvent.keyDown(document, { key: 'Escape', code: 'Escape' })
  expect(lifted()).toBe(0)
  await advance(1_000)
  mouse.release()
  await advance(100)
  expect(router.state.location.pathname).toBe('/')
  expect(sent).toEqual([])
})

it('a held Escape does not let the click of the release through', async () => {
  const { router } = await open()
  const mouse = pointer('mouse', 'Notes')
  mouse.press()
  await advance(HOLD_MS)
  fireEvent.keyDown(document, { key: 'Escape', code: 'Escape' })
  fireEvent.keyDown(document, { key: 'Escape', code: 'Escape', repeat: true })
  await advance(100)
  mouse.release()
  expect(router.state.location.pathname).toBe('/')
})

describe('after a drag', () => {
  async function dragNotes(release: 'letGo' | 'release') {
    const { router } = await open()
    const finger = pointer('touch', 'Notes')
    finger.press()
    await advance(HOLD_MS)
    finger[release]()
    await advance(100)
    return router
  }

  it('a click of assistive technology opens', async () => {
    const router = await dragNotes('letGo')
    act(() => button('Notes').click())
    expect(router.state.location.pathname).toBe('/apps/notes')
  })

  it.each(['letGo', 'release'] as const)('only one click is swallowed, no press needed (%s)', async (release) => {
    const router = await dragNotes(release)
    if (release === 'letGo') {
      click('Notes')
      expect(router.state.location.pathname).toBe('/')
    }
    click('Notes')
    expect(router.state.location.pathname).toBe('/apps/notes')
  })
})

describe('a drag that ends without a drop', () => {
  const layer = () => screen.queryByTestId('drag-layer')

  it.each(['touch', 'mouse'] as const)('the held row vanishes (%s)', async (kind) => {
    const { router, sent, queryClient } = await open()
    const held = pointer(kind, 'Notes')
    held.press()
    await advance(HOLD_MS)
    held.move(top('Wallet'))
    expect(layer()).toBeInTheDocument()
    act(() => queryClient.setQueryData(queryKeys.apps, [meals]))
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Notes/ })).toBeNull())
    // the pointer is still down, perhaps over an open app's frame
    expect(layer()).toBeInTheDocument()
    expect(screen.queryByTestId('drop-line')).toBeNull()
    held.letGo()
    await advance(100)
    expect(layer()).toBeNull()
    expect(sent).toEqual([])
    act(() => queryClient.setQueryData(queryKeys.apps, [notes, meals]))
    await row('Notes')
    expect(lifted()).toBe(0)
    const next = pointer(kind, 'Meals')
    next.press()
    next.release()
    expect(router.state.location.pathname).toBe('/apps/meals')
  })

  it('the system takes the finger away', async () => {
    const { router, sent } = await open()
    const finger = pointer('touch', 'Notes')
    finger.press()
    await advance(HOLD_MS)
    finger.move(top('Wallet'))
    finger.cancel()
    await advance(100)
    expect(layer()).toBeNull()
    expect(lifted()).toBe(0)
    expect(screen.queryByTestId('drop-line')).toBeNull()
    expect(sent).toEqual([])
    expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals'])
    finger.press()
    finger.release()
    expect(router.state.location.pathname).toBe('/apps/notes')
  })
})

it('a lifted row opens no context menu, and no row has a drag role', async () => {
  await open()
  const finger = pointer('touch', 'Notes')
  finger.press()
  await advance(HOLD_MS)
  expect(fireEvent.contextMenu(button('Notes'))).toBe(false)
  expect(document.querySelector('[aria-roledescription]')).toBeNull()
  // the copy is no second button for a screen reader
  expect(screen.getAllByRole('button', { name: /^Notes/ })).toHaveLength(1)
  expect(screen.getAllByText('Notes')).toHaveLength(2)
  for (const region of screen.queryAllByRole('status')) {
    expect(region).toBeEmptyDOMElement()
  }
  finger.release()
})

describe('what does not lift', () => {
  async function hold(name: string) {
    const finger = pointer('touch', name)
    finger.press()
    await advance(HOLD_MS)
    const count = lifted()
    fireEvent.touchEnd(button(name))
    return count
  }

  it('anything while offline, also a row let go after the connection went', async () => {
    const { sent } = await open()
    const finger = pointer('touch', 'Notes')
    finger.press()
    await advance(HOLD_MS)
    finger.move(top('Wallet'))
    act(() => onlineManager.setOnline(false))
    finger.release()
    await advance(100)
    expect(sent).toEqual([])
    expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals'])
    expect(await hold('Notes')).toBe(0)
    expect(await hold('Wallet')).toBe(0)
  })

  it('anything while a move is under way', async () => {
    const { sent } = await open()
    const finger = pointer('touch', 'Notes')
    finger.press()
    await advance(HOLD_MS)
    finger.move(top('Wallet'))
    finger.release()
    await vi.waitFor(() => expect(sent).toHaveLength(1))
    await advance(100)
    expect(await hold('Notes')).toBe(0)
    expect(await hold('Wallet')).toBe(0)
  })

  it('an account of a read-only user; an app does', async () => {
    await open({ user: { ...fixtureUser, accessLevel: 'readonly' } })
    expect(await hold('Wallet')).toBe(0)
    expect(await hold('Notes')).toBe(1)
  })

  it('an app known only from a saved record; the others do', async () => {
    vi.mocked(useOfflineLaunchers).mockReturnValue([appRow({ id: 'saved', name: 'Saved', folderId: null, sortKey: '' })])
    await open()
    expect(await hold('Saved')).toBe(0)
    expect(await hold('Notes')).toBe(1)
  })

  it('a row of the rail', async () => {
    const { router } = await open({ collapsed: true })
    const finger = pointer('touch', 'Notes')
    finger.press({ clientX: 10, clientY: 10 })
    await advance(HOLD_MS)
    expect(lifted()).toBe(0)
    finger.release()
    expect(router.state.location.pathname).toBe('/apps/notes')
  })
})

it('a refused move restores the order', async () => {
  const { sent, answer } = await open()
  const finger = pointer('touch', 'Notes')
  finger.press()
  await advance(HOLD_MS)
  finger.move(top('Wallet'))
  finger.release()
  expect(order()).toEqual(['Notes', 'Wallet', 'Bank', 'Meals'])
  await vi.waitFor(() => expect(sent).toHaveLength(1))
  answer(HttpResponse.json({ success: false, message: 'No such folder', code: 0, errors: {} }, { status: 400 }))
  await vi.waitFor(() => expect(order()).toEqual(['Wallet', 'Notes', 'Bank', 'Meals']))
  expect(toast.error).toHaveBeenCalledWith('No such folder')
})
