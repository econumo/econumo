import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { hashKey, hydrate, QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { act, type ReactNode } from 'react'
import { createMemoryRouter, RouterProvider, useLocation } from 'react-router'
import { http, HttpResponse } from 'msw'
import { toast } from 'sonner'
import { server } from '@/test/msw'
import { coreHandlers, fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { recordPathname, resetNavTracking } from '@/lib/navigation'
import i18n from '@/app/i18n'
import { ProfilePage } from './ProfilePage'
import { ThemeProvider } from '@/app/ThemeProvider'
import { useSidebarStore } from '@/app/uiStore'
import { SidebarApps } from '@/features/apps/SidebarApps'
import { locale } from '@/lib/config'
import { removeToken, setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import { writeConfig } from '@/features/appLock/config'
import { signIn, testConfig } from '@/features/appLock/testUtils'
import type { CurrentUserDto } from '@/api/dto/user'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { EN_US_RECIPE, recipeJson, type NumberRecipe } from '@/lib/numberFormat/recipe'

vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

function mockViewport(compact = false) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023') ? compact : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(), addListener: vi.fn(), removeListener: vi.fn(),
  }))
}

function renderWithHistory(initialEntries: string[], initialIndex: number) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/', element: <div>HOME ROUTE</div> },
      { path: '/account/:id', element: <div>ACCOUNT ROUTE</div> },
      { path: '/settings', element: <div>SETTINGS HUB ROUTE</div> },
      { path: '/settings/profile', element: <ProfilePage /> },
    ],
    { initialEntries, initialIndex },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider><RouterProvider router={router} /></ThemeProvider>
    </QueryClientProvider>,
  )
}

function LogoutRoute() {
  const { state } = useLocation()
  return <div>LOGOUT ROUTE<span data-testid="logout-state">{state ? JSON.stringify(state) : ''}</span></div>
}

function renderPage() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [
      { path: '/settings/profile', element: <ProfilePage /> },
      { path: '/logout', element: <LogoutRoute /> },
      { path: '/settings/profile/change-password', element: <div>CHANGE PASSWORD ROUTE</div> },
    ],
    { initialEntries: ['/settings/profile'] },
  )
  render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider><RouterProvider router={router} /></ThemeProvider>
    </QueryClientProvider>,
  )
  return queryClient
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockViewport()
  resetNavTracking()
})

// a capture answer landing while the form is being edited: the user object changes, nothing else
async function landCapture(queryClient: QueryClient) {
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!
  await act(async () => {
    writeUser(queryClient, { ...user, options: [...user.options, { name: 'number_format', value: recipeJson(EN_US_RECIPE) }] }, { format: beginUserWrite() })
    // the query observers notify on a timer
    await new Promise((r) => setTimeout(r, 20))
  })
}

it('a capture answer landing while the name is typed keeps the typed name', async () => {
  const user = userEvent.setup()
  const queryClient = renderPage()
  const field = await screen.findByDisplayValue('Ada')
  await user.clear(field)
  await user.type(field, 'Grace')
  await landCapture(queryClient)
  expect(field).toHaveValue('Grace')
})

it('titles the page "Personal settings"', async () => {
  renderPage()
  expect(await screen.findByText('Personal settings')).toBeInTheDocument()
  expect(screen.queryByText('Profile')).not.toBeInTheDocument()
})

it('mobile back returns to the settings hub when the user came from it', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  recordPathname('/settings')
  recordPathname('/settings/profile')
  renderWithHistory(['/settings', '/settings/profile'], 1)
  await user.click(await screen.findByRole('button', { name: 'back' }))
  expect(await screen.findByText('SETTINGS HUB ROUTE')).toBeInTheDocument()
})

it('mobile back falls back to the main screen when the origin is any other page', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  recordPathname('/account/a1')
  recordPathname('/settings/profile')
  renderWithHistory(['/account/a1', '/settings/profile'], 1)
  await user.click(await screen.findByRole('button', { name: 'back' }))
  expect(await screen.findByText('HOME ROUTE')).toBeInTheDocument()
})

it('mobile back falls back to the main screen on a deep link', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  recordPathname('/settings/profile')
  renderWithHistory(['/settings/profile'], 0)
  await user.click(await screen.findByRole('button', { name: 'back' }))
  expect(await screen.findByText('HOME ROUTE')).toBeInTheDocument()
})

it('saves the name on blur and updates the cache', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-name', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, name: 'Grace' } } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  const nameInput = await screen.findByLabelText('Name')
  await waitFor(() => expect(nameInput).toHaveValue('Ada'))
  await user.clear(nameInput)
  await user.type(nameInput, 'Grace')
  await user.tab()
  await waitFor(() => expect(body).toEqual({ name: 'Grace' }))
  await waitFor(() => expect(queryClient.getQueryData<{ name: string }>(queryKeys.user)!.name).toBe('Grace'))
})

