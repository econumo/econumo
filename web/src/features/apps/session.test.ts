import { QueryClient } from '@tanstack/react-query'
import { writeConfig } from '@/features/appLock/config'
import { initAppLock, resetAppLockForTests, unlock } from '@/features/appLock/lockStore'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { useLauncherOverrides } from './launcherStore'
import { IDBFactory } from 'fake-indexeddb'
import { appsIssuer } from '@/lib/config'
import { retireSession } from '@/lib/retiredSession'
import { getToken, removeToken, setToken } from '@/lib/storage'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, ensureAppKeys, readRepair, readStop, resetAppKeysForTests } from './appKeys'
import { putRecord, resetSavedStoreForTests, type SavedRecord } from './savedStore'
import { ensureSessionHash, hashToken } from './sessionHash'
import { endAppsSession, eraseAtStart, installAppsSessionListener, uninstallAppsSessionListenerForTests } from './session'

function storageEvent(key: string | null, oldValue: string | null, newValue: string | null, storageArea: Storage = localStorage): void {
  window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue, storageArea }))
}

function clientWithApps(): QueryClient {
  const client = new QueryClient()
  client.setQueryData(['apps'], [{ id: 'a1' }])
  client.setQueryData(['appNotifications'], { items: [{ id: 'n1', appId: 'a1', text: 'x', path: '', expiresAt: '' }], apps: {} })
  return client
}

const appsQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['apps'] })
const noticeQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['appNotifications'] })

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

describe('erase at start and after a sign-in', () => {
  const STORE = 'saved'
  let hashOf: Record<string, string> = {}

  function row(appId: string, session: string, userId = 'u1'): SavedRecord {
    return {
      userId, issuer: appsIssuer(), appId, origin: 'https://app.test', approval: 'X', permissions: [], granted: [], offline: true,
      session, stop: readStop(appId)?.id ?? 'no-stop', repair: readRepair(appId) ?? 'no-repair',
      launcher: { name: appId, icon: 'note', origin: 'https://app.test', page: '/', isGlobal: true, notForServer: false, logo: '' },
      data: 'd', savedAt: Date.now() - 1000, confirmedAt: Date.now() - 1000, suspect: false,
    }
  }

  function rawDb(): Promise<IDBDatabase> {
    return new Promise((resolve, reject) => {
      const req = indexedDB.open('econumo-apps', 1)
      req.onupgradeneeded = () => req.result.createObjectStore(STORE, { keyPath: ['userId', 'issuer', 'appId'] })
      req.onsuccess = () => resolve(req.result)
      req.onerror = () => reject(req.error)
    })
  }

  async function seed(...rows: SavedRecord[]): Promise<void> {
    const db = await rawDb()
    await new Promise<void>((resolve) => {
      const t = db.transaction(STORE, 'readwrite')
      rows.forEach((r) => t.objectStore(STORE).put(r))
      t.oncomplete = () => resolve()
    })
    db.close()
  }

  async function stored(): Promise<string[]> {
    const db = await rawDb()
    const all = await new Promise<SavedRecord[]>((resolve) => {
      const req = db.transaction(STORE, 'readonly').objectStore(STORE).getAll()
      req.onsuccess = () => resolve(req.result as SavedRecord[])
    })
    db.close()
    return all.map((r) => r.appId).sort()
  }

  async function keysFor(appId: string): Promise<void> {
    installLocks(fakeLocks())
    const f = authorityOf({ approval: 'X', origin: 'https://app.test', permissions: [], granted: [], offline: true, installed: true, approved: true, allowed: true })
    await ensureAppKeys(appId, f, { token: getToken()!, epoch: authorityEpoch(appId) })
  }

  beforeEach(async () => {
    globalThis.indexedDB = new IDBFactory()
    await resetSavedStoreForTests()
    resetAppKeysForTests()
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
    hashOf = { A: (await hashToken('tok-A'))!, B: (await hashToken('tok-B'))! }
  })

  afterEach(() => {
    removeLocks()
    removeToken()
    vi.useRealTimers()
  })

  test('at start it erases the rows of another session once the session hash is known', async () => {
    setToken('tok-A', 'u1')
    await keysFor('a1')
    await seed(row('a1', hashOf.A), row('b2', hashOf.B))
    await eraseAtStart()
    expect(await stored()).toEqual(['a1'])
  })

  test('signed out, the start erases everything', async () => {
    await seed(row('a1', hashOf.A), row('b2', hashOf.B))
    await eraseAtStart()
    expect(await stored()).toEqual([])
  })

  test('never with an unknown hash while a token exists', async () => {
    await seed(row('a1', hashOf.B))
    const subtle = globalThis.crypto.subtle
    Object.defineProperty(globalThis.crypto, 'subtle', { value: undefined, configurable: true })
    try {
      setToken('tok-never-hashed', 'u1')
      await eraseAtStart()
    } finally {
      Object.defineProperty(globalThis.crypto, 'subtle', { value: subtle, configurable: true })
    }
    expect(await stored()).toEqual(['a1'])
  })

  test('it never holds the start for more than 1.5 s', async () => {
    setToken('tok-A', 'u1')
    globalThis.indexedDB = { open: () => ({}) } as unknown as IDBFactory
    await resetSavedStoreForTests()
    vi.useFakeTimers()
    let done = false
    void eraseAtStart().then(() => {
      done = true
    })
    await vi.advanceTimersByTimeAsync(1_499)
    expect(done).toBe(false)
    await vi.advanceTimersByTimeAsync(2)
    expect(done).toBe(true)
  })

  test("a new session hash erases the previous session's rows", async () => {
    installAppsSessionListener(new QueryClient())
    setToken('tok-A', 'u1')
    await keysFor('a1')
    await seed(row('a1', hashOf.A))
    setToken('tok-B', 'u1')
    await vi.waitFor(async () => expect(await stored()).toEqual([]))
  })

  test('sign-out during a write: the put is refused inside its transaction', async () => {
    setToken('tok-A', 'u1')
    await ensureSessionHash()
    await keysFor('a1')
    const put = putRecord(row('a1', hashOf.A), () => true)
    retireSession()
    expect(await put).toBe('refused')
    expect(await stored()).toEqual([])
  })
})
