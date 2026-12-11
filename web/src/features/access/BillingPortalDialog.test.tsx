import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BillingPortalDialog } from './BillingPortalDialog'
import { useBillingPortalStore } from './billingPortalStore'
import { METRICS, trackEvent } from '@/lib/metrics'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const URL_SHOWN = 'https://pay.example.test/?t=abc'

function renderDialog() {
  const queryClient = new QueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  render(
    <QueryClientProvider client={queryClient}>
      <BillingPortalDialog />
    </QueryClientProvider>,
  )
  return { invalidate }
}

function post(data: unknown, origin = 'https://pay.example.test') {
  act(() => {
    window.dispatchEvent(new MessageEvent('message', { data, origin }))
  })
}

beforeEach(() => {
  useBillingPortalStore.getState().close()
  vi.mocked(trackEvent).mockClear()
  window.open = vi.fn()
})

afterEach(() => {
  vi.useRealTimers()
})

it('shows the minted link in a framed portal with payment allowed', () => {
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  const frame = screen.getByTitle('Subscription')
  expect(frame.getAttribute('src')).toBe(URL_SHOWN)
  expect(frame.getAttribute('allow')).toBe('payment')
  expect(frame.hasAttribute('sandbox')).toBe(false)
})

it('closes and refetches access when the portal asks to go back', () => {
  const { invalidate } = renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  post({ source: 'econumo-billing', type: 'close' })
  expect(useBillingPortalStore.getState().url).toBeNull()
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['billingAccess'] })
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['user'] })
})

it('ignores messages from any other origin', () => {
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  post({ source: 'econumo-billing', type: 'close' }, 'https://evil.example.test')
  expect(useBillingPortalStore.getState().url).toBe(URL_SHOWN)
})

it('refetches access on a payment without closing', () => {
  const { invalidate } = renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  post({ source: 'econumo-billing', type: 'paid' })
  expect(useBillingPortalStore.getState().url).toBe(URL_SHOWN)
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ['billingAccess'] })
})

it('offers a new tab when the portal never reports ready', () => {
  vi.useFakeTimers()
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  expect(screen.queryByText(/did not load here/)).toBeNull()
  act(() => vi.advanceTimersByTime(10_000))
  expect(screen.getByText(/did not load here/)).toBeTruthy()
})

it('keeps the frame visible once the portal reports ready', () => {
  vi.useFakeTimers()
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  post({ source: 'econumo-billing', type: 'ready' })
  act(() => vi.advanceTimersByTime(10_000))
  expect(screen.queryByText(/did not load here/)).toBeNull()
})

it('opens the same link in a new tab and closes the dialog', async () => {
  const user = userEvent.setup()
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  await user.click(screen.getAllByRole('button', { name: 'Open in new tab' })[0])
  expect(window.open).toHaveBeenCalledWith(URL_SHOWN, '_blank', 'noopener')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.SUBSCRIPTION_PORTAL_NEW_TAB, { stalled: false })
  expect(useBillingPortalStore.getState().url).toBeNull()
})
