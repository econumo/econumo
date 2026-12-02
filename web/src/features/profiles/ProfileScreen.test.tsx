import { StrictMode } from 'react'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { METRICS, trackEvent } from '@/lib/metrics'
import { APP_LOCK_FRESH_KEY } from '@/features/appLock/keys'
import type { DesktopProfileDto } from '@/api/dto/desktop'
import { ProfileScreen } from './ProfileScreen'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

const ANNA: DesktopProfileDto = { id: 'u-anna', name: 'Anna', avatar: 'face:green', hasPassword: 0 }
const DMITRY: DesktopProfileDto = { id: 'u-dmitry', name: 'Dmitry', avatar: 'pets:blue', hasPassword: 1 }

function session(id: string, hasPassword = false) {
  return { token: `tok-${id}`, user: { id, name: 'N', email: 'e@x.test', avatar: '', options: [], currency: 'USD', reportPeriod: 'month', hasPassword } }
}

function listProfiles(items: DesktopProfileDto[]) {
  server.use(http.get('*/api/v1/desktop/get-profile-list', () => HttpResponse.json({ success: true, message: '', data: { items } })))
}

let assign: ReturnType<typeof vi.fn>

function renderAt(path = '/profiles') {
  const router = createMemoryRouter(
    [
      { path: '/profiles', element: <ProfileScreen /> },
      { path: '/login', element: <div>LOGIN PAGE</div> },
    ],
    { initialEntries: [path] },
  )
  render(
    <StrictMode>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  return router
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.mocked(trackEvent).mockClear()
  window.econumoConfig = { APP_MODE: 'desktop' }
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
  assign = vi.fn()
  Object.defineProperty(window, 'location', { value: { ...window.location, assign }, writable: true })
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(http.get('*/api/v1/oauth/get-provider-list', () => HttpResponse.json({ success: true, message: '', data: [] })))
})

afterEach(() => {
  window.econumoConfig = {}
})

it('sends a window without the desktop key to the sign-in page', async () => {
  sessionStorage.clear()
  renderAt()
  expect(await screen.findByText('LOGIN PAGE')).toBeInTheDocument()
})

it('first run shows the create form, and creating a passwordless profile signs it in', async () => {
  listProfiles([])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/create-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-new'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  expect(await screen.findByRole('heading', { name: 'Create your profile' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Back to profiles' })).not.toBeInTheDocument()
  await user.type(screen.getByLabelText('Name'), 'Anna')
  await user.type(screen.getByLabelText('Email'), 'anna@example.test')
  await user.click(screen.getByRole('button', { name: 'Create profile' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ name: 'Anna', email: 'anna@example.test' })
  expect(localStorage.getItem('token')).toBe('tok-u-new')
  expect(localStorage.getItem('sessionUserId')).toBe('u-new')
  expect(sessionStorage.getItem(APP_LOCK_FRESH_KEY)).not.toBeNull()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_CREATE)
})

