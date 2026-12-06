import { UserOptions, type CurrentUserDto } from '@/api/dto/user'
import { deriveAccessState } from './access'
import { setAnalyticsUser } from './analytics'
import { rememberHasPassword } from './analyticsAuthMethods'
import { analyticsUserId } from './analyticsId'
import { rememberAnalyticsPreference } from './analyticsPreference'
import { setAnalyticsAccessState } from './metrics'

// Must run before the first event of a new session: a profile switch has
// cleared the identity, and the opt-out mirror may still be the previous
// user's.
export function primeSessionAnalytics(user: CurrentUserDto): void {
  setAnalyticsAccessState(deriveAccessState(user.accessLevel, user.accessUntil))
  setAnalyticsUser(analyticsUserId(user.id))
  rememberHasPassword(user.hasPassword !== false)
  rememberAnalyticsPreference(user.options.find((o) => o.name === UserOptions.ANALYTICS)?.value !== '0')
}
