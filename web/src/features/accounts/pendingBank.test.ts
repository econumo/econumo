import type { ImportPendingTransactionDto } from '@/api/dto/imports'
import { signed } from '@/lib/money'
import { accountIdsWithPending, oldestCheckedAt, pendingForAccount, pendingHint, showsSourceNames } from './pendingBank'

function row(over: Partial<ImportPendingTransactionDto>): ImportPendingTransactionDto {
  return {
    id: 'p1',
    accountId: 'a1',
    sourceId: 's1',
    sourceName: 'Bank Bridge',
    payee: 'Corner Coffee',
    description: '',
    amount: '-4.50',
    currency: 'USD',
    date: '2026-07-02 09:30:00',
    checkedAt: '2026-07-03 10:00:00',
    ...over,
  }
}

describe('pendingHint', () => {
  it('sums rows in the account currency', () => {
    expect(pendingHint([row({ amount: '-4.50' }), row({ id: 'p2', amount: '-62.18' })], 'USD')).toEqual({ kind: 'sum', amount: '-66.68' })
  })

  it('counts rows when any currency differs', () => {
    const rows = [row({}), row({ id: 'p2', currency: 'EUR' }), row({ id: 'p3' })]
    expect(pendingHint(rows, 'USD')).toEqual({ kind: 'count', count: 3 })
  })

  it('is null for no rows', () => {
    expect(pendingHint([], 'USD')).toBeNull()
  })

  it('keeps a positive sum positive for the signed format', () => {
    const hint = pendingHint([row({ amount: '12.00' })], 'USD')
    expect(hint).toEqual({ kind: 'sum', amount: '12' })
    expect(signed(hint && hint.kind === 'sum' ? hint.amount : '0', (a) => a)).toBe('+12')
  })
})

describe('oldestCheckedAt', () => {
  it('skips empty values and picks the earliest', () => {
    const rows = [
      row({ checkedAt: '2026-07-03 10:00:00' }),
      row({ id: 'p2', checkedAt: '' }),
      row({ id: 'p3', checkedAt: '2026-07-01 08:00:00' }),
    ]
    expect(oldestCheckedAt(rows)).toBe('2026-07-01 08:00:00')
  })

  it('is empty when no row was checked', () => {
    expect(oldestCheckedAt([row({ checkedAt: '' })])).toBe('')
    expect(oldestCheckedAt([])).toBe('')
  })
})

describe('showsSourceNames', () => {
  it('is false for one source', () => {
    expect(showsSourceNames([row({}), row({ id: 'p2' })])).toBe(false)
  })

  it('is true for two sources sharing a name', () => {
    expect(showsSourceNames([row({}), row({ id: 'p2', sourceId: 's2' })])).toBe(true)
  })
})

describe('pendingForAccount', () => {
  it('filters by account and keeps server order', () => {
    const items = [row({ id: 'x', accountId: 'a0' }), row({ id: 'u', date: '' }), row({ id: 'd2' }), row({ id: 'y', accountId: 'a2' }), row({ id: 'd1' })]
    expect(pendingForAccount(items, 'a1').map((r) => r.id)).toEqual(['u', 'd2', 'd1'])
  })

  it('is empty for no data', () => {
    expect(pendingForAccount(undefined, 'a1')).toEqual([])
  })
})

describe('accountIdsWithPending', () => {
  it('collects every account with a row', () => {
    expect(accountIdsWithPending([row({}), row({ id: 'p2', accountId: 'a2' }), row({ id: 'p3' })])).toEqual(new Set(['a1', 'a2']))
    expect(accountIdsWithPending(undefined)).toEqual(new Set())
  })
})
