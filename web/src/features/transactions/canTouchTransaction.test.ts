import { describe, expect, it } from 'vitest'
import type { AccountDto } from '@/api/dto/account'
import { canTouchTransaction } from './canTouchTransaction'
import type { ViewTransaction } from './useAccountTransactions'

const me = 'me'
const account = (id: string, role?: 'admin' | 'user' | 'guest'): AccountDto =>
  ({
    id,
    owner: { id: role ? 'owner' : me },
    sharedAccess: role ? [{ user: { id: me }, role, isAccepted: 1 }] : [],
  }) as unknown as AccountDto

const transfer = (from: AccountDto | undefined, to: AccountDto | undefined, toId: string | null = to?.id ?? 'hidden'): ViewTransaction =>
  ({ type: 'transfer', account: from, accountRecipient: to, accountRecipientId: toId }) as unknown as ViewTransaction

describe('canTouchTransaction', () => {
  it('lets a transfer be changed only with write access to both accounts', () => {
    expect(canTouchTransaction(transfer(account('a', 'user'), account('b')), true, me)).toBe(true)
    expect(canTouchTransaction(transfer(account('a', 'user'), account('b', 'guest')), true, me)).toBe(false)
    expect(canTouchTransaction(transfer(account('a', 'guest'), account('b')), true, me)).toBe(false)
    expect(canTouchTransaction(transfer(account('a', 'user'), undefined), true, me)).toBe(false)
  })

  it('keeps a recurring transfer row to a read-only account changeable', () => {
    const row = { ...transfer(account('a', 'user'), account('b', 'guest')), recurring: {} } as unknown as ViewTransaction
    expect(canTouchTransaction(row, true, me)).toBe(true)
  })

  it('keeps a transfer stored without a recipient deletable', () => {
    expect(canTouchTransaction(transfer(account('a'), undefined, null), true, me)).toBe(true)
  })

  it('follows the account for other types', () => {
    const expense = { type: 'expense', account: account('a') } as unknown as ViewTransaction
    expect(canTouchTransaction(expense, true, me)).toBe(true)
    expect(canTouchTransaction(expense, false, me)).toBe(false)
  })
})
