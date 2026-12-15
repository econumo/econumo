import { act, render, renderHook, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { setToken } from '@/lib/storage'
import { getSaleBanner } from '@/lib/billingBanner'
import en from '../../../../locales/en.json'
import { ApplicationLayout } from '@/app/layouts/ApplicationLayout'
import { SettingsPage } from '@/features/settings/SettingsPage'
import { ProfilePage } from '@/features/settings/ProfilePage'
import { ConnectionsPage } from '@/features/connections/ConnectionsPage'
import { useOpenBillingPortal } from './useOpenBillingPortal'
import { useBillingPortalStore } from './billingPortalStore'

vi.mock('@/lib/billingBanner', () => ({ getSaleBanner: vi.fn(async () => null) }))
vi.mock('@/features/imports/sidebarSync', () => ({ syncPullSourcesIfDue: vi.fn(async () => null) }))
vi.mock('@/hooks/useAvailableUpdate', () => ({ useAvailableUpdate: () => null }))

const SHELL = (channel: 'mas' | 'direct') => `Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (${channel})`

// Lines that name access, not a purchase, stay in the Mac App Store window; the
// two generic button labels are not billing wording.
const ALLOWED = new Set([
  'subscription.banner.readonly',
  'subscription.toast.readonly',
  'subscription.connections.status.readonly',
  'subscription.banner.dismiss',
  'subscription.portal.close',
])

function flatten(node: unknown, prefix: string, out: Array<[string, string]>) {
  if (typeof node === 'string') {
    out.push([prefix, node])
  } else if (node && typeof node === 'object') {
    for (const [k, v] of Object.entries(node)) {
      flatten(v, `${prefix}.${k}`, out)
    }
  }
}

function escape(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

// Each plural form, its placeholders matching any text.
const FORBIDDEN: Array<[string, RegExp]> = (() => {
  const keys: Array<[string, string]> = []
  flatten((en as Record<string, unknown>).subscription, 'subscription', keys)
  return keys
    .filter(([key]) => !ALLOWED.has(key))
    .flatMap(([key, value]) => value.split(' | ').map((form): [string, RegExp] => [key, new RegExp(form.split(/\{\w+\}/).map(escape).join('.+?'))]))
})()

function utcIn(days: number): string {
  return new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 19).replace('T', ' ')
}

function isoIn(hours: number): string {
  return new Date(Date.now() + hours * 3_600_000).toISOString()
}

const partner = (accessLevel: 'full' | 'readonly', accessUntil: string) => [
  { user: { id: 'u2', avatar: 'pets:sky', name: 'Megan' }, accessLevel, accessUntil, sharedAccounts: [] },
]

interface Variant {
  name: string
  user: typeof fixtureUser | (Omit<typeof fixtureUser, 'accessLevel'> & { accessLevel: 'readonly' })
  connections: unknown[]
  sale: boolean
  // what the direct build shows for it, proving the fixture reaches the banner
  control: string
}

const VARIANTS: Variant[] = [
  { name: 'a sale running', user: fixtureUser, connections: [], sale: true, control: 'Get the deal' },
  { name: 'own trial ending', user: { ...fixtureUser, accessUntil: utcIn(2) }, connections: [], sale: false, control: 'Your subscription ends in 2 days' },
  { name: 'own read-only', user: { ...fixtureUser, accessLevel: 'readonly', accessUntil: '' }, connections: [], sale: false, control: 'Manage subscription' },
  { name: 'partner trial', user: fixtureUser, connections: partner('full', utcIn(2)), sale: false, control: "Megan's subscription ends in 2 days" },
  { name: 'partner read-only', user: fixtureUser, connections: partner('readonly', ''), sale: false, control: "Megan's subscription has ended" },
]

const billingRequests: string[] = []

function arrange(variant: Variant, channel: 'mas' | 'direct') {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL(channel))
  window.econumoConfig = { BILLING_URL: 'https://pay.example.test/' }
  vi.mocked(getSaleBanner).mockResolvedValue(
    variant.sale ? { id: 'black-friday-2026', name: 'Black Friday', percent: 40, startsAt: isoIn(-1), endsAt: isoIn(48) } : null,
  )
  server.use(
    ...coreHandlers({ user: variant.user, connections: variant.connections }),
    http.post('*/api/v1/user/create-billing-link', ({ request }) => {
      billingRequests.push(request.url)
      return HttpResponse.json({ success: true, message: '', data: { url: 'https://pay.example.test/portal' } })
    }),
  )
}

