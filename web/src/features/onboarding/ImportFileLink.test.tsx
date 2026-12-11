import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { setToken } from '@/lib/storage'
import { ImportFileLink, ImportSetupStatus } from './ImportFileLink'
import { resetImportFinalizeMemory } from './importFinalize'
import { userWith } from './onboardingRoutes.test-utils'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const SETUP_FAILED = 'Transactions imported. Setup is incomplete.'

const CONSEQUENCE = "If you complete setup now, the accounts from this file won't be added to your budget."

let posts: { path: string; key: string | null; body: unknown }[]

function serve(option = 'categories', finish: () => Response = () => HttpResponse.json({ success: true, message: '', data: { user: userWith(option), budgetId: 'b1' } })) {
  posts = []
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: userWith(option) } })),
    ...coreHandlers(),
    http.post('*/api/v1/:module/:action', async ({ request, params }) => {
      posts.push({ path: `${String(params.module)}/${String(params.action)}`, key: request.headers.get('Idempotency-Key'), body: await request.json() })
      return params.action === 'finish-import' ? finish() : HttpResponse.json({ success: true, message: '', data: {} })
    }),
  )
}

function renderLink(step: 'categories' | 'accounts' = 'categories') {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportFileLink step={step} />
      <ImportSetupStatus />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  localStorage.clear()
  resetImportFinalizeMemory()
  vi.mocked(trackEvent).mockClear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({ matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  setToken('eco_ses_test', 'u1')
})

afterEach(() => {
  onlineManager.setOnline(true)
  vi.restoreAllMocks()
})

it('offers no import link on a phone', () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148')
  serve()
  renderLink()
  expect(screen.queryByRole('button', { name: 'Import a file' })).not.toBeInTheDocument()
})

it('opens the import wizard and counts the step it was opened from', async () => {
  serve()
  renderLink('accounts')
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Import a file' }))
  expect(await screen.findByRole('button', { name: /Choose a file/ })).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_IMPORT_OPEN, { step: 'accounts' })
})

it('after a reload, a failed setup shows Retry setup, blocks a new upload, and the retry sends only finish-import', async () => {
  serve()
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up1', ids: ['a1', 'a2'], key: 'key-1', state: 'failed' }]))
  renderLink()
  const user = userEvent.setup()
  expect(await screen.findByRole('alert')).toHaveTextContent(SETUP_FAILED)
  expect(screen.getByText(CONSEQUENCE)).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Retry setup' })).toHaveClass('max-sm:h-11')
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Retry setup' }))
  await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument())
  expect(screen.queryByText(CONSEQUENCE)).not.toBeInTheDocument()
  expect(posts).toEqual([{ path: 'onboarding/finish-import', key: 'key-1', body: { accountIds: ['a1', 'a2'] } }])
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeEnabled()
  expect(localStorage.getItem('econumo-import-finalize:u1')).toBeNull()
})

it('a retry that fails again keeps the upload blocked', async () => {
  serve('categories', () => HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 }))
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up1', ids: ['a1'], key: 'key-1', state: 'failed' }]))
  renderLink()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Retry setup' }))
  await waitFor(() => expect(posts).toHaveLength(1))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Retry setup' })).toBeEnabled())
  expect(screen.getByRole('alert')).toHaveTextContent(SETUP_FAILED)
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeDisabled()
})

it('once onboarding is over a stored failure neither shows nor blocks, and is forgotten', async () => {
  serve('completed')
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up1', ids: ['a1'], key: 'key-1', state: 'failed' }]))
  renderLink()
  await waitFor(() => expect(localStorage.getItem('econumo-import-finalize:u1')).toBeNull())
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeEnabled()
  expect(posts).toEqual([])
})

it('while a setup is under way the link waits and says why', async () => {
  serve()
  server.use(http.post('*/api/v1/onboarding/finish-import', () => new Promise<Response>(() => {})))
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up1', ids: ['a1'], key: 'key-1', state: 'pending' }]))
  renderLink()
  expect(await screen.findByRole('status')).toHaveTextContent('Setting up your import…')
  expect(screen.getByRole('button', { name: 'Import a file' })).toBeDisabled()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('is disabled offline', async () => {
  serve()
  onlineManager.setOnline(false)
  renderLink()
  expect(await screen.findByRole('button', { name: 'Import a file' })).toBeDisabled()
})
