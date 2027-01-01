import { act, renderHook, waitFor } from '@testing-library/react'
import { focusManager, onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import { server } from '@/test/msw'
import type { AppDto } from '@/api/dto/apps'
import type { AppNotificationDto, AppNotificationListDto } from '@/api/dto/notification'
import { toast } from 'sonner'
import { removeToken, setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { analyticsAppId } from './appFields'
import { SessionChangedError } from './errors'
import { authorityEpoch, authorityOf, ensureAppKeys, readRepair, readStop, resetAppKeysForTests } from './appKeys'
import { setLauncherOverride, useLauncherOverrides } from './launcherStore'
import {
  APPS_REFETCH_MS,
  appApproval,
  appOffline,
  endAppsSession,
  isUsableNow,
  useApp,
  useAppApprove,
  useAppInstall,
  useAppList,
  useAppNotificationList,
  useAppOrder,
  useMoveApp,
  useAppUninstall,
  useAppUpdate,
  useDismissAppNotification,
  useSetAppNotify,
  oweResetOfListedApps,
  resetAppAndRows,
  useSetAppPermissions,
  useResetApp,
} from './queries'
import { isResetOwed, resetCodeResetForTests } from './codeReset'
import { useConnectedApps, useRevokeConnectedApp } from '@/features/authserver/queries'
import { dropSerial, LIST_ATTEMPT_TIMEOUT_MS } from './connectivity'
import { IDBFactory } from 'fake-indexeddb'
import { appsIssuer } from '@/lib/config'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { answerResetPage, holdSavedStore, resetPageFrames, savedRowCount } from '@/test/savedRows'
import { entryOf } from './savedEligibility'
import { putRecord, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { ensureSessionHash, sessionHashNow } from './sessionHash'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const app: AppDto = {
  id: '0193a1b2-0000-7000-8000-000000000001', name: 'Notes', description: '', logo: '', icon: 'note',
  origin: 'https://notes.example.test', page: '/', website: '', permissions: ['read', 'write', 'import'], granted: ['read', 'write', 'import'],
  launcherText: '', isGlobal: true, isInstalled: true, isApproved: true,
  approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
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
    http.get('*/api/v1/apps/get-app-list', async () => {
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

test('appOffline reads the flag and a restored list without it as false', () => {
  expect(appOffline({ ...app, offline: true })).toBe(true)
  expect(appOffline(app)).toBe(false)
  const { offline: _omitted, ...restored } = app
  expect(appOffline(restored as AppDto)).toBe(false)
})

test('appApproval reads the id and a restored list without it as empty', () => {
  expect(appApproval({ ...app, approval: 'appr-9' })).toBe('appr-9')
  const { approval: _omitted, ...restored } = app
  expect(appApproval(restored as AppDto)).toBe('')
})

test('useAppList does not fetch while apps are unavailable', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/apps/get-app-list', () => { calls++; return ok([app]) }))
  window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppList(), { wrapper })
  await new Promise((r) => setTimeout(r, 20))
  expect(result.current.fetchStatus).toBe('idle')
  expect(calls).toBe(0)
})

test('useAppList fetches the list when apps are available', async () => {
  server.use(http.get('*/api/v1/apps/get-app-list', () => ok([app])))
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
  server.use(http.get('*/api/v1/apps/get-app-list', () => { calls++; return HttpResponse.error() }))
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
  server.use(http.get('*/api/v1/apps/get-app-list', async () => {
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

test('useApp with freshAfter refetches on mount over a cached list and finds the app', async () => {
  let calls = 0
  server.use(http.get('*/api/v1/apps/get-app-list', () => { calls++; return ok([app]) }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], [{ ...app, isApproved: false }])
  const { result } = renderHook(() => useApp(app.id, { freshAfter: 0 }), { wrapper })
  expect(result.current.app?.isApproved).toBe(false)
  expect(result.current.query.isFetchedAfterMount).toBe(false)
  await waitFor(() => expect(result.current.query.isFetchedAfterMount).toBe(true))
  expect(result.current.app?.isApproved).toBe(true)
  expect(calls).toBe(1)
  expect(renderHook(() => useApp(undefined), { wrapper }).result.current.app).toBeUndefined()
})

test('install fires appAppInstall with the app id, the requested permissions and global only', async () => {
  server.use(http.post('*/api/v1/apps/install-app', () => ok(app)))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useAppInstall(), { wrapper })
  result.current.mutate({ id: app.id })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_INSTALL, { app: 'custom', permissions: 'read write import', global: true })
  const props = vi.mocked(trackEvent).mock.calls[0][1]!
  expect(Object.keys(props).sort()).toEqual(['app', 'global', 'permissions'])
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('approve fires appAppApprove and invalidates apps', async () => {
  server.use(http.post('*/api/v1/apps/approve-app', () => ok({ ...app, permissions: ['read'], granted: ['read'], isGlobal: false })))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { result } = renderHook(() => useAppApprove(), { wrapper })
  result.current.mutate({ id: app.id, origin: app.origin, permissions: ['read'], grant: [] })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_APPROVE, { app: 'custom', permissions: 'read', global: false })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('allowing with ai switched on fires the AI event; without it, none', async () => {
  const asks: AppDto['permissions'] = ['read', 'ai']
  server.use(
    http.post('*/api/v1/apps/approve-app', () => ok({ ...app, permissions: asks, granted: asks })),
    http.post('*/api/v1/apps/install-app', () => ok({ ...app, permissions: asks, granted: ['read'] })),
  )
  const { wrapper } = makeWrapper()
  const writes = renderHook(() => ({ approve: useAppApprove(), install: useAppInstall() }), { wrapper }).result
  writes.current.approve.mutate({ id: app.id, origin: app.origin, permissions: asks, grant: ['ai'] })
  await waitFor(() => expect(writes.current.approve.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_AI_ALLOWED, { app: 'custom', global: true })
  vi.mocked(trackEvent).mockClear()
  writes.current.install.mutate({ url: app.origin, permissions: asks, grant: [] })
  await waitFor(() => expect(writes.current.install.isSuccess).toBe(true))
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_AI_ALLOWED, expect.anything())
})

test.each([
  ['https://checklists.econumo.com', 'checklists'],
  ['https://share.econumo.com', 'share'],
  ['https://planner.econumo.com', 'custom'],
  ['https://checklists.econumo.com.example.test', 'custom'],
  ['http://checklists.econumo.com', 'custom'],
])('analytics name only our own apps: %s is %s', (origin, id) => {
  expect(analyticsAppId(origin)).toBe(id)
})

test('installing with ai switched on fires the AI event', async () => {
  const asks: AppDto['permissions'] = ['read', 'ai']
  server.use(http.post('*/api/v1/apps/install-app', () => ok({ ...app, permissions: asks, granted: asks, isGlobal: false })))
  const { wrapper } = makeWrapper()
  const { result } = renderHook(() => useAppInstall(), { wrapper })
  result.current.mutate({ url: app.origin, permissions: asks, grant: ['ai'] })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_AI_ALLOWED, { app: 'custom', global: false })
})

test('uninstall invalidates apps and connected apps, clears the launcher override, fires appAppUninstall', async () => {
  server.use(http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })))
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  setLauncherOverride(app.id, '3 new', readStop(app.id)?.id ?? null)
  setLauncherOverride('other', 'kept', readStop('other')?.id ?? null)
  const { result } = renderHook(() => useAppUninstall(), { wrapper })
  result.current.mutate(app)
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UNINSTALL, { app: 'custom', global: true, permissions: 'read write import' })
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
    http.post('*/api/v1/apps/update-app', () => ok({ ...app, isGlobal: false, permissions: ['read'] })),
    http.post('*/api/v1/apps/set-app-order', () => ok({})),
  )
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const update = renderHook(() => useAppUpdate(), { wrapper }).result
  update.current.mutate(app.id)
  await waitFor(() => expect(update.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_UPDATE, { app: 'custom', permissions: 'read', global: false })

  invalidate.mockClear()
  const order = renderHook(() => useAppOrder(), { wrapper }).result
  order.current.mutate([app.id])
  await waitFor(() => expect(order.current.isSuccess).toBe(true))
  expect(trackEvent).toHaveBeenLastCalledWith(METRICS.APP_REORDER, {})
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
})

test('a move puts the answered app into the list, fires appAppReorder and refetches apps and accounts', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/apps/move-app', async ({ request }) => {
    body = await request.json()
    return ok({ ...app, folderId: 'f2', sortKey: 'a1V' })
  }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], [{ ...app, folderId: 'f1', sortKey: 'a0' }])
  queryClient.setQueryData(['accounts'], [])
  const { result } = renderHook(() => useMoveApp(), { wrapper })
  result.current.mutate({ id: app.id, afterId: null, folderId: 'f2' })
  await waitFor(() => expect(result.current.isSuccess).toBe(true))
  expect(body).toEqual({ id: app.id, afterId: null, folderId: 'f2' })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_REORDER, {})
  expect(queryClient.getQueryData(['apps'])).toMatchObject([{ id: app.id, folderId: 'f2', sortKey: 'a1V' }])
  expect(queryClient.getQueryState(['apps'])!.isInvalidated).toBe(true)
  expect(queryClient.getQueryState(['accounts'])!.isInvalidated).toBe(true)
})

