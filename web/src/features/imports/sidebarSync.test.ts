import { createElement } from 'react'
import { renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import * as importsApi from '@/api/imports'
import { queryKeys } from '@/app/queryKeys'
import { decryptCredential, loadStoredKey } from '@/lib/importCrypto'
import { METRICS, trackEvent } from '@/lib/metrics'
import { credentialBinding } from './usePullCredential'
import { useSyncImportSource } from './queries'
import { runSession } from './bridge/runSession'
import { lastPullSync, notePullSync, resetPullSyncTimers, SIDEBAR_SYNC_INTERVAL_MS, syncPullSourcesIfDue } from './sidebarSync'

vi.mock('@/lib/importCrypto', () => ({
  loadStoredKey: vi.fn(async () => ({ tag: 'wrapped' })),
  decryptCredential: vi.fn(async () => 'https://u:p@bridge.example/simplefin'),
}))
vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})
vi.mock('./bridge/runSession', () => ({ runSession: vi.fn() }))
vi.mock('@/api/imports', () => ({
  getImportSourceList: vi.fn(),
  getImportCredentialKey: vi.fn(),
  getBridgeList: vi.fn(),
  syncImportSource: vi.fn(),
}))

const source = (id: string, provider = 'simplefin', name = 'Bank') => ({ id, provider, name, credentialCiphertext: `ct-${id}`, lastSyncedAt: '', cards: [{ externalAccountId: 'ACT-1', state: 'mapped', accountId: 'a1' }] })
const bank = source('s1')
const wallet = { id: 's2', provider: 'apple-wallet', name: 'iPhone', credentialCiphertext: '', lastSyncedAt: '', cards: [] }
const run = { trigger: 'manual', status: 'completed', importedCount: 2, matchedCount: 1, amountsUpdatedCount: 0 }
const monobank = { provider: 'bridge:monobank', name: 'Monobank' }
const MIN = 60_000

const httpError = (status: number) => Object.assign(new Error(`HTTP ${status}`), { isAxiosError: true, response: { status } })
// offline, DNS, a timeout: the request never got an answer from the server
const noAnswer = () => Object.assign(new Error('Network Error'), { isAxiosError: true })

function client() {
  return new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } })
}

function sources(list: unknown[]) {
  vi.mocked(importsApi.getImportSourceList).mockResolvedValue(list as never)
}

function requested(): string[] {
  return vi.mocked(importsApi.syncImportSource).mock.calls.map((c) => c[0])
}

function answer(by: (id: string) => 'ok' | number) {
  vi.mocked(importsApi.syncImportSource).mockImplementation(async (id) => {
    const a = by(id)
    if (a === 'ok') {
      return { run, accounts: [] } as never
    }
    throw httpError(a)
  })
}

beforeEach(() => {
  localStorage.clear()
  resetPullSyncTimers()
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  sources([bank, wallet])
  vi.mocked(importsApi.getBridgeList).mockReset().mockResolvedValue([] as never)
  vi.mocked(importsApi.getImportCredentialKey).mockReset().mockResolvedValue({ wrappedDataKey: 'wrapped', kdf: '' } as never)
  vi.mocked(importsApi.syncImportSource).mockReset().mockResolvedValue({ run, accounts: [] } as never)
  vi.mocked(runSession).mockReset().mockResolvedValue({ kind: 'accounts', answer: { run: { ...run, provider: 'ebridge:example:citybank' }, accounts: [], pendingCount: 3 } } as never)
  vi.mocked(loadStoredKey).mockReset().mockResolvedValue({ tag: 'wrapped' } as never)
  vi.mocked(decryptCredential).mockReset().mockResolvedValue('https://u:p@bridge.example/simplefin')
})

it('syncs every connected SimpleFIN source, then waits ten minutes before the next one', async () => {
  const now = Date.now()
  expect(await syncPullSourcesIfDue(client(), now)).toEqual({ imported: 2, matched: 1, failed: 0, pending: 0 })
  expect(requested()).toEqual(['s1'])
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS - 1000)).toBeNull()
  expect(requested()).toEqual(['s1'])
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS + 1000)).not.toBeNull()
  expect(requested()).toEqual(['s1', 's1'])
})

it('a sync from a source\'s page counts for that source only', async () => {
  sources([bank, source('sm', 'bridge:monobank', 'Monobank')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([monobank] as never)
  notePullSync('s1', Date.now())
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['sm'])
})

it('does nothing while the key is locked on this device, and does not start the wait', async () => {
  vi.mocked(loadStoredKey).mockResolvedValue(null)
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('s1')).toBe(0)
  vi.mocked(loadStoredKey).mockResolvedValue({ tag: 'wrapped' } as never)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
})