it('shows a transient checkmark after the name is saved, hidden again on edit', async () => {
  server.use(
    http.post('*/api/v1/user/update-name', () =>
      HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, name: 'Grace' } } }),
    ),
  )
  const user = userEvent.setup()
  renderPage()
  const nameInput = await screen.findByLabelText('Name')
  await waitFor(() => expect(nameInput).toHaveValue('Ada'))
  expect(screen.getByTestId('name-saved')).toHaveClass('opacity-0')
  await user.clear(nameInput)
  await user.type(nameInput, 'Grace')
  await user.tab()
  await waitFor(() => expect(screen.getByTestId('name-saved')).toHaveClass('opacity-100'))
  await user.type(nameInput, '!')
  expect(screen.getByTestId('name-saved')).toHaveClass('opacity-0')
})

it('surfaces server field errors under the name input', async () => {
  server.use(
    http.post('*/api/v1/user/update-name', () =>
      HttpResponse.json(
        {
          success: false,
          message: 'Form validation error',
          code: 400,
          errors: { name: ['This value is too long.'] },
        },
        { status: 400 },
      ),
    ),
  )
  const user = userEvent.setup()
  renderPage()
  const nameInput = await screen.findByLabelText('Name')
  await waitFor(() => expect(nameInput).toHaveValue('Ada'))
  await user.clear(nameInput)
  await user.type(nameInput, 'A very long name over twenty chars')
  await user.tab()
  expect(await screen.findByText('This value is too long.')).toBeInTheDocument()
})

it('changing the default currency posts the code and the picked id and updates the cache', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-currency', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'currency_id' ? { ...o, value: 'cur-eur' } : o)) } },
      })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  // the same currency field as the account and budget forms; a pick saves
  const field = await screen.findByRole('combobox', { name: 'Currency' })
  await waitFor(() => expect(field).toHaveValue('USD, $, US Dollar'))
  await user.click(field)
  await user.click(await screen.findByRole('option', { name: 'EUR, €, Euro' }))
  await waitFor(() => expect(body).toEqual({ currency: 'EUR', currencyId: 'cur-eur' }))
  await waitFor(() => {
    const cached = queryClient.getQueryData<typeof fixtureUser>(queryKeys.user)!
    expect(cached.options.find((o) => o.name === 'currency_id')!.value).toBe('cur-eur')
  })
})

it('Language row opens a dialog to switch locale and closes on pick', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Language'))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('English')).toBeInTheDocument()
  await user.click(within(dialog).getByText('Русский'))
  await screen.findByText('Язык')
  expect(document.documentElement.lang).toBe('ru')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  // restore for later tests in this file
  await i18n.changeLanguage('en')
  document.documentElement.lang = 'en'
})

describe('an installed app with a translated name', () => {
  const app = {
    id: 'a1', description: '', logo: '', icon: 'note', origin: 'https://app.test', page: '/', website: '',
    permissions: [], granted: [], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true, approvedByOperator: false,
    notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false,
    deletesData: false, approval: 'appr-1',
  }
  // The language each list request asked in; one asked while `hold` is set is answered on its release.
  let asked: (string | null)[]
  let hold: Promise<void> | null

  beforeEach(() => {
    asked = []
    hold = null
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
    setToken('eco_ses_test', 'u1')
    useSidebarStore.setState({ appsOpen: true })
    server.use(
      http.get('*/api/v1/apps/get-app-list', async ({ request }) => {
        const language = request.headers.get('Accept-Language')
        asked.push(language)
        await hold
        return HttpResponse.json({ success: true, message: '', data: [{ ...app, name: language === 'de' ? 'Checklisten' : 'Checklists' }] })
      }),
      // The account's copy of the language is best effort: the names do not depend on it.
      http.post('*/api/v1/user/update-language', () => HttpResponse.json({}, { status: 500 })),
    )
  })

  afterEach(async () => {
    removeToken()
    locale('en')
    await act(() => i18n.changeLanguage('en'))
    document.documentElement.lang = 'en'
  })

  function renderProfile(element: ReactNode, queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })) {
    const router = createMemoryRouter([{ path: '/settings/profile', element }], { initialEntries: ['/settings/profile'] })
    render(
      <QueryClientProvider client={queryClient}>
        <ThemeProvider><RouterProvider router={router} /></ThemeProvider>
      </QueryClientProvider>,
    )
    return queryClient
  }

  const renderWithMenu = () => renderProfile(<><SidebarApps collapsed={false} /><ProfilePage /></>)

  async function pickGerman() {
    const user = userEvent.setup()
    await user.click(await screen.findByText('Language'))
    await user.click(within(await screen.findByRole('dialog')).getByText('Deutsch'))
  }

  it('follows a language change in the menu at once', async () => {
    renderWithMenu()
    expect(await screen.findByText('Checklists')).toBeInTheDocument()
    await pickGerman()
    expect(await screen.findByText('Checklisten')).toBeInTheDocument()
    expect(screen.queryByText('Checklists')).not.toBeInTheDocument()
    expect(asked).toEqual(['en', 'de'])
  })

  it('asks again after a request that left in the old language', async () => {
    let release = () => {}
    hold = new Promise((resolve) => { release = resolve })
    renderWithMenu()
    await waitFor(() => expect(asked).toEqual(['en']))
    await pickGerman()
    release()
    expect(await screen.findByText('Checklisten')).toBeInTheDocument()
    expect(asked).toEqual(['en', 'de'])
  })

  // A phone reloaded in Settings: the list comes from storage and no menu is mounted.
  it('refreshes a restored list that no menu shows', async () => {
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    hydrate(queryClient, { mutations: [], queries: [{
      queryKey: queryKeys.apps, queryHash: hashKey(queryKeys.apps), dehydratedAt: Date.now(),
      state: {
        data: [{ ...app, name: 'Checklists' }], dataUpdateCount: 1, dataUpdatedAt: Date.now(), error: null, errorUpdateCount: 0,
        errorUpdatedAt: 0, fetchFailureCount: 0, fetchFailureReason: null, fetchMeta: null, isInvalidated: false, status: 'success', fetchStatus: 'idle',
      },
    }] })
    renderProfile(<ProfilePage />, queryClient)
    await pickGerman()
    await waitFor(() => expect(queryClient.getQueryData<{ name: string }[]>(queryKeys.apps)?.[0].name).toBe('Checklisten'))
    expect(asked).toEqual(['de'])
  })
})

