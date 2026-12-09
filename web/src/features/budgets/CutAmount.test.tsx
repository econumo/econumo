import { act, render, screen, waitFor } from '@testing-library/react'
import { fixtureDeRecipe } from '@/test/fixtures'
import { setStoredRecipe, userClient, userClientWrapper } from '@/test/moneyFormat'
import { CutAmount } from './CutAmount'

let overflowing = true
beforeEach(() => {
  overflowing = true
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(() => (overflowing ? 200 : 50))
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => 100)
})
afterEach(() => vi.restoreAllMocks())

it('starts again from the full figure when the number format changes at the same width', async () => {
  const client = userClient()
  const forms = ['54,455,094.34', '54.5M', '54M']
  render(
    <span data-testid="cell">
      <CutAmount forms={forms} />
    </span>,
    { wrapper: userClientWrapper(client) },
  )
  expect(screen.getByTestId('cell')).toHaveTextContent('54M')

  // the same forms (a test stand-in for figures whose text the change leaves alone) now fit:
  // only a re-measure on the format change brings the full one back
  overflowing = false
  act(() => setStoredRecipe(client, fixtureDeRecipe))
  await waitFor(() => expect(screen.getByTestId('cell')).toHaveTextContent('54,455,094.34'))
})
