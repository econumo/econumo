import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import type { AppDto } from '@/api/dto/apps'
import { removeToken, setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { SessionChangedError } from './errors'
import { setLauncherOverride, useLauncherOverrides } from './launcherStore'
import {
  endAppsSession,
  useApp,
  useAppApprove,
  useAppInstall,
  useAppList,
  useAppOrder,
  useAppUninstall,
  useAppUpdate,
} from './queries'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const app: AppDto = {
  id: '0193a1b2-0000-7000-8000-000000000001', name: 'Notes', description: '', logo: '', icon: 'note',
  origin: 'https://notes.example.test', page: '/', settings: '', website: '', access: 'write', notifications: false,
  launcherText: '', isGlobal: true, isInstalled: true, isApproved: true,
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

function makeWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, retryDelay: 0 }, mutations: { retry: false } },
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

function deferredList() {
  let release: (data: unknown) => void = () => {}
  let calls = 0
  server.use(
    http.get('*/api/v1/authserver/get-app-list', async () => {
      calls++
      const data = await new Promise((resolve) => { release = resolve })
      return ok(data)
    }),
  )
  return { release: (data: unknown) => release(data), calls: () => calls }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  vi.mocked(trackEvent).mockClear()
  useLauncherOverrides.setState({ texts: {} })
})

test('useAppList does not fetch while apps are unavailable', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/authserver/get-app-list', () => { calls++; return ok([app]) }))
  window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppList(), { wrapper })
  await new Promise((r) => setTimeout(r, 20))
  expect(result.current.fetchStatus).toBe('idle')
  expect(calls).toBe(0)
})

test('useAppList fetches the list when apps are available', async () => {
  server.use(http.get('*/api/v1/authserver/get-app-list', () => ok([app])))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppList(), { wrapper })
  await waitFor(() => expect(result.current.data).toEqual([app]))
})

test('a get-app-list response that lands after sign-out never fills the cache', async () => {
  const list = deferredList()
  const { queryClient, wrapper } = makeWrapper()
  renderHook(() => useAppList(), { wrapper })
  await waitFor(() => expect(list.calls()).toBe(1))
  removeToken()
  list.release([app])
  await waitFor(() => expect(queryClient.getQueryState(['apps'])?.status).toBe('error'))
  expect(queryClient.getQueryData(['apps'])).toBeUndefined()
  expect(queryClient.getQueryState(['apps'])?.error).toBeInstanceOf(SessionChangedError)
})

test('a network failure ends in an error after two retries; SessionChangedError is not retried', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/authserver/get-app-list', () => { calls++; return HttpResponse.error() }))
  const first = makeWrapper()
  const { result } = renderHook(() => useAppList(), { wrapper: first.wrapper })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(calls).toBe(3)

  const list = deferredList()
  const second = makeWrapper()
  renderHook(() => useAppList(), { wrapper: second.wrapper })
  await waitFor(() => expect(list.calls()).toBe(1))
  setToken('another', 'u2')
  list.release([app])
  await waitFor(() => expect(second.queryClient.getQueryState(['apps'])?.status).toBe('error'))
  expect(second.queryClient.getQueryState(['apps'])?.error).toBeInstanceOf(SessionChangedError)
  expect(list.calls()).toBe(1)
})

test('a failure that lands after sign-out is a SessionChangedError and is not retried', async () => {
  let calls = 0
  let fail: () => void = () => {}
  server.use(http.get('*/api/v1/authserver/get-app-list', async () => {
    calls++
    await new Promise<void>((resolve) => { fail = resolve })
    return HttpResponse.error()
  }))
  const { queryClient, wrapper } = makeWrapper()
  renderHook(() => useAppList(), { wrapper })
  await waitFor(() => expect(calls).toBe(1))
  removeToken()
  fail()
  await waitFor(() => expect(queryClient.getQueryState(['apps'])?.status).toBe('error'))
  expect(queryClient.getQueryState(['apps'])?.error).toBeInstanceOf(SessionChangedError)
  expect(calls).toBe(1)
})