it('defaults Theme to System and keeps the modal open while storing choices on this device', async () => {
  const serverWrites = vi.fn()
  server.use(http.post('*/api/v1/user/update-theme', async () => {
    serverWrites()
    return HttpResponse.json({}, { status: 500 })
  }))
  const user = userEvent.setup()
  const cache = renderPage()
  expect(await screen.findByRole('button', { name: /Theme/ })).toHaveTextContent('System')
  expect(screen.queryByRole('radiogroup', { name: 'Theme' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /Theme/ }))
  const dialog = await screen.findByRole('dialog', { name: 'Theme' })
  for (const [label, value] of [['Dark', 'dark'], ['Light', 'light'], ['System', 'system']]) {
    const option = within(dialog).getByRole('radio', { name: label })
    await user.click(option)
    expect(localStorage.getItem('econumo.theme')).toBe(value)
    expect(dialog).toBeInTheDocument()
    expect(option).toBeChecked()
  }
  expect(serverWrites).not.toHaveBeenCalled()
  expect(cache.getQueryData<typeof fixtureUser>(queryKeys.user)?.options).toEqual(fixtureUser.options)
  await user.click(within(dialog).getAllByRole('button', { name: 'Close' }).find((button) => button.dataset.slot === 'button')!)
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.getByRole('button', { name: /Theme/ })).toHaveTextContent('System')
})

it('shows the device theme independently of the user profile', async () => {
  localStorage.setItem('econumo.theme', 'dark')
  const user = userEvent.setup()
  renderPage()
  const themeRow = await screen.findByRole('button', { name: /Theme/ })
  expect(themeRow).toHaveTextContent('Dark')
  await user.click(themeRow)
  expect(await screen.findByRole('radio', { name: 'Dark' })).toBeChecked()
  await user.click(screen.getByRole('radio', { name: 'Light' }))
  expect(localStorage.getItem('econumo.theme')).toBe('light')
  expect(document.documentElement).toHaveClass('light')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('clicking the avatar opens the avatar picker dialog', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Change avatar' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('Choose your avatar')).toBeInTheDocument()
})

it('toggles the analytics preference', async () => {
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-analytics', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'analytics', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  // the page shows only a plain row, no status; the switch and its explanation live in a dialog
  expect(screen.queryByRole('switch', { name: /help improve econumo/i })).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'Usage statistics' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText(/never included in the statistics/i)).toBeInTheDocument()
  const toggle = within(dialog).getByRole('switch', { name: /help improve econumo/i })
  expect(toggle).toBeChecked()

  await user.click(toggle)

  await waitFor(() => expect(body).toEqual({ enabled: false }))
  await waitFor(() => expect(toggle).not.toBeChecked())
})

it('shows the AI features row with only the decision model configured', async () => {
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  renderPage()
  expect(await screen.findByRole('button', { name: 'AI features' })).toBeInTheDocument()
})

it('hides the AI features row when the server has no AI', async () => {
  window.econumoConfig = { AI_ENABLED: false, AI_DECISIONS_ENABLED: false }
  renderPage()
  expect(await screen.findByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'AI features' })).not.toBeInTheDocument()
})

it('turns AI features off, tracks it and refreshes the suggestions', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-ai', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  queryClient.setQueryData(queryKeys.importSuggestions, [])
  // like the analytics row: a plain row, the promise and the switch live in a dialog
  expect(screen.queryByRole('switch', { name: /use ai features/i })).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SETTINGS_OPEN)
  const dialog = await screen.findByRole('dialog')
  const texts = Array.from(dialog.querySelectorAll('p'), (p) => p.textContent)
  expect(texts).toEqual([
    'Econumo sends AI only what a feature needs, and asks or tells you before any of your financial data is sent.',
    'AI helps you keep your finances organized and makes Econumo easier to use.',
  ])
  const toggle = within(dialog).getByRole('switch', { name: /use ai features/i })
  expect(toggle).toBeChecked()

  await user.click(toggle)

  await waitFor(() => expect(body).toEqual({ enabled: false }))
  await waitFor(() => expect(toggle).not.toBeChecked())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_UPDATE_AI, { enabled: false })
  expect(queryClient.getQueryState(queryKeys.importSuggestions)?.isInvalidated).toBe(true)
})

