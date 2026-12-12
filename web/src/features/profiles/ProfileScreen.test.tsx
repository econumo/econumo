import { StrictMode } from 'react'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { METRICS, trackEvent } from '@/lib/metrics'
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

function renderAtWithContainer(path = '/profiles') {
  const router = createMemoryRouter(
    [
      { path: '/profiles', element: <ProfileScreen /> },
      { path: '/login', element: <div>LOGIN PAGE</div> },
    ],
    { initialEntries: [path] },
  )
  return render(
    <StrictMode>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false }, queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
}

function renderAt(path = '/profiles') {
  renderAtWithContainer(path)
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
  expect(await screen.findByRole('heading', { name: 'Create a user' })).toBeInTheDocument()
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Add user' })).not.toBeInTheDocument()
  await user.type(screen.getByLabelText('Name'), 'Anna')
  await user.type(screen.getByLabelText('Email'), 'anna@example.test')
  await user.click(screen.getByRole('button', { name: 'Create user' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ name: 'Anna', email: 'anna@example.test' })
  expect(localStorage.getItem('token')).toBe('tok-u-new')
  expect(localStorage.getItem('sessionUserId')).toBe('u-new')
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
  await user.click(screen.getByRole('button', { name: 'Create user' }))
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
  await user.click(screen.getByRole('button', { name: 'Create user' }))
  expect(await screen.findByText('User already exists')).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
  expect(localStorage.getItem('token')).toBeNull()
})

it('renders a tile per profile, a lock marker on a password profile, and Add user', async () => {
  listProfiles([ANNA, DMITRY])
  renderAt()
  expect(await screen.findByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
  const anna = screen.getByRole('button', { name: "Sign in as Anna" })
  const dmitry = screen.getByRole('button', { name: "Sign in as Dmitry, password required" })
  expect(within(anna).queryByTestId('profile-lock')).not.toBeInTheDocument()
  expect(within(dmitry).getByTestId('profile-lock')).toBeInTheDocument()
  expect(within(anna).getByTestId('user-avatar')).toHaveAttribute('data-avatar', 'face:green')
  expect(screen.getByRole('button', { name: 'Add user' })).toBeInTheDocument()
})

it('opens a passwordless profile with one click', async () => {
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
  await user.click(await screen.findByRole('button', { name: "Sign in as Anna" }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ id: 'u-anna' })
  expect(localStorage.getItem('token')).toBe('tok-u-anna')
  expect(localStorage.getItem('sessionUserId')).toBe('u-anna')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_OPEN)
})

const DMITRY_TILE = 'Sign in as Dmitry, password required'

it('expands a password profile in place, focuses its field and opens it with the password', async () => {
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
  const tile = await screen.findByRole('button', { name: DMITRY_TILE })
  expect(tile).toHaveAttribute('aria-expanded', 'false')
  await user.click(tile)
  expect(tile).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Sign in as Anna' })).toBeInTheDocument()
  const form = screen.getByRole('form', { name: 'Sign in as Dmitry' })
  expect(tile.parentElement).toContainElement(form)
  expect(screen.getByLabelText('Password')).toHaveFocus()
  expect(body).toBeUndefined()
  await user.type(screen.getByLabelText('Password'), 'secret123')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ id: 'u-dmitry', password: 'secret123' })
  expect(localStorage.getItem('token')).toBe('tok-u-dmitry')
  expect(localStorage.getItem('sessionUserId')).toBe('u-dmitry')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_OPEN)
})

it('signs in with Enter in the password field', async () => {
  listProfiles([DMITRY])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/open-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-dmitry', true))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: DMITRY_TILE }))
  await user.type(screen.getByLabelText('Password'), 'secret123{Enter}')
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ id: 'u-dmitry', password: 'secret123' })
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
  await user.click(await screen.findByRole('button', { name: DMITRY_TILE }))
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  await user.type(screen.getByLabelText('Password'), '{Enter}')
  expect(await screen.findByText('Enter your password.')).toBeInTheDocument()
  expect(calls).toBe(0)
})

