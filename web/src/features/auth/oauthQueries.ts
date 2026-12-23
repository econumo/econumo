import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { create } from 'zustand'
import * as oauthApi from '@/api/oauth'
import type { OAuthProviderId, ProviderDto } from '@/api/dto/oauth'
import { backendHost, isPasswordLoginAllowed } from '@/lib/config'
import { endAppsSession } from '@/features/apps/session'
import { endAuditSession } from '@/features/audit/session'
import { forgetOtherUsersBankConnections } from '@/features/imports/bridge/forget'
import { clearPersistedQueryCache } from '@/lib/queryPersist'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { inDesktopShell } from '@/lib/desktopShell'
import { beginSignIn, cancelSignIn, openInBrowser, ShellRequestError } from '@/lib/desktopBridge'

export const PROVIDERS_QUERY_KEY = ['oauth', 'providers'] as const

const FLOW_KEY = 'oauthFlow'

// The flow secret must outlive a full-page navigation to the provider and back;
// sessionStorage scopes it to the tab that started the flow.
function flowStore(): Storage {
  return sessionStorage
}

export function rememberOAuthFlow(flow: string): void {
  try {
    flowStore().setItem(FLOW_KEY, flow)
  } catch {
    // a storage-less browser fails the exchange instead, with the same error
  }
}

export function takeOAuthFlow(): string {
  try {
    const store = flowStore()
    const flow = store.getItem(FLOW_KEY) ?? ''
    store.removeItem(FLOW_KEY)
    return flow
  } catch {
    return ''
  }
}

function peekOAuthFlow(): string {
  try {
    return flowStore().getItem(FLOW_KEY) ?? ''
  } catch {
    return ''
  }
}

function forgetOAuthFlow(): void {
  try {
    flowStore().removeItem(FLOW_KEY)
  } catch {
    // nothing stored then
  }
}

const DESKTOP_NONCE_KEY = 'oauthDesktopNonce'

export function storedDesktopNonce(): string {
  try {
    return flowStore().getItem(DESKTOP_NONCE_KEY) ?? ''
  } catch {
    return ''
  }
}

function rememberDesktopNonce(nonce: string): void {
  try {
    flowStore().setItem(DESKTOP_NONCE_KEY, nonce)
  } catch {
    // startInDesktopShell reads it back and refuses the start
  }
}

function forgetDesktopNonce(): void {
  try {
    flowStore().removeItem(DESKTOP_NONCE_KEY)
  } catch {
    // nothing stored then
  }
}

interface DesktopSignInState {
  // Moves on every start and cancel: an older start that is still awaiting the shell or the
  // server sees it changed and backs out instead of overwriting the newer attempt.
  seq: number
  active: { nonce: string; intent: 'login' | 'link' } | null
  waiting: boolean
}

export const useDesktopSignIn = create<DesktopSignInState>(() => ({ seq: 0, active: null, waiting: false }))

function abandonDesktopAttempt(): number {
  const { seq, active } = useDesktopSignIn.getState()
  const stored = storedDesktopNonce()
  if (active) {
    cancelSignIn(active.nonce)
  }
  if (stored && stored !== active?.nonce) {
    cancelSignIn(stored)
  }
  forgetDesktopNonce()
  useDesktopSignIn.setState({ seq: seq + 1, active: null, waiting: false })
  return seq + 1
}

export function cancelDesktopSignIn(): void {
  abandonDesktopAttempt()
  forgetOAuthFlow()
}

// The shell answered for the active attempt: nothing is left to cancel, and `flow` stays for
// the exchange or the link completion.
export function settleDesktopSignIn(): void {
  forgetDesktopNonce()
  useDesktopSignIn.setState((s) => ({ seq: s.seq + 1, active: null, waiting: false }))
}

// A nonce stored by a document that is gone (a reload mid sign-in) can never be acted on;
// the shell is told so it closes that attempt instead of handing its result to this page.
export function cancelAbandonedDesktopSignIn(): void {
  const stored = storedDesktopNonce()
  if (stored && !useDesktopSignIn.getState().active) {
    cancelSignIn(stored)
    forgetDesktopNonce()
  }
}

export function resetDesktopSignInForTests(): void {
  useDesktopSignIn.setState({ seq: 0, active: null, waiting: false })
}

const DESKTOP_LOGOUT_URL_KEY = 'desktopLogoutUrl'

// The sign-in page offers the provider's end-session URL when the shell would not open it.
export function rememberDesktopLogoutUrl(url: string): void {
  try {
    flowStore().setItem(DESKTOP_LOGOUT_URL_KEY, url)
  } catch {
    // the provider session then stays open, as it would with no end-session endpoint
  }
}

export function peekDesktopLogoutUrl(): string {
  try {
    const url = flowStore().getItem(DESKTOP_LOGOUT_URL_KEY) ?? ''
    return /^https?:\/\//i.test(url) ? url : ''
  } catch {
    return ''
  }
}

export function forgetDesktopLogoutUrl(): void {
  try {
    flowStore().removeItem(DESKTOP_LOGOUT_URL_KEY)
  } catch {
    // nothing stored then
  }
}

