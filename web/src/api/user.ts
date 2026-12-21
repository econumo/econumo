import { api, apiUrl } from './client'
import type { RetiredSession } from '@/lib/retiredSession'
import type { Id } from './types'
import type { BillingAccessDto, CreatedPersonalTokenDto, CurrentUserDto, CurrentUserResponseDto, LogoutResultDto, RequestUserDeletionResultDto, PersonalTokenDto, SessionDto, UserLoginItemDto } from './dto/user'
import { primeSessionAnalytics } from '@/lib/sessionAnalytics'
import { rememberSessionUser } from '@/lib/storage'
import { refreshAuthMethodFlags } from './oauth'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'

// login-user is the one endpoint that responds with a bare {token, user}
// body instead of the standard {success, message, data} envelope.
export async function login(username: string, password: string): Promise<UserLoginItemDto> {
  const response = await api.post<UserLoginItemDto>(apiUrl('/api/v1/user/login-user'), { username, password })
  return response.data
}

export async function confirmEmail(username: string, code: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/confirm-email'), { username, code })
}

// Returns the seconds to wait before another code may be requested, read from
// the standard Retry-After header. The server owns this number and enforces it,
// so a reload or a second tab cannot shorten the wait; the client only renders
// the countdown.
export async function resendVerificationCode(username: string): Promise<number> {
  const response = await api.post(apiUrl('/api/v1/user/resend-verification-code'), { username })
  const seconds = Number(response.headers?.['retry-after'])
  return Number.isFinite(seconds) && seconds > 0 ? seconds : 0
}

export const LOGOUT_TIMEOUT_MS = 5_000

export async function logout(retired: RetiredSession): Promise<LogoutResultDto> {
  const response = await api.post<Envelope<LogoutResultDto>>(`${retired.base}/api/v1/user/logout-user`, undefined, {
    retired: { token: retired.token, base: retired.base, push: false },
    timeout: LOGOUT_TIMEOUT_MS,
  })
  return response.data.data
}

export async function register(email: string, password: string, name: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/register-user'), { email, password, name })
}

// update-name/currency/budget echo the refreshed user (incl. the synthetic currency_id option)
export async function updateName(name: string): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-name'), { name })
  return response.data.data.user
}

export async function updateAvatar(icon: string, color: string): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-avatar'), { icon, color })
  return response.data.data.user
}

export async function updatePassword(oldPassword: string, newPassword: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/update-password'), { oldPassword, newPassword })
}

export async function requestEmailChange(newEmail: string, password: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/request-email-change'), { newEmail, password })
}

export async function confirmEmailChange(code: string): Promise<CurrentUserDto> {
  const response = await api.post<Envelope<CurrentUserDto>>(apiUrl('/api/v1/user/confirm-email-change'), { code })
  return response.data.data
}

export async function requestUserDeletion(password: string): Promise<RequestUserDeletionResultDto> {
  const response = await api.post<Envelope<RequestUserDeletionResultDto>>(apiUrl('/api/v1/user/request-user-deletion'), { password })
  return response.data?.data ?? {}
}

export async function confirmUserDeletion(code: string, opts?: { timeout?: number }): Promise<void> {
  await api.post(apiUrl('/api/v1/user/confirm-user-deletion'), { code }, { timeout: opts?.timeout })
}

export async function scheduleUserDeletion(code: string, opts?: { timeout?: number }): Promise<void> {
  await api.post(apiUrl('/api/v1/user/schedule-user-deletion'), { code }, { timeout: opts?.timeout })
}

// Returns the seconds to wait before another code may be requested, same
// Retry-After contract as resendVerificationCode.
export async function resendEmailChangeCode(): Promise<number> {
  const response = await api.post(apiUrl('/api/v1/user/resend-email-change-code'), {})
  const seconds = Number(response.headers?.['retry-after'])
  return Number.isFinite(seconds) && seconds > 0 ? seconds : 0
}

export async function updateCurrency(currency: string, currencyId: Id): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-currency'), { currency, currencyId })
  return response.data.data.user
}