it('disables the AI switch offline', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  act(() => onlineManager.setOnline(false))
  try {
    expect(within(dialog).getByRole('switch', { name: /use ai features/i })).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})

it('logout confirm has the exact copy and navigates', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Log out'))
  expect(await screen.findByText('Are you sure you want to log out?')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Stay' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Log out' }))
  expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
})

it('shows a Sign-in methods row in the Security group', async () => {
  renderPage()
  expect(await screen.findByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.getByText('Change password')).toBeInTheDocument()
})

it('shows the Connected apps row only when the server serves an MCP address', async () => {
  window.econumoConfig = { MCP_URL: 'https://money.example.test/mcp' }
  renderPage()
  expect(await screen.findByText('Connected apps')).toBeInTheDocument()
})

it('hides the Connected apps row when the server serves no MCP address', async () => {
  window.econumoConfig = { MCP_URL: '' }
  renderPage()
  expect(await screen.findByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.queryByText('Connected apps')).not.toBeInTheDocument()
})

it('replaces "Change password" with "Set a password" when the user has no password', async () => {
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
  renderPage()
  expect(await screen.findByText('Set a password')).toBeInTheDocument()
  expect(screen.getByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.queryByText('Change password')).not.toBeInTheDocument()
})

it('offers neither password entry when password sign-in is disabled', async () => {
  window.econumoConfig = { PASSWORD_LOGIN: false }
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
  renderPage()
  expect(await screen.findByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.queryByText('Change password')).not.toBeInTheDocument()
  expect(screen.queryByText('Set a password')).not.toBeInTheDocument()
})

it('"Set a password" opens the recovery dialog with the email locked', async () => {
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Set a password'))
  const dialog = await screen.findByRole('dialog')
  const emailField = within(dialog).getByLabelText(/e-?mail/i)
  expect(emailField).toHaveValue(fixtureUser.email)
  expect(emailField).toBeDisabled()
})

it('signs out after a passwordless user sets a password (the reset revoked this session)', async () => {
  server.use(
    ...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }),
    http.post('*/api/v1/user/remind-password', () => HttpResponse.json({ success: true, message: '', data: {} })),
    http.post('*/api/v1/user/reset-password', () => HttpResponse.json({ success: true, message: '', data: {} })),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Set a password'))
  await user.click(screen.getByRole('button', { name: 'Send code' }))
  await user.type(await screen.findByLabelText(/code/i), '123456')
  await user.type(screen.getByLabelText(/new password/i), 'Password123!')
  await user.click(screen.getByRole('button', { name: 'Reset password' }))
  expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
  // the same user signs back in, so what is waiting to be sent stays
  expect(screen.getByTestId('logout-state')).toHaveTextContent('{"keepPendingWrites":true}')
})

it('a plain log out does not ask to keep the queue', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('Log out'))
  await user.click(await screen.findByRole('button', { name: 'Log out' }))
  expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
  expect(screen.getByTestId('logout-state')).toBeEmptyDOMElement()
})

it('offline the name reads as plain text in its card: read-only, no grey bar behind it', async () => {
  renderPage()
  const nameInput = await screen.findByLabelText('Name')
  await waitFor(() => expect(nameInput).toHaveValue('Ada'))
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  await waitFor(() => expect(nameInput).toBeDisabled())
  // the shared input's disabled fill is for bordered fields; a card field has none
  expect(nameInput.className).not.toMatch(/(^|\s)(dark:)?disabled:bg-input/)
  expect(nameInput.className).toContain('disabled:bg-transparent')
  expect(nameInput.className).toContain('dark:disabled:bg-transparent')
})