test('installing or approving an app refetches the folders: one may have been made for it', async () => {
  server.use(
    http.post('*/api/v1/apps/install-app', () => ok(app)),
    http.post('*/api/v1/apps/approve-app', () => ok(app)),
  )
  const { queryClient, wrapper } = makeWrapper()
  const { result } = renderHook(() => ({ install: useAppInstall(), approve: useAppApprove() }), { wrapper })
  queryClient.setQueryData(['folders'], [])
  await act(async () => void (await result.current.install.mutateAsync({ id: app.id })))
  expect(queryClient.getQueryState(['folders'])!.isInvalidated).toBe(true)
  queryClient.setQueryData(['folders'], [])
  expect(queryClient.getQueryState(['folders'])!.isInvalidated).toBe(false)
  await act(async () => void (await result.current.approve.mutateAsync({ id: app.id, origin: app.origin, permissions: app.permissions, grant: [] })))
  expect(queryClient.getQueryState(['folders'])!.isInvalidated).toBe(true)
})

test('endAppsSession cancels and removes the apps queries and clears launcher overrides', async () => {
  const list = deferredList()
  const { queryClient, wrapper } = makeWrapper()
  renderHook(() => useAppList(), { wrapper })
  await waitFor(() => expect(list.calls()).toBe(1))
  setLauncherOverride(app.id, '3 new', readStop(app.id)?.id ?? null)
  endAppsSession(queryClient)
  expect(queryClient.getQueryCache().findAll({ queryKey: ['apps'] })).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
  list.release([app])
  await new Promise((r) => setTimeout(r, 20))
  expect(queryClient.getQueryData(['apps'])).toBeUndefined()
})

function failingListWith(apps: AppDto[]) {
  let calls = 0
  server.use(http.get('*/api/v1/apps/get-app-list', () => { calls++; return HttpResponse.error() }))
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], apps)
  const list = renderHook(() => useAppList(), { wrapper }).result
  return { queryClient, wrapper, list, calls: () => calls }
}

const userApp: AppDto = { ...app, id: '0193a1b2-0000-7000-8000-000000000002', name: 'Split', isGlobal: false, permissions: ['read'], granted: ['read'] }

test('install writes the returned app into the list even when the refetch fails', async () => {
  server.use(http.post('*/api/v1/apps/install-app', () => ok(app)))
  const { wrapper, list, calls } = failingListWith([{ ...app, isInstalled: false, isApproved: false }])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const install = renderHook(() => useAppInstall(), { wrapper }).result
  const before = calls()
  install.current.mutate({ id: app.id })
  await waitFor(() => expect(install.current.isSuccess).toBe(true))
  expect(calls()).toBeGreaterThan(before)
  await waitFor(() => expect(list.current.isFetching).toBe(false))
  expect(list.current.data).toEqual([app])

  server.use(http.post('*/api/v1/apps/install-app', () => ok(userApp)))
  install.current.mutate({ url: userApp.origin, permissions: ['read'], grant: [] })
  await waitFor(() => expect(list.current.data).toEqual([app, userApp]))
})

test('update writes the returned app into the list even when the refetch fails', async () => {
  const updated: AppDto = { ...userApp, permissions: ['read', 'write'], granted: [], isApproved: false }
  server.use(http.post('*/api/v1/apps/update-app', () => ok(updated)))
  const { wrapper, list } = failingListWith([app, userApp])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const update = renderHook(() => useAppUpdate(), { wrapper }).result
  update.current.mutate(userApp.id)
  await waitFor(() => expect(update.current.isSuccess).toBe(true))
  await waitFor(() => expect(list.current.isFetching).toBe(false))
  expect(list.current.data).toEqual([app, updated])
})

test('uninstall drops a user app and marks an official one not installed even when the refetch fails', async () => {
  server.use(http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })))
  const { wrapper, list } = failingListWith([app, userApp])
  await waitFor(() => expect(list.current.isError).toBe(true))
  const uninstall = renderHook(() => useAppUninstall(), { wrapper }).result
  uninstall.current.mutate(userApp)
  await waitFor(() => expect(list.current.data).toEqual([app]))
  uninstall.current.mutate(app)
  await waitFor(() => expect(list.current.data).toEqual([{ ...app, isInstalled: false, isApproved: false, granted: [] }]))
})

type AppWrite = 'install' | 'update' | 'uninstall' | 'approve' | 'order'

function useAppWrite(name: AppWrite, perCall: { onSuccess: () => void; onError: () => void; onSettled: () => void }) {
  const writes = {
    install: useAppInstall(), update: useAppUpdate(), uninstall: useAppUninstall(), approve: useAppApprove(), order: useAppOrder(),
  }
  const run = {
    install: () => writes.install.mutate({ id: app.id }, perCall),
    update: () => writes.update.mutate(app.id, perCall),
    uninstall: () => writes.uninstall.mutate(app, perCall),
    approve: () => writes.approve.mutate({ id: app.id, origin: app.origin, permissions: ['read'], grant: [] }, perCall),
    order: () => writes.order.mutate([app.id], perCall),
  }
  return { run: run[name], isIdle: writes[name].isIdle, isPending: writes[name].isPending }
}

const WRITES: [AppWrite, string, unknown][] = [
  ['install', '*/api/v1/apps/install-app', app],
  ['update', '*/api/v1/apps/update-app', { ...app, permissions: ['read'] }],
  ['uninstall', '*/api/v1/apps/uninstall-app', { appId: 'a1', approval: 'appr-1' }],
  ['approve', '*/api/v1/apps/approve-app', { ...app, permissions: ['read'] }],
  ['order', '*/api/v1/apps/set-app-order', {}],
]

function startHeldWrite(name: AppWrite, url: string, respond: () => Response) {
  let answer: () => void = () => {}
  server.use(http.post(url, async () => {
    await new Promise<void>((resolve) => { answer = resolve })
    return respond()
  }))
  const before = [{ ...app, isInstalled: false, isApproved: false }]
  const { queryClient, wrapper } = makeWrapper()
  queryClient.setQueryData(['apps'], before)
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const perCall = { onSuccess: vi.fn(), onError: vi.fn(), onSettled: vi.fn() }
  const { result } = renderHook(() => useAppWrite(name, perCall), { wrapper })
  result.current.run()
  return { queryClient, invalidate, perCall, before, result, answer: () => answer() }
}

