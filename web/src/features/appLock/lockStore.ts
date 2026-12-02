import { create } from 'zustand'
import { getSessionUserId, hasToken, setSignInListener } from '@/lib/storage'
import { activeConfig, isCurrentConfigKey, readConfig, resetAttempts, type AppLockConfig } from './config'
import { APP_LOCK_FRESH_KEY, APP_LOCK_SEEN_KEY } from './keys'
import { migrateLegacyLock } from './legacy'

interface AppLockState {
  locked: boolean
  obscured: boolean
}

export const useLockStore = create<AppLockState>()(() => ({ locked: false, obscured: false }))

const HEARTBEAT_MS = 15_000
const MIN_SLEEP_MS = 30_000
// A password login's reload follows within moments; a longer window would let
// a client-side sign-in's leftover marker skip a later cold-start lock.
const FRESH_SIGN_IN_MS = 30_000
export const PRIVACY_COVER_ID = 'privacy-cover'

let initialized = false
let hiddenAt: number | null = null
let lastTick = 0
let lockSeen = false
let heartbeat: ReturnType<typeof setInterval> | null = null
let cover: HTMLDivElement | null = null
let reloadPage: () => void = () => window.location.reload()
const removers: Array<() => void> = []

function sessionUser(): string | null {
  return hasToken() ? getSessionUserId() : null
}

// Both markers name the user they were set for, so a switch to another user in
// this tab never skips that user's lock. A bare time from an older build counts
// as no marker.
function writeMarker(key: string, at: number): void {
  sessionStorage.setItem(key, JSON.stringify({ userId: sessionUser(), at }))
}

function markerTime(key: string): number | null {
  let value: unknown = null
  try {
    value = JSON.parse(sessionStorage.getItem(key) ?? 'null')
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null) {
    return null
  }
  const { userId, at } = value as { userId?: unknown; at?: unknown }
  return userId === sessionUser() && typeof at === 'number' && Number.isFinite(at) ? at : null
}

export function clearFreshMarker(): void {
  try {
    sessionStorage.removeItem(APP_LOCK_FRESH_KEY)
  } catch {
    // no sessionStorage: there is no marker either
  }
}

// The marker outlives a client-side sign-in in this tab, so it only counts
// right after it was set; a lock (but the one taken as the page hides) and
// turning the lock on spend it.
function consumeFreshMarker(now: number): boolean {
  const at = markerTime(APP_LOCK_FRESH_KEY)
  clearFreshMarker()
  return at !== null && now - at >= 0 && now - at < FRESH_SIGN_IN_MS
}

function rememberSeen(at: number): void {
  try {
    writeMarker(APP_LOCK_SEEN_KEY, at)
  } catch {
    // no sessionStorage: a reload simply locks
  }
}

function forgetSeen(): void {
  try {
    sessionStorage.removeItem(APP_LOCK_SEEN_KEY)
  } catch {
    // nothing stored either
  }
}

// A reload is no new launch: within "Lock after" of the moment this tab was
// last unlocked and on screen, it comes back unlocked.
function seenRecently(now: number, config: AppLockConfig): boolean {
  const at = markerTime(APP_LOCK_SEEN_KEY)
  forgetSeen()
  return at !== null && now - at >= 0 && now - at < config.lockAfterMs
}

function setLocked(): void {
  forgetSeen()
  if (activeConfig() !== null) {
    useLockStore.setState({ locked: true })
  }
}

export function lock(): void {
  clearFreshMarker()
  setLocked()
}

// Every unlock is a success, PIN or pattern, so the attempt counter starts over.
export function unlock(): void {
  resetAttempts()
  lastTick = Date.now()
  rememberSeen(lastTick)
  useLockStore.setState({ locked: false })
}

// A sign-in that proved nothing (a desktop profile without a password) shows the
// new user's lock, if they have one, whatever this tab showed before.
function onSignIn(proven: boolean): void {
  if (proven) {
    unlock()
    return
  }
  forgetSeen()
  lastTick = Date.now()
  useLockStore.setState({ locked: activeConfig() !== null })
}

function setCover(visible: boolean): void {
  if (!cover) {
    return
  }
  cover.hidden = !visible
  cover.style.display = visible ? 'flex' : 'none'
}

function createCover(): void {
  const existing = document.getElementById(PRIVACY_COVER_ID)
  if (existing instanceof HTMLDivElement) {
    cover = existing
    return
  }
  cover = document.createElement('div')
  cover.id = PRIVACY_COVER_ID
  cover.setAttribute('aria-hidden', 'true')
  Object.assign(cover.style, {
    position: 'fixed',
    inset: '0',
    zIndex: '2147483647',
    background: 'var(--background, #fff)',
    alignItems: 'center',
    justifyContent: 'center',
  })
  const logo = document.createElement('img')
  logo.src = '/icons/android-chrome-192x192.png'
  logo.alt = ''
  logo.width = 96
  logo.height = 96
  cover.appendChild(logo)
  document.body.appendChild(cover)
  setCover(false)
}