it('does nothing on a plain-http page or without a pull source', async () => {
  Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  sources([wallet])
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(importsApi.syncImportSource).not.toHaveBeenCalled()
})

it('syncs SimpleFIN and bridge sources when any pull provider is enabled', async () => {
  sources([bank, wallet, source('sm', 'bridge:monobank', 'Monobank')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([monobank] as never)
  expect(await syncPullSourcesIfDue(client())).toEqual({ imported: 4, matched: 2, failed: 0, pending: 0 })
  expect(requested()).toEqual(['s1', 'sm'])
})

it('with SimpleFIN off and one bridge listed it still syncs', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: false }
  sources([bank, source('sm', 'bridge:monobank', 'Monobank')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([monobank] as never)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['sm'])
})

it('with SimpleFIN off and no bridges it does nothing and requests no key', async () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: false }
  sources([bank, source('sm', 'bridge:monobank', 'Monobank')])
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(importsApi.getImportCredentialKey).not.toHaveBeenCalled()
  expect(loadStoredKey).not.toHaveBeenCalled()
  expect(importsApi.syncImportSource).not.toHaveBeenCalled()
})

it('a source whose bridge is no longer listed is left alone', async () => {
  sources([bank, source('sm', 'bridge:monobank', 'Monobank'), source('sc', 'bridge:citybank', 'Citybank')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([monobank] as never)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1', 'sm'])
})

it('a failed bridge list leaves only SimpleFIN\'s sources', async () => {
  sources([bank, source('sm', 'bridge:monobank', 'Monobank')])
  vi.mocked(importsApi.getBridgeList).mockRejectedValue(httpError(500))
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1'])
})

it('takes sources by oldest attempt first', async () => {
  const now = Date.now()
  sources([source('a'), source('b'), source('c')])
  notePullSync('a', now - 30 * MIN)
  notePullSync('b', now - 20 * MIN)
  expect(await syncPullSourcesIfDue(client(), now)).not.toBeNull()
  expect(requested()).toEqual(['c', 'a', 'b'])
})

it('stops quietly on 429 and starts with the left-out sources next time', async () => {
  const now = Date.now()
  sources([source('a'), source('b'), source('c')])
  answer((id) => (id === 'b' ? 429 : 'ok'))
  expect(await syncPullSourcesIfDue(client(), now)).toEqual({ imported: 2, matched: 1, failed: 0, pending: 0 })
  expect(requested()).toEqual(['a', 'b'])
  expect(lastPullSync('a')).toBeGreaterThanOrEqual(now)
  expect(lastPullSync('b')).toBe(0)
  expect(lastPullSync('c')).toBe(0)
  answer(() => 'ok')
  vi.mocked(importsApi.syncImportSource).mockClear()
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS + MIN)).not.toBeNull()
  expect(requested()).toEqual(['b', 'c', 'a'])
})

it('a pass whose first request answers 429 attempted nothing', async () => {
  answer(() => 429)
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('s1')).toBe(0)
})

it('a failing early source does not starve the later ones', async () => {
  const now = Date.now()
  sources([source('a'), source('b'), source('c')])
  answer((id) => (id === 'a' ? 500 : id === 'c' ? 429 : 'ok'))
  expect(await syncPullSourcesIfDue(client(), now)).toEqual({ imported: 2, matched: 1, failed: 1, pending: 0 })
  expect(requested()).toEqual(['a', 'b', 'c'])
  answer((id) => (id === 'a' ? 500 : 'ok'))
  vi.mocked(importsApi.syncImportSource).mockClear()
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS + MIN)).not.toBeNull()
  expect(requested()[0]).toBe('c')
})

it('more sources than the allowance are all reached within two passes', async () => {
  const now = Date.now()
  const ids = Array.from({ length: 12 }, (_, i) => `x${i + 1}`)
  sources(ids.map((id) => source(id)))
  let allowance = 10
  vi.mocked(importsApi.syncImportSource).mockImplementation(async () => {
    if (allowance === 0) {
      throw httpError(429)
    }
    allowance -= 1
    return { run, accounts: [] } as never
  })
  expect(await syncPullSourcesIfDue(client(), now)).not.toBeNull()
  allowance = 10
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS + MIN)).not.toBeNull()
  expect(new Set(requested())).toEqual(new Set(ids))
})

