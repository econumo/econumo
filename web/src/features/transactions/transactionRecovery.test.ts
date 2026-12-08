import type { AccountDto } from '@/api/dto/account'
import type { TransactionDto } from '@/api/dto/transaction'
import { fixtureAccounts, fixtureOwner } from '@/test/fixtures'
import { transactionMatches, transactionOverlay } from './transactionRecovery'
import type { TransactionFormState } from './useTransactionForm'

const jpyAccount: AccountDto = {
  ...(fixtureAccounts[2] as AccountDto),
  id: 'a-jpy',
  name: 'Yen',
  currency: { ...fixtureAccounts[2].currency, id: 'cur-jpy', code: 'JPY', name: 'Yen', symbol: '¥', fractionDigits: 0 },
}
const accounts = [...(fixtureAccounts as AccountDto[]), jpyAccount]

// a USD -> EUR transfer of 100 -> 92
const saved: TransactionDto = {
  id: 't1', type: 'transfer', accountId: 'a1', accountRecipientId: 'a3', amount: '100', amountRecipient: '92',
  categoryId: null, payeeId: null, tagId: null, labelIds: [], description: '', date: '2030-08-20 10:00:00',
  author: fixtureOwner, recurringId: null, isImported: 0, isAiAssigned: 0,
}

const form = (over: Partial<TransactionFormState> = {}): TransactionFormState => ({
  id: 't1', isNew: true, type: 'transfer', accountId: 'a1', accountRecipientId: 'a3', amount: '100',
  amountRecipient: '92', categoryId: null, payeeId: null, tagId: null, labelIds: [], description: '',
  date: '2030-08-20 10:00:00', ...over,
})

describe('transactionOverlay', () => {
  it('a recipient changed EUR -> JPY carries the recipient amount the form shows', () => {
    const overlay = transactionOverlay(form({ accountRecipientId: 'a-jpy', amountRecipient: '15000' }), saved, new Set(['accountRecipientId']), accounts)
    expect(overlay).toMatchObject({ accountRecipientId: 'a-jpy', amountRecipient: '15000' })
  })

  it('swapped accounts carry the recipient amount the form shows', () => {
    const overlay = transactionOverlay(
      form({ accountId: 'a3', accountRecipientId: 'a1', amountRecipient: '108.70' }),
      saved,
      new Set(['accountId', 'accountRecipientId']),
      accounts,
    )
    expect(overlay).toMatchObject({ accountId: 'a3', accountRecipientId: 'a1', amountRecipient: '108.70' })
  })

  it('an untouched cross-currency pair keeps the saved recipient amount', () => {
    const overlay = transactionOverlay(form({ amount: '110', amountRecipient: '101.20' }), saved, new Set(['amount']), accounts)
    expect(overlay).toEqual({ amount: '110' })
  })

  it('a pair made same-currency follows the amount', () => {
    const overlay = transactionOverlay(form({ accountRecipientId: 'a2', amountRecipient: '100' }), saved, new Set(['accountRecipientId']), accounts)
    expect(overlay).toMatchObject({ accountRecipientId: 'a2', amountRecipient: '' })
  })

  it('a pair another editor changed meanwhile asks for a new recipient amount', () => {
    // the user changed the sender; the saved row's recipient moved to JPY elsewhere
    const elsewhere = { ...saved, accountRecipientId: 'a-jpy', amountRecipient: '15000' }
    const overlay = transactionOverlay(form({ accountId: 'a2', amountRecipient: '92' }), elsewhere, new Set(['accountId']), accounts)
    expect(overlay).toMatchObject({ accountId: 'a2', amountRecipient: '' })
  })

  it('a typed recipient amount is dropped when another editor changed the recipient', () => {
    const elsewhere = { ...saved, accountRecipientId: 'a-jpy', amountRecipient: '15000' }
    const overlay = transactionOverlay(form({ amountRecipient: '95' }), elsewhere, new Set(['amountRecipient']), accounts)
    expect(overlay).toEqual({ amountRecipient: '' })
  })

  it('an edited recipient amount does not match a saved transfer whose recipient changed elsewhere', () => {
    const elsewhere = { ...saved, accountRecipientId: 'a-jpy', amountRecipient: '95' }
    expect(transactionMatches(form({ amountRecipient: '95' }), elsewhere, new Set(['amountRecipient']))).toBe(false)
  })
})
