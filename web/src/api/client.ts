import axios, { type AxiosRequestConfig, type InternalAxiosRequestConfig } from 'axios'
import { v7 as uuidv7 } from 'uuid'
import { toast } from 'sonner'
import {
  DELETION_CLEANUP_KEY, DELETION_CLEANUP_OWED_KEY, DELETION_CLEANUP_OWED_USER_KEY, DELETION_CONFIRM_IN_FLIGHT_KEY,
  DELETION_CONFIRM_IN_FLIGHT_LIVE_MS, getToken,
} from '@/lib/storage'
import { noNewSession, retireSession } from '@/lib/retiredSession'
import { backendHost, locale } from '@/lib/config'
import { inDesktopShell } from '@/lib/desktopShell'
import i18n from '@/app/i18n'
import { queryClient } from '@/app/queryClient'
import { queryKeys } from '@/app/queryKeys'
import { navigateTo } from '@/app/routerRef'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { endAppsSession } from '@/features/apps/session'
import { endAuditSession } from '@/features/audit/session'
import { rememberPostLoginRedirect } from '@/features/authserver/postLoginRedirect'

declare module 'axios' {
  interface AxiosRequestConfig {
    /** a push enrollment call: sent only as the session it was decided under, to this page's own origin */
    pushToken?: string
    /** a request of a retired session (a sign-out's): sent as that token to the server captured with it, never as the current one */
    retired?: { token: string; base: string; push: boolean }
  }
}

export const api = axios.create()

/** A move that never settled would block the next one in every list. */
export const MOVE_TIMEOUT_MS = 30_000

export { DELETION_CLEANUP_KEY }
// The mark commits while the server handles the schedule request; a flag older
// than this belongs to an attempt long settled, not to this 401.
const DELETION_CLEANUP_WINDOW_MS = 10 * 60_000
// the bound LogoutPage gives its own local push pass
const DEVICE_PUSH_BOUND_MS = 1000

let deletionCleanup: Promise<void> | null = null

// While a schedule request is in flight its own outcome decides what a revoked
// session means, so a 401 on another request, in this tab or another, must not
// pre-empt it. Stored so every tab sees it; a tab closed mid-request stops
// refreshing it, so a reopened app finishes the clean-up on its first 401
// within seconds.
export function setDeletionConfirmInFlight(inFlight: boolean): void {
  try {
    if (inFlight) {
      localStorage.setItem(DELETION_CONFIRM_IN_FLIGHT_KEY, String(Date.now()))
    } else {
      localStorage.removeItem(DELETION_CONFIRM_IN_FLIGHT_KEY)
    }
  } catch {
    // without storage no tab can be told to wait; the 401 is handled as usual
  }
}

function deletionConfirmInFlight(): boolean {
  try {
    const raw = localStorage.getItem(DELETION_CONFIRM_IN_FLIGHT_KEY)
    if (raw === null) {
      return false
    }
    const beatAt = Number(raw)
    const age = Date.now() - beatAt
    // a stamp in the future (a clock set back) would otherwise mute 401s until the clock caught up
    if (Number.isFinite(beatAt) && beatAt > 0 && age >= 0 && age < DELETION_CONFIRM_IN_FLIGHT_LIVE_MS) {
      return true
    }
    localStorage.removeItem(DELETION_CONFIRM_IN_FLIGHT_KEY)
  } catch {
    // storage unavailable: no marker can have been written either
  }
  return false
}

/** `userId`: the retired session's user. Returns the user whose push state the owed clean-up ends. */
export function markDeletionCleanupOwed(userId: string | null): string | null {
  try {
    localStorage.setItem(DELETION_CLEANUP_OWED_KEY, String(Date.now()))
    // never cleared here: a second clean-up of the same deletion may run after the session user is gone
    if (userId) {
      localStorage.setItem(DELETION_CLEANUP_OWED_USER_KEY, userId)
    }
    return userId ?? localStorage.getItem(DELETION_CLEANUP_OWED_USER_KEY)
  } catch {
    // without storage nothing can be resumed at the next start
    return userId
  }
}

