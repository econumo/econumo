import type { QueryClient } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { userAiIconsActive } from '@/features/user/queries'
import { isAiDecisionsEnabled } from '@/lib/config'
import { placeholderIcon } from '@/lib/icons'

// like the import suggestion refresh: the server's background answer is usually in by then
export const ICON_REFRESH_DELAY_MS = 15_000

export type CreatedIconKind = 'category' | 'account' | 'envelope'

// what shows the item's icon: a category also shows in the budget views and on its debt
const shownIn: Record<CreatedIconKind, readonly (readonly string[])[]> = {
  category: [queryKeys.categories, queryKeys.budget, queryKeys.budgetPlan, queryKeys.debts],
  account: [queryKeys.accounts, queryKeys.budget, queryKeys.budgetPlan],
  envelope: [queryKeys.budget, queryKeys.budgetPlan, queryKeys.debts],
}

// The server gives an item created on the placeholder an AI icon in the background, after the
// create; one refetch later shows it without a reload. Nothing is waited for when the item has
// an icon or no icon can come (no decision model, the user's AI or "Suggest icons" off, readonly).
// Module-level, like the import refreshes: closing the dialog that created the item must not
// cancel it; a sign-out or another user meanwhile does.
export function scheduleIconRefresh(queryClient: QueryClient, kind: CreatedIconKind, icon: string): void {
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
  if (icon !== placeholderIcon || !isAiDecisionsEnabled() || !user || !userAiIconsActive(user)) return
  setTimeout(() => {
    if (queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id !== user.id) return
    for (const queryKey of shownIn[kind]) void queryClient.invalidateQueries({ queryKey })
  }, ICON_REFRESH_DELAY_MS)
}
