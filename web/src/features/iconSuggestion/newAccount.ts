import { onlineManager, type QueryClient } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import { suggestIcon } from '@/api/onboarding'
import { queryKeys } from '@/app/queryKeys'
import { isAiDecisionsEnabled } from '@/lib/config'
import { userAiIconsActive } from '@/features/user/queries'

// the server gives up on the provider after 8 s; this only covers a request that never answers
const WAIT_MS = 10_000
// a long import may create many accounts; the server rate-limits suggestions per user
const MAX_IN_FLIGHT = 4

export type AccountIconFor = (name: string, currencyId: string) => Promise<string>

// The icon the AI suggests for an account about to be created ('' for none, a failure or a late
// answer included), or undefined when no suggestion may be asked for: without an AI provider,
// offline, or with the user's AI or "Suggest icons" option off or readonly access. Accounts may share icons, so
// nothing is excluded.
export function newAccountIconSuggester(
  queryClient: QueryClient,
  currencyCode: (currencyId: string) => string | null,
): AccountIconFor | undefined {
  if (!isAiDecisionsEnabled() || !onlineManager.isOnline() || !userAiIconsActive(queryClient.getQueryData<CurrentUserDto>(queryKeys.user))) return undefined
  let running = 0
  const waiting: (() => void)[] = []
  const acquire = async () => {
    if (running >= MAX_IN_FLIGHT) await new Promise<void>((resolve) => waiting.push(resolve))
    else running++
  }
  const release = () => {
    const next = waiting.shift()
    if (next) next()
    else running--
  }
  return async (name, currencyId) => {
    await acquire()
    // the wait starts with the request, not while it is queued
    const controller = new AbortController()
    const timer = setTimeout(() => controller.abort(), WAIT_MS)
    try {
      const currency = currencyCode(currencyId)
      return await suggestIcon({ kind: 'account', name: name.trim(), ...(currency ? { currency } : {}) }, controller.signal)
    } catch {
      return ''
    } finally {
      clearTimeout(timer)
      release()
    }
  }
}
