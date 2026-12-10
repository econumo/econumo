import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureOwner, fixtureUsd } from '@/test/fixtures'
import { SidebarAccountTree } from './SidebarAccountTree'

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('1023') ? compact : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function account(id: string, name: string, overrides: Record<string, unknown>) {
  return {
    id, owner: fixtureOwner, folderId: 'f1', name, position: 0,
    currency: fixtureUsd, balance: '0', type: 0, kind: 'none', negativeLimit: null, icon: 'wallet', sharedAccess: [], transactionsRevision: 1,
    ...overrides,
  }
}

const friend = { id: 'u2', avatar: 'face:blue', name: 'Bob' }

const accounts = [
  account('card', 'Visa', { kind: 'credit_card', balance: '-300', negativeLimit: '1000', position: 0 }),
  account('card90', 'Amex', { kind: 'credit_card', balance: '-900', negativeLimit: '1000', position: 1 }),
  account('cardFull', 'Store', { kind: 'credit_card', balance: '-1000', negativeLimit: '1000', position: 2 }),
  account('cardOver', 'Gas card', { kind: 'credit_card', balance: '-1050', negativeLimit: '1000', position: 3 }),
  account('check', 'Bank', { kind: 'checking', balance: '2340.5', negativeLimit: '500', position: 4 }),
  account('checkIn', 'Overdraft', { kind: 'checking', balance: '-200', negativeLimit: '500', position: 8 }),
  account('cardNoLimit', 'Debit', { kind: 'credit_card', balance: '-20', negativeLimit: null, position: 5 }),
  account('plain', 'Cash', { kind: 'none', balance: '10', position: 6 }),
  account('shared', 'Family', {
    kind: 'none', balance: '5', position: 7,
    sharedAccess: [{ user: friend, role: 'user', isAccepted: 1 }],
  }),
]

function renderTree(route = '/') {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/', element: <SidebarAccountTree /> }, { path: '/account/:id', element: <SidebarAccountTree /> }],
    { initialEntries: [route] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

async function tile(name: string) {
  return screen.findByRole('button', { name: new RegExp(`^${name}`) })
}

function stripFill(button: HTMLElement) {
  return within(button).queryByTestId('credit-strip-fill')
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(
    ...coreHandlers({ accounts }),
    http.get('*/api/v1/oauth/get-identity-list', () => HttpResponse.json({ success: true, message: '', data: [] })),
  )
  mockViewport(true)
})

it('a credit card tile names its limit in the footer instead of the type, at the fixed height', async () => {
  renderTree()
  const button = await tile('Visa')
  expect(button).toHaveAccessibleName(expect.stringContaining('limit 1K'))
  expect(button).not.toHaveAccessibleName(expect.stringContaining('left'))
  expect(button).not.toHaveAccessibleName(expect.stringContaining('Credit card'))
  expect(button).toHaveClass('h-[108px]')
  const fill = stripFill(button)
  expect(fill).toHaveStyle({ width: '30%' })
  expect(fill).toHaveClass('bg-muted-foreground/60')
})

it('the strip turns amber at 90% used and stays full at the limit', async () => {
  renderTree()
  const fill90 = stripFill(await tile('Amex'))
  expect(fill90).toHaveStyle({ width: '90%' })
  expect(fill90).toHaveClass('bg-amber-500')
  const fillFull = stripFill(await tile('Store'))
  expect(fillFull).toHaveStyle({ width: '100%' })
  expect(fillFull).toHaveClass('bg-amber-500')
})

it('over the limit says so in words and fills the strip red', async () => {
  renderTree()
  const button = await tile('Gas card')
  expect(button).toHaveTextContent('50.00 over limit')
  expect(button).not.toHaveTextContent('$50.00')
  const fill = stripFill(button)
  expect(fill).toHaveStyle({ width: '100%' })
  expect(fill).toHaveClass('bg-destructive')
})

it('a checking account in the black shows its type but no left line or strip', async () => {
  renderTree()
  const button = await tile('Bank')
  expect(button).toHaveTextContent('Checking')
  expect(button).not.toHaveTextContent(/left/)
  expect(stripFill(button)).toBeNull()
})

it('a checking account below 0 shows its overdraft and its strip', async () => {
  renderTree()
  const button = await tile('Overdraft')
  expect(button).toHaveTextContent('overdraft 500')
  expect(stripFill(button)).toHaveStyle({ width: '40%' })
})

it('a credit card without a limit shows its type only', async () => {
  renderTree()
  const button = await tile('Debit')
  expect(button).toHaveTextContent('Credit card')
  expect(button).not.toHaveTextContent(/left/)
  expect(stripFill(button)).toBeNull()
})

it('an account of kind none shows no type', async () => {
  renderTree()
  const button = await tile('Cash')
  expect(button).not.toHaveTextContent(/Checking|Savings|Credit card/)
  expect(stripFill(button)).toBeNull()
})

it('a shared account tile is named as shared', async () => {
  renderTree()
  const button = await tile('Family')
  expect(button).toHaveAccessibleName(expect.stringContaining('Shared account'))
  expect(await tile('Cash')).not.toHaveAccessibleName(expect.stringContaining('Shared account'))
})

describe('desktop sidebar row', () => {
  beforeEach(() => mockViewport(false))

  const row = (name: string) => screen.findByRole('button', { name: new RegExp(`^${name}`) })
  const leftSpan = (button: HTMLElement, text: string) => within(button).getByText(new RegExp(text)).closest('span.tabular-nums') as HTMLElement

  it('a card row names its limit after the balance in a faint grey, as the tile does', async () => {
    renderTree()
    const button = await row('Visa')
    expect(button).toHaveTextContent('limit 1K')
    expect(button).not.toHaveTextContent(/left/)
    expect(button).toHaveTextContent('·')
    expect(leftSpan(button, 'limit 1K')).toHaveClass('text-muted-foreground/40')
    expect(button).toHaveAttribute('title', expect.stringContaining('· limit 1K'))
  })

  it('a checking row in its overdraft names the overdraft', async () => {
    renderTree()
    expect(await row('Overdraft')).toHaveTextContent('overdraft 500')
  })

  it('over the limit says so in a stronger grey', async () => {
    renderTree()
    const button = await row('Gas card')
    expect(button).toHaveTextContent('50.00 over limit')
    expect(button).not.toHaveTextContent('$50.00 over limit')
    expect(leftSpan(button, 'over limit')).toHaveClass('text-muted-foreground/70')
  })

  it('the selected row uses white tones', async () => {
    renderTree('/account/card')
    expect(leftSpan(await row('Visa'), 'limit')).toHaveClass('text-white/45')
  })

  it('the selected row over the limit uses the stronger white', async () => {
    renderTree('/account/cardOver')
    expect(leftSpan(await row('Gas card'), 'over limit')).toHaveClass('text-white/70')
  })

  it('a checking account in the black shows no limit line', async () => {
    renderTree()
    const button = await row('Bank')
    expect(button).not.toHaveTextContent(/left/)
    expect(button).not.toHaveTextContent('·')
  })

  it('shows no strip and no type label', async () => {
    renderTree()
    const button = await row('Visa')
    expect(stripFill(button)).toBeNull()
    expect(button).not.toHaveTextContent('Credit card')
    expect(screen.queryByTestId('credit-strip-fill')).toBeNull()
  })
})
