import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { BridgeCallbackPage } from './BridgeCallbackPage'
import { offerCallback } from './callback'

vi.mock('./callback', () => ({ offerCallback: vi.fn() }))

const ADDRESS = 'https://econumo.example.com/import/bridge-callback?code=demo&state=Zk3'
const TAKEN = 'https://econumo.example.com/import/bridge-callback?code=demo&state=Ab1'

it('says to go back when the open sign-in took the address, and shows no address', async () => {
  vi.mocked(offerCallback).mockResolvedValue(true)
  render(<BridgeCallbackPage address={TAKEN} />)
  expect(await screen.findByRole('heading', { name: 'You can close this page' })).toBeInTheDocument()
  expect(screen.queryByText(TAKEN)).toBeNull()
})

it('warns and offers the address for pasting when nobody took it', async () => {
  vi.mocked(offerCallback).mockResolvedValue(false)
  const user = userEvent.setup()
  render(<BridgeCallbackPage address={ADDRESS} />)
  expect(await screen.findByText('Paste this only into your own Econumo. Never send it to anybody. If you did not start this, close the page.')).toBeInTheDocument()
  expect(screen.getByText(ADDRESS)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Copy the address' }))
  expect(await navigator.clipboard.readText()).toBe(ADDRESS)
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
})