export async function updateAnalytics(enabled: boolean): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-analytics'), { enabled })
  return response.data.data.user
}

export async function updateAi(enabled: boolean): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-ai'), { enabled })
  return response.data.data.user
}

export async function updateNumberFormat(recipe: NumberRecipe, onlyIfUnset: boolean): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-number-format'), { recipe, onlyIfUnset })
  return response.data.data.user
}

export async function updateInactivityPeriod(months: number): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-inactivity-period'), { months })
  return response.data.data.user
}

export async function updateAiSuggestions(body: { suggestRules: boolean; suggestFill: boolean; suggestIcons: boolean; importFiles: boolean }): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-ai-suggestions'), body)
  return response.data.data.user
}

export async function updateOnboarding(value: string): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-onboarding'), { value })
  return response.data.data.user
}

export async function updateLastSeenVersion(version: string): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-last-seen-version'), { version })
  return response.data.data.user
}

export async function updateDefaultBudget(budgetId: Id): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/update-budget'), { value: budgetId })
  return response.data.data.user
}

export async function getUserData(): Promise<CurrentUserDto> {
  const response = await api.get<CurrentUserResponseDto>(apiUrl('/api/v1/user/get-user-data'))
  const user = response.data.data.user
  rememberSessionUser(user.id)
  primeSessionAnalytics(user)
  refreshAuthMethodFlags()
  return user
}

export async function remindPassword(username: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/remind-password'), { username })
}

export async function resetPassword(username: string, code: string, password: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/reset-password'), { username, code, password })
}

export async function updateLanguage(language: string): Promise<void> {
  await api.post(apiUrl('/api/v1/user/update-language'), { language })
}

// skipHandoff completes over a pending install hand-off; without it the server refuses while one is pending.
export async function completeOnboarding(body: { skipHandoff?: boolean } = {}): Promise<CurrentUserDto> {
  const response = await api.post<CurrentUserResponseDto>(apiUrl('/api/v1/user/complete-onboarding'), body)
  return response.data.data.user
}

// Minted per click: the handoff token in the URL lives 10 minutes, so the
// link must never be prefetched or cached.
export async function createBillingLink(forUserId?: Id): Promise<string> {
  const response = await api.post<Envelope<{ url: string }>>(
    apiUrl('/api/v1/user/create-billing-link'),
    forUserId ? { for: forUserId } : {},
  )
  return response.data.data.url
}

interface Envelope<T> {
  data: T
}

export async function getSessionList(): Promise<SessionDto[]> {
  const response = await api.get<Envelope<SessionDto[]>>(apiUrl('/api/v1/user/get-session-list'))
  return response.data.data
}

export async function revokeSession(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/user/revoke-session'), { id })
}

export async function revokeOtherSessions(): Promise<void> {
  await api.post(apiUrl('/api/v1/user/revoke-other-sessions'))
}

export async function getPersonalTokenList(): Promise<PersonalTokenDto[]> {
  const response = await api.get<Envelope<PersonalTokenDto[]>>(apiUrl('/api/v1/user/get-personal-token-list'))
  return response.data.data
}

// expiresAt: a "YYYY-MM-DD HH:mm:ss" datetime, or null for a token that never expires.
// The Settings -> Personal tokens UI creates full-scope tokens; the Apple
// Wallet setup on Settings -> Data mints ingest-scope ones.
export async function createPersonalToken(
  name: string,
  expiresAt: string | null,
  scope: 'full' | 'ingest' = 'full',
): Promise<CreatedPersonalTokenDto> {
  const response = await api.post<Envelope<CreatedPersonalTokenDto>>(
    apiUrl('/api/v1/user/create-personal-token'),
    { name, scope, expiresAt: expiresAt ?? '' },
  )
  return response.data.data
}

export async function revokePersonalToken(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/user/revoke-personal-token'), { id })
}

export async function getBillingAccess(): Promise<BillingAccessDto> {
  const response = await api.get<Envelope<BillingAccessDto>>(apiUrl('/api/v1/user/get-billing-access'))
  return response.data.data
}
