import type { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { isAiEnabled } from '@/lib/config'

// when, after a sync, the AI job's answer is looked for: its suggestions, the categories and
// payees it assigned (and the payees it created)
export const SUGGESTION_REFRESH_DELAYS_MS = [15_000, 60_000]

let suggestionRefresh: ReturnType<typeof setTimeout>[] = []

// What an import writes on the ledger. The accounts list carries the revisions that make the
// transaction sync download the changed accounts; the low balance warnings follow the balances.
export function invalidateLedgerViews(queryClient: QueryClient): void {
  for (const queryKey of [queryKeys.transactions, queryKeys.accounts, queryKeys.budget, queryKeys.budgetPlan, queryKeys.debts, queryKeys.budgetTransactions, queryKeys.notifications]) {
    void queryClient.invalidateQueries({ queryKey })
  }
}

export function cancelSuggestionRefresh(): void {
  suggestionRefresh.forEach(clearTimeout)
  suggestionRefresh = []
}

// Module-level, like finishImport's AI refetches: leaving the page that ran the sync must not
// stop the suggestions from showing up.
export function scheduleSuggestionRefresh(queryClient: QueryClient): void {
  cancelSuggestionRefresh()
  if (!isAiEnabled()) return
  suggestionRefresh = SUGGESTION_REFRESH_DELAYS_MS.map((delay) =>
    setTimeout(() => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      void queryClient.invalidateQueries({ queryKey: queryKeys.payees })
      invalidateLedgerViews(queryClient)
    }, delay),
  )
}
