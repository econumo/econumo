import { act, render, screen, waitFor } from '@testing-library/react'
import type { AccountDto } from '@/api/dto/account'
import { recipeKey } from '@/lib/numberFormat/recipe'
import { fixtureAccounts, fixtureDeRecipe } from '@/test/fixtures'
import { setStoredRecipe, userClient, userClientWrapper } from '@/test/moneyFormat'
import { browserRecipe } from '@/features/numberFormat/useNumberFormat'
import { AccountTile } from './AccountTile'

const fit = vi.hoisted(() => ({ level: 0, keys: [] as string[] }))
vi.mock('@/hooks/useFitLevel', () => ({
  useFitLevel: (_count: number, _floor: number, key: string) => {
    fit.keys.push(key)
    return [fit.level, () => {}]
  },
}))

const account = (over: Partial<AccountDto> = {}) => ({ ...fixtureAccounts[0], ...over }) as AccountDto

beforeEach(() => {
  fit.level = 0
  fit.keys = []
})

function renderTile(a: AccountDto, client = userClient()) {
  render(<AccountTile account={a} onOpen={() => {}} />, { wrapper: userClientWrapper(client) })
  return client
}

const balance = () => screen.getByTitle('Cash').parentElement?.nextElementSibling?.firstElementChild?.textContent

it('the fit key carries the number format, so a format change measures again', async () => {
  const client = renderTile(account())
  expect(fit.keys.at(-1)).toContain(recipeKey(browserRecipe()))
  const before = fit.keys.at(-1)
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(fit.keys.at(-1)).toContain(recipeKey(fixtureDeRecipe)))
  expect(fit.keys.at(-1)).not.toBe(before)
})

it('writes the full balance with the currency decimals', () => {
  renderTile(account({ balance: '1234.5' }))
  expect(balance()).toBe('$1,234.50')
})

it('whole units only from one unit up', () => {
  fit.level = 1
  renderTile(account({ balance: '1234.56' }))
  expect(balance()).toBe('$1,235')
})

it('a balance under one unit keeps its digits at every level', () => {
  fit.level = 2
  renderTile(account({ balance: '0.5' }))
  expect(balance()).toBe('$0.50')
})

it('compact from a thousand up, whole units below it', () => {
  fit.level = 2
  renderTile(account({ balance: '1234.56' }))
  expect(balance()).toBe('$1.2K')
})

it('compact level under a thousand reads whole units', () => {
  fit.level = 2
  renderTile(account({ balance: '999.4' }), userClient(fixtureDeRecipe))
  expect(balance()).toBe('999 $')
})

it('a tile with holds at the bank carries the clock mark', () => {
  render(<AccountTile account={account()} pending onOpen={() => {}} />, { wrapper: userClientWrapper(userClient()) })
  expect(screen.getByRole('img', { name: 'Pending bank transactions' })).toBeInTheDocument()
})

it('no mark by default', () => {
  renderTile(account())
  expect(screen.queryByRole('img', { name: 'Pending bank transactions' })).toBeNull()
})
