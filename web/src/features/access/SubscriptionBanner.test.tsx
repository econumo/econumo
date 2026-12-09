import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureDeRecipe, fixtureUser, userWithRecipe } from '@/test/fixtures'
import { formatDate } from '@/lib/datetime'
import i18n from '@/app/i18n'
import { SubscriptionBanner, useSubscriptionBanner } from './SubscriptionBanner'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSaleBanner } from '@/lib/billingBanner'

vi.mock('@/lib/billingBanner', () => ({ getSaleBanner: vi.fn() }))

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

function utcIn(days: number): string {
  return new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 19).replace('T', ' ')
}

function Banner() {
  return <SubscriptionBanner banner={useSubscriptionBanner()} />
}

function renderBanner() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return render(<Banner />, { wrapper })
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  vi.mocked(trackEvent).mockClear()
  vi.mocked(getSaleBanner).mockReset()
  vi.mocked(getSaleBanner).mockResolvedValue(null)
})

it('renders nothing for full access', async () => {
  server.use(...coreHandlers())
  renderBanner()
  await waitFor(() => expect(trackEvent).not.toHaveBeenCalled())
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
})

it('renders nothing for a trial outside the 3-day window', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(30) } }))
  renderBanner()
  await waitFor(() => expect(trackEvent).not.toHaveBeenCalled())
})

it('shows the dismissible trial variant inside 3 days, with the CTA, and fires the metric', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
  const user = userEvent.setup()
  renderBanner()
  expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Manage subscription' })).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.SUBSCRIPTION_BANNER_SHOW, expect.anything())
  await user.click(screen.getByRole('button', { name: 'Dismiss' }))
  expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
})

it('brings the trial variant back the next day in a tab left open', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  vi.mocked(getSaleBanner).mockResolvedValue(null)
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
  const user = userEvent.setup()
  renderBanner()
  await user.click(await screen.findByRole('button', { name: 'Dismiss' }))
  expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
  // Midnight passes: the stored dismissal now names a past day.
  localStorage.setItem('subscriptionBannerDismissedDay', '2000-01-01')
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
  expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
})

it('keeps the trial variant dismissed for the rest of the day across mounts', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
  const user = userEvent.setup()
  const { unmount } = renderBanner()
  await user.click(await screen.findByRole('button', { name: 'Dismiss' }))
  unmount()
  vi.mocked(trackEvent).mockClear()
  renderBanner()
  await new Promise((r) => setTimeout(r, 50))
  expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
  // No show metric for a banner suppressed by a persisted dismissal
  expect(trackEvent).not.toHaveBeenCalled()
})

it('shows the trial variant again when the dismissal is from a previous day', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  localStorage.setItem('subscriptionBannerDismissedDay', formatDate(new Date(Date.now() - 86_400_000)))
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
  renderBanner()
  expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
})

it('hides the trial variant entirely when billing is disabled', async () => {
  server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
  renderBanner()
  await waitFor(() => expect(trackEvent).not.toHaveBeenCalled())
})

it('shows the permanent readonly variant even without billing, minus the CTA', async () => {
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' } }))
  renderBanner()
  expect(await screen.findByText(/read-only/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Manage subscription' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
})

it('shows the readonly CTA when billing is enabled', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' } }))
  renderBanner()
  expect(await screen.findByRole('button', { name: 'Manage subscription' })).toBeInTheDocument()
})

function partnerConn(accessLevel: 'full' | 'readonly', accessUntil: string) {
  return [{ user: { id: 'u2', avatar: 'pets:sky', name: 'Megan' }, accessLevel, accessUntil, sharedAccounts: [] }]
}

it('warns when a connection trial ends within 3 days, with the partner name', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: partnerConn('full', utcIn(2)) }))
  renderBanner()
  expect(await screen.findByText("Megan's subscription ends in 2 days")).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Manage subscription' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Dismiss' })).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.SUBSCRIPTION_BANNER_SHOW, expect.anything())
})

it('shows nothing for a connection trial more than 3 days out', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: partnerConn('full', utcIn(30)) }))
  renderBanner()
  await waitFor(() => expect(trackEvent).not.toHaveBeenCalled())
})

it('warns dismissibly when a connection is read-only', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(...coreHandlers({ connections: partnerConn('readonly', '') }))
  const user = userEvent.setup()
  renderBanner()
  expect(await screen.findByText(/Megan's subscription has ended/)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Dismiss' }))
  expect(screen.queryByText(/Megan's subscription has ended/)).not.toBeInTheDocument()
  expect(localStorage.getItem('subscriptionBannerDismissedDay')).not.toBeNull()
})