describe('an answer that lands after the session changed', () => {
  let toastError: ReturnType<typeof vi.spyOn>
  beforeEach(() => {
    toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
  })
  afterEach(() => {
    toastError.mockRestore()
  })

  test.each(WRITES)('%s: a success does nothing for the new session', async (name, url, data) => {
    const w = startHeldWrite(name, url, () => ok(data))
    await waitFor(() => expect(w.result.current.isPending).toBe(true))
    await new Promise((r) => setTimeout(r, 20))
    setToken('another', 'u2')
    setLauncherOverride(app.id, 'new session text', readStop(app.id)?.id ?? null)
    w.answer()
    await waitFor(() => expect(w.result.current.isPending).toBe(false))
    await new Promise((r) => setTimeout(r, 20))
    expect(trackEvent).not.toHaveBeenCalled()
    expect(useLauncherOverrides.getState().texts).toEqual({ [app.id]: 'new session text' })
    expect(w.queryClient.getQueryData(['apps'])).toEqual(w.before)
    expect(w.invalidate).not.toHaveBeenCalled()
    expect(w.perCall.onSuccess).not.toHaveBeenCalled()
    expect(w.perCall.onSettled).not.toHaveBeenCalled()
    expect(toastError).not.toHaveBeenCalled()
  })

  test.each(WRITES)('%s: a failure shows nothing for the new session', async (name, url) => {
    const w = startHeldWrite(name, url, () => HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 }))
    await waitFor(() => expect(w.result.current.isPending).toBe(true))
    await new Promise((r) => setTimeout(r, 20))
    setToken('another', 'u2')
    w.answer()
    await waitFor(() => expect(w.result.current.isPending).toBe(false))
    await new Promise((r) => setTimeout(r, 20))
    expect(toastError).not.toHaveBeenCalled()
    expect(w.perCall.onError).not.toHaveBeenCalled()
    expect(w.perCall.onSettled).not.toHaveBeenCalled()
  })

  test('the same user signing in again with a new token is another session too', async () => {
    const w = startHeldWrite('uninstall', '*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' }))
    await waitFor(() => expect(w.result.current.isPending).toBe(true))
    setToken('tok2', 'u1')
    w.answer()
    await waitFor(() => expect(w.result.current.isPending).toBe(false))
    expect(trackEvent).not.toHaveBeenCalled()
    expect(w.perCall.onSuccess).not.toHaveBeenCalled()
  })

  test.each(WRITES)('%s: with the session unchanged, the hook and the page callbacks all run', async (name, url, data) => {
    const w = startHeldWrite(name, url, () => ok(data))
    await waitFor(() => expect(w.result.current.isPending).toBe(true))
    w.answer()
    await waitFor(() => expect(w.perCall.onSettled).toHaveBeenCalled())
    expect(w.perCall.onSuccess).toHaveBeenCalled()
    expect(trackEvent).toHaveBeenCalled()
    expect(w.invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
    if (name === 'install') {
      expect(w.queryClient.getQueryData(['apps'])).toEqual([app])
    }
    if (name === 'uninstall') {
      expect(w.queryClient.getQueryData(['apps'])).toEqual([{ ...app, isInstalled: false, isApproved: false, granted: [] }])
    }
  })

  test('with the session unchanged, a failure toasts and reaches the page callback', async () => {
    const w = startHeldWrite('uninstall', '*/api/v1/apps/uninstall-app', () => HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 }))
    await waitFor(() => expect(w.result.current.isPending).toBe(true))
    w.answer()
    await waitFor(() => expect(w.perCall.onError).toHaveBeenCalled())
    expect(toastError).toHaveBeenCalled()
  })
})

const notice: AppNotificationDto = {
  id: '0193a1b2-0000-7000-8000-0000000000a1', appId: app.id, text: 'Rent is due', path: '/rent', expiresAt: '2026-12-20 10:00:00',
}
const otherNotice: AppNotificationDto = { ...notice, id: '0193a1b2-0000-7000-8000-0000000000a2', text: 'Groceries' }
const noticeList: AppNotificationListDto = { items: [notice, otherNotice], apps: { [app.id]: { name: app.name, logo: '', icon: app.icon } } }

function deferredNotificationList() {
  let release: (data: unknown) => void = () => {}
  let calls = 0
  server.use(
    http.get('*/api/v1/apps/get-app-notification-list', async () => {
      calls++
      const data = await new Promise((resolve) => { release = resolve })
      return ok(data)
    }),
  )
  return { release: (data: unknown) => release(data), calls: () => calls }
}

describe('the app notification list', () => {
  afterEach(() => {
    focusManager.setFocused(undefined)
    onlineManager.setOnline(true)
  })

  test('the app notification list polls each minute and refetches on focus and reconnect', async () => {
    let calls = 0
    server.use(http.get('*/api/v1/apps/get-app-notification-list', () => { calls++; return ok(noticeList) }))
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(result.current.data).toEqual(noticeList))
    const options = queryClient.getQueryCache().find({ queryKey: ['appNotifications'] })!.observers[0].options
    expect(options.refetchInterval).toBe(APPS_REFETCH_MS)
    expect(APPS_REFETCH_MS).toBe(60_000)
    expect(options.refetchOnMount).toBe('always')
    expect(options.refetchOnWindowFocus).toBe(true)
    expect(options.refetchOnReconnect).toBe(true)

    act(() => focusManager.setFocused(false))
    act(() => focusManager.setFocused(true))
    await waitFor(() => expect(calls).toBe(2))

    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(calls).toBe(3))
  })

  test('the app notification list does not fetch while apps are unavailable', async () => {
    let calls = 0
    server.use(http.get('*/api/v1/apps/get-app-notification-list', () => { calls++; return ok(noticeList) }))
    window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await new Promise((r) => setTimeout(r, 20))
    expect(result.current.fetchStatus).toBe('idle')
    expect(calls).toBe(0)
  })

  test('a 404 from get-app-notification-list is an empty list', async () => {
    server.use(http.get('*/api/v1/apps/get-app-notification-list', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.data).toEqual({ items: [], apps: {} })
  })

  test('an answer that arrives after the session ended is dropped', async () => {
    const list = deferredNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    removeToken()
    endAppsSession(queryClient)
    list.release(noticeList)
    await new Promise((r) => setTimeout(r, 20))
    expect(queryClient.getQueryData(['appNotifications'])).toBeUndefined()
  })

  test('an answer that arrives after another sign-in is a SessionChangedError', async () => {
    const list = deferredNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    setToken('another', 'u2')
    list.release(noticeList)
    await waitFor(() => expect(queryClient.getQueryState(['appNotifications'])?.status).toBe('error'))
    expect(queryClient.getQueryData(['appNotifications'])).toBeUndefined()
    expect(queryClient.getQueryState(['appNotifications'])?.error).toBeInstanceOf(SessionChangedError)
    expect(list.calls()).toBe(1)
  })
})

