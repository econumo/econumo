import { onlineManager, type QueryClient } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import { suggestIcon } from '@/api/onboarding'
import { queryKeys } from '@/app/queryKeys'
import { isAiDecisionsEnabled } from '@/lib/config'
import { userAiActive } from '@/features/user/queries'

// the server gives up on the provider after 8 s; this only covers a request that never answers
const WAIT_MS = 10_000

export type AccountIconFor = (name: string, currencyId: string) => Promise<string>

// The icon the AI suggests for an account about to be created ('' for none, a failure or a late
// answer included), or undefined when no suggestion may be asked for: without an AI provider,
// offline, or with the user's AI option off or readonly access. Accounts may share icons, so
// nothing is excluded.
export function newAccountIconSuggester(
  queryClient: QueryClient,
  currencyCode: (currencyId: string) => string | null,
): AccountIconFor | undefined {
  if (!isAiDecisionsEnabled() || !onlineManager.isOnline() || !userAiActive(queryClient.getQueryData<CurrentUserDto>(queryKeys.user))) return undefined
  return async (name, currencyId) => {
    const controller = new AbortController()
    const timer = setTimeout(() => controller.abort(), WAIT_MS)
    try {
      const currency = currencyCode(currencyId)
      return await suggestIcon({ kind: 'account', name: name.trim(), ...(currency ? { currency } : {}) }, controller.signal)
    } catch {
      return ''
    } finally {
      clearTimeout(timer)
    }
  }
}