it('shows the wrong-password error inline, clears the field and stays expanded', async () => {
  listProfiles([DMITRY])
  server.use(
    http.post('*/api/v1/desktop/open-profile', () =>
      HttpResponse.json({ success: false, message: 'Invalid credentials.', code: 401, errors: {} }, { status: 401 }),
    ),
  )
  const user = userEvent.setup()
  renderAt()
  const tile = await screen.findByRole('button', { name: DMITRY_TILE })
  await user.click(tile)
  await user.type(screen.getByLabelText('Password'), 'wrong-one')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  const error = await screen.findByText('Incorrect password. Try again.')
  const field = screen.getByLabelText('Password')
  expect(field).toHaveValue('')
  expect(field).toHaveFocus()
  expect(field).toHaveAttribute('aria-invalid', 'true')
  expect(field.getAttribute('aria-describedby')).toContain(error.id)
  expect(screen.getByRole('form', { name: 'Sign in as Dmitry' })).toContainElement(error)
  expect(tile).toHaveAttribute('aria-expanded', 'true')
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
  await user.click(await screen.findByRole('button', { name: DMITRY_TILE }))
  await user.type(screen.getByLabelText('Password'), 'guess-one')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(await screen.findByText('Too many attempts. Try again in 5 min.')).toBeInTheDocument()
  await user.type(screen.getByLabelText('Password'), 'guess-two')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(calls).toBe(1)
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: DMITRY_TILE }))
  await user.type(screen.getByLabelText('Password'), 'guess-three{Enter}')
  expect(await screen.findByText(/Too many attempts\. Try again in \d+ min\./)).toBeInTheDocument()
  expect(calls).toBe(1)
})

it('Escape collapses the expanded row and returns focus to it; clicking the row again collapses it too', async () => {
  listProfiles([ANNA, DMITRY])
  const user = userEvent.setup()
  renderAt()
  const tile = await screen.findByRole('button', { name: DMITRY_TILE })
  await user.click(tile)
  expect(screen.getByLabelText('Password')).toHaveFocus()
  await user.keyboard('{Escape}')
  expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
  expect(tile).toHaveAttribute('aria-expanded', 'false')
  expect(tile).toHaveFocus()
  await user.click(tile)
  expect(screen.getByLabelText('Password')).toBeInTheDocument()
  await user.click(tile)
  expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
})

it('marks the expanded row as the one selected surface and leaves the other rows as they were', async () => {
  listProfiles([ANNA, DMITRY])
  const user = userEvent.setup()
  const { container } = renderAtWithContainer()
  const tile = await screen.findByRole('button', { name: DMITRY_TILE })
  const anna = screen.getByRole('button', { name: 'Sign in as Anna' })
  const add = screen.getByRole('button', { name: 'Add user' })
  const card = tile.parentElement!
  expect(container.querySelectorAll('[data-selected]')).toHaveLength(0)
  await user.click(tile)
  expect(tile).toHaveAttribute('aria-expanded', 'true')
  expect(card).toHaveAttribute('data-selected', 'true')
  expect(card).toContainElement(screen.getByLabelText('Password'))
  expect(container.querySelectorAll('[data-selected]')).toHaveLength(1)
  expect(container.querySelectorAll('[data-faded]')).toHaveLength(0)
  expect(anna).toBeEnabled()
  expect(add).toBeEnabled()
  await user.keyboard('{Escape}')
  expect(container.querySelectorAll('[data-selected]')).toHaveLength(0)
})

it('puts Add user below the list of users, not as one of its rows', async () => {
  listProfiles([ANNA, DMITRY])
  renderAt()
  const add = await screen.findByRole('button', { name: 'Add user' })
  const list = screen.getByRole('list')
  expect(within(list).getAllByRole('listitem')).toHaveLength(2)
  expect(list).not.toContainElement(add)
  expect(list.compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('Up and Down move between the row buttons and Add user, but not out of the password field', async () => {
  listProfiles([ANNA, DMITRY])
  const user = userEvent.setup()
  renderAt()
  const anna = await screen.findByRole('button', { name: 'Sign in as Anna' })
  const dmitry = screen.getByRole('button', { name: DMITRY_TILE })
  const add = screen.getByRole('button', { name: 'Add user' })
  anna.focus()
  await user.keyboard('{ArrowDown}')
  expect(dmitry).toHaveFocus()
  await user.keyboard('{ArrowDown}')
  expect(add).toHaveFocus()
  await user.keyboard('{ArrowDown}')
  expect(add).toHaveFocus()
  await user.keyboard('{ArrowUp}{ArrowUp}')
  expect(anna).toHaveFocus()
  await user.click(dmitry)
  const field = screen.getByLabelText('Password')
  expect(field).toHaveFocus()
  await user.keyboard('{ArrowDown}{ArrowUp}')
  expect(field).toHaveFocus()
  dmitry.focus()
  await user.keyboard('{ArrowDown}')
  expect(add).toHaveFocus()
})

it('the show-password eye is in the Tab order between the field and the arrow', async () => {
  listProfiles([DMITRY])
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: DMITRY_TILE }))
  const field = screen.getByLabelText('Password')
  expect(field).toHaveFocus()
  await user.tab()
  const eye = screen.getByRole('button', { name: 'Show password' })
  expect(eye).toHaveFocus()
  await user.keyboard('{Enter}')
  expect(field).toHaveAttribute('type', 'text')
  expect(screen.getByRole('button', { name: 'Hide password' })).toHaveFocus()
  await user.tab()
  expect(screen.getByRole('button', { name: 'Sign in' })).toHaveFocus()
})

