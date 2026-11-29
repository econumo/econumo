import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { formatDateTime, formatShortDay, formatShortInstantDay } from '@/lib/datetime'
import type { RecurringDto } from '@/api/dto/recurring'
import { ViewRecurringDialog } from './ViewRecurringDialog'

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

// a year out, so the "future" assumptions this fixture relies on never age into failures
const futurePaymentAt = formatDateTime(new Date(Date.now() + 365 * 24 * 3600 * 1000))

const fixtureRecurring: RecurringDto = {
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: '50.5', categoryId: 'cat-food', payeeId: null, tagId: null, labelIds: [], description: 'rent',
  schedule: 'monthly', nextPaymentAt: futurePaymentAt, endsAt: null, completedAt: null,
}

function renderView(overrides: {
  onPost?: () => void
  canChange?: boolean
  recurring?: RecurringDto
} = {}) {
  server.use(...coreHandlers())
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const onClose = vi.fn()
  const onSkip = vi.fn()
  const onEdit = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <ViewRecurringDialog
        recurring={overrides.recurring ?? fixtureRecurring}
        onClose={onClose}
        onPost={overrides.onPost}
        onSkip={onSkip}
        onEdit={onEdit}
        canChange={overrides.canChange ?? true}
      />
    </QueryClientProvider>,
  )
  return { onClose, onSkip, onEdit }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  mockMatchMedia()
})

it('settings context: skip only, no Post button', async () => {
  renderView({ onPost: undefined })
  expect(await screen.findByText('Recurring transaction')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Post' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Skip' })).toBeInTheDocument()
})

it('account context: Post is the primary action', async () => {
  const onPost = vi.fn()
  renderView({ onPost })
  await userEvent.setup().click(await screen.findByRole('button', { name: 'Post' }))
  expect(onPost).toHaveBeenCalled()
})

it('disables mutating actions when canChange is false', async () => {
  renderView({ canChange: false })
  expect(await screen.findByRole('button', { name: 'Skip' })).toBeDisabled()
})

it('account context: the footer is hide | post | skip, in that order', async () => {
  renderView({ onPost: vi.fn() })
  const footer = (await screen.findByRole('button', { name: 'Post' })).parentElement!
  const labels = Array.from(footer.querySelectorAll('button')).map(
    (b) => b.getAttribute('aria-label') ?? b.textContent,
  )
  expect(labels).toEqual(['Cancel', 'Post', 'Skip'])
})

it('offers no delete action — templates are deleted from the settings list', async () => {
  renderView({ onPost: vi.fn() })
  await screen.findByRole('button', { name: 'Post' })
  expect(screen.queryByRole('button', { name: /Delete/i })).toBeNull()
})

it('the recurring row shows the period and leads to edit', async () => {
  const { onEdit } = renderView({ onPost: vi.fn() })
  const row = await screen.findByRole('button', { name: /Recurring transaction/i })
  expect(row).toHaveTextContent('Monthly')
  await userEvent.setup().click(row)
  expect(onEdit).toHaveBeenCalled()
})

it('drops the redundant Repeats and Next payment cards', async () => {
  // the schedule lives in the recurring row and the next-payment date sits under
  // the amount, so separate cards for both would just repeat them
  renderView({ onPost: vi.fn() })
  await screen.findByRole('button', { name: 'Post' })
  expect(screen.queryByText('Repeats')).toBeNull()
  expect(screen.queryByText('Next payment')).toBeNull()
})

it('colours the amount like a regular expense', async () => {
  renderView({ onPost: vi.fn() })
  await screen.findByRole('button', { name: 'Post' })
  // the hero amount is the one span carrying the type colour class, and it
  // renders with the expense sign exactly as the transaction preview does
  const amount = document.querySelector('.text-2xl.text-expense')
  expect(amount).not.toBeNull()
  expect(amount?.textContent).toContain('50.5')
  expect(amount?.textContent).toMatch(/^-/)
})

it('offline: post and skip are disabled', async () => {
  onlineManager.setOnline(false)
  onTestFinished(() => onlineManager.setOnline(true))
  renderView({ onPost: () => {} })
  expect(await screen.findByRole('button', { name: 'Post' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Skip' })).toBeDisabled()
})

it('a completed template reads "Ended" and offers neither Post nor Skip', async () => {
  const completed = { ...fixtureRecurring, endsAt: '2026-05-01 00:00:00', completedAt: '2026-06-02 09:00:00' }
  for (const onPost of [vi.fn(), undefined]) {
    renderView({ recurring: completed, onPost })
    expect(await screen.findByText(`Monthly · Ended ${formatShortInstantDay('2026-06-02 09:00:00', 'en')}`)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Post' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Skip' })).toBeNull()
    cleanup()
  }
})

it('an active template with an end date shows "Until" on the schedule row', async () => {
  renderView({ recurring: { ...fixtureRecurring, endsAt: '2027-03-15 00:00:00' } })
  expect(await screen.findByText(`Monthly · Until ${formatShortDay('2027-03-15 00:00:00', 'en')}`)).toBeInTheDocument()
})

it('an active template without an end date shows the schedule alone', async () => {
  renderView()
  expect(await screen.findByText('Monthly')).toBeInTheDocument()
})

it('shows the completion in the viewer\'s timezone, not the UTC day', async () => {
  const tz = process.env.TZ
  process.env.TZ = 'America/New_York'
  onTestFinished(() => {
    process.env.TZ = tz
  })
  renderView({ recurring: { ...fixtureRecurring, completedAt: '2026-06-02 01:00:00' } })
  expect(await screen.findByText('Monthly · Ended Jun 1, 2026')).toBeInTheDocument()
})

it('Complete asks first, then completes the series from the preview', async () => {
  let completedId: string | null = null
  renderView()
  server.use(http.post('*/api/v1/recurring/complete-recurring-transaction', async ({ request }) => {
    completedId = ((await request.json()) as { id: string }).id
    return HttpResponse.json({ success: true, message: '', data: { item: { ...fixtureRecurring, completedAt: '2026-11-29 10:00:00' } } })
  }))
  const user = userEvent.setup()
  await user.click(await screen.findByTestId('recurring-status-action'))
  expect(completedId).toBeNull()
  await user.click(await screen.findByRole('button', { name: 'Complete' }))
  await vi.waitFor(() => expect(completedId).toBe('r1'))
})

it('a completed template offers Uncomplete, without asking', async () => {
  let called = false
  renderView({ recurring: { ...fixtureRecurring, completedAt: '2026-06-02 01:00:00' } })
  server.use(http.post('*/api/v1/recurring/uncomplete-recurring-transaction', () => {
    called = true
    return HttpResponse.json({ success: true, message: '', data: { item: fixtureRecurring } })
  }))
  const user = userEvent.setup()
  const action = await screen.findByTestId('recurring-status-action')
  expect(action).toHaveTextContent('Uncomplete')
  await user.click(action)
  await vi.waitFor(() => expect(called).toBe(true))
})

it('Complete is disabled offline and for a reader', async () => {
  renderView({ canChange: false })
  expect(await screen.findByTestId('recurring-status-action')).toBeDisabled()
})
