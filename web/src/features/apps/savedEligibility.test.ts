import { afterEach, beforeEach, describe, expect, test } from 'vitest'
import type { AppDto } from '@/api/dto/apps'
import { setToken } from '@/lib/storage'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityEpoch, authorityOf, ensureAppKeys, readRepair, readStop, resetAppKeysForTests, type StopValue } from './appKeys'
import {
  allowedHere,
  authorityOfRecord,
  entryOf,
  keysNow,
  matchesEntry,
  offlineEndsAt,
  offlineOpenable,
  originNeedsHttpAllowance,
  recordAsApp,
  recordCurrent,
  withinAge,
  type KeysNow,
} from './savedEligibility'
import type { SavedRecord } from './savedStore'
import { ensureSessionHash, resetSessionHashForTests } from './sessionHash'

const DAY = 86_400_000
const NOW = Date.UTC(2026, 11, 17, 12)

const stop: StopValue = {
  id: 'stop-1',
  approval: 'ap-1',
  origin: 'https://share.example.test',
  permissions: ['read'],
  granted: ['read'],
  offline: true,
  allowed: true,
  revoked: false,
}

const keys: KeysNow = { sessionHash: 'hash-1', stop, repair: 'repair-1' }

function record(over: Partial<SavedRecord> = {}): SavedRecord {
  return {
    userId: 'u1',
    issuer: window.location.origin,
    appId: 'app-1',
    origin: 'https://share.example.test',
    approval: 'ap-1',
    permissions: ['read', 'write'],
    granted: ['read', 'write'],
    offline: true,
    session: 'hash-1',
    stop: 'stop-1',
    repair: 'repair-1',
    launcher: {
      name: 'Share',
      icon: 'share',
      origin: 'https://share.example.test',
      page: '/embed',
      isGlobal: true,
      notForServer: false,
      logo: '',
    },
    data: '{"a":1}',
    savedAt: NOW - DAY,
    confirmedAt: NOW - DAY,
    suspect: false,
    ...over,
  }
}

function app(over: Partial<AppDto> = {}): AppDto {
  return {
    id: 'app-1',
    name: 'Share',
    description: '',
    logo: '',
    icon: 'share',
    origin: 'https://share.example.test',
    page: '/embed',
    website: '',
    permissions: ['write', 'read'],
    granted: ['write', 'read'],
    launcherText: '',
    isGlobal: true,
    isInstalled: true,
    isApproved: true,
    approvedByOperator: false,
    notForServer: false,
    notificationSettings: { send: true, dot: true, status: true },
    hasNotifications: false,
    offline: true,
    deletesData: false,
    approval: 'ap-1',
    ...over,
  }
}

beforeEach(() => {
  localStorage.clear()
  resetAppKeysForTests()
  resetSessionHashForTests()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
})

afterEach(() => {
  removeLocks()
})

const ctx = (over: Partial<{ now: number; locked: boolean; keys: KeysNow }> = {}) => ({ now: NOW, locked: false, keys, ...over })

