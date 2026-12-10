import { renderHook } from '@testing-library/react'
import { placeholderIcon } from '@/lib/icons'
import { moneyFormatter } from '@/lib/money'
import { fixtureDeRecipe } from '@/test/fixtures'
import { formatSigned, useAccountView } from './accountView'
import type { PreparedRow, WizardAnswers } from './prepare'

vi.mock('@/features/user/queries', () => ({ useUserData: () => ({ data: { id: 'me' } }) }))
vi.mock('@/features/currencies/queries', () => ({ useCurrencies: () => ({ data: [{ id: 'cur-usd', code: 'USD' }] }) }))
vi.mock('@/features/accounts/queries', () => ({ useAccounts: () => ({ data: [] }) }))

const view = (account: WizardAnswers['account'], row: Partial<PreparedRow> | null = null) =>
  renderHook(() => useAccountView({ account } as WizardAnswers)).result.current(row as PreparedRow | null)

it('previews a new account with the placeholder icon it is created with', () => {
  expect(view({ kind: 'new', name: 'Main', currencyId: 'cur-usd' }).icon).toBe(placeholderIcon)
})

it('previews an account a row names that does not exist yet with the placeholder', () => {
  const account = { kind: 'column', column: 'Account', currencyId: 'cur-usd', currencies: {} } as unknown as WizardAnswers['account']
  expect(view(account, { account: 'Brand new' }).icon).toBe(placeholderIcon)
})

it('previews no account yet with the placeholder', () => {
  expect(view(null as unknown as WizardAnswers['account']).icon).toBe(placeholderIcon)
})

describe('formatSigned', () => {
  const money = moneyFormatter({ recipe: fixtureDeRecipe, lang: 'de' })
  const EUR = { symbol: '€', code: 'EUR', fractionDigits: 2 }

  it('income takes a plus, a spend U+2212', () => {
    expect(formatSigned(money, '4.5', EUR).text).toBe('+4,50\u00a0€')
    expect(formatSigned(money, '-4.5', EUR).text).toBe('\u22124,50\u00a0€')
  })

  it('zero carries no sign', () => {
    expect(formatSigned(money, '0', EUR).text).toBe('0,00\u00a0€')
    expect(formatSigned(money, '-0.00', EUR).text).toBe('0,00\u00a0€')
  })

  it('keeps every digit the file carries, up to 20', () => {
    expect(formatSigned(money, '0.12345678901234567891', EUR).text).toBe('+0,12345678901234567891\u00a0€')
  })

  it('a spend below the eighth decimal is still a spend', () => {
    expect(formatSigned(money, '-0.000000001', EUR)).toEqual({ income: false, text: '\u22120,000000001\u00a0€' })
  })
})
