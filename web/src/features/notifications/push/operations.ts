import { isAxiosError, isCancel } from 'axios'
import { onlineManager } from '@tanstack/react-query'
import { v7 as uuidv7 } from 'uuid'
import { addChannelDevice, getPushSettings, removeChannelDevice, removeChannelDeviceRetired, type PushAuth } from '@/api/notification'
import type { AddChannelDeviceResult, WebPushChannelDto } from '@/api/dto/notification'
import { getToken } from '@/lib/storage'
import { noNewSession, type RetiredSession } from '@/lib/retiredSession'
import { channelOf } from '../queries'
import { deviceLabel } from './label'
import { endpointHash, forgetPushState, readPushState, writePushState, type PushState } from './store'
import { pushSupport, workerSupportsPush } from './support'

export interface PushContext {
  userId: string
  token: string
}

/** 'service': the browser's push service refused the subscription, so trying again changes nothing until the browser is set up */
export type TurnOnResult = 'on' | 'denied' | 'dismissed' | 'failed' | 'service'

export type PushChannelRead = { ok: true; channel: WebPushChannelDto | null } | { ok: false }

const LOCK = 'econumo-push'
const PENDING_TTL_MS = 60 * 60 * 1000

/** 'error': the answer never arrived or may change on a retry, so the pending enrolment is kept for a replay */
type EnrollOutcome = 'on' | 'failed' | 'error' | 'service'

interface Attempt {
  opId: string
  sub: PushSubscription
  hash: string
  key: string
}

export class PushOperationFailed extends Error {
  constructor() {
    super('push operation failed')
    this.name = 'PushOperationFailed'
  }
}

/** The server refused the enrolment itself: a replay of the same request gets the same answer. */
function refused(e: unknown): boolean {
  const status = isAxiosError(e) ? e.response?.status : undefined
  return status !== undefined && status >= 400 && status < 500 && status !== 408 && status !== 429
}

function current(ctx: PushContext): boolean {
  return getToken() === ctx.token && pushSupport() === 'supported'
}

function hasLocks(): boolean {
  return typeof navigator !== 'undefined' && 'locks' in navigator && !!navigator.locks
}

function usable(): boolean {
  return hasLocks() && pushSupport() === 'supported'
}

function withLock<T>(fn: () => Promise<T>): Promise<T> {
  return navigator.locks.request(LOCK, fn)
}

function toB64url(buf: ArrayBuffer | null | undefined): string {
  if (!buf) {
    return ''
  }
  let s = ''
  for (const b of new Uint8Array(buf)) {
    s += String.fromCharCode(b)
  }
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function fromB64url(s: string): Uint8Array<ArrayBuffer> {
  const b64 = s.replace(/-/g, '+').replace(/_/g, '/')
  const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4))
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) {
    out[i] = bin.charCodeAt(i)
  }
  return out
}

const sameKey = (a: string, b: string) => a.replace(/=+$/, '') === b.replace(/=+$/, '')

async function registration(): Promise<ServiceWorkerRegistration | undefined> {
  try {
    return await navigator.serviceWorker?.getRegistration()
  } catch {
    return undefined
  }
}

async function liveSubscription(): Promise<PushSubscription | null> {
  try {
    return (await (await registration())?.pushManager?.getSubscription()) ?? null
  } catch {
    return null
  }
}

async function unsubscribe(sub: PushSubscription | null | undefined): Promise<void> {
  try {
    await sub?.unsubscribe()
  } catch {
    // the browser keeps it: the server's row for it is not sent to once its session or device goes
  }
}

async function unsubscribeHash(hash: string | undefined): Promise<void> {
  if (!hash) {
    return
  }
  const sub = await liveSubscription()
  if (sub && (await endpointHash(sub.endpoint)) === hash) {
    await unsubscribe(sub)
  }
}

// `stillValid` is rechecked after every await: the subscription is the browser's, shared by whoever signs in next.
async function unsubscribeIfOwned(userId: string, extra: string[], stillValid: () => boolean): Promise<void> {
  const sub = await liveSubscription()
  if (!sub || !stillValid()) {
    return
  }
  const hash = await endpointHash(sub.endpoint)
  if (!stillValid()) {
    return
  }
  const s = readPushState(userId)
  const owned = [...extra, s.remembered?.endpointHash, s.pending?.endpointHash]
  if (owned.includes(hash)) {
    await unsubscribe(sub)
  }
}