it('a source this device cannot decrypt is skipped, not failed, and does not delay the others', async () => {
  const now = Date.now()
  sources([source('a'), source('b')])
  vi.mocked(decryptCredential).mockImplementation(async (ct) => {
    if (ct === 'ct-a') {
      throw new Error('OperationError')
    }
    return 'https://u:p@bridge.example/simplefin'
  })
  expect(await syncPullSourcesIfDue(client(), now)).toEqual({ imported: 2, matched: 1, failed: 0, pending: 0 })
  expect(requested()).toEqual(['b'])
  expect(lastPullSync('a')).toBe(0)
  expect(lastPullSync('b')).toBeGreaterThanOrEqual(now)
})

it('a stored time in the future (a clock once set forward) counts as never synced and is repaired', async () => {
  localStorage.setItem('econumo.pullSyncAt.s1', String(Date.now() + 24 * 60 * MIN))
  expect(lastPullSync('s1')).toBe(0)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1'])
  expect(Number(localStorage.getItem('econumo.pullSyncAt.s1'))).toBeLessThanOrEqual(Date.now())
})

it('a time in memory later than now (a clock set back while the page lived) counts as never synced', async () => {
  notePullSync('s1', Date.now() + 24 * 60 * MIN)
  localStorage.clear()
  expect(lastPullSync('s1')).toBe(0)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1'])
  expect(lastPullSync('s1')).toBeLessThanOrEqual(Date.now())
})

it('a pass that started a while ago keeps the time its sync finished', async () => {
  const startedAt = Date.now() - 5000
  expect(await syncPullSourcesIfDue(client(), startedAt)).not.toBeNull()
  expect(lastPullSync('s1')).toBeGreaterThan(startedAt)
})

it('a sync the server never answered is not an attempt, and the other sources still sync', async () => {
  const now = Date.now()
  sources([source('a'), source('b')])
  vi.mocked(importsApi.syncImportSource).mockImplementation(async (id) => {
    if (id === 'a') {
      throw noAnswer()
    }
    return { run, accounts: [] } as never
  })
  expect(await syncPullSourcesIfDue(client(), now)).toEqual({ imported: 2, matched: 1, failed: 0, pending: 0 })
  expect(requested()).toEqual(['a', 'b'])
  expect(lastPullSync('a')).toBe(0)
  expect(localStorage.getItem('econumo.pullSyncAt.a')).toBeNull()
})

it('a pass in which no request got an answer attempted nothing', async () => {
  vi.mocked(importsApi.syncImportSource).mockRejectedValue(noAnswer())
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('s1')).toBe(0)
  vi.mocked(importsApi.syncImportSource).mockRejectedValue(new Error('not from the server'))
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('s1')).toBe(0)
})

it('the old global timer key is ignored', async () => {
  const then = String(Date.now())
  localStorage.setItem('econumo.simplefinSyncAt', then)
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1'])
  expect(localStorage.getItem('econumo.simplefinSyncAt')).toBe(then)
  expect(localStorage.getItem('econumo.pullSyncAt.s1')).not.toBeNull()
})

it('with the timer storage throwing it still syncs and still rotates', async () => {
  const proto = Object.getPrototypeOf(localStorage) as Storage
  const realGet = proto.getItem
  const realSet = proto.setItem
  let throws = 0
  const getSpy = vi.spyOn(proto, 'getItem').mockImplementation(function (this: Storage, key: string) {
    if (key.startsWith('econumo.pullSyncAt.')) {
      throws += 1
      throw new Error('denied')
    }
    return realGet.call(this, key)
  })
  const setSpy = vi.spyOn(proto, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
    if (key.startsWith('econumo.pullSyncAt.')) {
      throws += 1
      throw new Error('denied')
    }
    realSet.call(this, key, value)
  })
  onTestFinished(() => {
    getSpy.mockRestore()
    setSpy.mockRestore()
  })
  const now = Date.now()
  sources([source('a'), source('b'), source('c')])
  answer((id) => (id === 'b' ? 429 : 'ok'))
  expect(await syncPullSourcesIfDue(client(), now)).not.toBeNull()
  answer((id) => (id === 'c' ? 429 : 'ok'))
  expect(await syncPullSourcesIfDue(client(), now + SIDEBAR_SYNC_INTERVAL_MS + MIN)).not.toBeNull()
  expect(requested()).toEqual(['a', 'b', 'b', 'c'])
  answer(() => 'ok')
  expect(await syncPullSourcesIfDue(client(), now + 2 * SIDEBAR_SYNC_INTERVAL_MS + 2 * MIN)).not.toBeNull()
  expect(requested().slice(4)[0]).toBe('c')
  expect(throws).toBeGreaterThan(0)
})

