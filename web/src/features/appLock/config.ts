import { getSessionUserId, getToken } from '@/lib/storage'
import { APP_LOCK_ATTEMPTS_KEY, APP_LOCK_CONFIG_KEY, appLockAttemptsKey, appLockConfigKey } from './keys'

export type SecretKind = 'pin' | 'pattern'

// length: the PIN's digits or the pattern's nodes, so the lock screen can
// show the right number of dots and the hash input never has to be read.
export interface SecretHash {
  kind: SecretKind
  salt: string
  hash: string
  iterations: number
  length: number
}

export interface AppLockConfig {
  v: 1
  userId: string
  secret: SecretHash
  lockAfterMs: number
}

export interface AppLockAttempts {
  failedAttempts: number
  lockedUntil: number | null
}

export const LOCK_AFTER_OPTIONS = [0, 60_000, 300_000, 900_000] as const
export const DEFAULT_LOCK_AFTER_MS = 60_000
export const MAX_FAILED_ATTEMPTS = 10
export const MAX_LOCKOUT_MS = 15 * 60_000

const NO_ATTEMPTS: AppLockAttempts = { failedAttempts: 0, lockedUntil: null }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value !== ''
}

interface LockKeys {
  config: string
  attempts: string
}

// null: a session from before the user id was kept. It reads the device lock,
// so it fails closed until its user is known and the lock moves to them.
function keysOf(userId: string | null): LockKeys {
  return userId === null
    ? { config: APP_LOCK_CONFIG_KEY, attempts: APP_LOCK_ATTEMPTS_KEY }
    : { config: appLockConfigKey(userId), attempts: appLockAttemptsKey(userId) }
}

function currentKeys(): LockKeys | null {
  return getToken() === null ? null : keysOf(getSessionUserId())
}

// The key whose changes in another tab change this tab's lock.
export function isCurrentConfigKey(key: string | null): boolean {
  return key !== null && key === currentKeys()?.config
}

function parse(key: string | undefined): unknown {
  if (key === undefined) {
    return null
  }
  const raw = localStorage.getItem(key)
  if (raw === null) {
    return null
  }
  try {
    return JSON.parse(raw)
  } catch {
    return null
  }
}

const MAX_LENGTH: Record<SecretKind, number> = { pin: 8, pattern: 9 }

function readSecret(value: unknown, kind: SecretKind): SecretHash | null {
  if (
    !isRecord(value) ||
    !nonEmptyString(value.salt) ||
    !nonEmptyString(value.hash) ||
    !Number.isInteger(value.iterations) ||
    (value.iterations as number) <= 0 ||
    !Number.isInteger(value.length) ||
    (value.length as number) < 4 ||
    (value.length as number) > MAX_LENGTH[kind]
  ) {
    return null
  }
  return { kind, salt: value.salt, hash: value.hash, iterations: value.iterations as number, length: value.length as number }
}

// Configs written before patterns existed hold `pin` and no kind.
function configSecret(value: Record<string, unknown>): SecretHash | null {
  if (value.secret !== undefined) {
    const kind = isRecord(value.secret) ? value.secret.kind : undefined
    return kind === 'pin' || kind === 'pattern' ? readSecret(value.secret, kind) : null
  }
  return readSecret(value.pin, 'pin')
}

export function readConfig(): AppLockConfig | null {
  return readConfigAt(currentKeys()?.config)
}

// By user rather than the session, for a write whose session may have changed
// while it was in flight.
export function readUserConfig(userId: string | null): AppLockConfig | null {
  return readConfigAt(keysOf(userId).config)
}

function readConfigAt(key: string | undefined): AppLockConfig | null {
  const value = parse(key)
  if (!isRecord(value) || value.v !== 1 || !nonEmptyString(value.userId)) {
    return null
  }
  const secret = configSecret(value)
  if (secret === null) {
    return null
  }
  if (!(LOCK_AFTER_OPTIONS as readonly unknown[]).includes(value.lockAfterMs)) {
    return null
  }
  return {
    v: 1,
    userId: value.userId,
    secret,
    lockAfterMs: value.lockAfterMs as number,
  }
}

function store(key: string, value: unknown): void {
  const encoded = JSON.stringify(value)
  localStorage.setItem(key, encoded)
}

function drop(key: string): void {
  localStorage.removeItem(key)
}

export function writeConfig(config: AppLockConfig): void {
  store(appLockConfigKey(config.userId), config)
}

export function clearConfig(): void {
  const keys = currentKeys()
  if (keys !== null) {
    clearConfigOf(keys)
  }
}

// By user rather than the session: a sign-out removes the session first.
export function clearUserConfig(userId: string | null): void {
  clearConfigOf(keysOf(userId))
}

function clearConfigOf(keys: LockKeys): void {
  drop(keys.config)
  drop(keys.attempts)
}

// The signed-in user's lock; every other user's stays stored and applies
// only once that user is signed in again.
export function activeConfig(): AppLockConfig | null {
  return readConfig()
}

// The delay before the next try once `failures` attempts have failed.
export function lockoutMs(failures: number): number {
  if (failures < 5) {
    return 0
  }
  return [30_000, 60_000, 300_000, MAX_LOCKOUT_MS, MAX_LOCKOUT_MS][Math.min(failures, 9) - 5]
}

export function readAttempts(now: number = Date.now()): AppLockAttempts {
  const key = currentKeys()?.attempts
  const value = parse(key)
  if (!isRecord(value)) {
    return { ...NO_ATTEMPTS }
  }
  const failed = Number.isInteger(value.failedAttempts) && (value.failedAttempts as number) > 0 ? (value.failedAttempts as number) : 0
  let lockedUntil = typeof value.lockedUntil === 'number' && Number.isFinite(value.lockedUntil) ? value.lockedUntil : null
  // A clock set back must not stretch a lockout beyond the longest one.
  // Stored back, so later reads count down from the cap instead of re-capping.
  if (key !== undefined && lockedUntil !== null && lockedUntil > now + MAX_LOCKOUT_MS) {
    lockedUntil = now + MAX_LOCKOUT_MS
    store(key, { failedAttempts: failed, lockedUntil })
  }
  return { failedAttempts: failed, lockedUntil }
}

export function lockoutRemainingMs(now: number = Date.now()): number {
  const { lockedUntil } = readAttempts(now)
  return lockedUntil === null ? 0 : Math.max(0, lockedUntil - now)
}

export function attemptsExceeded(): boolean {
  return readAttempts().failedAttempts >= MAX_FAILED_ATTEMPTS
}

// Written BEFORE the secret is checked, so a reload during the check cannot buy
// a free attempt; a correct one then resets it.
export function recordFailedAttempt(now: number = Date.now()): AppLockAttempts {
  const failedAttempts = readAttempts(now).failedAttempts + 1
  const delay = lockoutMs(failedAttempts)
  const next: AppLockAttempts = { failedAttempts, lockedUntil: delay > 0 ? now + delay : null }
  const key = currentKeys()?.attempts
  if (key !== undefined) {
    store(key, next)
  }
  return next
}

export function resetAttempts(): void {
  const key = currentKeys()?.attempts
  if (key !== undefined && localStorage.getItem(key) !== null) {
    drop(key)
  }
}