describe('offlineOpenable field by field', () => {
  test('all met → true', () => {
    expect(offlineOpenable(record(), ctx())).toBe(true)
  })

  test('no record', () => {
    expect(offlineOpenable(null, ctx())).toBe(false)
  })

  test('suspect', () => {
    expect(offlineOpenable(record({ suspect: true }), ctx())).toBe(false)
  })

  test('another session hash', () => {
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, sessionHash: 'hash-2' } }))).toBe(false)
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, sessionHash: null } }))).toBe(false)
  })

  test('stop id not current', () => {
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, stop: { ...stop, id: 'stop-2' } } }))).toBe(false)
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, stop: null } }))).toBe(false)
  })

  test('repair not current', () => {
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, repair: 'repair-2' } }))).toBe(false)
    expect(offlineOpenable(record(), ctx({ keys: { ...keys, repair: null } }))).toBe(false)
  })

  test('confirmedAt 7 d + 1 ms old', () => {
    expect(offlineOpenable(record({ confirmedAt: NOW - 7 * DAY }), ctx())).toBe(true)
    expect(offlineOpenable(record({ confirmedAt: NOW - 7 * DAY - 1 }), ctx())).toBe(false)
  })

  test('confirmedAt in the future', () => {
    expect(offlineOpenable(record({ confirmedAt: NOW + 1 }), ctx())).toBe(false)
  })

  test('savedAt in the future (the clock was set back)', () => {
    expect(offlineOpenable(record({ savedAt: NOW, confirmedAt: NOW }), ctx())).toBe(true)
    expect(offlineOpenable(record({ savedAt: NOW + 1, confirmedAt: NOW - DAY }), ctx())).toBe(false)
  })

  test('savedAt 30 d + 1 ms old', () => {
    expect(offlineOpenable(record({ savedAt: NOW - 30 * DAY, confirmedAt: NOW }), ctx())).toBe(true)
    expect(offlineOpenable(record({ savedAt: NOW - 30 * DAY - 1, confirmedAt: NOW }), ctx())).toBe(false)
  })

  test('APPS off', () => {
    window.econumoConfig = { APPS: false, MCP_URL: `${window.location.origin}/mcp` }
    expect(offlineOpenable(record(), ctx())).toBe(false)
  })

  test('a non-global app with APPS_USER_INSTALL off', () => {
    const r = record({ launcher: { ...record().launcher, isGlobal: false } })
    expect(offlineOpenable(r, ctx())).toBe(false)
    window.econumoConfig = { ...window.econumoConfig, APPS_USER_INSTALL: true }
    expect(offlineOpenable(r, ctx())).toBe(true)
  })

  test('an http://192.168.1.2 origin without APPS_ALLOW_HTTP', () => {
    const origin = 'http://192.168.1.2'
    const r = record({ origin, launcher: { ...record().launcher, origin, isGlobal: false } })
    window.econumoConfig = { ...window.econumoConfig, APPS_USER_INSTALL: true }
    expect(offlineOpenable(r, ctx())).toBe(false)
    window.econumoConfig = { ...window.econumoConfig, APPS_ALLOW_HTTP: true }
    expect(offlineOpenable(r, ctx())).toBe(true)
  })

  test('an app whose manifest leaves this server out', () => {
    expect(offlineOpenable(record({ launcher: { ...record().launcher, notForServer: true } }), ctx())).toBe(false)
  })

  test('lock closed', () => {
    expect(offlineOpenable(record(), ctx({ locked: true }))).toBe(false)
  })
})

test('originNeedsHttpAllowance matches the Go cases', () => {
  // internal/model/app_test.go TestAppOriginNeedsHTTPAllowance
  const cases: Record<string, boolean> = {
    'https://share.example.test': false,
    'https://8.8.8.8': false,
    'https://[2606:4700::1111]': false,
    'http://share.example.test': true,
    'http://localhost:9000': true,
    'https://localhost:9000': true,
    'https://notes.localhost': true,
    'https://127.0.0.1': true,
    'https://[::1]': true,
    'https://10.0.0.2': true,
    'https://172.16.0.1': true,
    'https://192.168.1.5:8206': true,
    'https://169.254.1.1': true,
    'https://100.64.0.1': true,
    'https://[fd00::1]': true,
    'https://[fe80::1]': true,
    'https://0.0.0.0': true,
    'https://notes.lan': false,
    'https://192.0.0.8': true,
    'https://198.18.0.1': true,
    'https://240.0.0.1': true,
    'https://[64:ff9b::a00:1]': true,
    'https://[::ffff:10.0.0.1]': true,
    'https://0.0.0.1': true,
    'https://127.1': true,
    'https://2130706433': true,
    'https://0x7f000001': true,
    'https://notes.lan.': false,
    'https://app.0x': true,
    'https://h2o.example': false,
  }
  for (const [origin, want] of Object.entries(cases)) {
    expect(originNeedsHttpAllowance(origin), origin).toBe(want)
  }
})

test('originNeedsHttpAllowance treats the other reserved ranges as needing the allowance', () => {
  for (const origin of ['https://224.0.0.1', 'https://255.255.255.255', 'https://[ff02::1]', 'https://[fec0::1]', 'https://[2002::1]', 'https://[2001::1]', 'https://[::]', 'not a url']) {
    expect(originNeedsHttpAllowance(origin), origin).toBe(true)
  }
  expect(originNeedsHttpAllowance('https://[2001:4860::8888]')).toBe(false)
})

test('allowedHere mirrors the server: global apps need APPS only', () => {
  const e = { origin: 'http://localhost:9000', isGlobal: true, notForServer: false }
  expect(allowedHere(e)).toBe(true)
  expect(allowedHere({ ...e, notForServer: true })).toBe(false)
  window.econumoConfig = {}
  expect(allowedHere(e)).toBe(false)
})