test('useApp with fresh refetches on mount over a cached list and finds the app', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/authserver/get-app-list', () => { calls++; return ok([app]) }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], [{ ...app, isApproved: false }])
  const { result } = renderHook(() => useApp(app.id, { fresh: true }), { wrapper })
  expect(result.current.app?.isApproved).toBe(false)
  expect(result.current.query.isFetchedAfterMount).toBe(false)
  await waitFor(() => expect(result.current.query.isFetchedAfterMount).toBe(true))
  expect(result.current.app?.isApproved).toBe(true)
  expect(calls).toBe(1)
  expect(renderHook(() => useApp(undefined), { wrapper }).result.current.app).toBeUndefined()
})

test('install fires appAppInstall with access and global only', async () => {
  server.use(http.post('*/api/v1/authserver/install-app', () => ok(app)))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useAppInstall(), { wrapper })
  result.current.mutate({ id: app.id })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_INSTALL, { access: 'write', global: true })
  const props = vi.mocked(trackEvent).mock.calls[0][1]!
  expect(Object.keys(props).sort()).toEqual(['access', 'global'])
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('approve fires appAppApprove and invalidates apps', async () => {
  server.use(http.post('*/api/v1/authserver/approve-app', () => ok({ ...app, access: 'read', isGlobal: false })))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useAppApprove(), { wrapper })
  result.current.mutate({ id: app.id, origin: app.origin, access: 'read', notifications: false })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_APPROVE, { access: 'read', global: false })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('uninstall invalidates apps and connected apps, clears the launcher override, fires appAppUninstall', async () => {
  server.use(http.post('*/api/v1/authserver/uninstall-app', () => ok({})))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  setLauncherOverride(app.id, '3 new')
  setLauncherOverride('other', 'kept')
  const { result } = renderHook(() => useAppUninstall(), { wrapper })
  result.current.mutate(app)
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, { global: true, access: 'write' })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['authserver', 'connected-apps'] })
  expect(useLauncherOverrides.getState().texts).toEqual({ other: 'kept' })

  vi.mocked(trackEvent).mockClear()
  result.current.mutate({ id: 'inert', isGlobal: false })
  await waitFor(() => expect(trackEvent).toHaveBeenCalled())
  expect(vi.mocked(trackEvent).mock.calls[0]).toEqual([METRICS.APP_UNINSTALL, { global: false }])
})