function renderAt(path: string, persisted: Variant | null) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (persisted) {
    queryClient.setQueryData(queryKeys.user, persisted.user)
    queryClient.setQueryData(queryKeys.connections, persisted.connections)
    queryClient.setQueryData(queryKeys.billingAccess, { available: false, user: null, connections: [] })
  }
  const router = createMemoryRouter(
    [
      {
        element: <ApplicationLayout />,
        children: [
          { path: '/settings', element: <SettingsPage /> },
          { path: '/settings/profile', element: <ProfilePage /> },
          { path: '/settings/connections', element: <ConnectionsPage /> },
        ],
      },
    ],
    { initialEntries: [path] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}

function purchaseWording(): string[] {
  const text = document.body.textContent ?? ''
  return FORBIDDEN.filter(([, pattern]) => pattern.test(text)).map(([key]) => key)
}

async function settle() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 100))
  })
}

beforeEach(() => {
  localStorage.clear()
  setToken('tok', 'u1')
  billingRequests.length = 0
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
})

afterEach(() => {
  vi.restoreAllMocks()
  window.econumoConfig = {}
})

it('builds the forbidden list from the catalogue', () => {
  const keys = new Set(FORBIDDEN.map(([key]) => key))
  for (const key of ['subscription.banner.cta', 'subscription.banner.sale_cta', 'subscription.settings.portal', 'subscription.connections.pay_for']) {
    expect(keys).toContain(key)
  }
})

describe.each(VARIANTS)('with $name and billing configured', (variant) => {
  it('the direct build shows the purchase control (control run)', async () => {
    arrange(variant, 'direct')
    renderAt(variant.connections.length ? '/settings/connections' : '/settings', null)
    expect(await screen.findAllByText(new RegExp(escape(variant.control)))).not.toHaveLength(0)
  })

  describe.each([
    ['cold', false],
    ['from a persisted cache', true],
  ])('in the Mac App Store window, %s', (_start, persisted) => {
    it.each(['/settings', '/settings/profile', '/settings/connections'])('shows no purchase wording on %s', async (path) => {
      arrange(variant, 'mas')
      renderAt(path, persisted ? variant : null)
      expect(purchaseWording()).toEqual([])
      if (path === '/settings') {
        expect(await screen.findByText('ada@example.test')).toBeInTheDocument()
      } else if (path === '/settings/profile') {
        expect(await screen.findByRole('link', { name: 'Delete my data' })).toBeInTheDocument()
      } else if (variant.connections.length) {
        expect(await screen.findByText('Megan')).toBeInTheDocument()
      }
      if (variant.user.accessLevel === 'readonly') {
        expect(await screen.findByText(/Your account is read-only/)).toBeInTheDocument()
      }
      await settle()
      expect(purchaseWording()).toEqual([])
      expect(billingRequests).toEqual([])
    })
  })
})

it('opens no billing portal in the Mac App Store window', async () => {
  arrange(VARIANTS[2], 'mas')
  const open = vi.spyOn(window, 'open')
  const queryClient = new QueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useOpenBillingPortal(), { wrapper })
  act(() => {
    result.current.open()
    result.current.open('u2', { inTab: true })
  })
  await settle()
  await waitFor(() => expect(result.current.pending).toBe(false))
  expect(open).not.toHaveBeenCalled()
  expect(billingRequests).toEqual([])
  expect(useBillingPortalStore.getState().url).toBeNull()
})