describe('Notifications row', () => {
  it('sits in Preferences, before the Security group', async () => {
    signIn('u1')
    renderPage()
    const row = await screen.findByRole('link', { name: 'Notifications' })
    expect(row).toHaveAttribute('href', '/settings/profile/notifications')
    const security = screen.getByText('Security')
    // DOCUMENT_POSITION_FOLLOWING: the Security heading comes after the row
    expect(row.compareDocumentPosition(security) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

describe('App lock row', () => {
  it('sits between Sessions and API tokens and says whether the lock is on', async () => {
    signIn('u1')
    renderPage()
    const row = await screen.findByRole('link', { name: /App lock/ })
    expect(row).toHaveAttribute('href', '/settings/profile/app-lock')
    expect(row).toHaveTextContent('Off')
    const links = screen.getAllByRole('link').map((l) => l.getAttribute('href'))
    const at = links.indexOf('/settings/profile/app-lock')
    expect(links[at - 1]).toBe('/settings/profile/sessions')
    expect(links[at + 1]).toBe('/settings/profile/tokens')
  })

  it('reads On for the signed-in user’s lock', async () => {
    signIn('u1')
    writeConfig(testConfig())
    renderPage()
    expect(await screen.findByRole('link', { name: /App lock/ })).toHaveTextContent('On')
  })

  it('is not offered in desktop mode, even with a lock stored by an earlier build', async () => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    signIn('u1')
    writeConfig(testConfig())
    renderPage()
    expect(await screen.findByRole('link', { name: 'API tokens' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /App lock/ })).not.toBeInTheDocument()
    expect(screen.queryByText('App lock')).not.toBeInTheDocument()
  })

})

describe('Activity row', () => {
  it.each([
    ['a server without apps or an OAuth server', {}, '/settings/profile/tokens'],
    ['the desktop app', { APP_MODE: 'desktop' as const }, '/settings/profile/connected-apps'],
    ['a server with an MCP address', { MCP_URL: 'https://econumo.test/mcp' }, '/settings/profile/connected-apps'],
  ])('is the last row of Security on %s', async (_label, config, before) => {
    window.econumoConfig = config
    signIn('u1')
    renderPage()
    const row = await screen.findByRole('link', { name: 'Activity' })
    expect(row).toHaveAttribute('href', '/settings/profile/activity')
    expect(row.parentElement?.lastElementChild).toBe(row)
    expect(row.previousElementSibling).toHaveAttribute('href', before)
  })
})

describe('Danger zone', () => {
  it('holds Delete my data as its only row, the last of the page', async () => {
    server.use(...coreHandlers())
    renderPage()
    const heading = await screen.findByText('Danger zone')
    const rows = heading.nextElementSibling
    expect(rows?.children).toHaveLength(1)
    expect(rows?.firstElementChild).toHaveAttribute('href', '/settings/profile/delete-data')
    const links = screen.getAllByRole('link').map((l) => l.getAttribute('href'))
    expect(links.at(-1)).toBe('/settings/profile/delete-data')
  })

  it.each([0, 12, 36])('has no inactivity row (inactivityMonths %i)', async (inactivityMonths) => {
    server.use(...coreHandlers({ user: { ...fixtureUser, inactivityMonths, inactivityChoices: [6, 12, 24] } }))
    renderPage()
    const nameInput = await screen.findByLabelText('Name')
    await waitFor(() => expect(nameInput).toHaveValue(fixtureUser.name))
    expect(screen.getByText('Danger zone')).toBeInTheDocument()
    expect(screen.queryByText(/Delete my account when inactive|Automatic deletion after inactivity/)).not.toBeInTheDocument()
  })
})

it('shows the import suggestion switches only while AI is on and saves a change', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_rules', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).queryByText('Imports')).toBeNull()
  expect(within(dialog).getAllByRole('switch').map((s) => s.id)).toEqual(['profile-ai', 'profile-ai-suggest-fill', 'profile-ai-suggest-rules', 'profile-ai-suggest-icons', 'profile-ai-import-files'])
  const rules = within(dialog).getByRole('switch', { name: 'Suggest rules' })
  expect(rules).toBeChecked()
  expect(within(dialog).getByRole('switch', { name: 'Auto-categorize' })).toBeChecked()

  await user.click(rules)

  await waitFor(() => expect(body).toEqual({ suggestRules: false, suggestFill: true, suggestIcons: true, importFiles: true }))
  await waitFor(() => expect(rules).not.toBeChecked())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: false, fill: true, icons: true, importFiles: true })
})

it.each([
  ['the chat model only', { AI_ENABLED: true }, ['profile-ai', 'profile-ai-suggest-fill', 'profile-ai-suggest-rules', 'profile-ai-import-files']],
  ['the decision model only', { AI_DECISIONS_ENABLED: true }, ['profile-ai', 'profile-ai-suggest-icons']],
  ['both models', { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }, ['profile-ai', 'profile-ai-suggest-fill', 'profile-ai-suggest-rules', 'profile-ai-suggest-icons', 'profile-ai-import-files']],
])('with %s, the AI dialog shows only the switches the server can serve', async (_name, config, switches) => {
  window.econumoConfig = config
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getAllByRole('switch').map((s) => s.id)).toEqual(switches)
  expect(within(dialog).getAllByRole('button', { name: 'What data the AI uses' })).toHaveLength(switches.length - 1)
})

it('shows the Suggest icons switch only while AI is on, saves a change and disables it offline', async () => {
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_icons', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).queryByText('Icons')).toBeNull()
  const icons = within(dialog).getByRole('switch', { name: 'Suggest icons' })
  expect(icons).toBeChecked()
  act(() => onlineManager.setOnline(false))
  try {
    expect(icons).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }

  await user.click(icons)

  await waitFor(() => expect(body).toEqual({ suggestRules: true, suggestFill: true, suggestIcons: false, importFiles: true }))
  await waitFor(() => expect(icons).not.toBeChecked())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: true, fill: true, icons: false, importFiles: true })
})

it('the Analyze import files switch comes last, on by default, disabled offline, and saves with the others', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_import_files', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  const files = within(dialog).getByRole('switch', { name: 'Analyze import files' })
  expect(within(dialog).getAllByRole('switch').at(-1)).toBe(files)
  expect(files).toBeChecked()
  act(() => onlineManager.setOnline(false))
  try {
    expect(files).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }

  await user.click(files)

  await waitFor(() => expect(body).toEqual({ suggestRules: true, suggestFill: true, suggestIcons: true, importFiles: false }))
  await waitFor(() => expect(files).not.toBeChecked())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: true, fill: true, icons: true, importFiles: false })
})