function update(userId: string, change: (s: PushState) => PushState): void {
  writePushState(userId, change(readPushState(userId)))
}

function withoutPending({ pending: _, ...rest }: PushState): PushState {
  return rest
}

function ownsPending(userId: string, opId: string): boolean {
  return readPushState(userId).pending?.opId === opId
}

export async function fetchPushChannel(auth: PushAuth): Promise<PushChannelRead> {
  try {
    return { ok: true, channel: channelOf(await getPushSettings(auth), 'webpush') ?? null }
  } catch {
    return { ok: false }
  }
}

async function postAttempt(ctx: PushContext, a: Attempt, replaces: string | undefined): Promise<AddChannelDeviceResult> {
  const keys = a.sub.toJSON().keys
  if (!keys?.p256dh || !keys.auth) {
    throw new PushOperationFailed()
  }
  return addChannelDevice({ token: ctx.token }, {
    provider: 'webpush',
    publicKey: a.key,
    subscription: { endpoint: a.sub.endpoint, keys: { p256dh: keys.p256dh, auth: keys.auth } },
    label: deviceLabel(navigator.userAgent, navigator.platform),
    ...(replaces ? { replaces } : {}),
  })
}

/**
 * Subscribes afresh for one attempt. The pending is written before subscribe() so a sign-out or Turn
 * off running meanwhile can tell this enrolment's subscription from any other.
 */
async function subscribeAttempt(ctx: PushContext, key: string, replaces: string | undefined): Promise<Attempt | 'service' | null> {
  const reg = await registration()
  if (!reg?.pushManager || !current(ctx)) {
    return null
  }
  await unsubscribe(await reg.pushManager.getSubscription().catch(() => null))
  if (!current(ctx)) {
    return null
  }
  let applicationServerKey: Uint8Array<ArrayBuffer>
  try {
    applicationServerKey = fromB64url(key)
  } catch {
    return null
  }
  const opId = uuidv7()
  update(ctx.userId, (s) => ({ ...s, pending: { opId, startedAt: Date.now(), ...(replaces ? { replaces } : {}) } }))
  let sub: PushSubscription
  try {
    sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey })
  } catch (e) {
    if (ownsPending(ctx.userId, opId)) {
      update(ctx.userId, withoutPending)
    }
    return current(ctx) && pushServiceRefused(e) ? 'service' : null
  }
  const hash = await endpointHash(sub.endpoint)
  const s = readPushState(ctx.userId)
  if (s.pending?.opId !== opId || !current(ctx)) {
    await unsubscribe(sub)
    return null
  }
  writePushState(ctx.userId, { ...s, pending: { ...s.pending, endpointHash: hash } })
  return { opId, sub, hash, key }
}

// Chromium (Brave with its push messaging off included) answers "Registration failed - push service
// error" or "... push service not available"; other AbortErrors (no worker, storage) are not this.
function pushServiceRefused(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError' && /push service/i.test(e.message)
}

async function dropAttempt(ctx: PushContext, a: Attempt): Promise<void> {
  await unsubscribeHash(a.hash)
  if (ownsPending(ctx.userId, a.opId)) {
    update(ctx.userId, withoutPending)
  }
}

/**
 * One enrolment with at most one retry per answer that asks for one. `resubscribe` false (Turn off)
 * settles keyChanged and taken without creating a new subscription.
 */
