import { act, render, screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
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
  const { unmount } = render(
    <QueryClientProvider client={queryClient}>
      <BillingPortalDialog />
    </QueryClientProvider>,
  )
  return { invalidate, unmount }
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

// The shown link may be past its handoff lifetime by now: the tab gets a new one.
it('opens a freshly minted link for the same person in a new tab and closes the dialog', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/user/create-billing-link', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { url: 'https://pay.example.test/?t=fresh' } })
    }),
  )
  const tab = { location: { href: '' }, opener: {} as unknown, close: vi.fn() }
  window.open = vi.fn().mockReturnValue(tab)
  const user = userEvent.setup()
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN, 'u2'))
  await user.click(screen.getAllByRole('button', { name: 'Open in new tab' })[0])
  expect(window.open).toHaveBeenCalledWith('', '_blank')
  await waitFor(() => expect(tab.location.href.split('#')[0]).toBe('https://pay.example.test/?t=fresh'))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.SUBSCRIPTION_PORTAL_NEW_TAB, { stalled: false })
  expect(useBillingPortalStore.getState().url).toBeNull()
  expect(tab.opener).toBeNull()
  expect(body).toEqual({ for: 'u2' })
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.SUBSCRIPTION_CTA_CLICK, expect.anything())
})

it('forgets the link when the layout unmounts (app lock, sign-out)', () => {
  const { unmount } = renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  unmount()
  expect(useBillingPortalStore.getState().url).toBeNull()
})

it('keeps the portal open when the new tab link cannot be minted', async () => {
  server.use(
    http.post('*/api/v1/user/create-billing-link', () =>
      HttpResponse.json({ success: false, message: 'Nope', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const tab = { location: { href: '' }, opener: null, close: vi.fn() }
  window.open = vi.fn().mockReturnValue(tab)
  const user = userEvent.setup()
  renderDialog()
  act(() => useBillingPortalStore.getState().show(URL_SHOWN))
  await user.click(screen.getAllByRole('button', { name: 'Open in new tab' })[0])
  await waitFor(() => expect(tab.close).toHaveBeenCalled())
  expect(useBillingPortalStore.getState().url).toBe(URL_SHOWN)
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.SUBSCRIPTION_PORTAL_NEW_TAB, expect.anything())
})
