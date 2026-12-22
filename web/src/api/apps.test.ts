import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { approveApp, getAppList, installApp, issueAppCode, previewApp, setAppOrder, setAppPermissions, uninstallApp, updateApp } from './apps'
import type { AppDto } from './dto/apps'

const UUID_V7 = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

const app: AppDto = {
  id: '0193a1b2-0000-7000-8000-000000000001', name: 'Notes', description: 'Notes on money', logo: '', icon: 'note',
  origin: 'https://notes.example.test', page: '/', website: '', permissions: ['read', 'write', 'import'], granted: ['read', 'write', 'import'],
  launcherText: '', isGlobal: false, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

interface Seen {
  method: string
  path: string
  body: unknown
  key: string | null
}

function record(seen: Seen[], data: unknown) {
  return async ({ request }: { request: Request }) => {
    seen.push({
      method: request.method,
      path: new URL(request.url).pathname,
      body: request.method === 'POST' ? await request.json() : undefined,
      key: request.headers.get('Idempotency-Key'),
    })
    return ok(data)
  }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('tok')
})

test('issueAppCode posts {id, codeChallenge, origin} with no Idempotency-Key', async () => {
  const seen: Seen[] = []
  server.use(http.post('*/api/v1/apps/issue-app-code', record(seen, { code: 'c0de', approval: 'appr-1' })))
  const req = { id: app.id, codeChallenge: 'chal', origin: app.origin }
  expect(await issueAppCode(req)).toEqual({ code: 'c0de', approval: 'appr-1' })
  expect(seen).toEqual([{ method: 'POST', path: '/api/v1/apps/issue-app-code', body: req, key: null }])
})

test('approveApp, installApp, uninstallApp, setAppOrder send an Idempotency-Key', async () => {
  const seen: Seen[] = []
  server.use(
    http.post('*/api/v1/apps/approve-app', record(seen, app)),
    http.post('*/api/v1/apps/install-app', record(seen, app)),
    http.post('*/api/v1/apps/uninstall-app', record(seen, { appId: app.id, approval: 'appr-1' })),
    http.post('*/api/v1/apps/set-app-order', record(seen, {})),
  )
  await approveApp({ id: app.id, origin: app.origin, permissions: ['read'], grant: [] })
  await installApp({ id: app.id })
  await uninstallApp(app.id)
  await setAppOrder([app.id])
  expect(seen).toHaveLength(4)
  for (const s of seen) {
    expect(s.key).toMatch(UUID_V7)
  }
})

test('each function calls its exact method and path and unwraps data', async () => {
  const seen: Seen[] = []
  const preview = {
    origin: app.origin, name: 'Notes', description: '', logo: '', icon: '', website: '', permissions: ['read'], existingId: '', isGlobal: false,
  }
  server.use(
    http.get('*/api/v1/apps/get-app-list', record(seen, [app])),
    http.post('*/api/v1/apps/preview-app', record(seen, preview)),
    http.post('*/api/v1/apps/install-app', record(seen, app)),
    http.post('*/api/v1/apps/update-app', record(seen, app)),
    http.post('*/api/v1/apps/uninstall-app', record(seen, { appId: app.id, approval: 'appr-1' })),
    http.post('*/api/v1/apps/approve-app', record(seen, app)),
    http.post('*/api/v1/apps/set-app-order', record(seen, {})),
    http.post('*/api/v1/apps/set-app-permissions', record(seen, app)),
  )
  expect(await getAppList({ timeout: 15_000, signal: new AbortController().signal })).toEqual([app])
  expect(await previewApp('notes.example.test')).toEqual(preview)
  expect(await installApp({ url: app.origin, permissions: ['read', 'notifications'], grant: ['notifications'] })).toEqual(app)
  expect(await updateApp(app.id)).toEqual(app)
  expect(await uninstallApp(app.id)).toEqual({ appId: app.id, approval: 'appr-1' })
  expect(await approveApp({ id: app.id, origin: app.origin, permissions: ['read', 'write'], grant: [] })).toEqual(app)
  expect(await setAppOrder([app.id, 'other'])).toBeUndefined()
  expect(await setAppPermissions({ id: app.id, permissions: ['read', 'notifications'], permission: 'notifications', on: true })).toEqual(app)
  expect(seen.map(({ method, path, body }) => ({ method, path, body }))).toEqual([
    { method: 'GET', path: '/api/v1/apps/get-app-list', body: undefined },
    { method: 'POST', path: '/api/v1/apps/preview-app', body: { url: 'notes.example.test' } },
    { method: 'POST', path: '/api/v1/apps/install-app', body: { url: app.origin, permissions: ['read', 'notifications'], grant: ['notifications'] } },
    { method: 'POST', path: '/api/v1/apps/update-app', body: { id: app.id } },
    { method: 'POST', path: '/api/v1/apps/uninstall-app', body: { id: app.id } },
    { method: 'POST', path: '/api/v1/apps/approve-app', body: { id: app.id, origin: app.origin, permissions: ['read', 'write'], grant: [] } },
    { method: 'POST', path: '/api/v1/apps/set-app-order', body: { ids: [app.id, 'other'] } },
    { method: 'POST', path: '/api/v1/apps/set-app-permissions', body: { id: app.id, permissions: ['read', 'notifications'], permission: 'notifications', on: true } },
  ])
})