async function enrollInner(
  ctx: PushContext,
  channel: WebPushChannelDto | null,
  replaces: string | undefined,
  resubscribe: boolean,
  first?: Attempt,
): Promise<EnrollOutcome> {
  let key = channel?.publicKey ?? ''
  let keyRetried = false
  let takenRetried = false
  let attempt = first ?? null
  for (;;) {
    if (!attempt) {
      if (!channel?.available || !key) {
        return 'failed'
      }
      const subscribed = await subscribeAttempt(ctx, key, replaces)
      if (subscribed === 'service') {
        return 'service'
      }
      if (!subscribed) {
        return 'failed'
      }
      attempt = subscribed
    }
    const a: Attempt = attempt
    attempt = null
    let answer: AddChannelDeviceResult
    try {
      answer = await postAttempt(ctx, a, replaces)
    } catch (e) {
      if (!current(ctx) || isCancel(e) || !ownsPending(ctx.userId, a.opId)) {
        await unsubscribeHash(a.hash)
        return 'failed'
      }
      if (e instanceof PushOperationFailed || refused(e)) {
        await dropAttempt(ctx, a)
        return 'failed'
      }
      return 'error'
    }
    if (!current(ctx) || !ownsPending(ctx.userId, a.opId)) {
      await unsubscribeHash(a.hash)
      return 'failed'
    }
    const s = readPushState(ctx.userId)
    if (answer.result === 'ok') {
      if (answer.device.id === s.pendingRemoval) {
        await dropAttempt(ctx, a)
        return 'failed'
      }
      writePushState(ctx.userId, { ...withoutPending(s), remembered: { deviceId: answer.device.id, endpointHash: a.hash } })
      return 'on'
    }
    if (answer.result === 'replacedGone') {
      await unsubscribeIfOwned(ctx.userId, [], () => current(ctx))
      if (!current(ctx)) {
        return 'failed'
      }
      const { remembered: _, ...rest } = withoutPending(readPushState(ctx.userId))
      writePushState(ctx.userId, rest)
      return 'failed'
    }
    const retried = answer.result === 'keyChanged' ? keyRetried : takenRetried
    if (retried || !resubscribe) {
      await dropAttempt(ctx, a)
      return 'failed'
    }
    if (answer.result === 'keyChanged') {
      keyRetried = true
      const fresh = await fetchPushChannel({ token: ctx.token })
      if (!current(ctx) || !ownsPending(ctx.userId, a.opId)) {
        await unsubscribeHash(a.hash)
        return 'failed'
      }
      if (!fresh.ok) {
        return 'error'
      }
      channel = fresh.channel
      key = channel?.publicKey ?? ''
      if (!channel?.available || !key) {
        await dropAttempt(ctx, a)
        return 'failed'
      }
    } else {
      takenRetried = true
    }
  }
}

/**
 * Replays a pending enrolment whose subscription is still live and under an hour old, with the key
 * that subscription was made with, while push is offered; drops any other pending. 'none' when nothing was pending.
 */
async function finishPending(ctx: PushContext, channel: WebPushChannelDto | null, resubscribe: boolean): Promise<EnrollOutcome | 'none'> {
  const p = readPushState(ctx.userId).pending
  if (!p) {
    return 'none'
  }
  const sub = await liveSubscription()
  const liveHash = sub ? await endpointHash(sub.endpoint) : undefined
  if (!current(ctx) || !ownsPending(ctx.userId, p.opId)) {
    return 'failed'
  }
  const matches = !!p.endpointHash && liveHash === p.endpointHash
  if (sub && matches && channel?.available && Date.now() - p.startedAt < PENDING_TTL_MS) {
    const key = toB64url(sub.options.applicationServerKey)
    if (!key) {
      await dropAttempt(ctx, { opId: p.opId, sub, hash: p.endpointHash!, key })
      return 'failed'
    }
    return enrollInner(ctx, channel, p.replaces, resubscribe, { opId: p.opId, sub, hash: p.endpointHash!, key })
  }
  if (matches) {
    await unsubscribe(sub)
  }
  if (ownsPending(ctx.userId, p.opId)) {
    update(ctx.userId, withoutPending)
  }
  return 'failed'
}

async function mayEnrollSilently(ctx: PushContext, channel: WebPushChannelDto | null): Promise<boolean> {
  if (!channel?.available || !channel.publicKey || window.Notification?.permission !== 'granted') {
    return false
  }
  return (await workerSupportsPush()) && current(ctx)
}

