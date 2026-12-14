import type { AccountDto } from '@/api/dto/account'
import { BudgetElementType, UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { Id } from '@/api/types'
import { hasAccountAdminAccess } from '@/features/connections/shared'

export const isEnvelopeType = (type: BudgetElementType): boolean =>
  type === BudgetElementType.ENVELOPE || type === BudgetElementType.INCOME_ENVELOPE

type IconElement = { id: Id; type: BudgetElementType; icon: string }
type IconStructure = { meta: { id: Id }; structure: { elements: IconElement[] } }

// The icons a new envelope's suggestion avoids: the budget's other envelopes. get-budget
// leaves income envelopes out, so this budget's plan structure adds them; null until that plan
// is loaded, so no suggestion is made against half the list. The budget's icon of an envelope
// wins over the plan's, which may be older.
export function envelopeIconsTaken(budget: IconStructure | null | undefined, plan: IconStructure | null | undefined, exceptId: Id | undefined): string[] | null {
  if (!budget || !plan || plan.meta.id !== budget.meta.id) return null
  const byId = new Map<Id, string>()
  for (const source of [budget, plan]) {
    for (const el of source.structure.elements) {
      if (isEnvelopeType(el.type) && el.id !== exceptId && !byId.has(el.id)) byId.set(el.id, el.icon)
    }
  }
  return [...byId.values()]
}

export interface EditableElement {
  id: Id
  type: BudgetElementType
  ownerUserId: Id | null
}

/**
 * Whether the caller may open an element's own edit dialog, by the right the
 * backend enforces on the matching update endpoint: the owner or an admin of
 * the budget for an envelope (it is structure), row ownership for a category or tag (update-category/update-tag
 * answer anyone else with NotFound), an owner or admin grant for a savings
 * account. null: there is nothing to edit (Uncategorized).
 */
export function elementEditAccess(el: EditableElement, userId: Id | undefined, structureEditable: boolean, accounts: AccountDto[]): boolean | null {
  if (el.id === UNCATEGORIZED_ID) {
    return null
  }
  if (isEnvelopeType(el.type)) {
    return structureEditable
  }
  if (!userId) {
    return false
  }
  if (el.type === BudgetElementType.SAVINGS) {
    // a deleted account is gone from the list and has no dialog to open
    const account = accounts.find((a) => a.id === el.id)
    return account ? hasAccountAdminAccess(account, userId) : false
  }
  return el.ownerUserId === userId
}
