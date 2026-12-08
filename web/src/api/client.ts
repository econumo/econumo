import axios, { type AxiosRequestConfig } from 'axios'
import { v7 as uuidv7 } from 'uuid'
import { toast } from 'sonner'
import { getToken, removeToken } from '@/lib/storage'
import { backendHost, locale } from '@/lib/config'
import i18n from '@/app/i18n'
import { queryClient } from '@/app/queryClient'
import { queryKeys } from '@/app/queryKeys'
import { navigateTo } from '@/app/routerRef'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { endAppsSession } from '@/features/apps/session'

declare module 'axios' {
  interface AxiosRequestConfig {
    /** a push enrollment call: sent only as the session it was decided under, to this page's own origin */
    pushToken?: string
  }
}

export const api = axios.create()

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
// and a key per call would only fill idempotency_keys.
export const NO_IDEMPOTENCY_KEY_PATHS: readonly string[] = ['/api/v1/authserver/issue-app-code']

function wantsIdempotencyKey(url: string | undefined): boolean {
  const path = url ?? ''
  return !NO_IDEMPOTENCY_KEY_PATHS.some((p) => path.endsWith(p))
}

export function mintIdempotencyKey(): string {
  return uuidv7()
}

function pushOriginOk(config: AxiosRequestConfig): boolean {
  try {
    const target = new URL(config.url ?? '', config.baseURL ?? window.location.href).origin
    return target === window.location.origin && new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}

api.interceptors.request.use((config) => {
  config.headers.Accept = 'application/json'
  const token = getToken()
  if (config.pushToken !== undefined) {
    // a push subscription is bound to this origin and this session, and both can change while the
    // browser's permission and subscribe steps run
    if (!config.pushToken || token !== config.pushToken || !pushOriginOk(config)) {
      return Promise.reject(new axios.CanceledError('push request no longer matches its session', undefined, config))
    }
    config.headers.Authorization = `Bearer ${config.pushToken}`
  } else if (token) {
    config.headers.Authorization = `Bearer ${token}`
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
    // A push call reports any failure to its operation, and the sign-out's push cleanup runs
    // before the logout it must not hijack.
    const ownsIts401 = error.config?.pushToken !== undefined || url.includes('/api/v1/user/login-user') || url.includes('/api/v1/oauth/exchange-handoff')
      || url.includes('/api/v1/user/logout-user') || url.includes('/api/v1/oauth/get-identity-list')
      || url.includes('/api/v1/desktop/get-profile-list') || url.includes('/api/v1/desktop/open-profile')
      || url.includes('/api/v1/desktop/create-profile')
    // a late 401 for an earlier session must not end the current one
    const sentBearer = String(error.config?.headers?.Authorization ?? '').replace(/^Bearer /, '')
    if (status === 401 && !ownsIts401 && sentBearer === (getToken() ?? '')) {
      removeToken()
      // No page reload happens here (client-side navigation only), so the
      // analytics module state would otherwise survive and misattribute the
      // next person's login/register events on a shared browser.
      resetAnalyticsIdentity()
      endAppsSession(queryClient)
      navigateTo('/login?reason=expired')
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