describe('isUsableNow', () => {
  type Row = [string, boolean]
  const failing = () => server.use(http.get('*/api/v1/apps/get-app-notification-list', () => HttpResponse.error()))
  const answering = () => server.use(http.get('*/api/v1/apps/get-app-notification-list', () => ok(noticeList)))

  async function observe(setup: 'cached-pending' | 'fresh' | 'cached-failed' | 'first-failed') {
    const { queryClient, wrapper } = makeWrapper()
    if (setup === 'cached-pending') {
      deferredNotificationList()
    } else if (setup === 'fresh') {
      answering()
    } else {
      failing()
    }
    if (setup === 'cached-pending' || setup === 'cached-failed') {
      queryClient.setQueryData(['appNotifications'], noticeList)
    }
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    if (setup === 'cached-pending') {
      await waitFor(() => expect(result.current.fetchStatus).toBe('fetching'))
    } else {
      await waitFor(() => expect(result.current.isFetchedAfterMount).toBe(true))
      await waitFor(() => expect(result.current.fetchStatus).toBe('idle'))
    }
    return result.current
  }

  test.each<Row>([
    ['a cached success before the mount fetch answered', false],
    ['a success after mount, online', true],
    ['a success after mount, then offline', false],
    ['a cached success whose refetch failed', false],
    ['a first fetch that failed', false],
  ])('isUsableNow: %s -> %s', async (name, usable) => {
    const setups: Record<string, [Parameters<typeof observe>[0], boolean]> = {
      'a cached success before the mount fetch answered': ['cached-pending', true],
      'a success after mount, online': ['fresh', true],
      'a success after mount, then offline': ['fresh', false],
      'a cached success whose refetch failed': ['cached-failed', true],
      'a first fetch that failed': ['first-failed', true],
    }
    const [setup, online] = setups[name]
    const query = await observe(setup)
    if (setup === 'cached-pending' || setup === 'cached-failed') {
      expect(query.data).toEqual(noticeList)
    }
    expect(isUsableNow(query, online)).toBe(usable)
  })

  function heldNotificationList() {
    const held: ((answer: Response) => void)[] = []
    let failing = false
    server.use(
      http.get('*/api/v1/apps/get-app-notification-list', () => (
        failing ? HttpResponse.error() : new Promise<Response>((resolve) => { held.push(resolve) })
      )),
    )
    return {
      calls: () => held.length,
      answer: (i: number) => {
        failing = false
        held[i](ok(noticeList))
      },
      // Its retries fail at once too.
      fail: (i: number) => {
        failing = true
        held[i](HttpResponse.error())
      },
    }
  }

  const edited: AppNotificationListDto = { ...noticeList, items: [otherNotice] }

  test('a cache write after a failed fetch is not usable', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    list.fail(0)
    await waitFor(() => expect(result.current.status).toBe('error'))
    act(() => { queryClient.setQueryData(['appNotifications'], edited) })
    await waitFor(() => expect(result.current.status).toBe('success'))
    expect(isUsableNow(result.current, true)).toBe(false)
  })

  test('a cache write while the first fetch is in flight is not usable; the answer is', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    act(() => { queryClient.setQueryData(['appNotifications'], edited) })
    await waitFor(() => expect(result.current.status).toBe('success'))
    expect(isUsableNow(result.current, true)).toBe(false)
    list.answer(0)
    await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    expect(result.current.data).toEqual(noticeList)
  })

  test('a success then a failed refetch is not usable, nor is a cache write after it', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    list.answer(0)
    await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    act(() => { void queryClient.refetchQueries({ queryKey: ['appNotifications'] }) })
    await waitFor(() => expect(list.calls()).toBe(2))
    list.fail(1)
    await waitFor(() => expect(result.current.status).toBe('error'))
    expect(isUsableNow(result.current, true)).toBe(false)
    act(() => { queryClient.setQueryData(['appNotifications'], edited) })
    await waitFor(() => expect(result.current.status).toBe('success'))
    expect(isUsableNow(result.current, true)).toBe(false)
  })

  test('the answer of a fetch cancelled by a write\'s invalidation is not usable', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    act(() => {
      queryClient.setQueryData(['appNotifications'], edited)
      void queryClient.invalidateQueries({ queryKey: ['appNotifications'] })
    })
    await waitFor(() => expect(list.calls()).toBe(2))
    list.answer(0)
    await new Promise((r) => setTimeout(r, 20))
    expect(isUsableNow(result.current, true)).toBe(false)
    list.answer(1)
    await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
  })

  test('a usable list stays usable through a dismissal while its refetch is pending', async () => {
    const list = heldNotificationList()
    server.use(http.post('*/api/v1/notification/dismiss-notification', () => ok({})))
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => ({ list: useAppNotificationList(), dismiss: useDismissAppNotification() }), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    list.answer(0)
    await waitFor(() => expect(isUsableNow(result.current.list, true)).toBe(true))
    act(() => result.current.dismiss.mutate(notice))
    await waitFor(() => expect(result.current.list.data?.items).toEqual([otherNotice]))
    expect(isUsableNow(result.current.list, true)).toBe(true)
  })

  test('an answer that landed before this observer mounted is not usable by it', async () => {
    const list = heldNotificationList()
    const { wrapper } = makeWrapper()
    const first = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(1))
    list.answer(0)
    await waitFor(() => expect(isUsableNow(first.result.current, true)).toBe(true))
    const second = renderHook(() => useAppNotificationList(), { wrapper })
    await waitFor(() => expect(list.calls()).toBe(2))
    expect(isUsableNow(second.result.current, true)).toBe(false)
    list.answer(1)
    await waitFor(() => expect(isUsableNow(second.result.current, true)).toBe(true))
  })

  test('a usable list stops being usable when the session ends, with no fetch to re-render it', async () => {
    server.use(http.get('*/api/v1/apps/get-app-list', () => ok([app])))
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppList(), { wrapper })
    await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    act(() => {
      removeToken()
      endAppsSession(queryClient)
    })
    await waitFor(() => expect(isUsableNow(result.current, true)).toBe(false))
  })

  test('after going offline, a list stays unusable on reconnect until the reconnect refetch answers', async () => {
    const list = heldNotificationList()
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    try {
      await waitFor(() => expect(list.calls()).toBe(1))
      list.answer(0)
      await waitFor(() => expect(isUsableNow(result.current, onlineManager.isOnline())).toBe(true))
      act(() => onlineManager.setOnline(false))
      expect(isUsableNow(result.current, onlineManager.isOnline())).toBe(false)
      act(() => onlineManager.setOnline(true))
      await waitFor(() => expect(list.calls()).toBe(2))
      expect(result.current.data).toEqual(noticeList)
      expect(isUsableNow(result.current, onlineManager.isOnline())).toBe(false)
      list.answer(1)
      await waitFor(() => expect(isUsableNow(result.current, onlineManager.isOnline())).toBe(true))
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('a blip offline and back with no render in between still hides the list until the reconnect refetch answers', async () => {
    const list = heldNotificationList()
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    try {
      await waitFor(() => expect(list.calls()).toBe(1))
      list.answer(0)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
      act(() => {
        onlineManager.setOnline(false)
        onlineManager.setOnline(true)
      })
      await waitFor(() => expect(list.calls()).toBe(2))
      expect(isUsableNow(result.current, true)).toBe(false)
      list.answer(1)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('a poll in flight across a blip makes the list usable only when its answer lands after the reconnect', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    try {
      await waitFor(() => expect(list.calls()).toBe(1))
      list.answer(0)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
      act(() => { void queryClient.refetchQueries({ queryKey: ['appNotifications'] }) })
      await waitFor(() => expect(list.calls()).toBe(2))
      act(() => {
        onlineManager.setOnline(false)
        onlineManager.setOnline(true)
      })
      await new Promise((r) => setTimeout(r, 20))
      expect(isUsableNow(result.current, true)).toBe(false)
      for (let i = 1; i < list.calls(); i++) {
        list.answer(i)
      }
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('a poll answer that lands while offline does not make the list usable after the reconnect', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppNotificationList(), { wrapper })
    try {
      await waitFor(() => expect(list.calls()).toBe(1))
      list.answer(0)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
      act(() => { void queryClient.refetchQueries({ queryKey: ['appNotifications'] }) })
      await waitFor(() => expect(list.calls()).toBe(2))
      act(() => onlineManager.setOnline(false))
      list.answer(1)
      await waitFor(() => expect(result.current.fetchStatus).toBe('idle'))
      act(() => onlineManager.setOnline(true))
      await waitFor(() => expect(list.calls()).toBe(3))
      expect(isUsableNow(result.current, true)).toBe(false)
      list.answer(2)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('an observer mounted while offline is not answered until a fetch after the reconnect answers', async () => {
    const list = heldNotificationList()
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['appNotifications'], noticeList)
    act(() => onlineManager.setOnline(false))
    try {
      const { result } = renderHook(() => useAppNotificationList(), { wrapper })
      await new Promise((r) => setTimeout(r, 20))
      expect(result.current.isAnsweredAfterMount).toBe(false)
      act(() => onlineManager.setOnline(true))
      await waitFor(() => expect(list.calls()).toBe(1))
      expect(isUsableNow(result.current, true)).toBe(false)
      list.answer(0)
      await waitFor(() => expect(isUsableNow(result.current, true)).toBe(true))
    } finally {
      onlineManager.setOnline(true)
    }
  })

  test('a write answer for one app does not make the apps list usable after its refetch failed', async () => {
    let listCalls = 0
    let failing = true
    let release: () => void = () => {}
    server.use(
      http.get('*/api/v1/apps/get-app-list', async () => {
        listCalls++
        if (failing) {
          return HttpResponse.error()
        }
        await new Promise<void>((resolve) => { release = resolve })
        return ok([app, userApp])
      }),
      http.post('*/api/v1/apps/set-app-permissions', () => ok(app)),
    )
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [app, userApp])
    const { result } = renderHook(() => ({ list: useAppList(), save: useSetAppPermissions() }), { wrapper })
    await waitFor(() => expect(result.current.list.status).toBe('error'))
    failing = false
    act(() => result.current.save.mutate({ id: app.id, permissions: app.permissions, permission: 'notifications', on: false }))
    await waitFor(() => expect(result.current.save.isSuccess).toBe(true))
    await waitFor(() => expect(result.current.list.status).toBe('success'))
    await waitFor(() => expect(listCalls).toBe(4))
    expect(isUsableNow(result.current.list, true)).toBe(false)
    release()
    await waitFor(() => expect(isUsableNow(result.current.list, true)).toBe(true))
  })
})

describe('dismissing an app notification', () => {
  test('dismissing removes the item, invalidates both lists and fires the event', async () => {
    let body: unknown
    server.use(http.post('*/api/v1/notification/dismiss-notification', async ({ request }) => {
      body = await request.json()
      return ok({})
    }))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['appNotifications'], noticeList)
    queryClient.setQueryData(['apps'], [{ ...app, origin: 'https://checklists.econumo.com' }])
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useDismissAppNotification(), { wrapper })
    result.current.mutate(notice)
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(body).toEqual({ id: notice.id })
    expect(queryClient.getQueryData<AppNotificationListDto>(['appNotifications'])?.items).toEqual([otherNotice])
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_NOTIFICATION_DISMISS, { app: 'checklists' }]])
  })

  test('a refused dismissal invalidates both lists, so a notice the app already cleared goes', async () => {
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    try {
      server.use(http.post('*/api/v1/notification/dismiss-notification', () => HttpResponse.json({ success: false, message: 'Not found', code: 0, errors: {} }, { status: 404 })))
      const { queryClient, wrapper } = makeWrapper()
      queryClient.setQueryData(['appNotifications'], noticeList)
      const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
      const { result } = renderHook(() => useDismissAppNotification(), { wrapper })
      result.current.mutate(notice)
      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
      expect(trackEvent).not.toHaveBeenCalled()
    } finally {
      toastError.mockRestore()
    }
  })

  test('a dismissal answer that arrives after the session changed leaves the new session\'s list untouched', async () => {
    let answer: () => void = () => {}
    server.use(http.post('*/api/v1/notification/dismiss-notification', async () => {
      await new Promise<void>((resolve) => { answer = resolve })
      return ok({})
    }))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['appNotifications'], noticeList)
    const { result } = renderHook(() => useDismissAppNotification(), { wrapper })
    result.current.mutate(notice)
    await waitFor(() => expect(result.current.isPending).toBe(true))
    await new Promise((r) => setTimeout(r, 20))
    setToken('another', 'u2')
    const theirs: AppNotificationListDto = { items: [notice], apps: noticeList.apps }
    queryClient.setQueryData(['appNotifications'], theirs)
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    answer()
    await waitFor(() => expect(result.current.isPending).toBe(false))
    await new Promise((r) => setTimeout(r, 20))
    expect(queryClient.getQueryData(['appNotifications'])).toEqual(theirs)
    expect(invalidate).not.toHaveBeenCalled()
    expect(trackEvent).not.toHaveBeenCalled()
  })
})

