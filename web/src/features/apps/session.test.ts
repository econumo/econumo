import { QueryClient } from '@tanstack/react-query'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { useLauncherOverrides } from './launcherStore'
import { endAppsSession, installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'

function storageEvent(key: string | null, oldValue: string | null, newValue: string | null, storageArea: Storage = localStorage): void {
  window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue, storageArea }))
}

function clientWithApps(): QueryClient {
  const client = new QueryClient()
  client.setQueryData(['apps'], [{ id: 'a1' }])
  client.setQueryData(['authserver', 'app-activity', null], { pages: [], pageParams: [] })
  client.setQueryData(['authserver', 'app-activity', 'a1'], { pages: [], pageParams: [] })
  client.setQueryData(['appNotifications'], { items: [{ id: 'n1', appId: 'a1', text: 'x', path: '', expiresAt: '' }], apps: {} })
  return client
}

const appsQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['apps'] })
const noticeQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['appNotifications'] })
const activityQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['authserver', 'app-activity'] })

beforeEach(() => {
  localStorage.clear()
  useLauncherOverrides.setState({ texts: {} })
})

afterEach(() => {
  uninstallAppsSessionListenerForTests()
  resetAppLockForTests()
})

test.each<[string, string | null, string | null, string | null]>([
  ['a new token', 'token', 't1', 't2'],
  ['a removed token', 'token', 't1', null],
  ['another session user', 'sessionUserId', 'u1', 'u2'],
  ['a cleared storage', null, null, null],
])('with no frame mounted, %s in another tab removes the apps queries', (_name, key, oldValue, newValue) => {
  const client = clientWithApps()
  useLauncherOverrides.setState({ texts: { a1: 'x' } })
  installAppsSessionListener(client)
  storageEvent(key, oldValue, newValue)
  expect(appsQueries(client)).toEqual([])
  expect(activityQueries(client)).toEqual([])
  expect(useLauncherOverrides.getState().texts).toEqual({})
})

test.each<[string, string | null, string | null, string | null, Storage]>([
  ['recording the session user', 'sessionUserId', null, 'u1', localStorage],
  ['an unchanged token', 'token', 't1', 't1', localStorage],
  ['another key', 'theme', 'a', 'b', localStorage],
  ['a sessionStorage change', null, null, null, sessionStorage],
])('%s keeps the apps queries', (_name, key, oldValue, newValue, area) => {
  const client = clientWithApps()
  installAppsSessionListener(client)
  storageEvent(key, oldValue, newValue, area)
  expect(appsQueries(client)).toHaveLength(1)
  expect(activityQueries(client)).toHaveLength(2)
  expect(noticeQueries(client)).toHaveLength(1)
})

test('ending the session removes the app notification list', () => {
  const client = clientWithApps()
  endAppsSession(client)
  expect(noticeQueries(client)).toEqual([])
})

test('a session change in another tab removes the app notification list', () => {
  const client = clientWithApps()
  installAppsSessionListener(client)
  storageEvent('token', 't1', 't2')
  expect(noticeQueries(client)).toEqual([])
})

test('the listener is installed exactly once', () => {
  const add = vi.spyOn(window, 'addEventListener')
  const first = clientWithApps()
  installAppsSessionListener(first)
  installAppsSessionListener(new QueryClient())
  expect(add.mock.calls.filter((c) => c[0] === 'storage')).toHaveLength(1)
  add.mockRestore()
  storageEvent('token', 't1', 't2')
  expect(appsQueries(first)).toEqual([])
})

test('with an app lock, the apps are gone before the lock store reloads the tab', () => {
  const client = clientWithApps()
  let atReload: number | null = null
  resetAppLockForTests({ reload: () => { atReload = appsQueries(client).length } })
  installAppsSessionListener(client)
  signIn('u1')
  writeConfig(testConfig({ userId: 'u1' }))
  initAppLock()
  unlock()
  storageEvent('token', 't1', 't2')
  expect(atReload).toBe(0)
})