test('withinAge and offlineEndsAt', () => {
  expect(withinAge(record(), NOW)).toBe(true)
  expect(withinAge(record({ confirmedAt: NOW + 1 }), NOW)).toBe(false)
  expect(offlineEndsAt({ confirmedAt: NOW, savedAt: NOW - 29 * DAY })).toBe(NOW + DAY)
  expect(offlineEndsAt({ confirmedAt: NOW - DAY, savedAt: NOW })).toBe(NOW + 6 * DAY)
})

test('recordCurrent needs every key equal and no suspect mark', () => {
  expect(recordCurrent(record(), keys)).toBe(true)
  expect(recordCurrent(record({ suspect: true }), keys)).toBe(false)
  expect(recordCurrent(record({ session: 'hash-2' }), keys)).toBe(false)
  expect(recordCurrent(record({ stop: 'stop-2' }), keys)).toBe(false)
  expect(recordCurrent(record({ repair: 'repair-2' }), keys)).toBe(false)
})

test('keysNow reads the session hash and both keys of the app', async () => {
  installLocks(fakeLocks())
  setToken('tok', 'u1')
  const hash = await ensureSessionHash()
  const made = await ensureAppKeys('app-1', authorityOf({ ...stop, installed: true, approved: true }), { token: 'tok', epoch: authorityEpoch('app-1') })
  expect(made).not.toBe('stale')
  expect(keysNow('app-1')).toEqual({ sessionHash: hash, stop: readStop('app-1'), repair: readRepair('app-1') })
  expect(keysNow('app-2')).toEqual({ sessionHash: hash, stop: null, repair: null })
})

test('entryOf reads the list entry', () => {
  expect(entryOf(app({ isApproved: false, approval: '' }))).toEqual({
    origin: 'https://share.example.test',
    approval: '',
    permissions: ['write', 'read'],
    granted: ['write', 'read'],
    offline: true,
    installed: true,
    approved: false,
    allowed: true,
  })
  const restored = { ...app() } as Partial<AppDto>
  delete restored.approval
  delete restored.offline
  delete restored.granted
  const e = entryOf(restored as AppDto)
  expect([e.approval, e.offline, e.granted]).toEqual(['', false, []])
})

test('authorityOfRecord is the record as an unrevoked authority', () => {
  expect(authorityOfRecord(record({ permissions: ['write', 'read'] }))).toEqual({
    approval: 'ap-1',
    origin: 'https://share.example.test',
    permissions: ['read', 'write'],
    granted: ['read', 'write'],
    offline: true,
    allowed: true,
    revoked: false,
  })
  window.econumoConfig = {}
  expect(authorityOfRecord(record())).toMatchObject({ allowed: false, revoked: false })
})

describe('matchesEntry false on any differing field', () => {
  test('the same app in another order matches', () => {
    expect(matchesEntry(record(), app())).toBe(true)
  })

  const differing: Array<[string, Partial<AppDto>]> = [
    ['not installed', { isInstalled: false }],
    ['not approved', { isApproved: false }],
    ['another approval', { approval: 'ap-2' }],
    ['no approval', { approval: '' }],
    ['another origin', { origin: 'https://other.example.test' }],
    ['not for this server', { notForServer: true }],
    ['a permission more', { permissions: ['read', 'write', 'ai'] }],
    ['a permission less', { permissions: ['read'] }],
    ['a grant less', { granted: ['read'] }],
    ['a grant more', { granted: ['read', 'write', 'ai'] }],
    ['offline off', { offline: false }],
  ]
  for (const [name, over] of differing) {
    test(name, () => {
      expect(matchesEntry(record(), app(over))).toBe(false)
    })
  }

  test('not allowed here', () => {
    expect(matchesEntry(record(), app({ isGlobal: false }))).toBe(false)
  })

  test('a record without approval or without offline', () => {
    expect(matchesEntry(record({ approval: '' }), app({ approval: '' }))).toBe(false)
    expect(matchesEntry(record({ offline: false }), app())).toBe(false)
  })
})

test('recordAsApp builds the entry the launcher and host show offline', () => {
  const a = recordAsApp(record({ launcher: { ...record().launcher, logo: 'data:image/png;base64,AA' } }))
  expect(a).toMatchObject({
    id: 'app-1',
    name: 'Share',
    icon: 'share',
    logo: 'data:image/png;base64,AA',
    origin: 'https://share.example.test',
    page: '/embed',
    permissions: ['read', 'write'],
    granted: ['read', 'write'],
    isGlobal: true,
    isInstalled: true,
    isApproved: true,
    notForServer: false,
    offline: true,
    approval: 'ap-1',
  })
  expect(matchesEntry(record(), recordAsApp(record()))).toBe(true)
})
