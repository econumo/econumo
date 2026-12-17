import { hashKey } from '@tanstack/react-query'
import type { PersistedClient } from '@tanstack/react-query-persist-client'
import type { AppDto } from '@/api/dto/apps'
import { PERSISTED_LOGOS_BUDGET_CHARS, PERSISTED_LOGO_MAX_CHARS, restorePersistedApps, trimPersistedApps } from './persist'

const session = { queuedToken: 't1', currentToken: 't1', listSession: 'h1' }

function logo(chars: number): string {
  const prefix = 'data:image/png;base64,'
  return prefix + 'A'.repeat(chars - prefix.length)
}

function app(i: number, logoChars: number): AppDto {
  return {
    id: `a${i}`, name: `App ${i}`, description: '', logo: logo(logoChars), icon: 'apps', origin: `https://a${i}.example.test`,
    page: '/', website: '', permissions: ['read'], granted: ['read'], launcherText: '',
    isGlobal: false, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, approval: 'appr-1',
  }
}

function client(apps: AppDto[]): PersistedClient {
  const query = (key: readonly unknown[], data: unknown) => ({
    queryKey: key, queryHash: hashKey(key), state: { data, status: 'success' },
  })
  return {
    buster: 'b', timestamp: 1,
    clientState: {
      mutations: [],
      queries: [query(['accounts'], [{ id: 'acc' }]), query(['apps'], apps), query(['user'], { id: 'u1' })],
    },
  } as unknown as PersistedClient
}

const appsOf = (c: PersistedClient) => c.clientState.queries.find((q) => q.queryKey[0] === 'apps')?.state.data as AppDto[] | undefined

test('keeps small logos in list order within the budget', () => {
  const apps = Array.from({ length: 10 }, (_, i) => app(i, 4096))
  expect(appsOf(trimPersistedApps(client(apps), session))!.map((a) => a.logo)).toEqual(apps.map((a) => a.logo))
})

test('drops a logo larger than PERSISTED_LOGO_MAX_CHARS', () => {
  const apps = [app(0, 87_000), app(1, PERSISTED_LOGO_MAX_CHARS), app(2, PERSISTED_LOGO_MAX_CHARS + 1)]
  const kept = appsOf(trimPersistedApps(client(apps), session))!
  expect(kept.map((a) => a.logo.length)).toEqual([0, PERSISTED_LOGO_MAX_CHARS, 0])
  expect(kept.map((a) => a.name)).toEqual(['App 0', 'App 1', 'App 2'])
})

test('fifty 16 KB logos stay under the budget', () => {
  const apps = Array.from({ length: 50 }, (_, i) => app(i, PERSISTED_LOGO_MAX_CHARS))
  const kept = appsOf(trimPersistedApps(client(apps), session))!
  const total = kept.reduce((sum, a) => sum + a.logo.length, 0)
  expect(total).toBeLessThanOrEqual(PERSISTED_LOGOS_BUDGET_CHARS)
  expect(kept.slice(0, 8).every((a) => a.logo.length === PERSISTED_LOGO_MAX_CHARS)).toBe(true)
  expect(kept.slice(8).every((a) => a.logo === '')).toBe(true)
})

test('a small logo after the budget ran out of room for a large one is still kept', () => {
  const apps = [...Array.from({ length: 7 }, (_, i) => app(i, PERSISTED_LOGO_MAX_CHARS)), app(7, 16_000), app(8, 16_384), app(9, 300)]
  const kept = appsOf(trimPersistedApps(client(apps), session))!
  expect(kept.map((a) => a.logo.length).slice(7)).toEqual([16_000, 0, 300])
})

test('leaves every other query and the in-memory list untouched', () => {
  const apps = [app(0, 87_000), app(1, 100)]
  const input = client(apps)
  const before = JSON.stringify(input)
  const out = trimPersistedApps(input, session)
  expect(JSON.stringify(input)).toBe(before)
  expect(apps[0].logo.length).toBe(87_000)
  expect(out).not.toBe(input)
  const [accounts, outApps, user] = out.clientState.queries
  expect(accounts).toBe(input.clientState.queries[0])
  expect(user).toBe(input.clientState.queries[2])
  expect(outApps).not.toBe(input.clientState.queries[1])
})

test('drops the apps query without a token, without the list\'s session, or when the snapshot was queued under another one', () => {
  const input = client([app(0, 100)])
  for (const s of [
    { queuedToken: 't1', currentToken: null, listSession: 'h1' },
    { queuedToken: null, currentToken: null, listSession: 'h1' },
    { queuedToken: 't1', currentToken: 't2', listSession: 'h1' },
    { queuedToken: null, currentToken: 't1', listSession: 'h1' },
    { queuedToken: 't1', currentToken: 't1', listSession: null },
  ]) {
    const out = trimPersistedApps(input, s)
    expect(out.clientState.queries.map((q) => q.queryKey[0])).toEqual(['accounts', 'user'])
  }
})

test('a persisted app never has hasNotifications true', () => {
  const apps = [{ ...app(0, 100), hasNotifications: true }, { ...app(1, 87_000), hasNotifications: true }, app(2, 100)]
  const kept = appsOf(trimPersistedApps(client(apps), session))!
  expect(kept.map((a) => a.hasNotifications)).toEqual([false, false, false])
  expect(kept[0].notificationSettings).toEqual({ send: true, dot: true, status: true })
  expect(apps[0].hasNotifications).toBe(true)
})

test('a snapshot without the apps query comes back as it was', () => {
  const input = { buster: 'b', timestamp: 1, clientState: { mutations: [], queries: [] } } as PersistedClient
  expect(trimPersistedApps(input, session)).toBe(input)
})

test.each([null, undefined, 42, { src: 'x' }])('a logo that is not a string (%s) is persisted as empty, the rest as usual', (bad) => {
  const apps = [{ ...app(0, 4096), logo: bad } as unknown as AppDto, app(1, 4096)]
  const kept = appsOf(trimPersistedApps(client(apps), session))!
  expect(kept.map((a) => a.logo)).toEqual(['', apps[1].logo])
})

describe('without crypto.subtle (plain HTTP): no session hash exists', () => {
  beforeEach(() => {
    vi.stubGlobal('crypto', {})
  })
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  test('the launcher list is still persisted for the same token, and restored', () => {
    const unhashed = { queuedToken: 't1', currentToken: 't1', listSession: null }
    const written = trimPersistedApps(client([app(0, 100)]), unhashed)
    expect(appsOf(written)!.map((a) => a.id)).toEqual(['a0'])
    const restored = restorePersistedApps(JSON.parse(JSON.stringify(written)) as PersistedClient, null)
    expect(appsOf(restored)!.map((a) => a.id)).toEqual(['a0'])
  })

  test('another token still drops it', () => {
    const out = trimPersistedApps(client([app(0, 100)]), { queuedToken: 't1', currentToken: 't2', listSession: null })
    expect(appsOf(out)).toBeUndefined()
  })
})

test('a list written without a hash is not restored where hashing works', () => {
  vi.stubGlobal('crypto', {})
  const written = trimPersistedApps(client([app(0, 100)]), { queuedToken: 't1', currentToken: 't1', listSession: null })
  vi.unstubAllGlobals()
  const snapshot = JSON.parse(JSON.stringify(written)) as PersistedClient
  expect(appsOf(restorePersistedApps(snapshot, 'h1'))).toBeUndefined()
  expect(appsOf(restorePersistedApps(snapshot, null))).toBeUndefined()
})
