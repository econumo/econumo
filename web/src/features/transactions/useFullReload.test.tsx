import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { isResetOwed, resetCodeResetForTests } from '@/features/apps/codeReset'
import { markForReload } from '@/lib/transactionStore'
import { useFullReload } from './useFullReload'

vi.mock('sonner', () => ({ toast: vi.fn() }))
vi.mock('@/lib/transactionStore', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/transactionStore')>()),
  markForReload: vi.fn(async () => {}),
}))

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
}

afterEach(() => {
  onlineManager.setOnline(true)
  vi.clearAllMocks()
})

it('is refused while the query client is offline, whatever navigator.onLine says', async () => {
  onlineManager.setOnline(false)
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(toast).toHaveBeenCalledTimes(1)
  expect(markForReload).not.toHaveBeenCalled()
})

it('reloads while the query client is online even if the browser reports offline', async () => {
  onlineManager.setOnline(true)
  const offline = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
  onTestFinished(() => offline.mockRestore())
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(markForReload).toHaveBeenCalled()
})

describe('apps that keep their code in the browser', () => {
  const app: AppDto = {
    id: 'a', name: 'Splitter', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/',
    website: '', permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true,
    isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: true, approval: 'appr-1',
  }
  const plain: AppDto = { ...app, id: 'b', origin: 'https://plain.test', offline: false }

  function renderWith(client: QueryClient) {
    return renderHook(() => useFullReload(), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    })
  }

  beforeEach(() => {
    localStorage.clear()
  })

  afterEach(() => {
    resetCodeResetForTests()
  })

  test('online, a reset is owed for every listed app with offline: true before the list is invalidated, and none is started', async () => {
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app, plain])
    const owedAtInvalidate: boolean[] = []
    vi.spyOn(client, 'invalidateQueries').mockImplementation(async () => {
      owedAtInvalidate.push(isResetOwed(app.origin))
    })
    const { result } = renderWith(client)
    await result.current('settings')
    expect(owedAtInvalidate).toEqual([true])
    expect(isResetOwed(app.origin)).toBe(true)
    expect(isResetOwed(plain.origin)).toBe(false)
    expect(document.querySelector('iframe')).toBeNull()
  })

  test("an app at Econumo's own origin is owed nothing", async () => {
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [{ ...app, origin: window.location.origin }])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
  })

  test('the owed and completed ids survive the reload', async () => {
    localStorage.setItem('econumo-app-reset:https://other.test', 'r1')
    localStorage.setItem('econumo-app-reset-done:https://other.test', 'r0')
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(localStorage.getItem('econumo-app-reset:https://other.test')).toBe('r1')
    expect(localStorage.getItem('econumo-app-reset-done:https://other.test')).toBe('r0')
    expect(localStorage.getItem('econumo-app-reset:https://app.test')).not.toBeNull()
  })

  test('offline nothing is owed', async () => {
    onlineManager.setOnline(false)
    const client = new QueryClient()
    client.setQueryData(queryKeys.apps, [app])
    const { result } = renderWith(client)
    await result.current('settings')
    expect(isResetOwed(app.origin)).toBe(false)
  })

  test('without a list nothing is owed', async () => {
    const { result } = renderWith(new QueryClient())
    await result.current('settings')
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
  })
})