it('a manual sync that failed counts as that source\'s attempt, a 429 or no answer does not', async () => {
  const qc = client()
  const { result } = renderHook(() => useSyncImportSource(), {
    wrapper: ({ children }) => createElement(QueryClientProvider, { client: qc }, children),
  })
  vi.mocked(importsApi.syncImportSource).mockRejectedValueOnce(httpError(500))
  await expect(result.current.mutateAsync({ sourceId: 'a', accessUrl: 'u', binding: 'b', startDate: '2026-01-01' })).rejects.toThrow()
  expect(lastPullSync('a')).toBeGreaterThan(0)
  vi.mocked(importsApi.syncImportSource).mockRejectedValueOnce(httpError(429))
  await expect(result.current.mutateAsync({ sourceId: 'z', accessUrl: 'u', binding: 'b', startDate: '2026-01-01' })).rejects.toThrow()
  expect(lastPullSync('z')).toBe(0)
  vi.mocked(importsApi.syncImportSource).mockRejectedValueOnce(noAnswer())
  await expect(result.current.mutateAsync({ sourceId: 'y', accessUrl: 'u', binding: 'b', startDate: '2026-01-01' })).rejects.toThrow()
  expect(lastPullSync('y')).toBe(0)
})

it('a bridge named SimpleFIN and SimpleFIN keep separate timers', async () => {
  const twin = { provider: 'bridge:simplefin', name: 'SimpleFIN' }
  sources([source('s1', 'simplefin', 'SimpleFIN'), source('sb', 'bridge:simplefin', 'SimpleFIN')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([twin] as never)
  notePullSync('sb', Date.now())
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['s1'])
  expect(localStorage.getItem('econumo.pullSyncAt.s1')).not.toBeNull()
  expect(localStorage.getItem('econumo.pullSyncAt.sb')).not.toBeNull()
  vi.mocked(importsApi.syncImportSource).mockClear()
  resetPullSyncTimers()
  localStorage.clear()
  notePullSync('s1', Date.now())
  expect(await syncPullSourcesIfDue(client())).not.toBeNull()
  expect(requested()).toEqual(['sb'])
})

it('a failed sync counts as failed and still starts the wait', async () => {
  vi.mocked(importsApi.syncImportSource).mockRejectedValue(httpError(502))
  expect(await syncPullSourcesIfDue(client())).toEqual({ imported: 0, matched: 0, failed: 1, pending: 0 })
  expect(await syncPullSourcesIfDue(client())).toBeNull()
})

it('a failed sync refreshes the holds: it may have committed some accounts first', async () => {
  vi.mocked(importsApi.syncImportSource).mockRejectedValue(httpError(502))
  const qc = client()
  qc.setQueryData(queryKeys.importPending, [])
  expect(await syncPullSourcesIfDue(qc)).toEqual({ imported: 0, matched: 0, failed: 1, pending: 0 })
  await vi.waitFor(() => expect(qc.getQueryState(queryKeys.importPending)?.isInvalidated).toBe(true))
})

it('a sidebar sync writes the account list under the credential it used', async () => {
  const accounts = [{ externalAccountId: 'ACT-1', externalName: 'Checking', externalCurrency: 'USD', balance: '1', orgName: 'Bank', state: 'unmapped', accountId: '' }]
  vi.mocked(importsApi.syncImportSource).mockResolvedValue({ run, accounts } as never)
  const qc = client()
  expect(await syncPullSourcesIfDue(qc)).not.toBeNull()
  expect(qc.getQueryData(queryKeys.importExternalAccounts('s1', credentialBinding(bank, 'wrapped')))).toEqual(accounts)
  expect(qc.getQueryCache().findAll({ queryKey: ['importExternalAccounts'] })).toHaveLength(1)
})

it('a sidebar sync adds the holds each source stored, tracks them and refreshes the rows', async () => {
  vi.mocked(trackEvent).mockReset()
  sources([bank, source('sm', 'bridge:monobank', 'Monobank')])
  vi.mocked(importsApi.getBridgeList).mockResolvedValue([monobank] as never)
  vi.mocked(importsApi.syncImportSource).mockImplementation(async (id) => ({ run, accounts: [], ...(id === 'sm' ? { pendingCount: 2 } : {}) }) as never)
  const qc = client()
  qc.setQueryData(queryKeys.importPending, [])
  expect(await syncPullSourcesIfDue(qc)).toEqual({ imported: 4, matched: 2, failed: 0, pending: 2 })
  expect(vi.mocked(trackEvent).mock.calls.filter(([m]) => m === METRICS.IMPORT_SYNC).map(([, data]) => (data as { pending: number }).pending)).toEqual([0, 2])
  await vi.waitFor(() => expect(qc.getQueryState(queryKeys.importPending)?.isInvalidated).toBe(true))
})

const cityBank = (over: object = {}) => ({
  ...source('e1', 'ebridge:example:citybank', 'City Bank'), credentialCiphertext: '', connectionId: 'e1.0', connected: true, background: true, ...over,
})

it('syncs a connected bank, without anybody to answer', async () => {
  sources([cityBank()])
  expect(await syncPullSourcesIfDue(client())).toEqual({ imported: 2, matched: 1, failed: 0, pending: 3 })
  expect(runSession).toHaveBeenCalledTimes(1)
  const [options, handlers] = vi.mocked(runSession).mock.calls[0]
  expect(options).toMatchObject({ sourceId: 'e1', connectionId: 'e1.0', provider: 'ebridge:example:citybank', interactive: false, skipIfBusy: true, key: { wrappedDataKey: 'wrapped' } })
  expect(options.unlessSyncedSince).toBeLessThanOrEqual(Date.now() - SIDEBAR_SYNC_INTERVAL_MS)
  expect(options.period?.startDate).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  expect(options.period?.endDate).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  expect(handlers.onAsk).toBeUndefined()
  // a second tap is not another request to the bank
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.BRIDGE_SYNC, expect.objectContaining({ imported: 2, from: 'sidebar' }))
})

