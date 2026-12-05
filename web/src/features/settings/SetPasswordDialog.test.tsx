import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { act } from 'react'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { SetPasswordDialog } from './SetPasswordDialog'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

const onClose = vi.fn()

function renderDialog() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, hasPassword: false })
  render(
    <QueryClientProvider client={queryClient}>
      <SetPasswordDialog open onClose={onClose} />
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop' }
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn(),
  }))
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: true } }))
  onClose.mockClear()
  vi.mocked(trackEvent).mockClear()
  vi.mocked(toast.success).mockClear()
})

afterEach(() => {
  sessionStorage.clear()
})

it('checks the fields before sending anything', async () => {
  let sent = false
  server.use(http.post('*/api/v1/desktop/set-password', () => {
    sent = true
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  const user = userEvent.setup()
  renderDialog()
  expect(await screen.findByRole('dialog', { name: 'Set a password' })).toBeInTheDocument()
  expect(screen.getByText('If you forget your password, you can only reset it from Terminal.')).toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Set password' }))
  expect(await screen.findByText('Enter a new password.')).toBeInTheDocument()
  expect(screen.getByText('Confirm your new password.')).toBeInTheDocument()
  expect(screen.getByLabelText('New password')).toHaveFocus()

  await user.type(screen.getByLabelText('New password'), 'short')
  await user.type(screen.getByLabelText('Confirm new password'), 'short')
  await user.click(screen.getByRole('button', { name: 'Set password' }))
  expect(await screen.findByText('Password must be at least 8 characters')).toBeInTheDocument()

  await user.clear(screen.getByLabelText('New password'))
  await user.type(screen.getByLabelText('New password'), 'longenough1')
  await user.clear(screen.getByLabelText('Confirm new password'))
  await user.type(screen.getByLabelText('Confirm new password'), 'longenough2')
  await user.click(screen.getByRole('button', { name: 'Set password' }))
  expect(await screen.findByText("The passwords don't match.")).toBeInTheDocument()
  expect(sent).toBe(false)
})

it('sets the password with the desktop key, marks the user stale and says so', async () => {
  let body: unknown = null
  let key: string | null = null
  server.use(http.post('*/api/v1/desktop/set-password', async ({ request }) => {
    body = await request.json()
    key = request.headers.get('X-Econumo-Desktop-Key')
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  const user = userEvent.setup()
  const queryClient = renderDialog()
  await user.type(await screen.findByLabelText('New password'), 'longenough1')
  await user.type(screen.getByLabelText('Confirm new password'), 'longenough1')
  await user.click(screen.getByRole('button', { name: 'Set password' }))

  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(body).toEqual({ password: 'longenough1' })
  expect(key).toBe('key-1')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PASSWORD_SET)
  expect(toast.success).toHaveBeenCalledWith('Password set.')
  expect(queryClient.getQueryState(queryKeys.user)?.isInvalidated).toBe(true)
})

it('keeps the form open when the server refuses', async () => {
  server.use(http.post('*/api/v1/desktop/set-password', () => HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })))
  const user = userEvent.setup()
  renderDialog()
  await user.type(await screen.findByLabelText('New password'), 'longenough1')
  await user.type(screen.getByLabelText('Confirm new password'), 'longenough1')
  await user.click(screen.getByRole('button', { name: 'Set password' }))
  expect(await screen.findByText("Couldn't set your password. Try again.")).toBeInTheDocument()
  expect(onClose).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.PASSWORD_SET)
})

it('cannot be sent offline', async () => {
  renderDialog()
  act(() => onlineManager.setOnline(false))
  try {
    expect(await screen.findByRole('button', { name: 'Set password' })).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})
