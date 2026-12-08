import type { Id } from '../types'
import type { AccountDto } from './account'
import type { TransactionBodyDto, TransactionDto, TransactionType } from './transaction'

export type RecurringSchedule = 'weekly' | 'biweekly' | 'monthly' | 'bimonthly' | 'quarterly' | 'yearly'

export interface CreateRecurringDto {
  type: TransactionType
  accountId: Id
  accountRecipientId: Id | null
  amount: string
  categoryId: Id | null
  payeeId: Id | null
  tagId: Id | null
  /** full replacement set, exactly as CreateTransactionDto.labelIds */
  labelIds: Id[]
  description: string
  schedule: RecurringSchedule
  nextPaymentAt: string
  /** last payment date; null = no end. Update always sends it (omitting keeps the stored one) */
  endsAt: string | null
  /** create only: an existing transaction the template is made FROM — the
      backend links it to the new template (its recurringId) in the same write */
  sourceTransactionId?: Id
}

export type UpdateRecurringDto = CreateRecurringDto & { id: Id }

export interface RecurringDto extends CreateRecurringDto {
  id: Id
  ownerUserId: Id
  completedAt: string | null
}

/** labelIds is optional here, and absent differs from empty:
 *  omitted  -> the created transaction inherits the TEMPLATE's labels
 *  a list   -> it gets exactly that list
 *  []       -> it gets none
 *  So a surface that lets the user edit the chips must always send the field
 *  (even empty), and one that does not must omit it rather than guess. */
export interface PostRecurringPayload extends Omit<TransactionBodyDto, 'labelIds'> {
  recurringId: Id
  labelIds?: Id[]
  /** the occurrence the user acted on (the template's nextPaymentAt as shown);
   *  a different stored date refuses with recurring.occurrence_moved */
  expectedNextPaymentAt: string
}

export interface SkipRecurringPayload {
  id: Id
  expectedNextPaymentAt: string
}

export interface PostRecurringResult {
  item: TransactionDto
  accounts: AccountDto[]
  nextPaymentAt: string
}