it('suggestion toggles are sent one at a time, so the latest toggle wins on the server and in the cache', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  const bodies: { suggestRules: boolean; suggestFill: boolean; suggestIcons: boolean; importFiles: boolean }[] = []
  const releases: (() => void)[] = []
  let inFlight = 0
  let maxInFlight = 0
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async ({ request }) => {
      const body = (await request.json()) as { suggestRules: boolean; suggestFill: boolean; suggestIcons: boolean; importFiles: boolean }
      bodies.push(body)
      inFlight++
      maxInFlight = Math.max(maxInFlight, inFlight)
      await new Promise<void>((resolve) => releases.push(resolve))
      inFlight--
      const options = [
        ...fixtureUser.options,
        { name: 'ai_suggest_rules', value: body.suggestRules ? '1' : '0' },
        { name: 'ai_suggest_fill', value: body.suggestFill ? '1' : '0' },
        { name: 'ai_suggest_icons', value: body.suggestIcons ? '1' : '0' },
        { name: 'ai_import_files', value: body.importFiles ? '1' : '0' },
      ]
      return HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, options } } })
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  const rules = within(dialog).getByRole('switch', { name: 'Suggest rules' })
  const fill = within(dialog).getByRole('switch', { name: 'Auto-categorize' })

  await user.click(rules)
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(rules).not.toBeChecked()
  await user.click(fill)
  expect(fill).not.toBeChecked()
  // the second write waits for the first answer: concurrent, it could commit first and lose
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(bodies).toHaveLength(1)

  // the first answer (fill still on) must not flip fill back while the second is queued
  releases[0]()
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(fill).not.toBeChecked()
  expect(bodies).toEqual([{ suggestRules: false, suggestFill: true, suggestIcons: true, importFiles: true }, { suggestRules: false, suggestFill: false, suggestIcons: true, importFiles: true }])
  releases[1]()
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: false, fill: false, icons: true, importFiles: true }))
  expect(maxInFlight).toBe(1)
  const cached = queryClient.getQueryData<typeof fixtureUser>(queryKeys.user)
  expect(cached?.options.filter((o) => o.name.startsWith('ai_suggest_'))).toEqual([
    { name: 'ai_suggest_rules', value: '0' },
    { name: 'ai_suggest_fill', value: '0' },
    { name: 'ai_suggest_icons', value: '1' },
  ])
  expect(rules).not.toBeChecked()
  expect(fill).not.toBeChecked()
})

it.each([
  ['a refusal', () => HttpResponse.json({ success: false, message: 'Not allowed', code: 0, errors: {} }, { status: 400 }), ['Not allowed']],
  ['no response', () => HttpResponse.error(), [expect.any(String), { id: 'no-response' }]],
  // the API client's own readonly toast, not a second one
  ['402 readonly', () => HttpResponse.json({ success: false, message: 'Read-only access', code: 0, errors: {} }, { status: 402 }), [expect.any(String), { id: 'subscription-readonly' }]],
])('a failed suggestion switch change (%s) flips back with one error toast', async (_name, respond, args) => {
  window.econumoConfig = { AI_ENABLED: true }
  const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
  onTestFinished(() => toastError.mockRestore())
  server.use(http.post('*/api/v1/user/update-ai-suggestions', respond))
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  const rules = within(dialog).getByRole('switch', { name: 'Suggest rules' })

  await user.click(rules)

  await waitFor(() => expect(toastError).toHaveBeenCalledTimes(1))
  expect(toastError).toHaveBeenCalledWith(...args)
  await waitFor(() => expect(rules).toBeChecked())
})

it('a late suggestion switch answer does not revert the main AI switch changed meanwhile', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  let release: () => void = () => {}
  let answered = false
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async () => {
      await new Promise<void>((resolve) => { release = resolve })
      answered = true
      // the user as this write saw it: main switch still on
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_rules', value: '0' }, { name: 'ai_suggest_fill', value: '1' }] } },
      })
    }),
    http.post('*/api/v1/user/update-ai', () =>
      HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai', value: '0' }] } },
      })),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('switch', { name: 'Suggest rules' }))
  const main = within(dialog).getByRole('switch', { name: /use ai features/i })
  await user.click(main)
  await waitFor(() => expect(main).not.toBeChecked())

  release()
  await waitFor(() => expect(answered).toBe(true))
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: false, fill: true, icons: true, importFiles: true }))
  expect(main).not.toBeChecked()
  const options = queryClient.getQueryData<typeof fixtureUser>(queryKeys.user)?.options ?? []
  expect(options).toContainEqual({ name: 'ai', value: '0' })
  expect(options).toContainEqual({ name: 'ai_suggest_rules', value: '0' })
})

it('disables the import suggestion switches offline', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  act(() => onlineManager.setOnline(false))
  try {
    expect(within(dialog).getByRole('switch', { name: 'Suggest rules' })).toBeDisabled()
    expect(within(dialog).getByRole('switch', { name: 'Auto-categorize' })).toBeDisabled()
  } finally {
    act(() => onlineManager.setOnline(true))
  }
})

it('hides the import suggestion switches once AI is turned off', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  server.use(
    http.post('*/api/v1/user/update-ai', () =>
      HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai', value: '0' }] } },
      })),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByRole('switch', { name: 'Suggest rules' })).toBeInTheDocument()

  await user.click(within(dialog).getByRole('switch', { name: /use ai features/i }))

  await waitFor(() => expect(within(dialog).queryByRole('switch', { name: 'Suggest rules' })).not.toBeInTheDocument())
  expect(within(dialog).queryByRole('switch', { name: 'Suggest icons' })).not.toBeInTheDocument()
})

