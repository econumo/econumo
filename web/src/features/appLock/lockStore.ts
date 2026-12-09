import { create } from 'zustand'
import { isDesktop } from '@/lib/config'
import { setSignInListener } from '@/lib/storage'
import { activeConfig, readConfig, resetAttempts, type AppLockConfig } from './config'
import { APP_LOCK_CONFIG_KEY, APP_LOCK_FRESH_KEY, APP_LOCK_SEEN_KEY, APP_LOCK_TAB_LOCKED_KEY } from './keys'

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
const beforeReload = new Set<() => void>()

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
  let value: string | null = null
  try {
    value = sessionStorage.getItem(APP_LOCK_FRESH_KEY)
  } catch {
    return false
  }
  clearFreshMarker()
  const at = Number(value)
  return value !== null && Number.isFinite(at) && now - at >= 0 && now - at < FRESH_SIGN_IN_MS
}

// Shared by every tab and kept across launches, so closing the app is no
// lock either; bound to the lock's owner so it never vouches for another user.
function rememberSeen(at: number): void {
  const config = activeConfig()
  if (config === null) {
    return
  }
  try {
    localStorage.setItem(APP_LOCK_SEEN_KEY, JSON.stringify({ userId: config.userId, at }))
  } catch {
    // storage full or blocked: the next launch simply locks
  }
}

function forgetSeen(): void {
  try {
    localStorage.removeItem(APP_LOCK_SEEN_KEY)
  } catch {
    // nothing stored either
  }
}

// Within "Lock after" of the moment the app was last unlocked and on screen, a
// reload, a new tab or a relaunch comes back unlocked. Returns that moment.
function seenRecently(now: number, config: AppLockConfig): number | null {
  let at = Number.NaN
  try {
    const value: unknown = JSON.parse(localStorage.getItem(APP_LOCK_SEEN_KEY) ?? 'null')
    if (typeof value === 'object' && value !== null && (value as { userId?: unknown }).userId === config.userId) {
      at = Number((value as { at?: unknown }).at)
    }
  } catch {
    return null
  }
  return Number.isFinite(at) && now - at >= 0 && now - at < config.lockAfterMs ? at : null
}

function markTabLocked(locked: boolean): void {
  try {
    if (locked) {
      sessionStorage.setItem(APP_LOCK_TAB_LOCKED_KEY, '1')
    } else {
      sessionStorage.removeItem(APP_LOCK_TAB_LOCKED_KEY)
    }
  } catch {
    // no sessionStorage: the shared record alone decides
  }
}

function tabLocked(): boolean {
  try {
    return sessionStorage.getItem(APP_LOCK_TAB_LOCKED_KEY) !== null
  } catch {
    return false
  }
}

function setLocked(): void {
  forgetSeen()
  if (activeConfig() !== null) {
    markTabLocked(true)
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
  markTabLocked(false)
  lastTick = Date.now()
  rememberSeen(lastTick)
  useLockStore.setState({ locked: false })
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
    if (config !== null && (away < 0 || away >= config.lockAfterMs) && !useLockStore.getState().locked) {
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
  } else if (document.visibilityState === 'visible') {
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

// An embedded app's frame must be gone, and its pending sign-in code dropped,
// before the page that held it reloads.
export function onBeforeAppLockReload(fn: () => void): () => void {
  beforeReload.add(fn)
  return () => {
    beforeReload.delete(fn)
  }
}

function reloadTab(): void {
  for (const fn of [...beforeReload]) {
    try {
      fn()
    } catch {
      // A failing listener must not keep the previous session's data on screen.
    }
  }
  reloadPage()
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
      reloadTab()
    }
    return
  }
  if (event.key === APP_LOCK_CONFIG_KEY) {
    const before = ownerOf(event.oldValue)
    const after = ownerOf(event.newValue)
    if (before !== null || after !== null) {
      lockSeen = true
    }
    // A locked tab's lock screen was drawn from the old config (PIN or
    // pattern, its length, owner); it boots again from the new one.
    if (locked && event.oldValue !== event.newValue) {
      reloadTab()
    }
    return
  }
  const sessionChanged =
    event.key === 'token' || (event.key === 'sessionUserId' && event.oldValue !== null && event.oldValue !== event.newValue)
  if (sessionChanged && (locked || lockSeen || readConfig() !== null)) {
    reloadTab()
  }
}

function listen(target: EventTarget, type: string, handler: (event: Event) => void): void {
  target.addEventListener(type, handler)
  removers.push(() => target.removeEventListener(type, handler))
}

// Runs once, before the first render (main.tsx), so the first frame is
// already the lock screen; nothing reads storage at module load.
export function initAppLock(): void {
  if (initialized || isDesktop()) {
    return
  }
  initialized = true
  const now = Date.now()
  const fresh = consumeFreshMarker(now)
  if (fresh) {
    resetAttempts()
  }
  lockSeen = readConfig() !== null
  const config = activeConfig()
  const wasTabLocked = tabLocked()
  const seenAt = config !== null && !wasTabLocked ? seenRecently(now, config) : null
  const locked = !fresh && seenAt === null && config !== null
  // A tab opened in the background has not been on screen: it neither renews
  // the shared record nor skips the time-away check when first shown.
  const hidden = document.visibilityState === 'hidden'
  useLockStore.setState({ locked, obscured: hidden && config !== null })
  markTabLocked(locked)
  // With the tab's own flag set, the record belongs to another tab in use.
  if (locked && !wasTabLocked) {
    forgetSeen()
  } else if (!locked && !hidden) {
    rememberSeen(now)
  }
  createCover()
  if (hidden && config !== null) {
    // Away since the app was last on screen, not since this tab loaded.
    hiddenAt = !fresh && seenAt !== null ? seenAt : now
    setCover(true)
  }
  listen(document, 'visibilitychange', onVisibilityChange)
  listen(window, 'pagehide', onHide)
  listen(window, 'pageshow', (event) => {
    if ((event as PageTransitionEvent).persisted) {
      onShow()
    }
  })
  listen(window, 'storage', (event) => onStorage(event as StorageEvent))
  setSignInListener(unlock)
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