it('own trial outranks a read-only connection', async () => {
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  server.use(
    ...coreHandlers({
      user: { ...fixtureUser, accessUntil: utcIn(2) },
      connections: partnerConn('readonly', ''),
    }),
  )
  renderBanner()
  expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
  expect(screen.queryByText(/Megan's subscription/)).not.toBeInTheDocument()
})

function billingAccess(user: Record<string, unknown> | null, connections: Record<string, unknown>[] = []) {
  return { available: true, user, connections }
}

describe('with billing access', () => {
  beforeEach(() => {
    window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  })

  it('gives a renewing subscriber no ending warning', async () => {
    server.use(
      ...coreHandlers({
        user: { ...fixtureUser, accessUntil: utcIn(2) },
        billingAccess: billingAccess({ paid: true, renewing: true, renewsAt: utcIn(1), endsAt: '', paymentFailed: false, discountUntil: '' }),
        connections: partnerConn('readonly', ''),
      }),
    )
    renderBanner()
    // the partner's banner shows once the user's own state has given up the slot
    expect(await screen.findByText(/Megan's subscription has ended/)).toBeInTheDocument()
    expect(screen.queryByText(/Your subscription ends/)).not.toBeInTheDocument()
    // never shown, not even while billing's answer was loading
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.SUBSCRIPTION_BANNER_SHOW, { variant: 'trial' })
  })

  it('holds the ending warning until billing has answered', async () => {
    let release = () => {}
    const answered = new Promise<void>((resolve) => (release = resolve))
    server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
    server.use(
      http.get('*/api/v1/user/get-billing-access', async () => {
        await answered
        return HttpResponse.json({ success: true, message: '', data: billingAccess(null) })
      }),
    )
    renderBanner()
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText(/Your subscription ends/)).not.toBeInTheDocument()
    release()
    // unavailable: today's warning
    expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
  })

  it('reads renewing from billing, not from a renewal date', async () => {
    server.use(
      ...coreHandlers({
        user: { ...fixtureUser, accessUntil: utcIn(2) },
        billingAccess: billingAccess({ paid: true, renewing: false, renewsAt: utcIn(1), endsAt: '', paymentFailed: false, discountUntil: '' }),
      }),
    )
    renderBanner()
    expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
  })

  it('warns as before when the renewal payment failed', async () => {
    server.use(
      ...coreHandlers({
        user: { ...fixtureUser, accessUntil: utcIn(2) },
        billingAccess: billingAccess({ paid: true, renewing: true, renewsAt: utcIn(1), endsAt: '', paymentFailed: true, discountUntil: '' }),
      }),
    )
    renderBanner()
    expect(await screen.findByText('Your subscription ends in 2 days')).toBeInTheDocument()
  })

  it('skips a renewing partner for one whose access really ends', async () => {
    server.use(
      ...coreHandlers({
        connections: [
          { ...partnerConn('full', utcIn(1))[0], user: { id: 'u2', avatar: 'pets:sky', name: 'Megan' } },
          { ...partnerConn('full', utcIn(3))[0], user: { id: 'u3', avatar: 'pets:sky', name: 'Sam' } },
        ],
        billingAccess: billingAccess(null, [{ id: 'u2', paid: true, renewing: true }]),
      }),
    )
    renderBanner()
    expect(await screen.findByText("Sam's subscription ends in 3 days")).toBeInTheDocument()
    expect(screen.queryByText(/Megan's subscription/)).not.toBeInTheDocument()
  })
})

it('shows no partner variants when billing is disabled', async () => {
  server.use(...coreHandlers({ connections: partnerConn('readonly', '') }))
  renderBanner()
  await waitFor(() => expect(trackEvent).not.toHaveBeenCalled())
})

function isoIn(hours: number): string {
  return new Date(Date.now() + hours * 3_600_000).toISOString()
}

function sale(id = 'black-friday-2026') {
  return {
    id,
    name: 'Black Friday',
    percent: 40,
    startsAt: isoIn(-1),
    endsAt: isoIn(48),
  }
}

describe('sale variant', () => {
  beforeEach(() => {
    window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  })

  it('outranks a read-only user banner', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(
      ...coreHandlers({
        user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' },
      }),
    )
    renderBanner()
    expect(await screen.findByText(/Black Friday: 40% off/)).toBeInTheDocument()
    expect(screen.queryByText(/read-only/)).not.toBeInTheDocument()
  })

  it('says when the sale ends, in the user\'s local time', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue({ ...sale(), endsAt: '2099-11-30T00:00:00Z' })
    server.use(...coreHandlers())
    renderBanner()
    const end = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }).format(
      new Date('2099-11-30T00:00:00Z'),
    )
    expect(await screen.findByText(`ends ${end}`)).toBeInTheDocument()
    expect(screen.getByText('Black Friday: 40% off')).toBeInTheDocument()
  })

  it('writes the sale percent with the number format\'s decimal mark', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue({ ...sale(), percent: 12.5 })
    server.use(...coreHandlers())
    renderBanner()
    expect(await screen.findByText('Black Friday: 12.5% off')).toBeInTheDocument()
  })

  it('writes the banner in the user\'s language around billing\'s promo name', async () => {
    await i18n.changeLanguage('ru')
    try {
      vi.mocked(getSaleBanner).mockResolvedValue({ ...sale(), name: 'Чёрная пятница', percent: 12.5 })
      server.use(...coreHandlers({ user: userWithRecipe(fixtureDeRecipe) }))
      renderBanner()
      // the words follow the language, the decimal mark the number format
      expect(await screen.findByText('Чёрная пятница: скидка 12,5%')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Купить со скидкой' })).toBeInTheDocument()
    } finally {
      await i18n.changeLanguage('en')
    }
  })

  it('outranks the trial banner', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
    renderBanner()
    expect(await screen.findByText(/Black Friday: 40% off/)).toBeInTheDocument()
    expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
  })

  it('labels the CTA from Econumo\'s own translations and opens the billing portal', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    let minted = false
    server.use(
      ...coreHandlers(),
      http.post('*/api/v1/user/create-billing-link', () => {
        minted = true
        return HttpResponse.json({
          success: true,
          message: '',
          data: { url: 'https://pay.example.test/?t=abc' },
        })
      }),
    )
    const tab = { location: { href: '' }, close: vi.fn() }
    window.open = vi.fn().mockReturnValue(tab)
    const user = userEvent.setup()
    renderBanner()
    await user.click(await screen.findByRole('button', { name: 'Get the deal' }))
    expect(window.open).toHaveBeenCalled()
    // The signed-in user's analytics handoff may follow as a #a= fragment
    // (useOpenBillingPortal.test.tsx covers it); this test is about the link.
    await waitFor(() => expect(tab.location.href.split('#')[0]).toBe('https://pay.example.test/?t=abc'))
    expect(minted).toBe(true)
  })

  it('fires the show metric with the sale id', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(...coreHandlers())
    renderBanner()
    await screen.findByText(/Black Friday: 40% off/)
    await waitFor(() =>
      expect(trackEvent).toHaveBeenCalledWith(METRICS.SUBSCRIPTION_BANNER_SHOW, {
        variant: 'sale',
        sale: 'black-friday-2026',
      }),
    )
  })

  it('stays dismissed for the day and suppresses the trial banner that day too', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(...coreHandlers({ user: { ...fixtureUser, accessUntil: utcIn(2) } }))
    const user = userEvent.setup()
    const { unmount } = renderBanner()
    await screen.findByText(/Black Friday: 40% off/)
    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(/Black Friday: 40% off/)).not.toBeInTheDocument()
    expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
    expect(localStorage.getItem('saleBannerDismissedDay:black-friday-2026')).toBe(formatDate(new Date()))
    expect(localStorage.getItem('subscriptionBannerDismissedDay')).toBe(formatDate(new Date()))
    unmount()
    renderBanner()
    await waitFor(() => expect(getSaleBanner).toHaveBeenCalledTimes(2))
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText(/Black Friday: 40% off/)).not.toBeInTheDocument()
    expect(screen.queryByText('Your subscription ends in 2 days')).not.toBeInTheDocument()
  })

  it('a read-only user sees the read-only banner after dismissing the sale', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(
      ...coreHandlers({
        user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' },
      }),
    )
    const user = userEvent.setup()
    renderBanner()
    await user.click(await screen.findByRole('button', { name: 'Dismiss' }))
    expect(await screen.findByText(/read-only/)).toBeInTheDocument()
  })

  it('brings a dismissed sale back the next day in a tab left open', async () => {
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(...coreHandlers())
    renderBanner()
    await screen.findByText(/Black Friday: 40% off/)
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(/Black Friday: 40% off/)).not.toBeInTheDocument()
    // Midnight passes: the stored dismissal now names a past day.
    localStorage.setItem('saleBannerDismissedDay:black-friday-2026', '2000-01-01')
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(await screen.findByText(/Black Friday: 40% off/)).toBeInTheDocument()
  })

  it('still shows a sale with a different id after the first was dismissed today', async () => {
    localStorage.setItem('saleBannerDismissedDay:black-friday-2026', formatDate(new Date()))
    localStorage.setItem('subscriptionBannerDismissedDay', formatDate(new Date()))
    vi.mocked(getSaleBanner).mockResolvedValue({
      ...sale('cyber-monday-2026'),
      name: 'Cyber Monday',
      percent: 30,
    })
    server.use(...coreHandlers())
    renderBanner()
    expect(await screen.findByText(/Cyber Monday: 30% off/)).toBeInTheDocument()
  })

  it('shows no sale banner when billing is disabled', async () => {
    window.econumoConfig = {}
    vi.mocked(getSaleBanner).mockResolvedValue(sale())
    server.use(...coreHandlers())
    renderBanner()
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText(/Black Friday: 40% off/)).not.toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalled()
  })
})