export function clearDeletionCleanupOwed(): void {
  try {
    localStorage.removeItem(DELETION_CLEANUP_OWED_KEY)
    localStorage.removeItem(DELETION_CLEANUP_OWED_USER_KEY)
  } catch {
    // nothing stored
  }
}

// The server already revoked the session, so only this device's half of a
// push sign-out runs. Never rejects and never outlasts its bound: the deletion
// clean-up around it goes on whether or not push works here.
export async function signOutDevicePush(userId: string | null, stillValid: () => boolean = noNewSession): Promise<void> {
  if (!userId) {
    return
  }
  let timer: ReturnType<typeof setTimeout> | undefined
  try {
    await Promise.race([
      // loaded on demand: the push module reaches modules that import this client
      import('@/features/notifications/push/operations').then(({ signOutPushDevice }) => signOutPushDevice(userId, stillValid)),
      new Promise<void>((resolve) => {
        timer = setTimeout(resolve, DEVICE_PUSH_BOUND_MS)
      }),
    ])
  } catch {
    // the push state stays; nothing is sent to it once the session is gone
  } finally {
    clearTimeout(timer)
  }
}

// Runs before the app renders: a deletion whose local sign-out was cut short
// (the tab closed between removing the token and clearing the caches) leaves
// no session behind, so no 401 would ever finish it. Never throws: the app
// must start either way, and the key stays for the next start.
export async function resumeDeletionCleanup(): Promise<void> {
  try {
    if (localStorage.getItem(DELETION_CLEANUP_OWED_KEY) === null) {
      return
    }
    // read before the retirement; a start may find no session left to retire
    const owedUser = localStorage.getItem(DELETION_CLEANUP_OWED_USER_KEY)
    const retired = retireSession()
    const push = signOutDevicePush(owedUser ?? retired?.userId ?? null)
    const { signOutLocally } = await import('@/features/auth/localSignOut')
    await signOutLocally({ retired })
    await push
    localStorage.removeItem(DELETION_CLEANUP_OWED_KEY)
    localStorage.removeItem(DELETION_CLEANUP_OWED_USER_KEY)
  } catch {
    // tried again at the next start
  }
}

// The flag is stamped by a schedule request and may be changed by another tab
// meanwhile (a sign-in, a new code request), so a change is made only while
// storage still holds the value its caller owns.
export function stampDeletionCleanup(): string | null {
  const stamp = String(Date.now())
  try {
    localStorage.setItem(DELETION_CLEANUP_KEY, stamp)
    return stamp
  } catch {
    // without storage the interceptor cannot finish an interrupted clean-up
    return null
  }
}

export function readDeletionCleanup(): string | null {
  try {
    return localStorage.getItem(DELETION_CLEANUP_KEY)
  } catch {
    return null
  }
}

// Replaces the flag with next (null removes it) only while it still holds expected.
export function replaceDeletionCleanupIf(expected: string, next: string | null): void {
  try {
    if (localStorage.getItem(DELETION_CLEANUP_KEY) !== expected) {
      return
    }
    if (next === null) {
      localStorage.removeItem(DELETION_CLEANUP_KEY)
    } else {
      localStorage.setItem(DELETION_CLEANUP_KEY, next)
    }
  } catch {
    // nothing stored
  }
}

// True when a deletion schedule was sent recently enough that this 401 can be
// its committed mark; an older flag is dropped so an ordinary expiry months
// later is not mistaken for a deletion.
export function deletionConfirmPending(): boolean {
  try {
    const raw = localStorage.getItem(DELETION_CLEANUP_KEY)
    if (raw === null) {
      return false
    }
    const sentAt = Number(raw)
    if (Number.isFinite(sentAt) && sentAt > 0 && Date.now() - sentAt < DELETION_CLEANUP_WINDOW_MS) {
      return true
    }
    localStorage.removeItem(DELETION_CLEANUP_KEY)
  } catch {
    // storage unavailable: no flag can have been written either
  }
  return false
}