it.each([
  ['that is signed out', cityBank({ connected: false })],
  ['that needs the user for every sync', cityBank({ background: false })],
])('leaves alone a bank %s', async (_name, bankSource) => {
  sources([bankSource])
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(runSession).not.toHaveBeenCalled()
})

it('a bank that wants the user counts as failed and is not asked again at once', async () => {
  sources([cityBank()])
  vi.mocked(runSession).mockResolvedValue({ kind: 'error', error: 'needs_user', retryAfter: 0 })
  expect(await syncPullSourcesIfDue(client())).toEqual({ imported: 0, matched: 0, failed: 1, pending: 0 })
  expect(await syncPullSourcesIfDue(client())).toBeNull()
})

it('a bank busy in another tab was not attempted', async () => {
  sources([cityBank()])
  vi.mocked(runSession).mockResolvedValue({ kind: 'busy' })
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('e1')).toBe(0)
})

it('without the passphrase on this device no bank is asked', async () => {
  sources([bank, cityBank()])
  vi.mocked(loadStoredKey).mockResolvedValue({ tag: 'an older one' } as never)
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(runSession).not.toHaveBeenCalled()
  expect(requested()).toEqual([])
})

it('a bank another device has just synced waits from that time', async () => {
  const at = Date.now() - 2 * MIN
  sources([cityBank()])
  vi.mocked(runSession).mockResolvedValue({ kind: 'recent', at })
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(lastPullSync('e1')).toBe(at)
})

it('a connection that ended meanwhile is no failed sync, and the list is read again', async () => {
  sources([cityBank()])
  vi.mocked(runSession).mockResolvedValue({ kind: 'ended' })
  const qc = client()
  expect(await syncPullSourcesIfDue(qc)).toBeNull()
  expect(qc.getQueryState(queryKeys.importSources)?.isInvalidated).toBe(true)
})

const ago = (ms: number) => new Date(Date.now() - ms).toISOString().slice(0, 19).replace('T', ' ')
const HOUR = 60 * MIN

it.each([
  ['the default day has not passed', 23 * HOUR, undefined, false],
  ['the default day has passed', 24 * HOUR + MIN, undefined, true],
  ['an hour, 50 minutes ago', 50 * MIN, 1, false],
  ['an hour, 61 minutes ago', 61 * MIN, 1, true],
  ['a month, 29 days ago', 29 * 24 * HOUR, 720, false],
  ['a month, 30 days ago', 30 * 24 * HOUR + MIN, 720, true],
  ['the server clock is a minute ahead', -MIN, 1, false],
])('the sync button keeps to the interval of each source: %s', async (_name, since, syncIntervalHours, synced) => {
  sources([{ ...bank, lastSyncedAt: ago(since), syncIntervalHours }, { ...cityBank(), lastSyncedAt: ago(since), syncIntervalHours }])
  await syncPullSourcesIfDue(client())
  expect(requested()).toEqual(synced ? ['s1'] : [])
  expect(runSession).toHaveBeenCalledTimes(synced ? 1 : 0)
})

it('a source with no mapped account has nothing to sync', async () => {
  sources([{ ...bank, cards: [] }, cityBank({ cards: [{ externalAccountId: 'ACT-1', state: 'ignored', accountId: '' }] })])
  expect(await syncPullSourcesIfDue(client())).toBeNull()
  expect(requested()).toEqual([])
  expect(runSession).not.toHaveBeenCalled()
})