describe('the optional permission switch', () => {
  const NOTIFY: AppDto['permissions'] = ['read', 'notifications']
  const quiet: AppDto = { ...app, permissions: NOTIFY, granted: ['read'] }
  const notifying: AppDto = { ...quiet, granted: NOTIFY }

  test('posts set-app-permissions, replaces the cached app, invalidates both lists and fires the event', async () => {
    let body: unknown
    server.use(http.post('*/api/v1/apps/set-app-permissions', async ({ request }) => {
      body = await request.json()
      return ok(notifying)
    }))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [quiet, userApp])
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    result.current.mutate({ id: app.id, permissions: NOTIFY, permission: 'notifications', on: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(body).toEqual({ id: app.id, permissions: NOTIFY, permission: 'notifications', on: true })
    expect(queryClient.getQueryData(['apps'])).toEqual([notifying, userApp])
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: true, global: true }]])
  })

  test('switching off fires the event with on false', async () => {
    server.use(http.post('*/api/v1/apps/set-app-permissions', () => ok({ ...quiet, isGlobal: false })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...notifying, isGlobal: false }])
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    result.current.mutate({ id: app.id, permissions: NOTIFY, permission: 'notifications', on: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: false, global: false }]])
  })

  test('switching ai on fires the AI event once next to the permission event', async () => {
    const asks: AppDto['permissions'] = ['read', 'notifications', 'ai']
    server.use(http.post('*/api/v1/apps/set-app-permissions', () => ok({ ...quiet, permissions: asks, granted: ['read', 'ai'] })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...quiet, permissions: asks }])
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    result.current.mutate({ id: app.id, permissions: asks, permission: 'ai', on: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(vi.mocked(trackEvent).mock.calls).toEqual([
      [METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'ai', on: true, global: true }],
      [METRICS.APP_AI_ALLOWED, { app: 'custom', global: true }],
    ])
  })

  test('switching ai off fires no AI event', async () => {
    const asks: AppDto['permissions'] = ['read', 'ai']
    server.use(http.post('*/api/v1/apps/set-app-permissions', () => ok({ ...quiet, permissions: asks, granted: ['read'] })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...quiet, permissions: asks, granted: asks }])
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    result.current.mutate({ id: app.id, permissions: asks, permission: 'ai', on: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'ai', on: false, global: true }]])
  })

  test('with a stale cache, ai switched on elsewhere fires nothing about AI for a local notifications switch', async () => {
    const asks: AppDto['permissions'] = ['read', 'notifications', 'ai']
    server.use(http.post('*/api/v1/apps/set-app-permissions', () => ok({ ...quiet, permissions: asks, granted: ['read', 'notifications', 'ai'] })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...quiet, permissions: asks, granted: ['read'] }])
    const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
    result.current.mutate({ id: app.id, permissions: asks, permission: 'notifications', on: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: true, global: true }]])
  })

  test('a failed save toasts nothing, fires nothing and invalidates both lists', async () => {
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    try {
      server.use(http.post('*/api/v1/apps/set-app-permissions', () => HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 })))
      const { queryClient, wrapper } = makeWrapper()
      queryClient.setQueryData(['apps'], [quiet])
      const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
      const { result } = renderHook(() => useSetAppPermissions(), { wrapper })
      result.current.mutate({ id: app.id, permissions: NOTIFY, permission: 'notifications', on: true })
      await waitFor(() => expect(result.current.isError).toBe(true))
      await new Promise((r) => setTimeout(r, 20))
      expect(toastError).not.toHaveBeenCalled()
      expect(trackEvent).not.toHaveBeenCalled()
      expect(queryClient.getQueryData(['apps'])).toEqual([quiet])
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
    } finally {
      toastError.mockRestore()
    }
  })
})

