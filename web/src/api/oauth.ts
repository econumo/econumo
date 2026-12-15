import { api, apiUrl } from './client'
import { backendHost } from '@/lib/config'
import { inDesktopShell } from '@/lib/desktopShell'
import type { UserLoginItemDto } from './dto/user'
import type { IdentityDto, OAuthProviderId, ProviderDto } from './dto/oauth'
import { primeSessionAnalytics } from '@/lib/sessionAnalytics'
import { rememberLinkedProviders } from '@/lib/analyticsAuthMethods'

interface Envelope<T> {
  data: T
}

export async function getProviderList(host: string = backendHost()): Promise<ProviderDto[]> {
  if (inDesktopShell() && new URL(host, window.location.href).origin !== window.location.origin) {
    throw new Error('the desktop window signs in only to its own server')
  }
  const response = await api.get<Envelope<ProviderDto[]>>(`${host}/api/v1/oauth/get-provider-list`)
  return response.data.data
}

// The flow secret binds the sign-in to this client: the callback carries no
// credential, so only whoever started the flow can redeem its handoff.
export interface StartOAuthResult {
  url: string
  flow: string
}

// The desktop window returns from the system browser through the shell's loopback listener.
export interface DesktopReturn {
  returnPort: number
  returnNonce: string
}

function startBody(provider: OAuthProviderId, desktop?: DesktopReturn) {
  return desktop ? { provider, client: 'desktop', returnPort: desktop.returnPort, returnNonce: desktop.returnNonce } : { provider, client: 'web' }
}

export async function startLogin(provider: OAuthProviderId, desktop?: DesktopReturn): Promise<StartOAuthResult> {
  const response = await api.post<Envelope<StartOAuthResult>>(apiUrl('/api/v1/oauth/start-login'), startBody(provider, desktop))
  return response.data.data
}

export async function startLink(provider: OAuthProviderId, desktop?: DesktopReturn): Promise<StartOAuthResult> {
  const response = await api.post<Envelope<StartOAuthResult>>(apiUrl('/api/v1/oauth/start-link'), startBody(provider, desktop))
  return response.data.data
}

// exchange-handoff answers with the bare {token, user} body like login-user,
// and primes the same analytics identity.
export async function exchangeHandoff(code: string, flow: string): Promise<UserLoginItemDto> {
  const response = await api.post<UserLoginItemDto>(apiUrl('/api/v1/oauth/exchange-handoff'), { code, flow })
  primeSessionAnalytics(response.data.user)
  return response.data
}

// The link callback parks the resolved identity behind a one-shot code instead
// of writing it: only this call — authenticated, and carrying the flow secret
// of the client that started the link — completes it.
export async function completeLink(code: string, flow: string): Promise<{ provider: OAuthProviderId }> {
  const response = await api.post<Envelope<{ provider: OAuthProviderId }>>(apiUrl('/api/v1/oauth/complete-link'), { code, flow })
  return response.data.data
}

export async function getIdentityList(): Promise<IdentityDto[]> {
  const response = await api.get<Envelope<IdentityDto[]>>(apiUrl('/api/v1/oauth/get-identity-list'))
  const identities = response.data.data
  // The one place the linked set is known for certain; every caller (the
  // Settings page and the post-link/unlink refetches) funnels through here,
  // so the analytics flags refresh without each call site remembering to.
  rememberLinkedProviders(identities.map((identity) => identity.provider))
  return identities
}

// Refreshes the analytics auth-method flags for a user who may never open
// Settings. Deliberately NOT a react-query query: nothing on screen consumes
// it, and a query in the cache would drag the shell's sync indicator amber on
// failure. Failure is silent for the same reason — the flags simply stay as
// they were rather than the app reporting a problem the user cannot act on.
export function refreshAuthMethodFlags(): void {
  void getIdentityList().catch(() => {})
}

export async function unlinkIdentity(provider: OAuthProviderId): Promise<void> {
  await api.post(apiUrl('/api/v1/oauth/unlink-identity'), { provider })
}