it('creates a profile with a password when one is given', async () => {
  listProfiles([])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/create-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-new'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.type(await screen.findByLabelText('Name'), 'Anna')
  await user.type(screen.getByLabelText('Email'), 'anna@example.test')
  await user.type(screen.getByLabelText('Password (optional)'), 'secret123')
  await user.click(screen.getByRole('button', { name: 'Create profile' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ name: 'Anna', email: 'anna@example.test', password: 'secret123' })
})

it("shows the server's refusal of a new profile", async () => {
  listProfiles([])
  server.use(
    http.post('*/api/v1/desktop/create-profile', () =>
      HttpResponse.json({ success: false, message: 'User already exists', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const user = userEvent.setup()
  renderAt()
  await user.type(await screen.findByLabelText('Name'), 'Anna')
  await user.type(screen.getByLabelText('Email'), 'anna@example.test')
  await user.click(screen.getByRole('button', { name: 'Create profile' }))
  expect(await screen.findByText('User already exists')).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
  expect(localStorage.getItem('token')).toBeNull()
})

it('renders a tile per profile, a lock marker on a password profile, and Add profile', async () => {
  listProfiles([ANNA, DMITRY])
  renderAt()
  expect(await screen.findByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
  const anna = screen.getByRole('button', { name: "Open Anna's profile" })
  const dmitry = screen.getByRole('button', { name: "Open Dmitry's profile, password required" })
  expect(within(anna).queryByTestId('profile-lock')).not.toBeInTheDocument()
  expect(within(dmitry).getByTestId('profile-lock')).toBeInTheDocument()
  expect(within(anna).getByTestId('user-avatar')).toHaveAttribute('data-avatar', 'face:green')
  expect(screen.getByRole('button', { name: 'Add profile' })).toBeInTheDocument()
})

it('opens a passwordless profile with one click, without proving anything to its app lock', async () => {
  listProfiles([ANNA, DMITRY])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/open-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-anna'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Anna's profile" }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ id: 'u-anna' })
  expect(localStorage.getItem('token')).toBe('tok-u-anna')
  expect(localStorage.getItem('sessionUserId')).toBe('u-anna')
  expect(sessionStorage.getItem(APP_LOCK_FRESH_KEY)).toBeNull()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_OPEN)
})

it('asks for the password of a password profile and opens it with the password', async () => {
  listProfiles([ANNA, DMITRY])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/open-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-dmitry', true))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Dmitry's profile, password required" }))
  expect(screen.getByRole('heading', { name: "Open Dmitry's profile" })).toBeInTheDocument()
  expect(body).toBeUndefined()
  await user.type(screen.getByLabelText('Password'), 'secret123')
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ id: 'u-dmitry', password: 'secret123' })
  expect(sessionStorage.getItem(APP_LOCK_FRESH_KEY)).not.toBeNull()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_OPEN)
})

// The tile was listed with a password that is gone by the time it is opened:
// the server ignores the typed one, so it proves nothing to the app lock.
it('a profile the server opens without a password is not proven, whatever was typed', async () => {
  listProfiles([{ ...ANNA, hasPassword: 1 }])
  server.use(http.post('*/api/v1/desktop/open-profile', () => HttpResponse.json(session('u-anna', false))))
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Anna's profile, password required" }))
  await user.type(screen.getByLabelText('Password'), 'secret123')
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(localStorage.getItem('sessionUserId')).toBe('u-anna')
  expect(sessionStorage.getItem(APP_LOCK_FRESH_KEY)).toBeNull()
})

it('never sends an empty password, by Enter or by the button', async () => {
  listProfiles([DMITRY])
  let calls = 0
  server.use(
    http.post('*/api/v1/desktop/open-profile', () => {
      calls++
      return HttpResponse.json(session('u-dmitry'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Dmitry's profile, password required" }))
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  await user.type(screen.getByLabelText('Password'), '{Enter}')
  expect(await screen.findByText('Enter your password.')).toBeInTheDocument()
  expect(calls).toBe(0)
})

it('shows the wrong-password error and stays on the prompt', async () => {
  listProfiles([DMITRY])
  server.use(
    http.post('*/api/v1/desktop/open-profile', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 401, errors: {} }, { status: 401 }),
    ),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Dmitry's profile, password required" }))
  await user.type(screen.getByLabelText('Password'), 'wrong-one')
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  expect(await screen.findByText('Incorrect password. Try again.')).toBeInTheDocument()
  expect(screen.getByLabelText('Password')).toHaveValue('')
  expect(screen.getByRole('heading', { name: "Open Dmitry's profile" })).toBeInTheDocument()
  expect(localStorage.getItem('token')).toBeNull()
  expect(assign).not.toHaveBeenCalled()
})

it('shows the rate limit and stops sending for that profile', async () => {
  listProfiles([DMITRY])
  let calls = 0
  server.use(
    http.post('*/api/v1/desktop/open-profile', () => {
      calls++
      return HttpResponse.json(
        { success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} },
        { status: 429, headers: { 'Retry-After': '300' } },
      )
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Dmitry's profile, password required" }))
  await user.type(screen.getByLabelText('Password'), 'guess-one')
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  expect(await screen.findByText('Too many attempts. Try again in 5 min.')).toBeInTheDocument()
  await user.type(screen.getByLabelText('Password'), 'guess-two')
  await user.click(screen.getByRole('button', { name: 'Open profile' }))
  expect(calls).toBe(1)
})

it('goes back from the password prompt to the tiles', async () => {
  listProfiles([ANNA, DMITRY])
  const user = userEvent.setup()
  renderAt()
  const tile = await screen.findByRole('button', { name: "Open Dmitry's profile, password required" })
  await user.click(tile)
  await user.click(screen.getByRole('button', { name: 'Back to profiles' }))
  expect(screen.getByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: "Open Dmitry's profile, password required" })).toHaveFocus()
})

it('Escape leaves the add-profile form', async () => {
  listProfiles([ANNA])
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Add profile' }))
  expect(screen.getByRole('heading', { name: 'Add profile' })).toBeInTheDocument()
  expect(screen.getByLabelText('Name')).toHaveFocus()
  await user.keyboard('{Escape}')
  expect(screen.getByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
})

it('shows a list failure with Try again', async () => {
  let calls = 0
  server.use(
    http.get('*/api/v1/desktop/get-profile-list', () => {
      calls++
      return calls === 1
        ? HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 })
        : HttpResponse.json({ success: true, message: '', data: { items: [ANNA] } })
    }),
  )
  const user = userEvent.setup()
  renderAt()
  expect(await screen.findByText("Couldn't load profiles.")).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByRole('button', { name: "Open Anna's profile" })).toBeInTheDocument()
})

it('a one-click profile that now refuses reloads the list instead of retrying', async () => {
  let listCalls = 0
  server.use(
    http.get('*/api/v1/desktop/get-profile-list', () => {
      listCalls++
      return HttpResponse.json({ success: true, message: '', data: { items: [listCalls === 1 ? ANNA : { ...ANNA, hasPassword: 1 }] } })
    }),
    http.post('*/api/v1/desktop/open-profile', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 401, errors: {} }, { status: 401 }),
    ),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: "Open Anna's profile" }))
  expect(await screen.findByText("Couldn't open Anna's profile. Try again.")).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: "Open Anna's profile, password required" })).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
})

it('carries the session-expired notice from the sign-in redirect', async () => {
  listProfiles([ANNA])
  renderAt('/profiles?reason=expired')
  expect(await screen.findByText('Your session has expired. Please sign in again.')).toBeInTheDocument()
})

it('leaves for the app when a session is already open', async () => {
  localStorage.setItem('token', 'tok')
  listProfiles([ANNA])
  renderAt()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledTimes(1))
  expect(assign).toHaveBeenCalledWith('/')
})
