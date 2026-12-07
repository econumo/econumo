import { v7 as uuidv7 } from 'uuid'
import type { AccountDto } from '@/api/dto/account'
import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { Id } from '@/api/types'
import { evaluatedAmount, type TransactionFormState } from './useTransactionForm'

/** an existing row of the account owner's, or a name created at import */
export type DraftPick = { id: Id } | { newName: string }

export interface DraftValues {
  type: 'expense' | 'income'
  /** null: the row keeps the account it already goes to */
  accountId: Id | null
  /** "YYYY-MM-DD HH:MM:SS" */
  date: string
  /** a positive decimal; the type carries the sign */
  amount: string
  description: string
  category: DraftPick | null
  payee: DraftPick | null
  tag: DraftPick | null
  labels: DraftPick[]
}

export interface DraftKeepAccount {
  label: string
  /** whose lists the pickers show while the row keeps its account */
  ownerUserId: Id
  /** may add to that owner's lists */
  canCreate: boolean
}

export interface DraftOptions {
  initial: DraftValues
  /** accounts the row may move to */
  accounts: AccountDto[]
  /** offered first; choosing it returns `accountId: null`. Required when `initial.accountId` is null */
  keepAccount?: DraftKeepAccount
  /** the pickers show the chosen account owner's rows from these */
  lists: { categories: CategoryDto[]; payees: PayeeDto[]; tags: TagDto[]; labels: LabelDto[] }
  /** names created at import, offered with a "New" mark where the user may create */
  proposed: { categories: { name: string; income: boolean }[]; payees: string[]; tags: string[]; labels: string[] }
  onSave: (values: DraftValues) => void
  /** offered as "Undo edit" when given */
  onUndo?: () => void
}

export const KEEP_ACCOUNT = '__keep__'

// Form state holds ids only; a pending name rides there under a prefix no
// UUID can start with, and turns back into `{ newName }` on save.
const NEW_PREFIX = 'new:'

export const pendingValue = (name: string): Id => NEW_PREFIX + name

export const pendingNameOf = (value: Id | null): string | null =>
  value !== null && value.startsWith(NEW_PREFIX) ? value.slice(NEW_PREFIX.length) : null

const toValue = (pick: DraftPick): Id => ('id' in pick ? pick.id : pendingValue(pick.newName))

const toPick = (value: Id): DraftPick => {
  const name = pendingNameOf(value)
  return name === null ? { id: value } : { newName: name }
}

export function draftFormState(initial: DraftValues): TransactionFormState {
  return {
    id: uuidv7(),
    isNew: true,
    type: initial.type,
    accountId: initial.accountId ?? KEEP_ACCOUNT,
    accountRecipientId: null,
    amount: initial.amount,
    amountRecipient: '',
    categoryId: initial.category && toValue(initial.category),
    payeeId: initial.payee && toValue(initial.payee),
    tagId: initial.tag && toValue(initial.tag),
    labelIds: initial.labels.map(toValue),
    description: initial.description,
    date: initial.date,
  }
}

export function draftValuesOf(form: TransactionFormState, initial: DraftValues): DraftValues {
  return {
    type: form.type === 'income' ? 'income' : 'expense',
    accountId: form.accountId === KEEP_ACCOUNT ? null : form.accountId,
    date: form.date,
    // evaluating normalizes ("12.50" -> "12.5"): an untouched amount comes back
    // as given so it never reads as an edit
    amount: form.amount === initial.amount ? initial.amount : evaluatedAmount(form.amount),
    description: form.description,
    category: form.categoryId ? toPick(form.categoryId) : null,
    payee: form.payeeId ? toPick(form.payeeId) : null,
    tag: form.tagId ? toPick(form.tagId) : null,
    labels: form.labelIds.map(toPick),
  }
}

/** pending names to offer: the chosen ones, then the proposed ones no existing row already names */
export function pendingNames(proposed: string[], chosen: (Id | null)[], existing: { name: string }[]): string[] {
  const taken = new Set(existing.map((row) => row.name.toLowerCase()))
  const names: string[] = []
  const seen = new Set<string>()
  const add = (name: string) => {
    const key = name.toLowerCase()
    if (!seen.has(key)) {
      seen.add(key)
      names.push(name)
    }
  }
  chosen.map(pendingNameOf).forEach((name) => name !== null && add(name))
  proposed.filter((name) => !taken.has(name.toLowerCase())).forEach(add)
  return names
}