export async function turnOnPush(ctx: PushContext, permission: Promise<NotificationPermission>): Promise<TurnOnResult> {
  if (!usable()) {
    permission.catch(() => {})
    return 'failed'
  }
  let granted: NotificationPermission
  try {
    granted = await permission
  } catch {
    return 'dismissed'
  }
  if (granted !== 'granted') {
    return granted === 'denied' ? 'denied' : 'dismissed'
  }
  try {
    return await withLock(async (): Promise<TurnOnResult> => {
      if (!current(ctx) || !(await workerSupportsPush()) || !current(ctx)) {
        return 'failed'
      }
      const fresh = await fetchPushChannel({ token: ctx.token })
      if (!fresh.ok || !current(ctx) || !fresh.channel?.available || !fresh.channel.publicKey) {
        return 'failed'
      }
      // A Turn off whose removal failed comes first: the server can answer the new enrolment with
      // that same device, which would then be dropped as the one being removed.
      const removal = readPushState(ctx.userId)
      if (removal.pendingRemoval) {
        await unsubscribeHash(removal.remembered?.deviceId === removal.pendingRemoval ? removal.remembered.endpointHash : undefined)
        if (!current(ctx) || !(await removeDevice(ctx, removal.pendingRemoval)) || !current(ctx)) {
          return 'failed'
        }
      }
      const s = readPushState(ctx.userId)
      let replaces: string | undefined
      if (s.remembered) {
        const listed = fresh.channel.devices.some((d) => d.id === s.remembered!.deviceId)
        if (listed && s.remembered.deviceId !== s.pendingRemoval) {
          replaces = s.remembered.deviceId
        } else {
          const { remembered: _, ...rest } = s
          writePushState(ctx.userId, rest)
        }
      }
      const outcome = await enrollInner(ctx, fresh.channel, replaces, true)
      return outcome === 'on' || outcome === 'service' ? outcome : 'failed'
    })
  } catch {
    return 'failed'
  }
}

async function removeDevice(ctx: PushContext, deviceId: string): Promise<boolean> {
  try {
    await removeChannelDevice({ token: ctx.token }, { provider: 'webpush', deviceId })
  } catch {
    return false
  }
  update(ctx.userId, ({ remembered, pendingRemoval, ...rest }) => ({
    ...rest,
    ...(remembered && remembered.deviceId !== deviceId ? { remembered } : {}),
    ...(pendingRemoval && pendingRemoval !== deviceId ? { pendingRemoval } : {}),
  }))
  return true
}

/** Rejects with PushOperationFailed when the device could not be removed; a retry is left to repairPush. */
export async function turnOffPush(ctx: PushContext): Promise<void> {
  if (!usable()) {
    return
  }
  const ok = await withLock(async () => {
    const fresh = await fetchPushChannel({ token: ctx.token })
    if (!fresh.ok || !current(ctx)) {
      return false
    }
    if ((await finishPending(ctx, fresh.channel, false)) === 'error' || !current(ctx)) {
      return false
    }
    const earlier = readPushState(ctx.userId).pendingRemoval
    if (earlier && earlier !== readPushState(ctx.userId).remembered?.deviceId && !(await removeDevice(ctx, earlier))) {
      return false
    }
    const s = readPushState(ctx.userId)
    const deviceId = s.remembered?.deviceId ?? s.pendingRemoval
    if (!deviceId || !current(ctx)) {
      return !deviceId
    }
    writePushState(ctx.userId, { ...s, pendingRemoval: deviceId })
    await unsubscribeIfOwned(ctx.userId, [], () => current(ctx))
    if (!current(ctx)) {
      return false
    }
    return removeDevice(ctx, deviceId)
  }).catch(() => false)
  if (!ok) {
    throw new PushOperationFailed()
  }
}

