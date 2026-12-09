import { act, render, screen, waitFor } from '@testing-library/react'
import { fixtureDeRecipe } from '@/test/fixtures'
import { setStoredRecipe, userClient, userClientWrapper } from '@/test/moneyFormat'
import { MonthFit } from './MonthFit'

let overflowing = true
beforeEach(() => {
  overflowing = true
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => (overflowing ? 200 : 50))
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => 100)
})
afterEach(() => vi.restoreAllMocks())

it('fits the month again when the number format changes at the same width', async () => {
  const client = userClient()
  const { container } = render(
    <MonthFit contentKey="month" columns={[]} nameFloor="5rem" compactNameFloor="3rem">
      <span data-testid="figure">1</span>
    </MonthFit>,
    { wrapper: userClientWrapper(client) },
  )
  const table = () => container.querySelector<HTMLElement>('[data-fit]')!
  expect(screen.getByTestId('figure')).toBeInTheDocument()
  expect(table().dataset.fit).toBe('2')

  overflowing = false
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(table().dataset.fit).toBe('0'))
})
