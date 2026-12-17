import { http, HttpResponse } from 'msw'
import { AxiosError } from 'axios'
import { api } from '@/api/client'
import { onlineManager } from '@tanstack/react-query'
import { server } from '@/test/msw'
import { queryClient } from '@/app/queryClient'
import { queryKeys } from '@/app/queryKeys'
import { backendHost, clearBackendHost, selfHosted } from '@/lib/config'
import type { PushDeviceDto } from '@/api/dto/notification'
import { endpointHash, forgetPushState, readPushState, writePushState, type PushState } from './store'
import {
  fetchPushChannel, repairPush, signOutPush, signOutPushDevice, signOutPushLocal, turnOffPush, turnOnPush, type PushContext,
} from './operations'
import { noNewSession, type RetiredSession } from '@/lib/retiredSession'

const KEY1 = Buffer.alloc(65, 1).toString('base64url')
const KEY2 = Buffer.alloc(65, 2).toString('base64url')
const ctx: PushContext = { userId: 'u1', token: 't1' }

// The sign-out retires the fixture's session before its push clean-up runs.
function retire(): RetiredSession & { userId: string } {
  localStorage.removeItem('token')
  return { token: 't1', userId: 'u1', base: backendHost() }
}
const USERS: Record<string, string> = { t1: 'u1', t2: 'u1', t9: 'u9' }

function define(target: object, name: string, value: unknown) {
  Object.defineProperty(target, name, { value, configurable: true, writable: true })
}

function deferred() {
  let release!: () => void
  const promise = new Promise<void>((r) => {
    release = r
  })
  return { promise, release }
}

async function until(cond: () => boolean) {
  for (let i = 0; i < 600 && !cond(); i++) {
    await new Promise((r) => setTimeout(r, 5))
  }
  expect(cond()).toBe(true)
}

const b64 = (buf: ArrayBuffer) => Buffer.from(buf).toString('base64url')

interface Dev {
  id: string
  userId: string
  endpoint: string
  session: string
  state: PushDeviceDto['state']
}

interface AddCall {
  body: { publicKey: string; subscription: { endpoint: string; keys: { p256dh: string; auth: string } }; label: string; replaces?: string }
  idem: string | null
  auth: string | null
  stateAtPost: PushState
}

let srv: {
  key: string
  available: boolean
  noChannel: boolean
  devices: Dev[]
  n: number
  forced: string[]
  beforeAdd?: () => void
  onSettings?: () => void
  loseNext: number
  addNetworkError: boolean
  /** HTTP statuses the next add-channel-device calls answer, one each */
  addStatuses: number[]
  addGate: Promise<void> | null
  removeFails: boolean
  removeGate: Promise<void> | null
  adds: AddCall[]
  removes: { deviceId: string; auth: string | null; stateAtPost: PushState }[]
  settingsReads: number
}

class FakeSub {
  endpoint: string
  options: { userVisibleOnly: boolean; applicationServerKey: ArrayBuffer }
  private pm: FakePushManager
  constructor(endpoint: string, key: ArrayBuffer, pm: FakePushManager) {
    this.endpoint = endpoint
    this.options = { userVisibleOnly: true, applicationServerKey: key }
    this.pm = pm
  }
  toJSON() {
    if (this.pm.noKeys) return { endpoint: this.endpoint }
    return { endpoint: this.endpoint, keys: { p256dh: 'p256dh-' + this.endpoint, auth: 'auth' } }
  }
  async unsubscribe() {
    this.pm.unsubscribed.push(this.endpoint)
    this.pm.onUnsubscribe?.()
    if (this.pm.current === this) this.pm.current = null
    return true
  }
}

class FakePushManager {
  current: FakeSub | null = null
  noKeys = false
  n = 0
  subscribed: { endpoint: string; key: string; userVisibleOnly: boolean }[] = []
  unsubscribed: string[] = []
  onSubscribe?: () => void
  onUnsubscribe?: () => void
  async getSubscription() {
    return this.current
  }
  async subscribe(opts: { userVisibleOnly?: boolean; applicationServerKey?: BufferSource | string }) {
    this.onSubscribe?.()
    const raw = opts.applicationServerKey
    const key = typeof raw === 'string' ? new Uint8Array(Buffer.from(raw, 'base64url')).buffer
      : new Uint8Array(raw instanceof ArrayBuffer ? raw : (raw as Uint8Array)).slice().buffer
    if (this.current) {
      if (b64(this.current.options.applicationServerKey) === b64(key)) return this.current
      throw new DOMException('a subscription with another key exists', 'InvalidStateError')
    }
    const sub = new FakeSub(`https://push.example/ep${++this.n}`, key, this)
    this.current = sub
    this.subscribed.push({ endpoint: sub.endpoint, key: b64(key), userVisibleOnly: !!opts.userVisibleOnly })
    return sub
  }
  /** a subscription this test's code did not create (another user's, or an old one) */
  adopt(endpoint: string, key = KEY1) {
    this.current = new FakeSub(endpoint, new Uint8Array(Buffer.from(key, 'base64url')).buffer, this)
    return this.current
  }
}

let pm: FakePushManager
let workerPush: boolean
let notes: { close: ReturnType<typeof vi.fn> }[]

