import * as recurringApi from '@/api/recurring'
import type { RecurringDto } from '@/api/dto/recurring'
import { editedOverlay, matchesOnEdited } from '@/lib/keptKeyRecovery'
import { amountError } from '@/features/transactions/useTransactionForm'
import { buildRecurringPayload, type RecurringFormState } from './useRecurringForm'

// A list read of its own, started now: a cached or in-flight one may predate the commit.
export async function findSavedRecurring(id: string): Promise<RecurringDto | undefined> {
  const items = await recurringApi.getRecurringList()
  return items.find((r) => r.id === id)
}

export function recurringMatches(form: RecurringFormState, saved: RecurringDto, edited: ReadonlySet<string>): boolean {
  return matchesOnEdited(edited, buildRecurringPayload(form), saved, { amount: amountError(form.amount, true) === null })
}

export function recurringOverlay(form: RecurringFormState, saved: RecurringDto, edited: ReadonlySet<string>): Partial<RecurringFormState> {
  return editedOverlay(edited, form, saved)
}