test('update fires appAppUpdate; reorder fires appAppReorder with no properties', async () => {
  server.use(
    http.post('*/api/v1/authserver/update-app', () => ok({ ...app, isGlobal: false, access: 'read' })),
    http.post('*/api/v1/authserver/set-app-order', () => ok({})),
  )
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const update = renderHook(() => useAppUpdate(), { wrapper }).result
  update.current.mutate(app.id)
  await waitFor(() => expect(update.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UPDATE, { access: 'read', global: false })

  invalidate.mockClear()
  const order = renderHook(() => useAppOrder(), { wrapper }).result
  order.current.mutate([app.id])
  await waitFor(() => expect(order.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenLastCalledWith(METRICS.APP_REORDER, {})
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('endAppsSession cancels and removes the apps queries and clears launcher overrides', async () => {
  const list = deferredList()
  const { queryClient, wrapper } = makeWrapper()
  renderHook(() => useAppList(), { wrapper })
  await waitFor(() => expect(list.calls()).toBe(1))
  setLauncherOverride(app.id, '3 new')
  endAppsSession(queryClient)
  expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
  list.release([app])
  await new Promise((r) => setTimeout(r, 20))
  expect(queryClient.getQueryData(['apps'])).toBeUndefined()
})

function failingListWith(apps: AppDto[]) {
  let calls = 0
  server.use(http.get('*/api/v1/authserver/get-app-list', () => { calls++; return HttpResponse.error() }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], apps)
  const list = renderHook(() => useAppList(), { wrapper }).result
  return { queryClient, wrapper, list, calls: () => calls }
}

const userApp: AppDto = { ...app, id: '0193a1b2-0000-7000-8000-000000000002', name: 'Split', isGlobal: false, access: 'read' }

test('install writes the returned app into the list even when the refetch fails', async () => {
  server.use(http.post('*/api/v1/authserver/install-app', () => ok(app)))
  const { wrapper, list, calls } = failingListWith([{ ...app, isInstalled: false, isApproved: false }])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const install = renderHook(() => useAppInstall(), { wrapper }).result
  const before = calls()
  install.current.mutate({ id: app.id })
  await waitFor(() => expect(install.current.isSuccess).toBe(true))
  expect(calls()).toBeGreaterThan(before)
  await waitFor(() => expect(list.current.isFetching).toBe(false))
  expect(list.current.data).toEqual([app])

  server.use(http.post('*/api/v1/authserver/install-app', () => ok(userApp)))
  install.current.mutate({ url: userApp.origin, access: 'read', notifications: false })
  await waitFor(() => expect(list.current.data).toEqual([app, userApp]))
})

test('update writes the returned app into the list even when the refetch fails', async () => {
  const updated = { ...userApp, access: 'write' as const, isApproved: false }
  server.use(http.post('*/api/v1/authserver/update-app', () => ok(updated)))
  const { wrapper, list } = failingListWith([app, userApp])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const update = renderHook(() => useAppUpdate(), { wrapper }).result
  update.current.mutate(userApp.id)
  await waitFor(() => expect(update.current.isSuccess).toBe(true))
  await waitFor(() => expect(list.current.isFetching).toBe(false))
  expect(list.current.data).toEqual([app, updated])
})

test('uninstall drops a user app and marks an official one not installed even when the refetch fails', async () => {
  server.use(http.post('*/api/v1/authserver/uninstall-app', () => ok({})))
  const { wrapper, list } = failingListWith([app, userApp])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const uninstall = renderHook(() => useAppUninstall(), { wrapper }).result
  uninstall.current.mutate(userApp)
  await waitFor(() => expect(list.current.data).toEqual([app]))
  uninstall.current.mutate(app)
  await waitFor(() => expect(list.current.data).toEqual([{ ...app, isInstalled: false, isApproved: false }]))
})

type AppWrite = 'install' | 'update' | 'uninstall' | 'approve'

function useAppWrite(name: AppWrite) {
  const writes = { install: useAppInstall(), update: useAppUpdate(), uninstall: useAppUninstall(), approve: useAppApprove() }
  const run = {
    install: () => writes.install.mutate({ id: app.id }),
    update: () => writes.update.mutate(app.id),
    uninstall: () => writes.uninstall.mutate(app),
    approve: () => writes.approve.mutate({ id: app.id, origin: app.origin, access: 'read', notifications: false }),
  }
  return { run: run[name], isSuccess: writes[name].isSuccess }
}

test.each<[AppWrite, string, unknown]>([
  ['install', '*/api/v1/authserver/install-app', app],
  ['update', '*/api/v1/authserver/update-app', { ...app, access: 'read' }],
  ['uninstall', '*/api/v1/authserver/uninstall-app', {}],
  ['approve', '*/api/v1/authserver/approve-app', { ...app, access: 'read' }],
])('%s writes nothing into the list when the session changed meanwhile', async (name, url, data) => {
  let answer: () => void = () => {}
  server.use(http.post(url, async () => {
    await new Promise<void>((resolve) => { answer = resolve })
    return ok(data)
  }))
  const before = [{ ...app, isInstalled: false, isApproved: false }]
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], before)
  const { result } = renderHook(() => useAppWrite(name), { wrapper })
  result.current.run()
  await new Promise((r) => setTimeout(r, 20))
  setToken('another', 'u2')
  answer()
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(queryClient.getQueryData(['apps'])).toEqual(before)
})