it('a passwordless user being opened shows a spinner in place of its chevron', async () => {
  listProfiles([ANNA, DMITRY])
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/desktop/open-profile', async () => {
      await new Promise<void>((resolve) => { release = resolve })
      return HttpResponse.json(session('u-anna'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  const anna = await screen.findByRole('button', { name: 'Sign in as Anna' })
  expect(within(anna).queryByTestId('profile-opening')).not.toBeInTheDocument()
  await user.click(anna)
  expect(await within(anna).findByTestId('profile-opening')).toBeInTheDocument()
  expect(within(anna).getByText('Signing in…')).toBeInTheDocument()
  expect(anna).toBeDisabled()
  expect(screen.getByRole('button', { name: DMITRY_TILE })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Add user' })).toBeDisabled()
  release()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
})

it('submits from an arrow inside the field, which spins and is disabled while signing in', async () => {
  listProfiles([DMITRY])
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/desktop/open-profile', async () => {
      await new Promise<void>((resolve) => { release = resolve })
      return HttpResponse.json(session('u-dmitry', true))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: DMITRY_TILE }))
  const field = screen.getByLabelText('Password')
  expect(field).toHaveAttribute('placeholder', 'Password')
  const submit = screen.getByRole('button', { name: 'Sign in' })
  expect(field.closest('[data-slot="input-group"]')).toContainElement(submit)
  await user.type(field, 'secret123')
  await user.click(submit)
  await vi.waitFor(() => expect(submit).toBeDisabled())
  expect(submit).toHaveAccessibleName('Sign in')
  expect(submit.querySelector('.animate-spin')).not.toBeNull()
  release()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
})

it('opening another password profile collapses the first', async () => {
  const OLGA: DesktopProfileDto = { id: 'u-olga', name: 'Olga', avatar: 'face:red', hasPassword: 1 }
  listProfiles([DMITRY, OLGA])
  const user = userEvent.setup()
  renderAt()
  const dmitry = await screen.findByRole('button', { name: DMITRY_TILE })
  const olga = screen.getByRole('button', { name: 'Sign in as Olga, password required' })
  await user.click(dmitry)
  await user.type(screen.getByLabelText('Password'), 'half-typed')
  await user.click(olga)
  expect(dmitry).toHaveAttribute('aria-expanded', 'false')
  expect(olga).toHaveAttribute('aria-expanded', 'true')
  expect(screen.queryByRole('form', { name: 'Sign in as Dmitry' })).not.toBeInTheDocument()
  expect(screen.getAllByLabelText('Password')).toHaveLength(1)
  expect(screen.getByRole('form', { name: 'Sign in as Olga' })).toBeInTheDocument()
  expect(screen.getByLabelText('Password')).toHaveFocus()
  expect(screen.getByLabelText('Password')).toHaveValue('')
})

it('Add user opens a dialog over the list; Cancel closes it and focus returns to Add user', async () => {
  listProfiles([ANNA])
  const user = userEvent.setup()
  renderAt()
  const add = await screen.findByRole('button', { name: 'Add user' })
  const anna = screen.getByRole('button', { name: 'Sign in as Anna' })
  await user.click(add)
  const dialog = screen.getByRole('dialog', { name: 'Add user' })
  expect(anna).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Who is using Econumo?', hidden: true })).toBeInTheDocument()
  expect(within(dialog).getByLabelText('Name')).toHaveFocus()
  expect(within(dialog).getByLabelText('Email')).toBeInTheDocument()
  expect(within(dialog).getByLabelText('Password (optional)')).toBeInTheDocument()
  expect(within(dialog).getByText('If you forget your password, you can only reset it from Terminal.')).toBeInTheDocument()
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await vi.waitFor(() => expect(add).toHaveFocus())
  expect(screen.getByRole('heading', { name: 'Who is using Econumo?' })).toBeInTheDocument()
})