async function startInDesktopShell(provider: OAuthProviderId, intent: 'login' | 'link'): Promise<void> {
  const seq = abandonDesktopAttempt()
  const stale = () => useDesktopSignIn.getState().seq !== seq
  let nonce = ''
  try {
    const shell = await beginSignIn()
    nonce = shell.nonce
    if (stale()) {
      cancelSignIn(nonce)
      return
    }
    const desktop = { returnPort: shell.port, returnNonce: nonce }
    const { url, flow } = intent === 'link' ? await oauthApi.startLink(provider, desktop) : await oauthApi.startLogin(provider, desktop)
    if (stale()) {
      cancelSignIn(nonce)
      return
    }
    rememberOAuthFlow(flow)
    rememberDesktopNonce(nonce)
    // Without both the listener can match no result and the exchange has no
    // flow secret: the dialog would wait until cancelled.
    if (storedDesktopNonce() !== nonce || !peekOAuthFlow()) {
      throw new Error('desktop sign-in state not stored')
    }
    useDesktopSignIn.setState({ active: { nonce, intent } })
    await openInBrowser(url)
  } catch (err) {
    if (stale()) {
      if (nonce) {
        cancelSignIn(nonce)
      }
      return
    }
    if (nonce && useDesktopSignIn.getState().active?.nonce !== nonce) {
      cancelSignIn(nonce)
    }
    cancelDesktopSignIn()
    throw err
  }
  if (!stale()) {
    useDesktopSignIn.setState({ waiting: true })
  }
}

// The flow returns to the BACKEND's origin (ECONUMO_URL), where a tab pointed
// at a different backend has no flow secret and cannot finish the exchange, so
// it must not offer to start one — for either the login buttons or Settings'
// "Link" buttons; the linked list itself stays visible and unlink keeps
// working, since neither needs a return trip. Origins (not raw strings) so a
// trailing slash on a same-origin host doesn't look off-origin, and a malformed
// stored host fails closed instead of throwing.
export function oauthFlowCanReturnHere(): boolean {
  try {
    return new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}

// PASSWORD_LOGIN describes the instance serving this page. A custom backend on
// another origin cannot take the provider round trip back here, so there the
// password form stays and that backend decides whether it accepts passwords.
export function passwordLoginAvailable(): boolean {
  return isPasswordLoginAllowed() || !oauthFlowCanReturnHere()
}

export function usePasswordLoginAvailable(): boolean {
  return passwordLoginAvailable()
}

// A top-level navigation (Google and Apple require it).
export function openAuthorizationUrl(url: string): void {
  window.location.assign(url)
}

export function useProviders() {
  return useQuery({
    queryKey: PROVIDERS_QUERY_KEY,
    queryFn: () => oauthApi.getProviderList(),
    staleTime: Infinity,
  })
}

// The catalogue's "SSO" is a placeholder for the unnamed custom slot — once the
// deployment's provider list carries a configured name (e.g. "Authentik"), that
// takes precedence everywhere the provider is shown to the user.
export function providerDisplayName(id: string, providers: ProviderDto[] | undefined, t: (key: string) => string): string {
  const configured = providers?.find((p) => p.id === id)?.name
  if (configured) {
    return configured
  }
  const key = `auth.oauth.provider_name.${id}`
  const translated = t(key)
  return translated === key ? id : translated
}

// A start in the desktop window fails either at the shell (it would not open the browser) or at
// the server; only the first is the browser's fault. Explicit keys for the i18n key guard.
export function desktopStartErrorKey(error: unknown): string {
  return error instanceof ShellRequestError ? 'auth.oauth.desktop.browser_failed' : 'auth.oauth.errors.provider_error'
}

export function useStartOAuth() {
  return useMutation({
    mutationFn: async ({ provider, intent }: { provider: OAuthProviderId; intent: 'login' | 'link' }) => {
      if (inDesktopShell()) {
        await startInDesktopShell(provider, intent)
        return
      }
      const { url, flow } = intent === 'link'
        ? await oauthApi.startLink(provider)
        : await oauthApi.startLogin(provider)
      rememberOAuthFlow(flow)
      openAuthorizationUrl(url)
    },
  })
}

export function useExchangeHandoff() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ code, flow }: { code: string; flow: string }) => oauthApi.exchangeHandoff(code, flow),
    onSuccess: async (data) => {
      // The new session may belong to a different user. Dropping only the
      // persisted snapshot would leave the previous user's profile and
      // accounts live in memory, still inside their staleTime — so cancel what
      // is in flight and empty the cache too.
      await queryClient.cancelQueries()
      endAppsSession(queryClient)
      endAuditSession(queryClient)
      await clearPersistedQueryCache()
      await forgetOtherUsersBankConnections(data.user.id)
      queryClient.clear()
      setToken(data.token, data.user.id)
      // After the token is stored, for the same reason as the password login
      // (see useLogin): an unawaited probe must not 401 its way into a logout.
      oauthApi.refreshAuthMethodFlags()
      trackEvent(METRICS.OAUTH_LOGIN_COMPLETED)
      // In the desktop window the callback page is reached only from a browser sign-in.
      if (inDesktopShell()) {
        trackEvent(METRICS.DESKTOP_BROWSER_SIGN_IN)
      }
      if (isFreshAccount(data.user.createdAt)) {
        trackEvent(METRICS.OAUTH_ACCOUNT_CREATED)
      }
    },
  })
}

// The exchange response does not say whether the callback provisioned the
// account; a createdAt within the last two minutes is the proxy (the handoff
// itself lives sixty seconds). createdAt is the frozen UTC "YYYY-MM-DD HH:mm:ss".
export function isFreshAccount(createdAt: string, now: Date = new Date()): boolean {
  if (typeof createdAt !== 'string') {
    return false
  }
  const created = Date.parse(createdAt.replace(' ', 'T') + 'Z')
  return Number.isFinite(created) && now.getTime() - created < 2 * 60 * 1000
}