export function finishDeletionCleanup(): void {
  deletionCleanup ??= (async () => {
    const retired = retireSession()
    const push = signOutDevicePush(markDeletionCleanupOwed(retired?.userId ?? null))
    try {
      // loaded on demand: the sign-out reaches modules that import this client
      const { signOutLocally } = await import('@/features/auth/localSignOut')
      await signOutLocally({ retired })
      await push
      localStorage.removeItem(DELETION_CLEANUP_OWED_KEY)
      localStorage.removeItem(DELETION_CLEANUP_OWED_USER_KEY)
      localStorage.removeItem(DELETION_CLEANUP_KEY)
    } catch {
      // the flag stays for a later 401 to try again
    }
    window.location.assign('/login?reason=deletion-scheduled')
  })().finally(() => {
    deletionCleanup = null
  })
}

// What any request answered 401 does for an ordinary expired session; the
// offline queue stays for the same user's next sign-in.
export function expireSession(): void {
  // a reminder link opened on an expired session still opens its form after
  // sign-in; the helper keeps only allowlisted links
  rememberPostLoginRedirect(window.location.pathname + window.location.search)
  retireSession()
  endAppsSession(queryClient)
  endAuditSession(queryClient)
  // No page reload happens here (client-side navigation only), so the
  // analytics module state would otherwise survive and misattribute the
  // next person's login/register events on a shared browser.
  resetAnalyticsIdentity()
  navigateTo('/login?reason=expired')
}

export interface WriteOptions {
  /** The same key on every attempt: the queue's retries must read as one operation. */
  idempotencyKey?: string
  timeout?: number
}

export function writeConfig(opts?: WriteOptions): AxiosRequestConfig {
  return {
    timeout: opts?.timeout,
    headers: opts?.idempotencyKey ? { 'Idempotency-Key': opts.idempotencyKey } : undefined,
  }
}

// A code request is not a retried write: a replay must return a code, not 409,
// and a key per call would only fill idempotency_keys. A bridge has its own
// session id for the same purpose, and "what now?" is asked every few seconds.
export const NO_IDEMPOTENCY_KEY_PATHS: readonly string[] = [
  '/api/v1/apps/issue-app-code',
  '/api/v1/import/call-bridge',
  '/api/v1/import/cancel-bridge-session',
]

function wantsIdempotencyKey(url: string | undefined): boolean {
  const path = url ?? ''
  return !NO_IDEMPOTENCY_KEY_PATHS.some((p) => path.endsWith(p))
}

export function mintIdempotencyKey(): string {
  return uuidv7()
}

// A retired request goes only to the server captured with its session; a push
// clean-up also only from this page's own origin, as its enrolment did.
function retiredOriginOk(config: InternalAxiosRequestConfig, retired: { base: string; push: boolean }): boolean {
  try {
    const target = new URL(api.getUri(config), window.location.href).origin
    return target === new URL(retired.base).origin && (!retired.push || target === window.location.origin)
  } catch {
    return false
  }
}