// The cover is toggled here, outside React, so it is painted before the OS
// takes its app-switcher snapshot, as far as the platform allows.
function onHide(): void {
  // visibilitychange and pagehide both arrive for one departure; the first one counts.
  if (hiddenAt !== null) {
    return
  }
  const config = activeConfig()
  if (config === null) {
    return
  }
  lockSeen = true
  hiddenAt = Date.now()
  setCover(true)
  // Not lock(): a password login hides the page on its way to the reload,
  // which still needs the sign-in marker.
  if (config.lockAfterMs === 0) {
    setLocked()
  } else if (!useLockStore.getState().locked) {
    rememberSeen(hiddenAt)
  }
  useLockStore.setState({ obscured: true })
}

function onShow(): void {
  const at = hiddenAt
  hiddenAt = null
  const now = Date.now()
  if (at !== null) {
    const config = activeConfig()
    const away = now - at
    // A clock set back reads as a negative time away: lock rather than trust it.
    if (config !== null && (away < 0 || away >= config.lockAfterMs)) {
      lock()
    }
    lastTick = now
  }
  useLockStore.setState({ obscured: false })
  if (!useLockStore.getState().locked) {
    setCover(false)
    return
  }
  // Locked: keep the cover until the lock screen has replaced the app.
  const raf = window.requestAnimationFrame?.bind(window) ?? ((cb: () => void) => setTimeout(cb, 16))
  raf(() => {
    if (hiddenAt === null) {
      setCover(false)
    }
  })
}

function onVisibilityChange(): void {
  if (document.visibilityState === 'hidden') {
    onHide()
  } else {
    onShow()
  }
}

// A device asleep keeps the page "visible" on some platforms; a long gap
// between ticks is the only sign of it.
function tick(): void {
  const now = Date.now()
  const gap = now - lastTick
  lastTick = now
  if (useLockStore.getState().locked || hiddenAt !== null) {
    return
  }
  const config = activeConfig()
  if (config === null) {
    return
  }
  lockSeen = true
  if (gap < 0 || gap >= Math.max(config.lockAfterMs, MIN_SLEEP_MS)) {
    lock()
  } else {
    rememberSeen(now)
  }
}

function ownerOf(raw: string | null): string | null {
  if (raw === null) {
    return null
  }
  try {
    const owner: unknown = JSON.parse(raw)?.userId
    return typeof owner === 'string' ? owner : null
  } catch {
    return null
  }
}

// Another tab never unlocks this one. When it changes who is signed in, a tab
// that is locked or showing data reloads and boots into whatever the new state
// is (unlocked, locked, or the login page); any change to the lock reloads a
// locked tab, while an unlocked one just reads the new settings.
function onStorage(event: StorageEvent): void {
  if (event.storageArea !== null && event.storageArea !== localStorage) {
    return
  }
  const locked = useLockStore.getState().locked
  if (event.key === null) {
    if (locked || lockSeen) {
      reloadPage()
    }
    return
  }
  if (isCurrentConfigKey(event.key)) {
    const before = ownerOf(event.oldValue)
    const after = ownerOf(event.newValue)
    if (before !== null || after !== null) {
      lockSeen = true
    }
    // A locked tab's lock screen was drawn from the old config (PIN or
    // pattern, its length, owner); it boots again from the new one.
    if (locked && event.oldValue !== event.newValue) {
      reloadPage()
    }
    return
  }
  const sessionChanged =
    event.key === 'token' || (event.key === 'sessionUserId' && event.oldValue !== null && event.oldValue !== event.newValue)
  if (sessionChanged && (locked || lockSeen || readConfig() !== null)) {
    reloadPage()
  }
}

function listen(target: EventTarget, type: string, handler: (event: Event) => void): void {
  target.addEventListener(type, handler)
  removers.push(() => target.removeEventListener(type, handler))
}

// Runs once, before the first render (main.tsx), so the first frame is
// already the lock screen; nothing reads storage at module load.
export function initAppLock(): void {
  if (initialized) {
    return
  }
  initialized = true
  const userId = sessionUser()
  if (userId !== null) {
    migrateLegacyLock(userId)
  }
  const now = Date.now()
  const fresh = consumeFreshMarker(now)
  if (fresh) {
    resetAttempts()
  }
  lockSeen = readConfig() !== null
  const config = activeConfig()
  const recent = config !== null && seenRecently(now, config)
  useLockStore.setState({ locked: !fresh && !recent && config !== null, obscured: false })
  createCover()
  listen(document, 'visibilitychange', onVisibilityChange)
  listen(window, 'pagehide', onHide)
  listen(window, 'pageshow', (event) => {
    if ((event as PageTransitionEvent).persisted) {
      onShow()
    }
  })
  listen(window, 'storage', (event) => onStorage(event as StorageEvent))
  setSignInListener(onSignIn)
  lastTick = now
  heartbeat = setInterval(tick, HEARTBEAT_MS)
}

export function useAppLock(): { locked: boolean; obscured: boolean; config: AppLockConfig | null } {
  const locked = useLockStore((state) => state.locked)
  const obscured = useLockStore((state) => state.obscured)
  return { locked, obscured, config: activeConfig() }
}

export function resetAppLockForTests(options: { reload?: () => void } = {}): void {
  for (const remove of removers.splice(0)) {
    remove()
  }
  if (heartbeat !== null) {
    clearInterval(heartbeat)
    heartbeat = null
  }
  cover?.remove()
  cover = null
  setSignInListener(null)
  initialized = false
  hiddenAt = null
  lastTick = 0
  lockSeen = false
  reloadPage = options.reload ?? (() => window.location.reload())
  useLockStore.setState({ locked: false, obscured: false })
}