// the info modal's own Close button, not the desktop dialog's corner X
const infoCloseButton = (info: HTMLElement) =>
  within(info).getAllByRole('button', { name: 'Close' }).find((b) => b.dataset.slot !== 'dialog-close')!

it('an info button by each AI switch opens a modal on what data the AI uses', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  vi.mocked(trackEvent).mockClear()
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog', { name: 'AI features' })
  const infos = within(dialog).getAllByRole('button', { name: 'What data the AI uses' })
  expect(infos).toHaveLength(4)
  const [fill, rules, icons, files] = infos
  expect(files).toHaveAccessibleDescription('Analyze import files')
  expect(rules).toHaveAccessibleDescription('Suggest rules')
  expect(fill).toHaveAccessibleDescription('Auto-categorize')
  expect(icons).toHaveAccessibleDescription('Suggest icons')
  expect(screen.getAllByRole('dialog')).toHaveLength(1)

  await user.click(rules)
  const rulesInfo = await screen.findByRole('dialog', { name: 'Suggest rules' })
  expect(within(rulesInfo).getByText(/^Proposes an import rule for a merchant/)).toBeInTheDocument()
  expect(within(rulesInfo).getByText("A suggested rule can propose a new payee for a well-known brand; it's created only when you save the rule.")).toBeInTheDocument()
  expect(within(rulesInfo).getByText('The AI sees:')).toBeInTheDocument()
  expect(within(rulesInfo).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
    'the merchant text your bank gives the transaction',
    'whether it is income or an expense',
    "the account's name and currency",
    'your category names',
    'the names of your payees that might match',
    'your language and time zone',
  ])
  expect(within(rulesInfo).getByText('Never sent: amounts, balances, budget plans, dates, notes or descriptions, your name or email.')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_INFO_OPEN, { feature: 'suggest_rules' })

  // Escape closes the info modal and leaves the AI dialog open
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Suggest rules' })).not.toBeInTheDocument())
  expect(screen.getByRole('dialog', { name: 'AI features' })).toBeInTheDocument()
  await waitFor(() => expect(rules).toHaveFocus())

  await user.click(fill)
  const fillInfo = await screen.findByRole('dialog', { name: 'Auto-categorize' })
  expect(within(fillInfo).getByText('Fills in the category and payee of new imported transactions that no rule categorized, and of rows you import from a file.')).toBeInTheDocument()
  expect(within(fillInfo).getByText("If the merchant is a well-known brand you don't have a payee for yet, a new payee is created.")).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_INFO_OPEN, { feature: 'suggest_fill' })

  vi.mocked(trackEvent).mockClear()
  await user.click(infoCloseButton(fillInfo))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Auto-categorize' })).not.toBeInTheDocument())
  expect(trackEvent).not.toHaveBeenCalled()

  await user.click(icons)
  const iconsInfo = await screen.findByRole('dialog', { name: 'Suggest icons' })
  expect(within(iconsInfo).getByText(/^Picks an icon for a category, account or envelope/)).toBeInTheDocument()
  expect(within(iconsInfo).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
    'the name of the category, account or envelope',
    "a category's type: income or expense",
    "an account's currency",
    'your language and time zone',
  ])
  expect(within(iconsInfo).getByText('Never sent: amounts, balances, budget plans, dates, notes or descriptions, your name or email.')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_INFO_OPEN, { feature: 'suggest_icons' })
  await user.click(infoCloseButton(iconsInfo))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Suggest icons' })).not.toBeInTheDocument())
  await waitFor(() => expect(icons).toHaveFocus())

  await user.click(files)
  const filesInfo = await screen.findByRole('dialog', { name: 'Analyze import files' })
  expect(within(filesInfo).getByText(/^Recognizes the columns of a file you import/)).toBeInTheDocument()
  expect(within(filesInfo).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
    "the file's first row: its column names, or the text cells of the first transaction when the file has none",
    'what kind of values each column holds (dates, numbers, text or nothing) and whether its numbers include negative ones',
    'your language',
  ])
  expect(within(filesInfo).getByText(/A statement you choose to read with AI is sent in full, only after you confirm\./)).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.USER_AI_INFO_OPEN, { feature: 'import_files' })
  await user.click(infoCloseButton(filesInfo))
  await waitFor(() => expect(files).toHaveFocus())

  expect(within(dialog).getByRole('switch', { name: /use ai features/i })).toBeChecked()
  expect(within(dialog).getByRole('switch', { name: 'Suggest rules' })).toBeChecked()
  expect(within(dialog).getByRole('switch', { name: 'Suggest icons' })).toBeChecked()
})

