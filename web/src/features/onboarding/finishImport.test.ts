import { QueryClient } from '@tanstack/react-query'
import { AxiosError, AxiosHeaders } from 'axios'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { setToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { sendStep, StepSessionChangedError } from './finishImport'
import { finalizeImport, importFinalizeStatus, loadImportFinalize, resetImportFinalizeMemory, retryImportFinalize } from './importFinalize'
import { loadDraft } from './draft'
import { stepRoutes, userWith } from './onboardingRoutes.test-utils'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const replayError = () => {
  const response = { status: 409, statusText: 'Conflict', headers: {}, config: { headers: new AxiosHeaders() }, data: { success: false, message: '', code: 409, errors: {} } }
  return new AxiosError('replay', 'ERR_BAD_REQUEST', response.config, null, response)
}

function serveUser(user: unknown) {
  server.use(http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user } })))
}

// the first call is the same-key resend that replays; any later one is the follow-up under a fresh key
function stepCall() {
  const keys: string[] = []
  const call = vi.fn(async (key: string) => {
    keys.push(key)
    if (keys.length === 1) throw replayError()
    return 'mappings'
  })
  return { call, keys }
}

beforeEach(() => {
  localStorage.clear()
  resetImportFinalizeMemory()
  vi.mocked(trackEvent).mockClear()
  window.econumoConfig = {}
  setToken('eco_ses_test', 'u1')
})

describe('sendStep under another session', () => {
  it('sends nothing when another user signed in after the step began', async () => {
    setToken('eco_ses_other', 'u2')
    const call = vi.fn(async () => 'mappings')
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toBeInstanceOf(StepSessionChangedError)
    expect(call).not.toHaveBeenCalled()
  })
})