test('approve, install, uninstall and update invalidate the notification list', async () => {
  server.use(
    http.post('*/api/v1/apps/approve-app', () => ok(app)),
    http.post('*/api/v1/apps/install-app', () => ok(app)),
    http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })),
    http.post('*/api/v1/apps/update-app', () => ok(app)),
  )
  const { queryClient, wrapper } = makeWrapper()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const writes = renderHook(() => ({
    approve: useAppApprove(), install: useAppInstall(), uninstall: useAppUninstall(), update: useAppUpdate(),
  }), { wrapper }).result
  const runs: [string, () => void, () => boolean][] = [
    ['approve', () => writes.current.approve.mutate({ id: app.id, origin: app.origin, permissions: ['read', 'notifications'], grant: ['notifications'] }), () => writes.current.approve.isSuccess],
    ['install', () => writes.current.install.mutate({ id: app.id }), () => writes.current.install.isSuccess],
    ['uninstall', () => writes.current.uninstall.mutate(app), () => writes.current.uninstall.isSuccess],
    ['update', () => writes.current.update.mutate(app.id), () => writes.current.update.isSuccess],
  ]
  for (const [name, run, done] of runs) {
    invalidate.mockClear()
    run()
    await waitFor(() => expect(done(), name).toBe(true))
    expect(invalidate, name).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
  }
})

describe('uninstalling an app that keeps its code in the browser', () => {
  const REQUESTED = `econumo-app-reset:${app.origin}`
  const resetFrames = () => [...document.querySelectorAll('iframe')].filter((f) => f.getAttribute('src') === `${app.origin}/.well-known/econumo-reset.html`)

  afterEach(() => {
    resetFrames().forEach((f) => f.remove())
    resetCodeResetForTests()
  })

  test('owes and starts a reset, without waiting for it, from the list as it was before the uninstall', async () => {
    server.use(http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })))
    const { queryClient, wrapper } = makeWrapper()
    const byAddress = { ...app, isGlobal: false, offline: true }
    queryClient.setQueryData(['apps'], [byAddress])
    const { result } = renderHook(() => useAppUninstall(), { wrapper })
    result.current.mutate({ id: byAddress.id, isGlobal: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(queryClient.getQueryData(['apps'])).toEqual([])
    expect(localStorage.getItem(REQUESTED)).not.toBeNull()
    expect(isResetOwed(app.origin)).toBe(true)
    expect(resetFrames()).toHaveLength(1)
  })

  test('with offline: false nothing is owed or started', async () => {
    server.use(http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [app])
    const { result } = renderHook(() => useAppUninstall(), { wrapper })
    result.current.mutate(app)
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(localStorage.getItem(REQUESTED)).toBeNull()
    expect(resetFrames()).toHaveLength(0)
  })

  test("an app at Econumo's own origin owes nothing", async () => {
    server.use(http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: 'a1', approval: 'appr-1' })))
    const { queryClient, wrapper } = makeWrapper()
    const shell = { ...app, offline: true, origin: window.location.origin }
    queryClient.setQueryData(['apps'], [shell])
    const { result } = renderHook(() => useAppUninstall(), { wrapper })
    result.current.mutate(shell)
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
    expect(document.querySelector('iframe')).toBeNull()
  })

  test('a failed uninstall clears nothing', async () => {
    server.use(http.post('*/api/v1/apps/uninstall-app', () => HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 })))
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    onTestFinished(() => toastError.mockRestore())
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...app, offline: true }])
    const { result } = renderHook(() => useAppUninstall(), { wrapper })
    result.current.mutate(app)
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(localStorage.getItem(REQUESTED)).toBeNull()
    expect(resetFrames()).toHaveLength(0)
  })
})

describe('oweResetOfListedApps', () => {
  test('owes a reset for every listed app with offline: true and starts none', () => {
    const { queryClient } = makeWrapper()
    const second = { ...app, id: 'b', origin: 'https://second.example.test', offline: true, isInstalled: false }
    queryClient.setQueryData(['apps'], [{ ...app, offline: true }, { ...app, id: 'c', origin: 'https://plain.example.test' }, second])
    oweResetOfListedApps(queryClient)
    expect(isResetOwed(app.origin)).toBe(true)
    expect(isResetOwed(second.origin)).toBe(true)
    expect(isResetOwed('https://plain.example.test')).toBe(false)
    expect(document.querySelector('iframe')).toBeNull()
  })

  test('without a list it does nothing', () => {
    const { queryClient } = makeWrapper()
    oweResetOfListedApps(queryClient)
    expect(Object.keys(localStorage).filter((k) => k.startsWith('econumo-app-reset'))).toEqual([])
  })
})

describe('useResetApp', () => {
  test.each([
    ['throws', () => { throw new Error('boom') }],
    ['rejects', () => Promise.reject(new Error('boom'))],
  ])('a run that %s counts as failed and leaves the button free', async (_, run) => {
    const { wrapper } = makeWrapper()
    const fn = vi.fn(run)
    const { result } = renderHook(() => useResetApp(fn), { wrapper })
    act(() => result.current.reset({ ...app, offline: true }))
    await waitFor(() => expect(result.current.failed).toBe(true))
    expect(result.current.pending).toBe(false)
    // counted when it starts, not when it succeeds
    expect(trackEvent).toHaveBeenCalledTimes(1)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_RESET, { app: 'custom', source: 'settings' })
    act(() => result.current.reset({ ...app, offline: true }))
    expect(fn).toHaveBeenCalledTimes(2)
  })
})