function fakeLocks() {
  const tails = new Map<string, Promise<unknown>>()
  return {
    request<T>(name: string, cb: () => Promise<T>): Promise<T> {
      const run = (tails.get(name) ?? Promise.resolve()).then(() => cb())
      tails.set(name, run.catch(() => {}))
      return run
    },
  }
}

function installBrowser() {
  pm = new FakePushManager()
  workerPush = true
  notes = []
  const active = { postMessage: (_m: unknown, ports: MessagePort[]) => ports[0].postMessage(workerPush ? { push: 1 } : { ok: true }) }
  const registration = { active, pushManager: pm, getNotifications: async () => notes }
  define(window, 'Notification', { permission: 'granted' })
  define(window, 'PushManager', class {})
  define(navigator, 'serviceWorker', { getRegistration: async () => registration })
  define(navigator, 'locks', fakeLocks())
}

function removeBrowser() {
  for (const [t, n] of [[window, 'Notification'], [window, 'PushManager'], [navigator, 'serviceWorker'], [navigator, 'locks']] as const) {
    delete (t as unknown as Record<string, unknown>)[n]
  }
}

function permission(p: NotificationPermission) {
  define(window, 'Notification', { permission: p })
}

function envelope(data: unknown) {
  return HttpResponse.json({ success: true, message: '', data })
}

function userOf(request: Request): { user: string; token: string } {
  const token = (request.headers.get('Authorization') ?? '').replace('Bearer ', '')
  return { user: USERS[token] ?? '', token }
}

function settingsFor(user: string, token: string) {
  const inbox = { provider: 'inbox', kind: 'toggle', toggleable: true, enabled: true }
  const devices = srv.devices.filter((d) => d.userId === user)
  if (srv.noChannel) {
    return { range: { from: 9, to: 22 }, lowBalance: { enabled: true }, channels: [inbox] }
  }
  return {
    range: { from: 9, to: 22 },
    lowBalance: { enabled: true },
    channels: [inbox, {
      provider: 'webpush',
      kind: 'device',
      available: srv.available,
      publicKey: srv.available ? srv.key : '',
      devices: devices.map((d) => ({ id: d.id, label: 'Linux · Chrome', connectedAt: '2026-12-07 10:00:00', state: d.state, thisSession: d.session === token })),
    }],
  }
}

function installServer() {
  srv = {
    key: KEY1, available: true, noChannel: false, devices: [], n: 0, forced: [], loseNext: 0, addNetworkError: false, addStatuses: [],
    addGate: null, removeFails: false, removeGate: null, adds: [], removes: [], settingsReads: 0,
  }
  server.use(
    http.get('*/api/v1/notification/get-settings', ({ request }) => {
      srv.settingsReads++
      const hook = srv.onSettings
      srv.onSettings = undefined
      hook?.()
      const { user, token } = userOf(request)
      return envelope(settingsFor(user, token))
    }),
    http.post('*/api/v1/notification/add-channel-device', async ({ request }) => {
      const body = (await request.json()) as AddCall['body']
      const { user, token } = userOf(request)
      srv.adds.push({ body, idem: request.headers.get('Idempotency-Key'), auth: request.headers.get('Authorization'), stateAtPost: readPushState('u1') })
      if (srv.addNetworkError) return HttpResponse.error()
      const status = srv.addStatuses.shift()
      if (status) {
        return HttpResponse.json({ success: false, message: 'refused', code: status, errors: { subscription: ['refused'] } }, { status })
      }
      if (srv.beforeAdd) {
        srv.beforeAdd()
        srv.beforeAdd = undefined
      }
      const forced = srv.forced.shift()
      if (forced) return envelope({ result: forced })
      if (body.publicKey !== srv.key) return envelope({ result: 'keyChanged' })
      const held = srv.devices.find((d) => d.endpoint === body.subscription.endpoint)
      if (held && held.userId !== user) return envelope({ result: 'taken' })
      if (body.replaces && !held && !srv.devices.some((d) => d.id === body.replaces && d.userId === user)) {
        return envelope({ result: 'replacedGone' })
      }
      let dev = held
      if (dev) {
        dev.session = token
        dev.state = 'active'
      } else {
        dev = { id: `d${++srv.n}`, userId: user, endpoint: body.subscription.endpoint, session: token, state: 'active' }
        srv.devices.push(dev)
      }
      if (body.replaces && body.replaces !== dev.id) {
        srv.devices = srv.devices.filter((d) => d.id !== body.replaces)
      }
      if (srv.loseNext > 0) {
        srv.loseNext--
        return HttpResponse.error()
      }
      if (srv.addGate) await srv.addGate
      return envelope({ result: 'ok', device: { id: dev.id, label: 'Linux · Chrome', connectedAt: '2026-12-07 10:00:00', state: 'active', thisSession: true } })
    }),
    http.post('*/api/v1/notification/remove-channel-device', async ({ request }) => {
      const body = (await request.json()) as { deviceId: string }
      const { user } = userOf(request)
      srv.removes.push({ deviceId: body.deviceId, auth: request.headers.get('Authorization'), stateAtPost: readPushState('u1') })
      if (srv.removeGate) await srv.removeGate
      if (srv.removeFails) return HttpResponse.error()
      srv.devices = srv.devices.filter((d) => !(d.id === body.deviceId && d.userId === user))
      return envelope(null)
    }),
  )
}