it('the AI info buttons work offline and the switches still save', async () => {
  window.econumoConfig = { AI_ENABLED: true }
  let body: unknown
  server.use(
    http.post('*/api/v1/user/update-ai-suggestions', async ({ request }) => {
      body = await request.json()
      return HttpResponse.json({
        success: true, message: '',
        data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_fill', value: '0' }] } },
      })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'AI features' }))
  const dialog = await screen.findByRole('dialog')
  const fillInfo = within(dialog).getAllByRole('button', { name: 'What data the AI uses' })[0]
  act(() => onlineManager.setOnline(false))
  try {
    expect(fillInfo).toBeEnabled()
    await user.click(fillInfo)
    const info = await screen.findByRole('dialog', { name: 'Auto-categorize' })
    await user.click(infoCloseButton(info))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Auto-categorize' })).not.toBeInTheDocument())
  } finally {
    act(() => onlineManager.setOnline(true))
  }

  const fill = within(dialog).getByRole('switch', { name: 'Auto-categorize' })
  await user.click(fill)

  await waitFor(() => expect(body).toEqual({ suggestRules: true, suggestFill: false, suggestIcons: true, importFiles: true }))
  await waitFor(() => expect(fill).not.toBeChecked())
})

it('hides Change email and the recovery entry in desktop mode', async () => {
  window.econumoConfig = { APP_MODE: 'desktop' }
  server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
  renderPage()
  expect(await screen.findByText('Sign-in methods')).toBeInTheDocument()
  expect(screen.queryByText('Change email')).not.toBeInTheDocument()
  expect(screen.queryByText('Set a password')).not.toBeInTheDocument()
})

describe('desktop profile controls', () => {
  beforeEach(() => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    sessionStorage.setItem('econumo.desktopKey', 'key-1')
    signIn('u1')
  })

  afterEach(() => {
    sessionStorage.clear()
  })

  it('keeps the normal "Log out" control and dialog', async () => {
    const user = userEvent.setup()
    renderPage()
    expect(screen.queryByRole('button', { name: 'Switch user' })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Log out' }))
    const dialog = await screen.findByRole('dialog', { name: 'Log out' })
    expect(within(dialog).getByText('Are you sure you want to log out?')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Stay' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Log out' }))
    expect(await screen.findByText('LOGOUT ROUTE')).toBeInTheDocument()
  })

  it('a passwordless profile can set a password and has no other password row', async () => {
    server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: false } }))
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Set a password' }))
    expect(await screen.findByRole('dialog', { name: 'Set a password' })).toBeInTheDocument()
    expect(screen.queryByText('Change password')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove password' })).not.toBeInTheDocument()
  })

  it('a profile with a password can change or remove it', async () => {
    server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: true } }))
    renderPage()
    expect(await screen.findByRole('link', { name: 'Change password' })).toHaveAttribute('href', '/settings/profile/change-password')
    expect(screen.getByRole('button', { name: 'Remove password' })).toBeInTheDocument()
    expect(screen.queryByText('Set a password')).not.toBeInTheDocument()
  })

  it('removing the password turns the profile passwordless', async () => {
    let hasPassword = true
    server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: true } }))
    server.use(
      http.get('*/api/v1/user/get-user-data', () =>
        HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, hasPassword } } })),
      http.post('*/api/v1/desktop/remove-password', () => {
        hasPassword = false
        return HttpResponse.json({ success: true, message: '', data: {} })
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Remove password' }))
    const dialog = await screen.findByRole('dialog', { name: 'Remove password?' })
    await user.type(within(dialog).getByLabelText('Current password'), 'secret-123')
    await user.click(within(dialog).getByRole('button', { name: 'Remove password' }))

    const setRow = await screen.findByRole('button', { name: 'Set a password' })
    await waitFor(() => expect(setRow).toHaveFocus())
    expect(screen.queryByText('Change password')).not.toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.PASSWORD_REMOVE)
  })

  it('without the desktop key keeps "Log out" and offers no desktop password rows', async () => {
    sessionStorage.clear()
    server.use(...coreHandlers({ user: { ...fixtureUser, hasPassword: true } }))
    renderPage()
    expect(await screen.findByText('Log out')).toBeInTheDocument()
    expect(screen.queryByText('Switch user')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove password' })).not.toBeInTheDocument()
    expect(screen.getByText('Change password')).toBeInTheDocument()
  })
})

it('the Number format row shows a sample in the stored format and the default currency', async () => {
  const de: NumberRecipe = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }
  server.use(...coreHandlers({ user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'number_format', value: recipeJson(de) }] } }))
  renderPage()
  const row = await screen.findByRole('button', { name: /Number format/ })
  await waitFor(() => expect(row.textContent).toContain('1.234,56\u00a0$'))
})

it('the Number format row opens its picker and is disabled offline', async () => {
  const user = userEvent.setup()
  renderPage()
  const row = await screen.findByRole('button', { name: /Number format/ })
  await user.click(row)
  expect(await screen.findByRole('dialog', { name: 'Number format' })).toBeInTheDocument()
  await user.keyboard('{Escape}')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('button', { name: /Number format/ })).toBeDisabled()
})

it('the Number format sample keeps two decimals before the currency list answers', async () => {
  server.use(http.get('*/api/v1/currency/get-currency-list', () => new Promise(() => {})))
  renderPage()
  const row = await screen.findByRole('button', { name: /Number format/ })
  expect(row).toHaveTextContent('1,234.56')
  expect(row.textContent).not.toContain('1,234.560')
})
