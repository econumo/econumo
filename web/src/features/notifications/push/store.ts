export interface RememberedDevice {
  deviceId: string
  endpointHash: string
}

export interface PendingEnrollment {
  opId: string
  /** absent until subscribe() returned */
  endpointHash?: string
  replaces?: string
  startedAt: number
}

export interface PushState {
  remembered?: RememberedDevice
  pending?: PendingEnrollment
  pendingRemoval?: string
}

const OFFERED_KEY = 'econumo.push.offered'

// The page origin, not the API host: a push subscription belongs to the origin that registered the
// worker, so the state must not move when a custom API host is set or cleared.
function key(userId: string): string {
  return `econumo.push.${window.location.origin}.${userId}`
}

const isStr = (v: unknown): v is string => typeof v === 'string'
const isObj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

function validated(raw: unknown): PushState {
  if (!isObj(raw)) {
    return {}
  }
  const out: PushState = {}
  const { remembered, pending, pendingRemoval } = raw
  if (isObj(remembered) && isStr(remembered.deviceId) && isStr(remembered.endpointHash)) {
    out.remembered = { deviceId: remembered.deviceId, endpointHash: remembered.endpointHash }
  }
  if (
    isObj(pending) && isStr(pending.opId) && typeof pending.startedAt === 'number' && Number.isFinite(pending.startedAt)
    && (pending.endpointHash === undefined || isStr(pending.endpointHash))
    && (pending.replaces === undefined || isStr(pending.replaces))
  ) {
    out.pending = { opId: pending.opId, startedAt: pending.startedAt }
    if (pending.endpointHash !== undefined) out.pending.endpointHash = pending.endpointHash as string
    if (pending.replaces !== undefined) out.pending.replaces = pending.replaces as string
  }
  if (isStr(pendingRemoval)) {
    out.pendingRemoval = pendingRemoval
  }
  return out
}

export function readPushState(userId: string): PushState {
  try {
    return validated(JSON.parse(localStorage.getItem(key(userId)) ?? '{}'))
  } catch {
    return {}
  }
}

export function writePushState(userId: string, s: PushState): void {
  try {
    localStorage.setItem(key(userId), JSON.stringify(s))
  } catch {
    // storage full or blocked: the state only helps a later repair
  }
}

export function forgetPushState(userId: string): void {
  try {
    localStorage.removeItem(key(userId))
  } catch {
    // nothing stored that could be read back anyway
  }
}

export function isPushOffered(): boolean {
  try {
    return localStorage.getItem(OFFERED_KEY) === '1'
  } catch {
    return false
  }
}

export function markPushOffered(): void {
  try {
    localStorage.setItem(OFFERED_KEY, '1')
  } catch {
    // the offer is shown again next time
  }
}

export async function endpointHash(endpoint: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(endpoint))
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('')
}