describe('sendStep after a replay', () => {
  it('a finished onboarding counts the step done and sends the follow-up under a fresh key', async () => {
    serveUser(userWith('completed'))
    const { call, keys } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).resolves.toBe('mappings')
    expect(keys).toHaveLength(2)
    expect(keys[1]).not.toBe(keys[0])
  })

  it('a read showing another user rejects with the replay and sends nothing more', async () => {
    serveUser({ ...userWith('categories'), id: 'u2' })
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toMatchObject({ response: { status: 409 } })
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('a step the read does not show done rejects with the replay', async () => {
    serveUser(userWith('import'))
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toMatchObject({ response: { status: 409 } })
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('a step the read shows done sends the follow-up', async () => {
    serveUser({ ...fixtureUser, options: userWith('import,categories').options })
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).resolves.toBe('mappings')
    expect(call).toHaveBeenCalledTimes(2)
  })
})

describe('import finalisation', () => {
  function setup(option = '') {
    const routes = stepRoutes({ option })
    server.use(routes.userHandler, ...routes.handlers)
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    queryClient.setQueryData(queryKeys.user, userWith(option))
    return { srv: routes.srv, queryClient }
  }
  const finishCalls = (srv: ReturnType<typeof setup>['srv']) => srv.calls.filter((c) => c.path === 'finish-import')

  it('sends the upload\'s accounts under its own key, takes the user and keeps the budget for the plan step', async () => {
    const { srv, queryClient } = setup('')
    await finalizeImport(queryClient, 'u1', 'up1', ['a1', 'a2'])
    expect(finishCalls(srv)).toEqual([{ path: 'finish-import', key: expect.any(String), body: { accountIds: ['a1', 'a2'] } }])
    expect(queryClient.getQueryData<{ options: { name: string; value: string }[] }>(queryKeys.user)?.options.find((o) => o.name === 'onboarding')?.value).toBe('import')
    expect(loadDraft('u1')!.budgetId).toBe('b-onb')
    expect(loadDraft('u1')!.keys).not.toHaveProperty('import')
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_IMPORT_FINISHED, { budget: true })
    expect(importFinalizeStatus('u1')).toBeNull()
  })

  it('a second import while the first is settling finalises separately with its own ids', async () => {
    const { srv, queryClient } = setup('')
    await Promise.all([finalizeImport(queryClient, 'u1', 'up1', ['a1']), finalizeImport(queryClient, 'u1', 'up2', ['b1'])])
    const calls = finishCalls(srv)
    expect(calls.map((c) => c.body)).toEqual([{ accountIds: ['a1'] }, { accountIds: ['b1'] }])
    expect(calls[0].key).not.toBe(calls[1].key)
  })

  it('only calls for the same upload share one request', async () => {
    const { srv, queryClient } = setup('')
    await Promise.all([finalizeImport(queryClient, 'u1', 'up1', ['a1']), finalizeImport(queryClient, 'u1', 'up1', ['a1'])])
    expect(finishCalls(srv)).toHaveLength(1)
    // a retried chunk of a finalised upload sends nothing more
    await finalizeImport(queryClient, 'u1', 'up1', ['a1'])
    expect(finishCalls(srv)).toHaveLength(1)
  })

  it('a failure marks the upload failed; the retry resends the same key and ids', async () => {
    const { srv, queryClient } = setup('')
    srv.failNext.import = 'http500'
    await expect(finalizeImport(queryClient, 'u1', 'up1', ['a1'])).rejects.toBeDefined()
    expect(importFinalizeStatus('u1')).toBe('failed')
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_IMPORT_FINISHED, expect.anything())
    await retryImportFinalize(queryClient, 'u1')
    const calls = finishCalls(srv)
    expect(calls).toHaveLength(2)
    expect(calls[1]).toEqual(calls[0])
    expect(importFinalizeStatus('u1')).toBeNull()
  })

  it('a lost answer: the retry under the same key replays, which counts as finalised', async () => {
    const { srv, queryClient } = setup('')
    srv.failNext.import = 'lost'
    await expect(finalizeImport(queryClient, 'u1', 'up1', ['a1'])).rejects.toBeDefined()
    await retryImportFinalize(queryClient, 'u1')
    const calls = finishCalls(srv)
    expect(calls.map((c) => c.key)).toEqual([calls[0].key, calls[0].key])
    expect(importFinalizeStatus('u1')).toBeNull()
  })

  it('after a reload the failed upload is restored and its retry sends only finish-import, with the same key and ids', async () => {
    const { srv, queryClient } = setup('')
    srv.failNext.import = 'http500'
    await expect(finalizeImport(queryClient, 'u1', 'up1', ['a1'])).rejects.toBeDefined()
    const [first] = finishCalls(srv)
    resetImportFinalizeMemory()
    expect(importFinalizeStatus('u1')).toBeNull()
    loadImportFinalize(queryClient, 'u1')
    expect(importFinalizeStatus('u1')).toBe('failed')
    await retryImportFinalize(queryClient, 'u1')
    expect(srv.calls).toEqual([first, first])
    expect(importFinalizeStatus('u1')).toBeNull()
  })

  it('an upload whose finalisation was under way at the reload is sent again on load', async () => {
    const { srv, queryClient } = setup('')
    // the page goes away with the request still in flight: it never answers
    let sent = 0
    server.use(
      http.post('*/api/v1/onboarding/finish-import', () => {
        sent++
        return new Promise<Response>(() => {})
      }),
    )
    void finalizeImport(queryClient, 'u1', 'up1', ['a1']).catch(() => undefined)
    await vi.waitFor(() => expect(sent).toBe(1))
    expect(importFinalizeStatus('u1')).toBe('pending')
    resetImportFinalizeMemory()
    server.resetHandlers()
    const fresh = setup('')
    loadImportFinalize(fresh.queryClient, 'u1')
    await vi.waitFor(() => expect(finishCalls(fresh.srv)).toHaveLength(1))
    expect(finishCalls(fresh.srv)[0].body).toEqual({ accountIds: ['a1'] })
    await vi.waitFor(() => expect(importFinalizeStatus('u1')).toBeNull())
    expect(srv.calls).toEqual([])
  })

  it('a tab keeps the uploads another tab stored, and drops only the ones it settled', async () => {
    const { queryClient } = setup('')
    localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'failed' }]))
    loadImportFinalize(queryClient, 'u1')
    // the other tab's newer failure arrives after this tab loaded
    localStorage.setItem(
      'econumo-import-finalize:u1',
      JSON.stringify([
        { uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'failed' },
        { uploadId: 'later', ids: ['y1'], key: 'key-y', state: 'failed' },
      ]),
    )
    await finalizeImport(queryClient, 'u1', 'mine', ['a1'])
    const stored = JSON.parse(localStorage.getItem('econumo-import-finalize:u1') ?? '[]') as { uploadId: string }[]
    expect(stored.map((e) => e.uploadId).sort()).toEqual(['later', 'other'])
  })

  it('an open tab sees another tab\'s unsettled upload as it is stored, and lets go once that tab settles it', async () => {
    const { srv, queryClient } = setup('')
    loadImportFinalize(queryClient, 'u1')
    expect(importFinalizeStatus('u1')).toBeNull()
    const KEY = 'econumo-import-finalize:u1'
    const otherTab = (entries: unknown[] | null) => {
      const value = entries === null ? null : JSON.stringify(entries)
      if (value === null) localStorage.removeItem(KEY)
      else localStorage.setItem(KEY, value)
      window.dispatchEvent(new StorageEvent('storage', { key: KEY, newValue: value, storageArea: localStorage }))
    }
    otherTab([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' }])
    expect(importFinalizeStatus('u1')).toBe('pending')
    otherTab([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'failed' }])
    expect(importFinalizeStatus('u1')).toBe('failed')
    // another user's key is none of this tab's business
    window.dispatchEvent(new StorageEvent('storage', { key: 'econumo-import-finalize:u2', newValue: '[]', storageArea: localStorage }))
    expect(importFinalizeStatus('u1')).toBe('failed')
    otherTab(null)
    expect(importFinalizeStatus('u1')).toBeNull()
    // this tab's own upload never writes the settled one back
    await finalizeImport(queryClient, 'u1', 'mine', ['a1'])
    expect(localStorage.getItem(KEY)).toBeNull()
    // nothing of the other tab's was sent from here
    expect(finishCalls(srv).map((c) => c.body)).toEqual([{ accountIds: ['a1'] }])
  })

  it('Retry setup leaves an upload another tab is still finalising to that tab', async () => {
    const { srv, queryClient } = setup('')
    loadImportFinalize(queryClient, 'u1')
    const KEY = 'econumo-import-finalize:u1'
    localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' }]))
    window.dispatchEvent(new StorageEvent('storage', { key: KEY, storageArea: localStorage }))
    await retryImportFinalize(queryClient, 'u1')
    expect(finishCalls(srv)).toEqual([])
    expect(importFinalizeStatus('u1')).toBe('pending')
  })

  it('an adopted upload is not written back over the other tab\'s newer copy', async () => {
    const { srv, queryClient } = setup('')
    loadImportFinalize(queryClient, 'u1')
    const KEY = 'econumo-import-finalize:u1'
    localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'failed' }]))
    window.dispatchEvent(new StorageEvent('storage', { key: KEY, storageArea: localStorage }))
    // the other tab's retry is under way; this tab has not heard yet
    localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' }]))
    srv.failNext.import = 'http500'
    await expect(finalizeImport(queryClient, 'u1', 'mine', ['a1'])).rejects.toBeDefined()
    const stored = JSON.parse(localStorage.getItem(KEY) ?? '[]') as { uploadId: string; state: string }[]
    expect(stored.find((e) => e.uploadId === 'other')?.state).toBe('pending')
    expect(stored.find((e) => e.uploadId === 'mine')?.state).toBe('failed')
  })

  it('a restored upload is not written back after another tab settled it', async () => {
    const { srv, queryClient } = setup('')
    const KEY = 'econumo-import-finalize:u1'
    localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'failed' }]))
    loadImportFinalize(queryClient, 'u1')
    expect(importFinalizeStatus('u1')).toBe('failed')
    // the other tab's retry settled it; this tab has not heard yet
    localStorage.removeItem(KEY)
    srv.failNext.import = 'http500'
    await expect(finalizeImport(queryClient, 'u1', 'mine', ['a1'])).rejects.toBeDefined()
    const stored = JSON.parse(localStorage.getItem(KEY) ?? '[]') as { uploadId: string }[]
    expect(stored.map((e) => e.uploadId)).toEqual(['mine'])
  })

  it('an upload another tab left pending with no word for 30 s becomes retryable here, under its own key', async () => {
    const { srv, queryClient } = setup('')
    loadImportFinalize(queryClient, 'u1')
    const KEY = 'econumo-import-finalize:u1'
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' }]))
      window.dispatchEvent(new StorageEvent('storage', { key: KEY, storageArea: localStorage }))
      vi.advanceTimersByTime(20_000)
      // a write about another upload is no word about this one
      localStorage.setItem(
        KEY,
        JSON.stringify([
          { uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' },
          { uploadId: 'later', ids: ['y1'], key: 'key-y', state: 'failed' },
        ]),
      )
      window.dispatchEvent(new StorageEvent('storage', { key: KEY, storageArea: localStorage }))
      localStorage.setItem(KEY, JSON.stringify([{ uploadId: 'other', ids: ['x1'], key: 'key-x', state: 'pending' }]))
      window.dispatchEvent(new StorageEvent('storage', { key: KEY, storageArea: localStorage }))
      expect(importFinalizeStatus('u1')).toBe('pending')
      vi.advanceTimersByTime(10_000)
      expect(importFinalizeStatus('u1')).toBe('failed')
    } finally {
      vi.useRealTimers()
    }
    await retryImportFinalize(queryClient, 'u1')
    const calls = finishCalls(srv)
    expect(calls.map((c) => c.body)).toEqual([{ accountIds: ['x1'] }])
    expect(calls[0].key).toBe('key-x')
    expect(importFinalizeStatus('u1')).toBeNull()
  })

  it('sends nothing under another user\'s session', async () => {
    const { srv, queryClient } = setup('')
    setToken('eco_ses_other', 'u2')
    await expect(finalizeImport(queryClient, 'u1', 'up1', ['a1'])).rejects.toBeInstanceOf(StepSessionChangedError)
    expect(srv.calls).toEqual([])
  })
})