describe('Reset app and the saved rows', () => {
  const offline: AppDto = { ...app, offline: true }

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    resetAppKeysForTests()
    installLocks(fakeLocks())
    await ensureSessionHash()
    const keys = await ensureAppKeys(app.id, authorityOf(entryOf(offline)), { token: 'tok', epoch: authorityEpoch(app.id) })
    if (typeof keys === 'string') {
      throw new Error(keys)
    }
    const now = Date.now()
    const r: SavedRecord = {
      userId: 'u1', issuer: appsIssuer(), appId: app.id, origin: app.origin, approval: 'appr-1', permissions: [...app.permissions].sort(), granted: [...app.granted].sort(),
      offline: true, session: sessionHashNow()!, stop: keys.stop.id, repair: keys.repair,
      launcher: { name: app.name, icon: app.icon, origin: app.origin, page: app.page, isGlobal: true, notForServer: false, logo: '' },
      data: 'kept', savedAt: now - 1000, confirmedAt: now - 1000, suspect: false,
    }
    expect(await putRecord(r, () => true)).toBe('stored')
  })

  afterEach(() => {
    resetPageFrames(app.origin).forEach((f) => f.remove())
    resetCodeResetForTests()
    removeLocks()
  })

  async function answered(ok = true): Promise<void> {
    await waitFor(() => expect(resetPageFrames(app.origin)).toHaveLength(1))
    await answerResetPage(app.origin, ok)
  }

  test('success only when both the row deletion and the code reset succeeded; both keys stay, one owed-reset id', async () => {
    const stop = readStop(app.id)
    const repair = readRepair(app.id)
    const setItem = vi.spyOn(Storage.prototype, 'setItem')
    onTestFinished(() => setItem.mockRestore())
    const success = vi.spyOn(toast, 'success').mockImplementation(() => '')
    onTestFinished(() => success.mockRestore())
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useResetApp(), { wrapper })
    act(() => result.current.reset(offline))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_RESET, { app: 'custom', source: 'settings' })
    await answered()
    await waitFor(() => expect(result.current.pending).toBe(false))
    expect(result.current.failed).toBe(false)
    expect(success).toHaveBeenCalledTimes(1)
    expect(await savedRowCount()).toBe(0)
    expect(readStop(app.id)).toEqual(stop)
    expect(readRepair(app.id)).toBe(repair)
    expect(setItem.mock.calls.filter((c) => c[0] === `econumo-app-reset:${app.origin}`)).toHaveLength(1)
  })

  test('the code reset failing with the rows deleted reports failure', async () => {
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useResetApp(), { wrapper })
    act(() => result.current.reset(offline))
    await answered(false)
    await waitFor(() => expect(result.current.failed).toBe(true))
    expect(await savedRowCount()).toBe(0)
  })

  test('rows not deleted within 1.5 s: the repair key moves and the reset reports failure, the code reset done', async () => {
    const repair = readRepair(app.id)
    const release = await holdSavedStore()
    const run = resetAppAndRows(offline)
    await answered()
    const outcome = await run
    release()
    expect(outcome).toEqual({ code: 'done', rows: false })
    expect(readRepair(app.id)).not.toBe(repair)
    expect(await savedRowCount()).toBe(1)
  })

  test('a sign-in while the deletion stalls moves no repair key', async () => {
    const repair = readRepair(app.id)
    const release = await holdSavedStore()
    const run = resetAppAndRows(offline)
    setToken('tok2', 'u2')
    await answered()
    expect((await run).rows).toBe(false)
    release()
    expect(readRepair(app.id)).toBe(repair)
  })
})

describe('a consent granting notifications', () => {
  const asks: AppDto['permissions'] = ['read', 'notifications']
  const granted: AppDto = { ...app, permissions: asks, granted: asks }

  function noFollowUp() {
    let calls = 0
    server.use(http.post('*/api/v1/apps/set-app-permissions', () => {
      calls++
      return ok(granted)
    }))
    return () => calls
  }

  test('approve sends no switches, makes no second call and fires no switch event', async () => {
    let approveBody: unknown
    server.use(http.post('*/api/v1/apps/approve-app', async ({ request }) => {
      approveBody = await request.json()
      return ok(granted)
    }))
    const followUps = noFollowUp()
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [{ ...granted, granted: ['read'], isApproved: false }])
    const { result } = renderHook(() => useAppApprove(), { wrapper })
    result.current.mutate({ id: app.id, origin: app.origin, permissions: asks, grant: ['notifications'] })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(approveBody).toEqual({ id: app.id, origin: app.origin, permissions: asks, grant: ['notifications'] })
    expect(followUps()).toBe(0)
    expect(queryClient.getQueryData<AppDto[]>(['apps'])?.[0].notificationSettings).toEqual({ send: true, dot: true, status: true })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_SEND_CHANGE, expect.anything())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_DOT_CHANGE, expect.anything())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_STATUS_CHANGE, expect.anything())
    expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_APPROVE, { app: 'custom', permissions: 'read notifications', global: true })
  })

  test('install sends no switches, makes no second call and fires no switch event', async () => {
    let installBody: unknown
    server.use(http.post('*/api/v1/apps/install-app', async ({ request }) => {
      installBody = await request.json()
      return ok(granted)
    }))
    const followUps = noFollowUp()
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => useAppInstall(), { wrapper })
    result.current.mutate({ url: app.origin, permissions: asks, grant: ['notifications'] })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(installBody).toEqual({ url: app.origin, permissions: asks, grant: ['notifications'] })
    expect(followUps()).toBe(0)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_SEND_CHANGE, expect.anything())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_DOT_CHANGE, expect.anything())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.APP_NOTIFICATION_STATUS_CHANGE, expect.anything())
  })
})

