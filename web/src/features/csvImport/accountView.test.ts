import { renderHook } from '@testing-library/react'
import { placeholderIcon } from '@/lib/icons'
import { useAccountView } from './accountView'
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