const listed = (user = 'u1') => srv.devices.filter((d) => d.userId === user)
const state = () => readPushState('u1')
const granted = () => Promise.resolve<NotificationPermission>('granted')

async function enrolled(): Promise<string> {
  expect(await turnOnPush(ctx, granted())).toBe('on')
  pm.unsubscribed = []
  return pm.current!.endpoint
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  localStorage.setItem('token', 't1')
  installBrowser()
  installServer()
  onlineManager.setOnline(true)
})

afterEach(() => {
  removeBrowser()
  clearBackendHost()
  onlineManager.setOnline(true)
  queryClient.clear()
  localStorage.clear()
})

test('the lock fake is not reentrant', async () => {
  let inner = false
  const outer = navigator.locks.request('econumo-push', async () => {
    void navigator.locks.request('econumo-push', async () => {
      inner = true
    })
    await new Promise((r) => setTimeout(r, 30))
    return inner
  })
  expect(await outer).toBe(false)
  await until(() => inner)
})

describe('turnOnPush', () => {
  test('granted: pending before subscribe and the POST, then remembered', async () => {
    let atSubscribe: PushState = {}
    pm.onSubscribe = () => {
      atSubscribe = state()
    }
    expect(await turnOnPush(ctx, granted())).toBe('on')
    expect(atSubscribe.pending?.opId).toBeTruthy()
    expect(atSubscribe.pending?.endpointHash).toBeUndefined()
    expect(pm.subscribed).toEqual([{ endpoint: 'https://push.example/ep1', key: KEY1, userVisibleOnly: true }])
    expect(srv.adds).toHaveLength(1)
    expect(srv.adds[0].stateAtPost.pending).toEqual({ ...atSubscribe.pending, endpointHash: await endpointHash('https://push.example/ep1') })
    expect(srv.adds[0].body.publicKey).toBe(KEY1)
    expect(srv.adds[0].body.replaces).toBeUndefined()
    expect(srv.adds[0].auth).toBe('Bearer t1')
    expect(state()).toEqual({ remembered: { deviceId: 'd1', endpointHash: await endpointHash('https://push.example/ep1') } })
  })

  test('denied or dismissed: nothing stored, nothing sent', async () => {
    expect(await turnOnPush(ctx, Promise.resolve('denied'))).toBe('denied')
    expect(await turnOnPush(ctx, Promise.resolve('default'))).toBe('dismissed')
    expect(await turnOnPush(ctx, Promise.reject(new Error('dismissed')))).toBe('dismissed')
    expect(pm.subscribed).toEqual([])
    expect(srv.adds).toEqual([])
    expect(state()).toEqual({})
  })

  test('the push service refusing the subscription: service, nothing pending or sent', async () => {
    pm.onSubscribe = () => {
      throw new DOMException('Registration failed - push service error', 'AbortError')
    }
    expect(await turnOnPush(ctx, granted())).toBe('service')
    expect(srv.adds).toEqual([])
    expect(state()).toEqual({})
  })

  test.each([
    ['InvalidStateError', 'no active worker'],
    ['AbortError', 'Registration failed - missing applicationServerKey, and manifest empty or missing'],
  ])('any other subscribe error (%s: %s): failed', async (name, message) => {
    pm.onSubscribe = () => {
      throw new DOMException(message, name)
    }
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toEqual([])
    expect(state()).toEqual({})
  })

  test('a silent old worker: failed, nothing subscribed', async () => {
    workerPush = false
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(pm.subscribed).toEqual([])
    expect(srv.adds).toEqual([])
  })

  test('first opt-in during a key rotation: keyChanged, then ok with the new key', async () => {
    srv.beforeAdd = () => {
      srv.key = KEY2
    }
    expect(await turnOnPush(ctx, granted())).toBe('on')
    expect(srv.adds.map((a) => a.body.publicKey)).toEqual([KEY1, KEY2])
    expect(pm.subscribed.map((s) => s.key)).toEqual([KEY1, KEY2])
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state().remembered?.endpointHash).toBe(await endpointHash('https://push.example/ep2'))
  })

  test('keyChanged and push no longer offered: failed, the attempt dropped', async () => {
    srv.beforeAdd = () => {
      srv.key = KEY2
      srv.available = false
    }
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toHaveLength(1)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('keyChanged, then the pending is forgotten during the refetch: stops and unsubscribes its subscription', async () => {
    srv.beforeAdd = () => {
      srv.key = KEY2
      srv.onSettings = () => forgetPushState('u1')
    }
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toHaveLength(1)
    expect(pm.subscribed).toHaveLength(1)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state()).toEqual({})
  })

  test('a subscription without keys: terminal, dropped, no POST', async () => {
    pm.noKeys = true
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toEqual([])
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('a timed-out POST keeps the pending for a replay', async () => {
    const post = vi.spyOn(api, 'post').mockImplementationOnce(() => Promise.reject(new AxiosError('timeout of 15000ms exceeded', 'ECONNABORTED')))
    try {
      expect(await turnOnPush(ctx, granted())).toBe('failed')
    } finally {
      post.mockRestore()
    }
    expect(state().pending?.endpointHash).toBe(await endpointHash('https://push.example/ep1'))
    expect(pm.current).not.toBeNull()
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(1)
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test('a refused POST (4xx) drops the pending and unsubscribes, with no replay', async () => {
    srv.addStatuses = [400]
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toHaveLength(1)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(1)
  })

  test.each([503, 429, 408])('a %d answer keeps the pending for a replay', async (status) => {
    srv.addStatuses = [status]
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(state().pending?.endpointHash).toBe(await endpointHash('https://push.example/ep1'))
    expect(pm.unsubscribed).toEqual([])
    expect(pm.current).not.toBeNull()
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(srv.adds[1].body.subscription.endpoint).toBe('https://push.example/ep1')
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test('the permission prompt is awaited outside the push lock', async () => {
    let answer!: (p: NotificationPermission) => void
    const op = turnOnPush(ctx, new Promise<NotificationPermission>((r) => {
      answer = r
    }))
    let ran = false
    await navigator.locks.request('econumo-push', async () => {
      ran = true
    })
    expect(ran).toBe(true)
    answer('granted')
    expect(await op).toBe('on')
  })

  test('two keyChanged answers: failed', async () => {
    srv.forced = ['keyChanged', 'keyChanged']
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toHaveLength(2)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('taken: one retry with a fresh subscription and a new idempotency key', async () => {
    srv.forced = ['taken']
    expect(await turnOnPush(ctx, granted())).toBe('on')
    expect(srv.adds).toHaveLength(2)
    expect(srv.adds[0].body.subscription.endpoint).not.toBe(srv.adds[1].body.subscription.endpoint)
    expect(srv.adds[0].idem).toBeTruthy()
    expect(srv.adds[0].idem).not.toBe(srv.adds[1].idem)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state().remembered?.endpointHash).toBe(await endpointHash('https://push.example/ep2'))
  })

  test('two taken answers: failed', async () => {
    srv.forced = ['taken', 'taken']
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.adds).toHaveLength(2)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('an existing subscription is unsubscribed before subscribing', async () => {
    pm.adopt('https://push.example/foreign', KEY2)
    expect(await turnOnPush(ctx, granted())).toBe('on')
    expect(pm.unsubscribed).toEqual(['https://push.example/foreign'])
  })

  test('a token change while the POST is awaited: the created subscription goes, nothing remembered', async () => {
    const gate = deferred()
    srv.addGate = gate.promise
    const op = turnOnPush(ctx, granted())
    await until(() => srv.adds.length === 1)
    localStorage.setItem('token', 't9')
    gate.release()
    expect(await op).toBe('failed')
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state().remembered).toBeUndefined()
  })

  test('a late ok after the pending was forgotten: nothing remembered, its subscription unsubscribed', async () => {
    const gate = deferred()
    srv.addGate = gate.promise
    const op = turnOnPush(ctx, granted())
    await until(() => srv.adds.length === 1)
    forgetPushState('u1')
    gate.release()
    expect(await op).toBe('failed')
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state()).toEqual({})
  })
})

describe('pending replay', () => {
  test('an ambiguous POST is replayed by repair with the same subscription and a new key', async () => {
    srv.loseNext = 1
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(state().pending?.endpointHash).toBe(await endpointHash('https://push.example/ep1'))
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(srv.adds[1].body.subscription.endpoint).toBe('https://push.example/ep1')
    expect(srv.adds[1].body.publicKey).toBe(KEY1)
    expect(srv.adds[1].idem).not.toBe(srv.adds[0].idem)
    expect(pm.subscribed).toHaveLength(1)
    expect(pm.unsubscribed).toEqual([])
    expect(state()).toEqual({ remembered: { deviceId: 'd1', endpointHash: await endpointHash('https://push.example/ep1') } })
  })

  test('a replay the server refuses (4xx) drops the pending and unsubscribes', async () => {
    srv.loseNext = 1
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    srv.addStatuses = [400]
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(pm.current).toBeNull()
    expect(state().pending).toBeUndefined()
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
  })

  test('a replay answered 503 keeps the pending', async () => {
    srv.loseNext = 1
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    srv.addStatuses = [503]
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(pm.unsubscribed).toEqual([])
    expect(state().pending?.endpointHash).toBe(await endpointHash('https://push.example/ep1'))
  })

  test('a pending older than an hour is dropped and its subscription unsubscribed, no POST', async () => {
    srv.loseNext = 1
    await turnOnPush(ctx, granted())
    const s = state()
    writePushState('u1', { ...s, pending: { ...s.pending!, startedAt: Date.now() - 2 * 60 * 60 * 1000 } })
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(1)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state()).toEqual({})
  })

  test('push no longer offered: the pending is dropped, not replayed', async () => {
    srv.loseNext = 1
    await turnOnPush(ctx, granted())
    srv.available = false
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(1)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(state()).toEqual({})
  })

  test('a live subscription with another hash: the pending is dropped, nothing unsubscribed', async () => {
    pm.adopt('https://push.example/other')
    writePushState('u1', { pending: { opId: 'o1', endpointHash: await endpointHash('https://push.example/mine'), startedAt: Date.now() } })
    await repairPush(ctx)
    expect(srv.adds).toEqual([])
    expect(pm.unsubscribed).toEqual([])
    expect(state()).toEqual({})
  })

  test('a pending without a hash: dropped, nothing unsubscribed', async () => {
    pm.adopt('https://push.example/other')
    writePushState('u1', { pending: { opId: 'o1', startedAt: Date.now() } })
    await repairPush(ctx)
    expect(srv.adds).toEqual([])
    expect(pm.unsubscribed).toEqual([])
    expect(state()).toEqual({})
  })
})

describe('a lost successful replacement', () => {
  async function lostReplacement() {
    await enrolled()
    srv.devices[0].state = 'signedOut'
    srv.loseNext = 1
    await repairPush(ctx)
    expect(listed().map((d) => d.id)).toEqual(['d2'])
    expect(state().pending?.replaces).toBe('d1')
    expect(state().remembered?.deviceId).toBe('d1')
    pm.unsubscribed = []
  }

  test('repair replays first and adopts the new id', async () => {
    await lostReplacement()
    await repairPush(ctx)
    expect(srv.adds.at(-1)!.body.subscription.endpoint).toBe('https://push.example/ep2')
    expect(srv.adds.at(-1)!.body.replaces).toBe('d1')
    expect(state()).toEqual({ remembered: { deviceId: 'd2', endpointHash: await endpointHash('https://push.example/ep2') } })
    expect(pm.unsubscribed).toEqual([])
  })

  test('the same after signing in again', async () => {
    await lostReplacement()
    localStorage.setItem('token', 't2')
    const again = { userId: 'u1', token: 't2' }
    await repairPush(again)
    expect(srv.adds.at(-1)!.auth).toBe('Bearer t2')
    expect(state()).toEqual({ remembered: { deviceId: 'd2', endpointHash: await endpointHash('https://push.example/ep2') } })
    expect(listed()[0].session).toBe('t2')
    expect(pm.unsubscribed).toEqual([])
  })

  test('a key rotation before the replay: the old key is sent, then a new subscription with the new key', async () => {
    await lostReplacement()
    srv.key = KEY2
    const before = srv.adds.length
    await repairPush(ctx)
    expect(srv.adds.slice(before).map((a) => a.body.publicKey)).toEqual([KEY1, KEY2])
    expect(srv.adds[before].body.subscription.endpoint).toBe('https://push.example/ep2')
    expect(pm.subscribed.at(-1)!.key).toBe(KEY2)
    expect(pm.unsubscribed[0]).toBe('https://push.example/ep2')
  })
})

describe('Turn on after a failed Turn off', () => {
  async function failedTurnOff() {
    await enrolled()
    srv.removeFails = true
    await expect(turnOffPush(ctx)).rejects.toThrow()
    expect(state()).toMatchObject({ remembered: { deviceId: 'd1' }, pendingRemoval: 'd1' })
    expect(listed().map((d) => d.id)).toEqual(['d1'])
    srv.devices[0].state = 'repair'
    srv.removes = []
    pm.subscribed = []
  }

  test('the removal is sent first, then the enrolment is remembered', async () => {
    await failedTurnOff()
    srv.removeFails = false
    expect(await turnOnPush(ctx, granted())).toBe('on')
    expect(srv.removes.map((r) => r.deviceId)).toEqual(['d1'])
    expect(srv.adds.at(-1)!.stateAtPost.pendingRemoval).toBeUndefined()
    expect(srv.adds.at(-1)!.body.replaces).toBeUndefined()
    expect(listed().map((d) => d.id)).toEqual(['d2'])
    expect(state()).toEqual({ remembered: { deviceId: 'd2', endpointHash: await endpointHash(pm.current!.endpoint) } })
  })

  test('the removal failing again: failed, nothing subscribed', async () => {
    await failedTurnOff()
    const adds = srv.adds.length
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(srv.removes.map((r) => r.deviceId)).toEqual(['d1'])
    expect(srv.adds).toHaveLength(adds)
    expect(pm.subscribed).toEqual([])
    expect(state()).toMatchObject({ pendingRemoval: 'd1' })
  })
})

describe('turnOffPush', () => {
  test('pendingRemoval is written before the local unsubscribe and the request', async () => {
    await enrolled()
    let atUnsubscribe: PushState = {}
    pm.onUnsubscribe = () => {
      atUnsubscribe = state()
    }
    await turnOffPush(ctx)
    expect(atUnsubscribe.pendingRemoval).toBe('d1')
    expect(srv.removes).toHaveLength(1)
    expect(srv.removes[0].stateAtPost.pendingRemoval).toBe('d1')
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(listed()).toEqual([])
    expect(state()).toEqual({})
  })

  test('right after a lost first enrolment: the pending is finished, then its device removed', async () => {
    srv.loseNext = 1
    expect(await turnOnPush(ctx, granted())).toBe('failed')
    expect(listed()).toHaveLength(1)
    await turnOffPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(srv.removes.map((r) => r.deviceId)).toEqual(['d1'])
    expect(listed()).toEqual([])
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('push no longer offered: the pending is dropped, then the remembered device removed', async () => {
    const endpoint = await enrolled()
    writePushState('u1', { ...state(), pending: { opId: 'o', endpointHash: await endpointHash(endpoint), replaces: 'd1', startedAt: Date.now() } })
    srv.available = false
    await turnOffPush(ctx)
    expect(srv.adds).toHaveLength(1)
    expect(srv.removes.map((r) => r.deviceId)).toEqual(['d1'])
    expect(pm.unsubscribed).toEqual([endpoint])
    expect(listed()).toEqual([])
    expect(state()).toEqual({})
  })

  test('finishing the pending fails offline: nothing removed, failed', async () => {
    srv.loseNext = 1
    await turnOnPush(ctx, granted())
    const before = state()
    srv.addNetworkError = true
    await expect(turnOffPush(ctx)).rejects.toThrow()
    expect(srv.removes).toEqual([])
    expect(state()).toEqual(before)
    expect(pm.current).not.toBeNull()
  })

  test.each([
    ['permission denied', () => permission('denied')],
    ['push unavailable', () => {
      srv.available = false
    }],
  ])('a failed remove is retried by repair with %s, never re-enrolled', async (_name, setup) => {
    await enrolled()
    srv.removeFails = true
    await expect(turnOffPush(ctx)).rejects.toThrow()
    expect(state().pendingRemoval).toBe('d1')
    expect(pm.current).toBeNull()
    setup()
    srv.removeFails = false
    const adds = srv.adds.length
    await repairPush(ctx)
    expect(srv.removes.map((r) => r.deviceId)).toEqual(['d1', 'd1'])
    expect(srv.adds).toHaveLength(adds)
    expect(listed()).toEqual([])
    expect(state()).toEqual({})
  })

  test('a removal that failed and was then committed elsewhere stays removed', async () => {
    await enrolled()
    srv.removeFails = true
    await expect(turnOffPush(ctx)).rejects.toThrow()
    srv.devices = []
    srv.removeFails = false
    const adds = srv.adds.length
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(adds)
    expect(pm.subscribed).toHaveLength(1)
    expect(listed()).toEqual([])
    expect(state()).toEqual({})
  })
})

describe('repairPush', () => {
  test('stale settings in the query cache: the fresh read decides, nothing unsubscribed', async () => {
    await enrolled()
    queryClient.setQueryData(queryKeys.notificationSettings, { ...settingsFor('u1', 't1'), channels: [] })
    const reads = srv.settingsReads
    await repairPush(ctx)
    expect(srv.settingsReads).toBe(reads + 1)
    expect(pm.unsubscribed).toEqual([])
    expect(srv.adds).toHaveLength(1)
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test('two overlapping repairs: one add request', async () => {
    await enrolled()
    srv.devices[0].state = 'signedOut'
    await Promise.all([repairPush(ctx), repairPush(ctx)])
    expect(srv.adds).toHaveLength(2)
    expect(state().remembered?.deviceId).toBe('d2')
  })

  test.each(['signedOut', 'expired', 'repair'] as const)('rule 3 for %s: unsubscribe, subscribe, add with replaces', async (s) => {
    await enrolled()
    srv.devices[0].state = s
    await repairPush(ctx)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(pm.subscribed.map((x) => x.endpoint)).toEqual(['https://push.example/ep1', 'https://push.example/ep2'])
    expect(srv.adds[1].body.replaces).toBe('d1')
    expect(state()).toEqual({ remembered: { deviceId: 'd2', endpointHash: await endpointHash('https://push.example/ep2') } })
  })

  test('rule 3 when the device is bound to another session', async () => {
    await enrolled()
    localStorage.setItem('token', 't2')
    await repairPush({ userId: 'u1', token: 't2' })
    expect(srv.adds[1].body.replaces).toBe('d1')
    expect(srv.adds[1].auth).toBe('Bearer t2')
    expect(state().remembered?.deviceId).toBe('d2')
  })

  test('rule 3 for a live subscription made with the old key: unsubscribed before the new key', async () => {
    await enrolled()
    srv.key = KEY2
    await repairPush(ctx)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(pm.subscribed.at(-1)!.key).toBe(KEY2)
    expect(srv.adds[1].body).toMatchObject({ publicKey: KEY2, replaces: 'd1' })
  })

  test('rule 3 for a browser without its subscription', async () => {
    await enrolled()
    pm.current = null
    await repairPush(ctx)
    expect(srv.adds[1].body.replaces).toBe('d1')
    expect(state().remembered?.deviceId).toBe('d2')
  })

  test('a replacedGone answer forgets the device and unsubscribes', async () => {
    await enrolled()
    srv.devices[0].state = 'signedOut'
    srv.forced = ['replacedGone']
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
  })

  test('a replacedGone answer after the session changed writes no push state and unsubscribes nothing', async () => {
    await enrolled()
    srv.devices[0].state = 'signedOut'
    srv.forced = ['replacedGone']
    const real = pm.getSubscription.bind(pm)
    pm.getSubscription = async () => {
      // the first read after the answer: another session is stored meanwhile
      if (srv.adds.length === 2) {
        localStorage.setItem('token', 't9')
      }
      return real()
    }
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(2)
    expect(pm.current).not.toBeNull()
    expect(pm.unsubscribed).not.toContain(pm.current!.endpoint)
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test.each([
    ['permission not granted', () => permission('default')],
    ['a worker without push', () => {
      workerPush = false
    }],
  ])('%s: no silent enrolment', async (_name, setup) => {
    await enrolled()
    srv.devices[0].state = 'expired'
    setup()
    await repairPush(ctx)
    expect(srv.adds).toHaveLength(1)
    expect(pm.unsubscribed).toEqual([])
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test('rule 2: a removed device is forgotten and its subscription unsubscribed', async () => {
    await enrolled()
    srv.devices = []
    await repairPush(ctx)
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(srv.adds).toHaveLength(1)
    expect(state()).toEqual({})
  })

  test('rule 1: nothing remembered, nothing done', async () => {
    await repairPush(ctx)
    expect(srv.settingsReads).toBe(0)
    expect(srv.adds).toEqual([])
  })
})

describe('signOutPush', () => {
  test('online: removes with the outgoing token, unsubscribes, closes notifications, forgets', async () => {
    await enrolled()
    notes = [{ close: vi.fn() }, { close: vi.fn() }]
    const hashes = await signOutPush(retire(), 1000)
    expect(hashes).toEqual([await endpointHash('https://push.example/ep1')])
    expect(srv.removes).toEqual([expect.objectContaining({ deviceId: 'd1', auth: 'Bearer t1' })])
    expect(pm.unsubscribed).toEqual(['https://push.example/ep1'])
    expect(notes.every((n) => n.close.mock.calls.length === 1)).toBe(true)
    expect(state()).toEqual({})
  })

  test('a remove that never answers: resolves by the bound, already unsubscribed', async () => {
    await enrolled()
    const gate = deferred()
    srv.removeGate = gate.promise
    await signOutPush(retire(), 300)
    await until(() => srv.removes.length === 1)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
    gate.release()
  })

  test('offline: no request, still unsubscribed and forgotten', async () => {
    await enrolled()
    onlineManager.setOnline(false)
    await signOutPush(retire(), 1000)
    expect(srv.removes).toEqual([])
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })

  test('a live subscription that is not this user\'s stays subscribed', async () => {
    pm.adopt('https://push.example/someone-else')
    await signOutPush(retire(), 1000)
    expect(pm.unsubscribed).toEqual([])
    expect(srv.removes).toEqual([])
  })

  test('only a pending enrolment with a hash: that subscription is unsubscribed', async () => {
    pm.adopt('https://push.example/pending')
    writePushState('u1', { pending: { opId: 'o', endpointHash: await endpointHash('https://push.example/pending'), startedAt: Date.now() } })
    await signOutPush(retire(), 1000)
    expect(pm.unsubscribed).toEqual(['https://push.example/pending'])
    expect(srv.removes).toEqual([])
    expect(state()).toEqual({})
  })

  test('an enrolment writing its state while the remove is in flight: its hash is returned and unsubscribed', async () => {
    await enrolled()
    const gate = deferred()
    srv.removeGate = gate.promise
    const op = signOutPush(retire(), 5000)
    await until(() => srv.removes.length === 1)
    const other = 'https://push.example/other-tab'
    const otherHash = await endpointHash(other)
    pm.adopt(other)
    writePushState('u1', { pending: { opId: 'o2', endpointHash: otherHash, startedAt: Date.now() } })
    gate.release()
    const hashes = await op
    expect(hashes).toEqual([await endpointHash('https://push.example/ep1'), otherHash])
    expect(state()).toEqual({})
    await signOutPushLocal('u1', hashes, noNewSession)
    expect(pm.unsubscribed).toContain(other)
  })

  test('completes while a locked enrolment awaits a POST that never answers', async () => {
    const gate = deferred()
    srv.addGate = gate.promise
    const op = turnOnPush(ctx, granted())
    await until(() => srv.adds.length === 1)
    await signOutPush(retire(), 300)
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
    gate.release()
    expect(await op).toBe('failed')
    expect(state()).toEqual({})
  })

  test('the API host moved to another origin: no request, local steps still run', async () => {
    await enrolled()
    window.econumoConfig = { ALLOW_CUSTOM_API: true }
    selfHosted(true)
    backendHost('https://other.example')
    await signOutPush(retire(), 1000)
    expect(srv.removes).toEqual([])
    expect(pm.current).toBeNull()
    expect(state()).toEqual({})
  })
})

describe('signOutPushLocal', () => {
  test('unsubscribes a subscription whose hash was passed, after the state was forgotten', async () => {
    const endpoint = await enrolled()
    const hashes = [await endpointHash(endpoint)]
    forgetPushState('u1')
    localStorage.removeItem('token')
    await signOutPushLocal('u1', hashes, noNewSession)
    expect(pm.unsubscribed).toEqual([endpoint])
    expect(srv.removes).toEqual([])
  })

  test('unsubscribes one matching the stored state and forgets it', async () => {
    const endpoint = await enrolled()
    localStorage.removeItem('token')
    await signOutPushLocal('u1', [], noNewSession)
    expect(pm.unsubscribed).toEqual([endpoint])
    expect(state()).toEqual({})
    expect(srv.removes).toEqual([])
  })

  test('leaves a foreign subscription', async () => {
    pm.adopt('https://push.example/foreign')
    await signOutPushLocal('u1', [await endpointHash('https://push.example/mine')], () => true)
    expect(pm.unsubscribed).toEqual([])
  })
})

describe('signOutPushDevice', () => {
  test('a session already ended: unsubscribes this user\'s subscription, closes notifications, forgets, sends nothing', async () => {
    const endpoint = await enrolled()
    notes = [{ close: vi.fn() }, { close: vi.fn() }]
    localStorage.removeItem('token')
    await signOutPushDevice('u1', noNewSession)
    expect(pm.unsubscribed).toEqual([endpoint])
    expect(notes.every((n) => n.close.mock.calls.length === 1)).toBe(true)
    expect(state()).toEqual({})
    expect(srv.removes).toEqual([])
  })

  test('a pending enrolment\'s subscription is unsubscribed too', async () => {
    pm.adopt('https://push.example/pending')
    writePushState('u1', { pending: { opId: 'o', endpointHash: await endpointHash('https://push.example/pending'), startedAt: Date.now() } })
    localStorage.removeItem('token')
    await signOutPushDevice('u1', noNewSession)
    expect(pm.unsubscribed).toEqual(['https://push.example/pending'])
    expect(state()).toEqual({})
  })

  test('leaves a foreign subscription and another user\'s state', async () => {
    pm.adopt('https://push.example/foreign')
    writePushState('u9', { remembered: { deviceId: 'd9', endpointHash: await endpointHash('https://push.example/foreign') } })
    await signOutPushDevice('u1', noNewSession)
    expect(pm.unsubscribed).toEqual([])
    expect(readPushState('u9').remembered?.deviceId).toBe('d9')
  })

  test('without push APIs: resolves and still forgets the state', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    removeBrowser()
    localStorage.removeItem('token')
    await expect(signOutPushDevice('u1', noNewSession)).resolves.toBeUndefined()
    expect(state()).toEqual({})
  })
})

describe('fetchPushChannel', () => {
  test('a webpush entry', async () => {
    const read = await fetchPushChannel({ token: 't1' })
    expect(read).toEqual({ ok: true, channel: expect.objectContaining({ provider: 'webpush', publicKey: KEY1 }) })
  })

  test('settings without a webpush entry', async () => {
    srv.noChannel = true
    expect(await fetchPushChannel({ token: 't1' })).toEqual({ ok: true, channel: null })
  })

  test('a network error', async () => {
    server.use(http.get('*/api/v1/notification/get-settings', () => HttpResponse.error()))
    expect(await fetchPushChannel({ token: 't1' })).toEqual({ ok: false })
  })

  test('a guard refusal sends nothing', async () => {
    expect(await fetchPushChannel({ token: 'stale' })).toEqual({ ok: false })
    expect(srv.settingsReads).toBe(0)
  })
})

test('a secure page with Web Locks but no PushManager: every function resolves, no request', async () => {
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' }, pending: { opId: 'o', endpointHash: 'h', startedAt: Date.now() }, pendingRemoval: 'd0' })
  delete (window as unknown as Record<string, unknown>).PushManager
  expect('locks' in navigator).toBe(true)
  await expect(turnOnPush(ctx, granted())).resolves.toBe('failed')
  await expect(turnOffPush(ctx)).resolves.toBeUndefined()
  await expect(repairPush(ctx)).resolves.toBeUndefined()
  expect(srv.settingsReads).toBe(0)
  expect(srv.adds).toEqual([])
  expect(srv.removes).toEqual([])
})

test('plain HTTP: every function resolves without push APIs', async () => {
  writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' }, pending: { opId: 'o', endpointHash: 'h', startedAt: Date.now() } })
  removeBrowser()
  define(window, 'isSecureContext', false)
  try {
    await expect(turnOnPush(ctx, granted())).resolves.toBe('failed')
    await expect(turnOffPush(ctx)).resolves.toBeUndefined()
    await expect(repairPush(ctx)).resolves.toBeUndefined()
    await expect(signOutPush(retire(), 200)).resolves.toEqual(['h'])
    await expect(signOutPushLocal('u1', ['h'], noNewSession)).resolves.toBeUndefined()
    expect(state()).toEqual({})
  } finally {
    define(window, 'isSecureContext', true)
  }
})

describe('a sign-in landing during the sign-out\'s local push steps', () => {
  const signIn = () => localStorage.setItem('token', 't2')

  test('signOutPushLocal leaves the new session\'s subscription and state alone', async () => {
    const endpoint = await enrolled()
    localStorage.removeItem('token')
    const op = signOutPushLocal('u1', [await endpointHash(endpoint)], noNewSession)
    signIn()
    await op
    expect(pm.unsubscribed).toEqual([])
    expect(state().remembered?.deviceId).toBe('d1')
  })

  test('signOutPushDevice leaves the subscription, the state and the notifications alone', async () => {
    await enrolled()
    notes = [{ close: vi.fn() }]
    localStorage.removeItem('token')
    const op = signOutPushDevice('u1', noNewSession)
    signIn()
    await op
    expect(pm.unsubscribed).toEqual([])
    expect(state().remembered?.deviceId).toBe('d1')
    expect(notes[0].close).not.toHaveBeenCalled()
  })

  test('signOutPush\'s local steps and its forget stop once a session is back', async () => {
    await enrolled()
    notes = [{ close: vi.fn() }]
    const op = signOutPush(retire(), 1000)
    signIn()
    await op
    expect(pm.unsubscribed).toEqual([])
    expect(state().remembered?.deviceId).toBe('d1')
    expect(notes[0].close).not.toHaveBeenCalled()
  })

  test('turnOffPush still unsubscribes while signed in', async () => {
    const endpoint = await enrolled()
    await turnOffPush(ctx)
    expect(pm.unsubscribed).toEqual([endpoint])
    expect(state().remembered).toBeUndefined()
  })
})
