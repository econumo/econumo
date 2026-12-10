import { StrictMode } from 'react'
import { act, render, screen, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { RequireAuth } from '@/app/RequireAuth'
import { setRouter } from '@/app/routerRef'
import { useUiStore } from '@/app/uiStore'
import { queryKeys } from '@/app/queryKeys'
import { getToken, setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { useAddTransactionLink } from './useAddTransactionLink'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const userResponse = () => HttpResponse.json({ success: true, message: '', data: { user: fixtureUser } })

function Layout() {
  useAddTransactionLink()
  return <Outlet />
}

function renderAt(path: string, queryClient = new QueryClient()) {
  const router = createMemoryRouter(
    [
      { path: '/login', element: <div>LOGIN PAGE</div> },
      { element: <RequireAuth />, children: [{ element: <Layout />, children: [{ path: '/', element: <div>HOME</div> }] }] },
    ],
    { initialEntries: [path] },
  )
  setRouter(router as never)
  const view = render(
    <StrictMode>
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  return { router, view }
}

function opened() {
  return vi.mocked(trackEvent).mock.calls.filter(([m]) => m === METRICS.NOTIFICATION_REMINDER_OPEN)
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.mocked(trackEvent).mockClear()
  useUiStore.setState({ transactionModal: null })
  window.matchMedia = ((query: string) => ({ matches: false, media: query, addEventListener: () => {}, removeEventListener: () => {} })) as unknown as typeof window.matchMedia
})

afterEach(() => {
  onlineManager.setOnline(true)
  setRouter(null)
  resetAppLockForTests()
})

it('opens the form once a fresh user fetch succeeds, then drops the link from the URL', async () => {
  server.use(http.get('*/api/v1/user/get-user-data', userResponse))
  setToken('tok')
  const { router } = renderAt('/?add=transaction&src=push')
  await waitFor(() => expect(useUiStore.getState().transactionModal).toEqual({}))
  expect(opened()).toEqual([[METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'push' }]])
  expect(router.state.location.pathname).toBe('/')
  expect(router.state.location.search).toBe('')
  expect(takePostLoginRedirect()).toBe('/')
})

it('waits out an expired session served from a populated cache, and opens once after sign-in', async () => {
  let answer401!: () => void
  const held = new Promise<void>((resolve) => {
    answer401 = resolve
  })
  server.use(
    http.get('*/api/v1/user/get-user-data', async () => {
      await held
      return HttpResponse.json({ success: false, message: 'Invalid access token', code: 0, errors: {} }, { status: 401 })
    }),
  )
  setToken('expired')
  const queryClient = new QueryClient()
  queryClient.setQueryData(queryKeys.user, fixtureUser)
  const { router } = renderAt('/?add=transaction&src=telegram', queryClient)
  expect(screen.getByText('HOME')).toBeInTheDocument()
  // the restored user is no proof the session still works
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(useUiStore.getState().transactionModal).toBeNull()
  expect(opened()).toEqual([])

  answer401()
  await waitFor(() => expect(router.state.location.pathname).toBe('/login'))
  expect(getToken()).toBeNull()
  expect(useUiStore.getState().transactionModal).toBeNull()

  server.use(http.get('*/api/v1/user/get-user-data', userResponse))
  setToken('fresh')
  const back = takePostLoginRedirect()
  expect(back).toBe('/?add=transaction&src=telegram')
  await act(() => router.navigate(back))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toEqual({}))
  expect(opened()).toEqual([[METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'telegram' }]])
  expect(router.state.location.search).toBe('')
})

it('ignores a link with an unknown source and remembers nothing', async () => {
  let fetched = 0
  server.use(
    http.get('*/api/v1/user/get-user-data', () => {
      fetched++
      return userResponse()
    }),
  )
  setToken('tok')
  const { router } = renderAt('/?add=transaction&src=email')
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(fetched).toBe(0)
  expect(useUiStore.getState().transactionModal).toBeNull()
  expect(takePostLoginRedirect()).toBe('/')
  expect(router.state.location.search).toBe('?add=transaction&src=email')
})

it('opens nothing while the app is locked, and opens once after unlocking', async () => {
  server.use(http.get('*/api/v1/user/get-user-data', userResponse))
  signIn('u1')
  writeConfig(testConfig({ userId: 'u1' }))
  initAppLock()
  renderAt('/?add=transaction&src=push')
  expect(screen.getByRole('heading', { name: 'Enter PIN' })).toBeInTheDocument()
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(useUiStore.getState().transactionModal).toBeNull()

  act(() => unlock())
  await waitFor(() => expect(useUiStore.getState().transactionModal).toEqual({}))
  expect(opened()).toHaveLength(1)
})

it('does not reopen the form on a re-render after it was closed', async () => {
  server.use(http.get('*/api/v1/user/get-user-data', userResponse))
  setToken('tok')
  const { router, view } = renderAt('/?add=transaction&src=push')
  await waitFor(() => expect(useUiStore.getState().transactionModal).toEqual({}))
  act(() => useUiStore.getState().closeTransactionModal())
  view.rerender(
    <StrictMode>
      <QueryClientProvider client={new QueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(useUiStore.getState().transactionModal).toBeNull()
  expect(opened()).toHaveLength(1)
})

it('waits while offline and opens once when the connection returns', async () => {
  let fetched = 0
  server.use(
    http.get('*/api/v1/user/get-user-data', () => {
      fetched++
      return userResponse()
    }),
  )
  setToken('tok')
  onlineManager.setOnline(false)
  const { router } = renderAt('/?add=transaction&src=push')
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 20))
  })
  expect(fetched).toBe(0)
  expect(useUiStore.getState().transactionModal).toBeNull()

  act(() => onlineManager.setOnline(true))
  await waitFor(() => expect(useUiStore.getState().transactionModal).toEqual({}))
  expect(opened()).toEqual([[METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'push' }]])
  expect(router.state.location.search).toBe('')
})