export async function repairPush(ctx: PushContext): Promise<void> {
  if (!usable()) {
    return
  }
  try {
    await withLock(async () => {
      const initial = readPushState(ctx.userId)
      if (!initial.remembered && !initial.pending && !initial.pendingRemoval) {
        return
      }
      let fresh = await fetchPushChannel({ token: ctx.token })
      if (!fresh.ok || !current(ctx)) {
        return
      }
      if (initial.pendingRemoval) {
        // that device is never re-enrolled or adopted, so nothing else runs until its removal lands
        await unsubscribeHash(initial.remembered?.deviceId === initial.pendingRemoval ? initial.remembered.endpointHash : undefined)
        if (!current(ctx) || !(await removeDevice(ctx, initial.pendingRemoval)) || !current(ctx)) {
          return
        }
      }
      if (readPushState(ctx.userId).pending) {
        const silent = await mayEnrollSilently(ctx, fresh.channel)
        if (!current(ctx)) {
          return
        }
        const outcome = await finishPending(ctx, fresh.channel, silent)
        if ((outcome !== 'failed' && outcome !== 'service') || !current(ctx)) {
          // a replay that adopted a device or kept its pending is settled for now; a later repair
          // reads the settings it changed
          return
        }
        fresh = await fetchPushChannel({ token: ctx.token })
        if (!fresh.ok || !current(ctx)) {
          return
        }
      }
      const s = readPushState(ctx.userId)
      if (!s.remembered) {
        return
      }
      const channel = fresh.channel
      const device = channel?.devices.find((d) => d.id === s.remembered!.deviceId)
      const sub = await liveSubscription()
      const liveHash = sub ? await endpointHash(sub.endpoint) : undefined
      if (!current(ctx)) {
        return
      }
      if (!device) {
        if (liveHash === s.remembered.endpointHash) {
          await unsubscribe(sub)
        }
        update(ctx.userId, ({ remembered: _, ...rest }) => rest)
        return
      }
      const healthy = device.state === 'active' && device.thisSession && !!sub
        && liveHash === s.remembered.endpointHash
        && !!channel?.publicKey && sameKey(toB64url(sub.options.applicationServerKey), channel.publicKey)
      if (healthy || !(await mayEnrollSilently(ctx, channel))) {
        return
      }
      await enrollInner(ctx, channel, device.id, true)
    })
  } catch {
    // repair runs again on the next app start or Settings visit
  }
}

async function closeNotifications(stillValid: () => boolean): Promise<void> {
  try {
    const notes = await (await registration())?.getNotifications()
    if (!stillValid()) {
      return
    }
    for (const n of notes ?? []) {
      n.close()
    }
  } catch {
    // nothing shown, or no worker
  }
}

/**
 * Explicit sign-out, right after the session was retired. Never takes the push lock: an operation
 * awaiting a hung request must not hold a sign-out. Returns the hashes the second, local pass also
 * matches. Its local steps stop once a new session is stored: the subscription is then that one's.
 */
export async function signOutPush(retired: RetiredSession & { userId: string }, boundMs = 3000): Promise<string[]> {
  const userId = retired.userId
  const s = readPushState(userId)
  const hashesOf = (st: PushState) => [st.remembered?.endpointHash, st.pending?.endpointHash].filter((h): h is string => !!h)
  const hashes = [...new Set(hashesOf(s))]
  const remove = async () => {
    if (!s.remembered || !onlineManager.isOnline()) {
      return
    }
    try {
      await removeChannelDeviceRetired(retired, s.remembered.deviceId)
    } catch {
      // the server stops sending to it once this session ends
    }
  }
  const local = async () => {
    try {
      await unsubscribeIfOwned(userId, hashes, noNewSession)
    } catch {
      // the second pass tries again
    }
  }
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    await Promise.race([
      Promise.allSettled([remove(), local(), closeNotifications(noNewSession)]),
      new Promise((resolve) => {
        timer = setTimeout(resolve, boundMs)
      }),
    ])
  } finally {
    clearTimeout(timer)
    // an enrolment in another tab may have written its record since the first read
    for (const h of hashesOf(readPushState(userId))) {
      if (!hashes.includes(h)) {
        hashes.push(h)
      }
    }
    if (noNewSession()) {
      forgetPushState(userId)
    }
  }
  return hashes
}

/** After the token is gone: catches an enrolment from another tab that finished during the sign-out. */
export async function signOutPushLocal(userId: string, hashes: string[], stillValid: () => boolean): Promise<void> {
  try {
    await unsubscribeIfOwned(userId, hashes, stillValid)
  } catch {
    // nothing more can be done without push APIs
  }
  if (stillValid()) {
    forgetPushState(userId)
  }
}

/** A session the server already ended (the data was deleted): no request can be sent, so only this device is cleared. */
export async function signOutPushDevice(userId: string, stillValid: () => boolean): Promise<void> {
  await Promise.allSettled([signOutPushLocal(userId, [], stillValid), closeNotifications(stillValid)])
}
