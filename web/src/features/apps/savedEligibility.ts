import type { AppDto, AppPermission } from '@/api/dto/apps'
import { appsAvailable, isAppInstallByAddressEnabled, isAppsAllowHttpEnabled } from '@/lib/config'
import { appApproval, appGranted, appOffline, appPermissions } from './appFields'
import { authorityOf, readRepair, readStop, type AuthorityEntry, type AuthorityFields, type StopValue } from './appKeys'
import type { SavedRecord } from './savedStore'
import { sessionHashNow } from './sessionHash'

const DAY_MS = 86_400_000
export const SAVED_MAX_AGE_MS = 30 * DAY_MS
export const OFFLINE_CONFIRM_MAX_MS = 7 * DAY_MS

export interface KeysNow {
  sessionHash: string | null
  stop: StopValue | null
  repair: string | null
}

export function keysNow(appId: string): KeysNow {
  return { sessionHash: sessionHashNow(), stop: readStop(appId), repair: readRepair(appId) }
}

export function recordCurrent(r: SavedRecord, k: KeysNow): boolean {
  return (
    k.sessionHash !== null &&
    k.stop !== null &&
    k.repair !== null &&
    r.session === k.sessionHash &&
    r.stop === k.stop.id &&
    r.repair === k.repair &&
    !r.suspect
  )
}

// A time in the future proves nothing: the clock was set back, or a wrong one wrote it.
export function withinAge(r: Pick<SavedRecord, 'confirmedAt' | 'savedAt'>, now: number): boolean {
  return r.confirmedAt <= now && now - r.confirmedAt <= OFFLINE_CONFIRM_MAX_MS && r.savedAt <= now && now - r.savedAt <= SAVED_MAX_AGE_MS
}

export function offlineEndsAt(r: Pick<SavedRecord, 'confirmedAt' | 'savedAt'>): number {
  return Math.min(r.confirmedAt + OFFLINE_CONFIRM_MAX_MS, r.savedAt + SAVED_MAX_AGE_MS)
}

type Prefix = [bytes: number[], bits: number]

function inPrefix(ip: number[], [bytes, bits]: Prefix): boolean {
  if (bytes.length !== ip.length) {
    return false
  }
  for (let i = 0; i < bits; i += 8) {
    const take = Math.min(8, bits - i)
    const mask = (0xff << (8 - take)) & 0xff
    if ((ip[i / 8] & mask) !== (bytes[i / 8] & mask)) {
      return false
    }
  }
  return true
}

const v6 = (...groups: number[]): number[] => groups.flatMap((g) => [g >> 8, g & 0xff]).concat(Array(16 - groups.length * 2).fill(0))

// internal/shared/netaddr: not global unicast, private, or one of ReservedPrefixes.
const NOT_PUBLIC: Prefix[] = [
  [[127, 0, 0, 0], 8],
  [[224, 0, 0, 0], 4],
  [[169, 254, 0, 0], 16],
  [[255, 255, 255, 255], 32],
  [[10, 0, 0, 0], 8],
  [[172, 16, 0, 0], 12],
  [[192, 168, 0, 0], 16],
  [[0, 0, 0, 0], 8],
  [[100, 64, 0, 0], 10],
  [[192, 0, 0, 0], 24],
  [[198, 18, 0, 0], 15],
  [[240, 0, 0, 0], 4],
  [v6(), 128],
  [v6(0, 0, 0, 0, 0, 0, 0, 1), 128],
  [v6(0xff00), 8],
  [v6(0xfe80), 10],
  [v6(0xfc00), 7],
  [v6(0x64, 0xff9b), 96],
  [v6(0x64, 0xff9b, 1), 48],
  [v6(0xfec0), 10],
  [v6(), 96],
  [v6(0x2002), 16],
  [v6(0x2001, 0), 32],
]

function parseIPv4(host: string): number[] | null {
  const parts = host.split('.')
  if (parts.length !== 4 || !parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)) {
    return null
  }
  return parts.map(Number)
}

function parseIPv6(host: string): number[] | null {
  let text = host
  const last = text.slice(text.lastIndexOf(':') + 1)
  if (last.includes('.')) {
    const v4 = parseIPv4(last)
    if (v4 === null) {
      return null
    }
    const hex = (hi: number, lo: number) => ((hi << 8) | lo).toString(16)
    text = text.slice(0, text.length - last.length) + hex(v4[0], v4[1]) + ':' + hex(v4[2], v4[3])
  }
  const halves = text.split('::')
  if (halves.length > 2) {
    return null
  }
  const groups = (s: string) => (s === '' ? [] : s.split(':'))
  const head = groups(halves[0])
  const rest = halves.length === 2 ? groups(halves[1]) : []
  const fill = halves.length === 2 ? 8 - head.length - rest.length : 0
  if (fill < 0 || head.length + fill + rest.length !== 8) {
    return null
  }
  const all = [...head, ...Array<string>(fill).fill('0'), ...rest]
  if (!all.every((g) => /^[0-9a-f]{1,4}$/i.test(g))) {
    return null
  }
  return all.flatMap((g) => [parseInt(g, 16) >> 8, parseInt(g, 16) & 0xff])
}