it('Escape closes the Add user dialog and focus returns to Add user', async () => {
  listProfiles([ANNA])
  const user = userEvent.setup()
  renderAt()
  const add = await screen.findByRole('button', { name: 'Add user' })
  await user.click(add)
  expect(screen.getByRole('dialog', { name: 'Add user' })).toBeInTheDocument()
  await user.type(screen.getByLabelText('Name'), 'Half')
  await user.keyboard('{Escape}')
  await vi.waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await vi.waitFor(() => expect(add).toHaveFocus())
  await user.click(add)
  expect(screen.getByLabelText('Name')).toHaveValue('')
})

it('creating a user from the Add user dialog signs it in', async () => {
  listProfiles([ANNA])
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/create-profile', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json(session('u-new'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Add user' }))
  const dialog = screen.getByRole('dialog', { name: 'Add user' })
  await user.type(within(dialog).getByLabelText('Name'), 'Boris')
  await user.type(within(dialog).getByLabelText('Email'), 'boris@example.test')
  await user.click(within(dialog).getByRole('button', { name: 'Create user' }))
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  expect(body).toEqual({ name: 'Boris', email: 'boris@example.test' })
  expect(localStorage.getItem('token')).toBe('tok-u-new')
  expect(localStorage.getItem('sessionUserId')).toBe('u-new')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.PROFILE_CREATE)
})

it('the Add user dialog keeps its actions in the footer, outside the scrolling form, and disables Create user while creating', async () => {
  listProfiles([ANNA])
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/desktop/create-profile', async () => {
      await new Promise<void>((resolve) => { release = resolve })
      return HttpResponse.json(session('u-new'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Add user' }))
  const dialog = screen.getByRole('dialog', { name: 'Add user' })
  const form = within(dialog).getByLabelText('Name').closest('form')!
  const create = within(dialog).getByRole('button', { name: 'Create user' })
  expect(form).not.toContainElement(create)
  expect(form).not.toContainElement(within(dialog).getByRole('button', { name: 'Cancel' }))
  expect(create).toHaveAttribute('form', form.id)
  await user.type(within(dialog).getByLabelText('Name'), 'Boris')
  await user.type(within(dialog).getByLabelText('Email'), 'boris@example.test')
  await user.click(create)
  expect(await within(dialog).findByRole('button', { name: 'Creating user…' })).toBeDisabled()
  release()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
})

it('while a user is being created, the Add user dialog cannot be cancelled or closed with Escape', async () => {
  listProfiles([ANNA])
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/desktop/create-profile', async () => {
      await new Promise<void>((resolve) => { release = resolve })
      return HttpResponse.json(session('u-new'))
    }),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Add user' }))
  const dialog = screen.getByRole('dialog', { name: 'Add user' })
  await user.type(within(dialog).getByLabelText('Name'), 'Boris')
  await user.type(within(dialog).getByLabelText('Email'), 'boris@example.test')
  await user.click(within(dialog).getByRole('button', { name: 'Create user' }))
  expect(await within(dialog).findByRole('button', { name: 'Creating user…' })).toBeDisabled()
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled()
  await user.keyboard('{Escape}')
  expect(screen.getByRole('dialog', { name: 'Add user' })).toBeInTheDocument()
  release()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
})

