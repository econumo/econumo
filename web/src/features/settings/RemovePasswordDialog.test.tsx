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
import { readConfig, writeConfig } from '@/features/appLock/config'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import { RemovePasswordDialog } from './RemovePasswordDialog'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

const onClose = vi.fn()
const onRemoved = vi.fn()

function renderDialog() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, hasPassword: true })
  render(
    <QueryClientProvider client={queryClient}>
      <RemovePasswordDialog open onClose={onClose} onRemoved={onRemoved} />
    </QueryClientProvider>,
  )
  return queryClient
}

function answerRemove(status: number, check?: (body: unknown) => void) {
  server.use(http.post('*/api/v1/desktop/remove-password', async ({ request }) => {
    check?.(await request.json())
    if (status === 200) {
      return HttpResponse.json({ success: true, message: '', data: {} })
    }
    return HttpResponse.json({ success: false, message: 'Password is not correct', code: 400, errors: {} }, { status })
  }))
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop' }
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn(),
  }))
  signIn('u1')
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
  onClose.mockClear()
  onRemoved.mockClear()
  vi.mocked(trackEvent).mockClear()
  vi.mocked(toast.success).mockClear()
})

afterEach(() => {
  sessionStorage.clear()
})

it('warns that one click will open the profile, and about the app lock only when one is set', async () => {
  renderDialog()
  expect(await screen.findByRole('dialog', { name: 'Remove password?' })).toBeInTheDocument()
  expect(screen.getByText('Anyone using this computer will be able to open your profile with one click.')).toBeInTheDocument()
  expect(screen.queryByText('Removing your password also turns off app lock for this profile.')).not.toBeInTheDocument()
})

it('warns that the app lock goes too', async () => {
  writeConfig(testConfig())
  renderDialog()
  expect(await screen.findByText('Removing your password also turns off app lock for this profile.')).toBeInTheDocument()
})

it('asks for the current password before sending anything', async () => {
  let sent = false
  answerRemove(200, () => {
    sent = true
  })
  const user = userEvent.setup()
  renderDialog()
  await user.click(await screen.findByRole('button', { name: 'Remove password' }))
  expect(await screen.findByText('Enter your current password.')).toBeInTheDocument()
  expect(screen.getByLabelText('Current password')).toHaveFocus()
  expect(sent).toBe(false)
})

it('a wrong current password keeps the password and the app lock', async () => {
  writeConfig(testConfig())
  answerRemove(400)
  const user = userEvent.setup()
  renderDialog()
  await user.type(await screen.findByLabelText('Current password'), 'not-it-123')
  await user.click(screen.getByRole('button', { name: 'Remove password' }))
  expect(await screen.findByText('Incorrect current password. Try again.')).toBeInTheDocument()
  expect(screen.getByLabelText('Current password')).toHaveValue('')
  expect(screen.getByLabelText('Current password')).toHaveFocus()
  expect(readConfig()).not.toBeNull()
  expect(onRemoved).not.toHaveBeenCalled()
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.PASSWORD_REMOVE)
})

it('removes the password and the app lock, then marks the user stale', async () => {
  writeConfig(testConfig())
  let body: unknown = null
  answerRemove(200, (b) => {
    body = b
  })
  const user = userEvent.setup()
  const queryClient = renderDialog()
  await user.type(await screen.findByLabelText('Current password'), 'secret-123')
  await user.click(screen.getByRole('button', { name: 'Remove password' }))

  await waitFor(() => expect(onRemoved).toHaveBeenCalled())
  expect(body).toEqual({ password: 'secret-123' })
  expect(readConfig()).toBeNull()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PASSWORD_REMOVE)
  expect(toast.success).toHaveBeenCalledWith('Password removed. App lock is off.')
  expect(queryClient.getQueryState(queryKeys.user)?.isInvalidated).toBe(true)
})

it('says only that the password is gone when there was no lock', async () => {
  answerRemove(200)
  const user = userEvent.setup()
  renderDialog()
  await user.type(await screen.findByLabelText('Current password'), 'secret-123')
  await user.click(screen.getByRole('button', { name: 'Remove password' }))
  await waitFor(() => expect(onRemoved).toHaveBeenCalled())
  expect(toast.success).toHaveBeenCalledWith('Password removed.')
})

it('keeps the dialog open on another failure', async () => {
  answerRemove(500)
  const user = userEvent.setup()
  renderDialog()
  await user.type(await screen.findByLabelText('Current password'), 'secret-123')
  await user.click(screen.getByRole('button', { name: 'Remove password' }))
  expect(await screen.findByText("Couldn't remove your password. Try again.")).toBeInTheDocument()
  expect(onRemoved).not.toHaveBeenCalled()
})

it('cannot be sent offline', async () => {
  renderDialog()
  act(() => onlineManager.setOnline(false))
  try {
    expect(await screen.findByRole('button', { name: 'Remove password' })).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})