function pushOriginOk(config: AxiosRequestConfig): boolean {
  try {
    const target = new URL(config.url ?? '', config.baseURL ?? window.location.href).origin
    return target === window.location.origin && new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}

// Resolved the way axios builds the URL it sends, params included. A URL that
// cannot be parsed fails closed.
function requestIsPageOrigin(config: InternalAxiosRequestConfig): boolean {
  try {
    return new URL(api.getUri(config), window.location.href).origin === window.location.origin
  } catch {
    return false
  }
}

api.interceptors.request.use((config) => {
  if (inDesktopShell()) {
    // The desktop window shows one server and its sign-in forms post passwords and handoff
    // codes: nothing leaves for another origin, not even after a redirect (XHR would follow a
    // 307/308 and re-send the body).
    if (!requestIsPageOrigin(config)) {
      return Promise.reject(new axios.CanceledError('the desktop window talks only to its own server', undefined, config))
    }
    config.adapter = 'fetch'
    config.fetchOptions = { ...config.fetchOptions, redirect: 'error' }
    // axios's fetch adapter fills in its own User-Agent when none is set, which would replace
    // the window's desktop marker wherever the runtime lets a page set that header.
    config.headers.set('User-Agent', navigator.userAgent)
  }
  config.headers.Accept = 'application/json'
  if (config.retired !== undefined) {
    if (!config.retired.token || !retiredOriginOk(config, config.retired)) {
      return Promise.reject(new axios.CanceledError('a retired session\'s request leaves only for its own server', undefined, config))
    }
    config.headers.Authorization = `Bearer ${config.retired.token}`
  } else if (config.pushToken !== undefined) {
    // a push subscription is bound to this origin and this session, and both can change while the
    // browser's permission and subscribe steps run
    if (!config.pushToken || getToken() !== config.pushToken || !pushOriginOk(config)) {
      return Promise.reject(new axios.CanceledError('push request no longer matches its session', undefined, config))
    }
    config.headers.Authorization = `Bearer ${config.pushToken}`
  } else {
    const token = getToken()
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
  }
  config.headers['Accept-Language'] = locale()
  config.headers['X-Timezone'] = Intl.DateTimeFormat().resolvedOptions().timeZone
  if (config.method === 'post' && !config.headers.has('Idempotency-Key') && wantsIdempotencyKey(config.url)) {
    config.headers.set('Idempotency-Key', mintIdempotencyKey())
  }
  return config
})

api.interceptors.response.use(
  (response) => response,
  (error) => {
    const status = error.response?.status
    const url: string = error.config?.url ?? ''
    // login-user/exchange-handoff report a 401 as "wrong credentials", not "session expired";
    // logout-user's 401 means the session was already gone before the request — LogoutPage
    // owns the cleanup (removeToken/clearPersistedQueryCache) and the exit itself either way.
    // The desktop profile calls run before any session: their 401 is a wrong password or
    // a bad desktop key, which the profile screen reports itself.
    // get-identity-list is a best-effort analytics probe fired without awaiting: it must
    // never be the request that logs someone out, whatever races it.
    // schedule-user-deletion's 401 is read by DeleteDataPage, which alone knows
    // whether an earlier attempt of its own may have committed the mark.
    // A push call reports any failure to its operation, and the sign-out's push cleanup runs
    // before the logout it must not hijack.
    // A retired session's request (a sign-out's) ends nothing: its session is already over here.
    const ownsIts401 = error.config?.retired !== undefined || error.config?.pushToken !== undefined || url.includes('/api/v1/user/login-user') || url.includes('/api/v1/oauth/exchange-handoff')
      || url.includes('/api/v1/user/logout-user') || url.includes('/api/v1/oauth/get-identity-list')
      || url.includes('/api/v1/desktop/get-profile-list') || url.includes('/api/v1/desktop/open-profile')
      || url.includes('/api/v1/desktop/create-profile')
      || url.includes('/api/v1/user/schedule-user-deletion')
    // a late 401 for an earlier session must not end the current one
    const sentBearer = String(error.config?.headers?.Authorization ?? '').replace(/^Bearer /, '')
    const sessionEnded = status === 401 && !ownsIts401 && sentBearer === (getToken() ?? '')
    if (sessionEnded && deletionConfirmInFlight()) {
      // left to DeleteDataPage, which settles it when its schedule request returns
    } else if (sessionEnded && deletionConfirmPending()) {
      finishDeletionCleanup()
    } else if (sessionEnded) {
      expireSession()
    }
    if (status === 402) {
      // The 402 envelope message is deliberately product-neutral and carries
      // no messageCode — render our own localized copy. Fixed id: repeated
      // 402s must not stack toasts.
      toast.error(i18n.t('subscription.toast.readonly'), { id: 'subscription-readonly' })
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
    }
    return Promise.reject(error)
  },
)

export function apiUrl(path: string): string {
  return `${backendHost()}${path}`
}