function unmap(ip: number[]): number[] {
  return ip.length === 16 && ip.slice(0, 10).every((b) => b === 0) && ip[10] === 0xff && ip[11] === 0xff ? ip.slice(12) : ip
}

// The WHATWG rule that sends a name to the IPv4 parser; the URL parser applies it already, this
// covers a runtime that does not.
function endsInANumber(host: string): boolean {
  const trimmed = host.endsWith('.') ? host.slice(0, -1) : host
  const last = trimmed.slice(trimmed.lastIndexOf('.') + 1)
  if (last.startsWith('0x')) {
    return /^[0-9a-f]*$/.test(last.slice(2))
  }
  return /^\d+$/.test(last)
}

// The client mirror of model.AppOriginNeedsHTTPAllowance.
export function originNeedsHttpAllowance(origin: string): boolean {
  let u: URL
  try {
    u = new URL(origin)
  } catch {
    return true
  }
  if (u.protocol !== 'https:') {
    return true
  }
  const host = u.hostname.toLowerCase()
  if (host === 'localhost' || host.endsWith('.localhost')) {
    return true
  }
  const ip = host.startsWith('[') ? parseIPv6(host.slice(1, -1)) : parseIPv4(host)
  if (ip === null) {
    return host.startsWith('[') || endsInANumber(host)
  }
  const addr = unmap(ip)
  return NOT_PUBLIC.some((p) => inPrefix(addr, p))
}

// The server's rule for an app that is neither listed as inert nor left out by its manifest.
export function allowedHere(e: { origin: string; isGlobal: boolean; notForServer: boolean }): boolean {
  if (!appsAvailable() || e.notForServer) {
    return false
  }
  if (e.isGlobal) {
    return true
  }
  return isAppInstallByAddressEnabled() && (isAppsAllowHttpEnabled() || !originNeedsHttpAllowance(e.origin))
}

export function entryOf(app: AppDto): AuthorityEntry {
  return {
    origin: app.origin,
    approval: appApproval(app),
    permissions: appPermissions(app),
    granted: appGranted(app),
    offline: appOffline(app),
    installed: app.isInstalled,
    approved: app.isApproved,
    allowed: allowedHere(app),
  }
}

export function offlineOpenable(r: SavedRecord | null, ctx: { now: number; locked: boolean; keys: KeysNow }): boolean {
  return r !== null && !ctx.locked && r.offline && recordCurrent(r, ctx.keys) && withinAge(r, ctx.now) && allowedHere(r.launcher)
}

export function authorityOfRecord(r: SavedRecord): AuthorityFields {
  const allowed = allowedHere(r.launcher)
  return {
    ...authorityOf({ origin: r.origin, approval: r.approval, permissions: r.permissions, granted: r.granted, offline: r.offline, installed: true, approved: true, allowed }),
    revoked: false,
  }
}

function sameSet(a: readonly AppPermission[], b: readonly AppPermission[]): boolean {
  const x = new Set(a)
  const y = new Set(b)
  return x.size === y.size && [...x].every((p) => y.has(p))
}

export function matchesEntry(r: SavedRecord, e: AppDto): boolean {
  return (
    e.isInstalled &&
    e.isApproved &&
    r.approval !== '' &&
    appApproval(e) === r.approval &&
    e.origin === r.origin &&
    allowedHere(e) &&
    sameSet(appPermissions(e), r.permissions) &&
    sameSet(appGranted(e), r.granted) &&
    r.offline &&
    appOffline(e)
  )
}

export function recordAsApp(r: SavedRecord): AppDto {
  return {
    id: r.appId,
    name: r.launcher.name,
    description: '',
    logo: r.launcher.logo,
    icon: r.launcher.icon,
    origin: r.origin,
    page: r.launcher.page,
    website: '',
    permissions: [...r.permissions],
    granted: [...r.granted],
    launcherText: '',
    isGlobal: r.launcher.isGlobal,
    isInstalled: true,
    isApproved: true,
    approvedByOperator: false,
    notForServer: r.launcher.notForServer,
    notificationSettings: { send: false, dot: false, status: false },
    hasNotifications: false,
    offline: r.offline,
    deletesData: false,
    approval: r.approval,
  }
}