it('a successful open leaves without reloading the list or showing the loading state', async () => {
  let listRequests = 0
  server.use(
    http.get('*/api/v1/desktop/get-profile-list', () => {
      listRequests += 1
      return HttpResponse.json({ success: true, message: '', data: { items: [ANNA] } })
    }),
    http.post('*/api/v1/desktop/open-profile', () => HttpResponse.json(session('u-anna'))),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Sign in as Anna' }))
  const loaded = listRequests
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/'))
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(listRequests).toBe(loaded)
  expect(screen.queryByText('Loading users…')).not.toBeInTheDocument()
})

it('the Add user dialog keeps the validation and the server refusal', async () => {
  listProfiles([ANNA])
  server.use(
    http.post('*/api/v1/desktop/create-profile', () =>
      HttpResponse.json({ success: false, message: 'User already exists', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  const user = userEvent.setup()
  renderAt()
  await user.click(await screen.findByRole('button', { name: 'Add user' }))
  const dialog = screen.getByRole('dialog', { name: 'Add user' })
  await user.type(within(dialog).getByLabelText('Name'), 'Boris')
  await user.type(within(dialog).getByLabelText('Email'), 'boris@example.test')
  await user.type(within(dialog).getByLabelText('Password (optional)'), 'short')
  await user.click(within(dialog).getByRole('button', { name: 'Create user' }))
  expect(within(dialog).getByLabelText('Password (optional)')).toHaveAttribute('aria-invalid', 'true')
  await user.clear(within(dialog).getByLabelText('Password (optional)'))
  await user.click(within(dialog).getByRole('button', { name: 'Create user' }))
  expect(await within(dialog).findByText('User already exists')).toBeInTheDocument()
  expect(screen.getByRole('dialog', { name: 'Add user' })).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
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
  expect(await screen.findByText("Couldn't load users.")).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByRole('button', { name: "Sign in as Anna" })).toBeInTheDocument()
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
  await user.click(await screen.findByRole('button', { name: "Sign in as Anna" }))
  expect(await screen.findByText("Couldn't sign in as Anna. Try again.")).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: "Sign in as Anna, password required" })).toBeInTheDocument()
  expect(assign).not.toHaveBeenCalled()
})

it('carries the session-expired notice from the sign-in redirect', async () => {
  listProfiles([ANNA])
  renderAt('/profiles?reason=expired')
  expect(await screen.findByText('Your session has expired. Please sign in again.')).toBeInTheDocument()
})

it('says the data was deleted after a deletion, and nothing of it for other reasons', async () => {
  listProfiles([ANNA])
  renderAt('/profiles?reason=deletion-scheduled')
  const notice = await screen.findByText('Your data was deleted.')
  expect(screen.getByRole('alert')).toContainElement(notice)
  // a deletion the user asked for is information, not an error
  expect(screen.getByRole('alert')).not.toHaveClass('text-destructive')
  expect(screen.queryByText('Your session has expired. Please sign in again.')).not.toBeInTheDocument()
})

it('says the data was deleted for the immediate-deletion reason', async () => {
  listProfiles([ANNA])
  renderAt('/profiles?reason=data-deleted')
  expect(await screen.findByText('Your data was deleted.')).toBeInTheDocument()
})

it('shows no deletion notice without that reason', async () => {
  listProfiles([ANNA])
  renderAt('/profiles?reason=expired')
  await screen.findByText('Your session has expired. Please sign in again.')
  expect(screen.queryByText('Your data was deleted.')).not.toBeInTheDocument()
})

it('leaves for the app when a session is already open', async () => {
  localStorage.setItem('token', 'tok')
  listProfiles([ANNA])
  renderAt()
  await vi.waitFor(() => expect(assign).toHaveBeenCalledTimes(1))
  expect(assign).toHaveBeenCalledWith('/')
})

describe('usage-data notice', () => {
  const PRIVACY = 'https://econumo.com/docs/legal/privacy-policy/'
  const NOTICE = /Econumo shares anonymous usage data/

  it.each([
    ['first-user form', []],
    ['Add user dialog', [ANNA]],
  ])('shows the notice with the privacy link in a store build, in the %s', async (_name, profiles) => {
    window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_CHANNEL: 'mas', PRODUCT_ANALYTICS: true }
    listProfiles(profiles)
    const user = userEvent.setup()
    renderAt()
    if (profiles.length > 0) await user.click(await screen.findByRole('button', { name: 'Add user' }))
    expect(await screen.findByText(NOTICE)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Privacy policy' })).toHaveAttribute('href', PRIVACY)
    expect(screen.getByRole('link', { name: 'Privacy policy' })).toHaveAttribute('target', '_blank')
  })

  it.each([
    ['direct build', { DESKTOP_CHANNEL: 'direct', PRODUCT_ANALYTICS: true }],
    ['build without analytics', { DESKTOP_CHANNEL: 'mas', PRODUCT_ANALYTICS: false }],
  ])('is absent in a %s', async (_name, config) => {
    window.econumoConfig = { APP_MODE: 'desktop', ...config } as typeof window.econumoConfig
    listProfiles([])
    renderAt()
    await screen.findByRole('heading', { name: 'Create a user' })
    expect(screen.queryByText(NOTICE)).not.toBeInTheDocument()
  })
})