describe('useSetAppNotify', () => {
  const asks: AppDto['permissions'] = ['read', 'notifications']
  const granted: AppDto = { ...app, permissions: asks, granted: asks }
  const notGranted: AppDto = { ...app, permissions: asks, granted: ['read'] }

  // The server's state: both endpoints read and write it, as the real one does.
  function serverWith(start: AppDto) {
    let stored = start
    const calls: { url: string; body: unknown }[] = []
    server.use(
      http.post('*/api/v1/apps/set-app-permissions', async ({ request }) => {
        const body = await request.json() as { permission: AppDto['permissions'][number]; on: boolean; notify?: AppDto['notificationSettings'] }
        calls.push({ url: 'set-app-permissions', body })
        const rest = stored.granted.filter((p) => p !== body.permission)
        stored = { ...stored, granted: body.on ? [...rest, body.permission] : rest, notificationSettings: body.on ? body.notify ?? { send: true, dot: true, status: true } : stored.notificationSettings }
        return ok(stored)
      }),
      http.post('*/api/v1/apps/set-app-notifications', async ({ request }) => {
        const body = await request.json() as { send: boolean; dot: boolean; status?: boolean }
        calls.push({ url: 'set-app-notifications', body })
        stored = { ...stored, notificationSettings: { send: body.send, dot: body.dot, status: body.status ?? true } }
        return ok(stored)
      }),
    )
    return calls
  }

  function setup(cached: AppDto) {
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryData(['apps'], [cached])
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { result } = renderHook(() => useSetAppNotify(), { wrapper })
    return { queryClient, invalidate, result }
  }

  test('both off on a granted app withdraws the permission only, and fires the permission event', async () => {
    const calls = serverWith(granted)
    const { queryClient, invalidate, result } = setup(granted)
    result.current.mutate({ id: app.id, permissions: asks, send: false, dot: false, status: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([{ url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: false } }])
    expect(queryClient.getQueryData<AppDto[]>(['apps'])?.[0].granted).toEqual(['read'])
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: false, global: true }]])
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['appNotifications'] })
  })

  test('both off on an app without the grant posts nothing', async () => {
    const calls = serverWith(notGranted)
    const { result } = setup(notGranted)
    result.current.mutate({ id: app.id, permissions: asks, send: false, dot: false, status: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([])
    expect(trackEvent).not.toHaveBeenCalled()
  })

  test('one switch on an app without the grant is one set-app-permissions carrying the switches, and fires only the permission event', async () => {
    const calls = serverWith(notGranted)
    const { queryClient, result } = setup(notGranted)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: false, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([
      { url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: true, dot: false, status: true } } },
    ])
    const cached = queryClient.getQueryData<AppDto[]>(['apps'])?.[0]
    expect(cached?.granted).toEqual(asks)
    expect(cached?.notificationSettings).toEqual({ send: true, dot: false, status: true })
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: true, global: true }]])
  })

  test('both on an app without the grant is one set-app-permissions carrying both on', async () => {
    const calls = serverWith(notGranted)
    const { result } = setup(notGranted)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: true, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([
      { url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: true, dot: true, status: true } } },
    ])
  })

  test('a granted app posts one set-app-permissions carrying the switches, and fires only the event of the one that changed', async () => {
    const calls = serverWith(granted)
    const { queryClient, result } = setup(granted)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: false, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([{ url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: true, dot: false, status: true } } }])
    expect(queryClient.getQueryData<AppDto[]>(['apps'])?.[0].notificationSettings).toEqual({ send: true, dot: false, status: true })
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_NOTIFICATION_DOT_CHANGE, { app: 'custom', enabled: false }]])
  })

  test('Status text off on a granted app keeps the grant, sends the triple and fires only the status event', async () => {
    const calls = serverWith(granted)
    const { queryClient, result } = setup(granted)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: true, status: false })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([{ url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: true, dot: true, status: false } } }])
    const cached = queryClient.getQueryData<AppDto[]>(['apps'])?.[0]
    expect(cached?.granted).toEqual(asks)
    expect(cached?.notificationSettings).toEqual({ send: true, dot: true, status: false })
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_NOTIFICATION_STATUS_CHANGE, { app: 'custom', enabled: false }]])
  })

  test('Status text back on fires the status event enabled', async () => {
    const quiet: AppDto = { ...granted, notificationSettings: { send: true, dot: true, status: false } }
    serverWith(quiet)
    const { result } = setup(quiet)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: true, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_NOTIFICATION_STATUS_CHANGE, { app: 'custom', enabled: true }]])
  })

  test('Status text alone on an app without the grant is a grant carrying it', async () => {
    const calls = serverWith(notGranted)
    const { queryClient, result } = setup(notGranted)
    result.current.mutate({ id: app.id, permissions: asks, send: false, dot: false, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([{ url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: false, dot: false, status: true } } }])
    expect(queryClient.getQueryData<AppDto[]>(['apps'])?.[0].granted).toEqual(asks)
    expect(vi.mocked(trackEvent).mock.calls).toEqual([[METRICS.APP_PERMISSIONS_SET, { app: 'custom', permission: 'notifications', on: true, global: true }]])
  })

  test('a failed grant ends in an error that toasts nothing, fires nothing and refetches the list', async () => {
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    try {
      server.use(http.post('*/api/v1/apps/set-app-permissions', () => HttpResponse.json({ success: false, message: 'x', code: 500, exceptionType: 'x' }, { status: 500 })))
      const { invalidate, result } = setup(notGranted)
      result.current.mutate({ id: app.id, permissions: asks, send: false, dot: true, status: true })
      await waitFor(() => expect(result.current.isError).toBe(true))
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ['apps'] })
      expect(trackEvent).not.toHaveBeenCalled()
      await new Promise((r) => setTimeout(r, 20))
      expect(toastError).not.toHaveBeenCalled()
    } finally {
      toastError.mockRestore()
    }
  })

  test('cached as granted but withdrawn on another device, a switch is still one grant with the switches, and they stick', async () => {
    const calls = serverWith(notGranted)
    const { queryClient, result } = setup(granted)
    result.current.mutate({ id: app.id, permissions: asks, send: false, dot: true, status: true })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(calls).toEqual([{ url: 'set-app-permissions', body: { id: app.id, permissions: asks, permission: 'notifications', on: true, notify: { send: false, dot: true, status: true } } }])
    const cached = queryClient.getQueryData<AppDto[]>(['apps'])?.[0]
    expect(cached?.granted).toEqual(asks)
    expect(cached?.notificationSettings).toEqual({ send: false, dot: true, status: true })
  })

  test('an app missing from the cached list is an error, with nothing posted', async () => {
    const calls = serverWith(granted)
    const { result } = setup(userApp)
    result.current.mutate({ id: app.id, permissions: asks, send: true, dot: false, status: true })
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(calls).toEqual([])
  })
})

describe('a server that hangs', () => {
  // Honours the abort, as a real server connection does.
  const hang = ({ request }: { request: Request }) => new Promise<Response>((resolve) => {
    request.signal.addEventListener('abort', () => resolve(HttpResponse.error()))
  })

  afterEach(() => vi.useRealTimers())

  test.each(['install', 'uninstall', 'revoke'] as const)('a pending %s awaiting its invalidations settles within 15 s', async (kind) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    server.use(
      http.get('*/api/v1/apps/get-app-list', hang),
      http.get('*/api/v1/apps/get-app-notification-list', hang),
      http.get('*/api/v1/authserver/get-connected-app-list', hang),
      http.post('*/api/v1/apps/install-app', () => ok(app)),
      http.post('*/api/v1/apps/uninstall-app', () => ok({ appId: app.id, approval: 'appr-1' })),
      http.post('*/api/v1/authserver/revoke-connected-app', () => ok({ appId: app.id, approval: 'appr-1' })),
    )
    const { wrapper } = makeWrapper()
    const { result } = renderHook(() => {
      useAppList()
      useAppNotificationList()
      useConnectedApps()
      return { install: useAppInstall(), uninstall: useAppUninstall(), revoke: useRevokeConnectedApp() }
    }, { wrapper })
    act(() => {
      if (kind === 'install') {
        result.current.install.mutate({ id: app.id })
      } else if (kind === 'uninstall') {
        result.current.uninstall.mutate({ id: app.id, isGlobal: false })
      } else {
        result.current.revoke.mutate(app.id)
      }
    })
    await act(() => vi.advanceTimersByTimeAsync(1_000))
    expect(result.current[kind].isPending).toBe(true)
    await act(() => vi.advanceTimersByTimeAsync(14_000))
    await waitFor(() => expect(result.current[kind].isSuccess).toBe(true))
  })

  test('appsRetry stays finite: an attempt aborted at 15 s is retried twice, then the list fails', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let calls = 0
    server.use(http.get('*/api/v1/apps/get-app-list', (info) => {
      calls++
      return hang(info)
    }))
    const { queryClient, wrapper } = makeWrapper()
    queryClient.setQueryDefaults(['apps'], { retryDelay: 0 })
    renderHook(() => useAppList(), { wrapper })
    for (let i = 0; i < 3; i++) {
      await act(() => vi.advanceTimersByTimeAsync(LIST_ATTEMPT_TIMEOUT_MS))
    }
    await waitFor(() => expect(queryClient.getQueryState(['apps'])?.status).toBe('error'))
    expect(calls).toBe(3)
  })

  test('a received answer is processed even when the query is cancelled', async () => {
    let aborted = false
    let release: () => void = () => {}
    server.use(http.get('*/api/v1/apps/get-app-list', async ({ request }) => {
      await new Promise<void>((resolve) => { release = resolve })
      aborted = request.signal.aborted
      return ok([app])
    }))
    // a key from before, with a permission the answer no longer grants
    const key = { id: 'kept-from-before', approval: 'appr-1', origin: app.origin, permissions: ['import', 'read', 'write'], granted: ['import', 'read', 'write'], offline: true, allowed: true, revoked: false }
    localStorage.setItem(`econumo-app-stop:${app.id}`, JSON.stringify(key))
    const { queryClient, wrapper } = makeWrapper()
    renderHook(() => useAppList(), { wrapper })
    await waitFor(() => expect(queryClient.getQueryState(['apps'])?.fetchStatus).toBe('fetching'))
    await new Promise((r) => setTimeout(r, 20))
    const drops = dropSerial()
    const epoch = authorityEpoch(app.id)
    await act(() => queryClient.cancelQueries({ queryKey: ['apps'] }))
    release()
    await new Promise((r) => setTimeout(r, 50))
    // the transport is not the query's signal: the answer arrived, and counts as a response
    expect(aborted).toBe(false)
    expect(dropSerial()).toBe(drops)
    expect(queryClient.getQueryData(['apps'])).toBeUndefined()
    // and its negative evidence was processed: the offline grant it no longer carries is withdrawn
    expect(readStop(app.id)).toBeNull()
    expect(authorityEpoch(app.id)).toBeGreaterThan(epoch)
  })
})
