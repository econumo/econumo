import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { installApp, previewApp, setAppNotifications } from '@/api/apps'
import type { AppDto, AppPreviewDto } from '@/api/dto/apps'
import { removeToken, setToken } from '@/lib/storage'
import { InstallByAddressDialog } from './InstallByAddress'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'

const preview: AppPreviewDto = {
  origin: 'https://notes.test', name: 'Notes', description: 'Keeps notes.', logo: '', icon: 'apps', website: '',
  permissions: ['read', 'write', 'import', 'notifications'], existingId: '',
}
const installed: AppDto = {
  id: ID, name: 'Notes', description: 'Keeps notes.', logo: '', icon: 'apps', origin: 'https://notes.test', page: '/', 
  website: '', permissions: ['read', 'write', 'import', 'notifications'], granted: ['read', 'write', 'import', 'notifications'], launcherText: '', isGlobal: false, isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true }, hasNotifications: false, offline: false,
}

function refusal(data: Record<string, unknown>, status = 400): AxiosError {
  const response = {
    status, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'Translated text', code: status, errors: {}, ...data },
  } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function renderIt(accessLevel: 'full' | 'readonly' = 'full', onClose: () => void = () => {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  client.setQueryData(['user'], { id: 'u1', accessLevel, accessUntil: '', options: [] })
  const router = createMemoryRouter(
    [
      { path: '/settings/apps', element: <InstallByAddressDialog onClose={onClose} /> },
      { path: '/apps/:appId', element: <div>APP PAGE</div> },
    ],
    { initialEntries: ['/settings/apps'] },
  )
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

function pointerMove() {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: 4, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

function field(): HTMLInputElement {
  return screen.getByLabelText('App address')
}

async function previewAddress(address = 'https://notes.test') {
  await userEvent.type(field(), address)
  await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
}

beforeEach(() => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  vi.mocked(previewApp).mockReset().mockResolvedValue(preview)
  vi.mocked(installApp).mockReset().mockResolvedValue(installed)
  vi.mocked(setAppNotifications).mockReset()
})

afterEach(() => {
  onlineManager.setOnline(true)
  removeToken()
  vi.restoreAllMocks()
})

test('the popup opens on the address step with the field focused', async () => {
  renderIt()
  expect(screen.getByRole('dialog', { name: 'Install a custom app' })).toBeInTheDocument()
  await waitFor(() => expect(field()).toHaveFocus())
  expect(field()).toHaveAttribute('type', 'url')
  expect(field()).toHaveAttribute('inputmode', 'url')
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

test('Continue previews the address and shows the confirmation step', async () => {
  renderIt()
  await previewAddress('  https://notes.test  ')
  expect(previewApp).toHaveBeenCalledWith('https://notes.test')
  expect(await screen.findByText('Notes')).toBeInTheDocument()
  expect(screen.getByText('https://notes.test')).toBeInTheDocument()
  expect(screen.getByText('Add and change transactions')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Install' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Not now' })).toBeInTheDocument()
  expect(screen.queryByLabelText('App address')).not.toBeInTheDocument()
})

test('Enter in the field submits the address', async () => {
  renderIt()
  await userEvent.type(field(), 'https://notes.test{Enter}')
  expect(previewApp).toHaveBeenCalledWith('https://notes.test')
  expect(await screen.findByRole('button', { name: 'Install' })).toBeInTheDocument()
})

test('Continue is disabled while the preview loads', async () => {
  vi.mocked(previewApp).mockReturnValue(new Promise(() => {}))
  renderIt()
  await previewAddress()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

test('Not now returns to the address step with the address kept', async () => {
  renderIt()
  await previewAddress('https://notes.test/start')
  await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
  expect(field()).toHaveValue('https://notes.test/start')
  expect(screen.queryByRole('button', { name: 'Install' })).not.toBeInTheDocument()
})

test('Not now does nothing while an install is on its way', async () => {
  vi.mocked(installApp).mockReturnValue(new Promise(() => {}))
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  await userEvent.click(screen.getByRole('button', { name: 'Not now' }))
  expect(screen.getByRole('button', { name: 'Install' })).toBeInTheDocument()
  expect(screen.queryByLabelText('App address')).not.toBeInTheDocument()
})

test('Cancel closes the popup', async () => {
  const onClose = vi.fn()
  renderIt('full', onClose)
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onClose).toHaveBeenCalled()
})

test('Install sends the preview origin and permissions, not the typed address', async () => {
  renderIt()
  await previewAddress('https://notes.test/some/path')
  await screen.findByRole('button', { name: 'Install' })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ url: 'https://notes.test', permissions: ['read', 'write', 'import', 'notifications'], grant: ['notifications'], notify: { send: true, dot: true } })
})

test('Install grants no notifications when both its switches are turned off', async () => {
  renderIt()
  await previewAddress()
  expect(await screen.findByTestId('app-permission-notifications')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('switch', { name: 'Send you notifications' }))
  await userEvent.click(screen.getByRole('switch', { name: 'Show a dot on the icon' }))
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(vi.mocked(installApp).mock.calls[0][0]).toEqual({ url: 'https://notes.test', permissions: ['read', 'write', 'import', 'notifications'], grant: [] })
})

test('Install with Send switched off grants notifications with the switches in the same call, and opens the app', async () => {
  vi.mocked(installApp).mockResolvedValue({ ...installed, notificationSettings: { send: false, dot: true } })
  const router = renderIt()
  await previewAddress()
  await userEvent.click(await screen.findByRole('switch', { name: 'Send you notifications' }))
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  await waitFor(() => expect(router.state.location.pathname).toBe(`/apps/${ID}`))
  expect(vi.mocked(installApp).mock.calls[0][0]).toEqual({ url: 'https://notes.test', permissions: ['read', 'write', 'import', 'notifications'], grant: ['notifications'], notify: { send: false, dot: true } })
  expect(setAppNotifications).not.toHaveBeenCalled()
})

test('Install sends the list as shown: a name this build does not know is left out', async () => {
  vi.mocked(previewApp).mockResolvedValue({ ...preview, permissions: ['read', 'admin'] as AppPreviewDto['permissions'] })
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(vi.mocked(installApp).mock.calls[0][0]).toEqual({ url: 'https://notes.test', permissions: ['read'], grant: [] })
})

test('a preview without notifications has no switch and sends its list', async () => {
  vi.mocked(previewApp).mockResolvedValue({ ...preview, permissions: ['read'] })
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  expect(screen.queryByTestId('app-permission-notifications')).not.toBeInTheDocument()
  expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(vi.mocked(installApp).mock.calls[0][0]).toEqual({ url: 'https://notes.test', permissions: ['read'], grant: [] })
})

test('success opens the new app page', async () => {
  const router = renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  await waitFor(() => expect(router.state.location.pathname).toBe(`/apps/${ID}`))
})

test('a preview with existingId shows already installed and Open on the address step, no Install', async () => {
  vi.mocked(previewApp).mockResolvedValue({ ...preview, existingId: ID })
  renderIt()
  await previewAddress()
  expect(await screen.findByText('This app is already installed.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Open' })).toHaveAttribute('href', `/apps/${ID}`)
  expect(screen.queryByRole('button', { name: 'Install' })).not.toBeInTheDocument()
  // Open takes Continue's place, and editing the address brings Continue back.
  expect(screen.queryByRole('button', { name: 'Continue' })).not.toBeInTheDocument()
  await userEvent.type(field(), 'x')
  expect(screen.queryByText('This app is already installed.')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

test('manifest_changed re-previews and shows the new facts with the changed line', async () => {
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  vi.mocked(installApp).mockRejectedValueOnce(refusal({ messageCode: 'authserver.manifest_changed' }))
  vi.mocked(previewApp).mockResolvedValue({ ...preview, name: 'Notes Pro', permissions: ['read', 'notifications'] })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(await screen.findByText('Notes Pro')).toBeInTheDocument()
  expect(previewApp).toHaveBeenLastCalledWith('https://notes.test')
  expect(screen.getByText(/This app changed since you looked at it/)).toBeInTheDocument()
  expect(screen.getByText(/It will see your accounts, transactions/)).toBeInTheDocument()
  expect(screen.queryByText('Add and change transactions')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Install' })).toBeDisabled()
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenLastCalledWith({ url: 'https://notes.test', permissions: ['read', 'notifications'], grant: ['notifications'], notify: { send: true, dot: true } })
})

test('a manifest_invalid refusal shows the server message under the field', async () => {
  vi.mocked(previewApp).mockRejectedValue(refusal({ message: 'The app manifest is not valid.', messageCode: 'authserver.manifest_invalid' }))
  renderIt()
  await previewAddress()
  expect(await screen.findByText('The app manifest is not valid.')).toBeInTheDocument()
  expect(field()).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Install' })).not.toBeInTheDocument()
})

test('an install refusal stays on the confirmation step', async () => {
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  vi.mocked(installApp).mockRejectedValue(refusal({ message: 'You have too many apps.', messageCode: 'authserver.too_many_apps' }))
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(await screen.findByText('You have too many apps.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Not now' })).toBeInTheDocument()
  expect(screen.getByText('Notes')).toBeInTheDocument()
})

test('a readonly account sees the readonly line and cannot continue', async () => {
  renderIt('readonly')
  expect(screen.getByText("Installing apps isn't available on a read-only account.")).toBeInTheDocument()
  expect(field()).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

test('Continue is disabled offline', async () => {
  renderIt()
  await userEvent.type(field(), 'https://notes.test')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

test('Install is disabled offline', async () => {
  renderIt()
  await previewAddress()
  await screen.findByRole('button', { name: 'Install' })
  act(() => onlineManager.setOnline(false))
  pointerMove()
  expect(screen.getByRole('button', { name: 'Install' })).toBeDisabled()
})

test('the field says the server takes local http addresses only while it does', async () => {
  renderIt()
  expect(field()).toHaveAttribute('placeholder', 'https://app.example.com')
  expect(screen.getByText('Install only apps you trust.')).toBeInTheDocument()
})

test('with http apps allowed, a local http address is previewed and installed as shown', async () => {
  window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, APPS_ALLOW_HTTP: true, MCP_URL: window.location.origin + '/mcp' }
  vi.mocked(previewApp).mockResolvedValue({ ...preview, origin: 'http://nas.local:8080' })
  renderIt()
  expect(field()).toHaveAttribute('placeholder', 'http://nas.local:8080')
  expect(screen.getByText('Install only apps you trust. This server also accepts http and local network addresses.')).toBeInTheDocument()
  await previewAddress('http://nas.local:8080/notes')
  expect(previewApp).toHaveBeenCalledWith('http://nas.local:8080/notes')
  await screen.findByRole('button', { name: 'Install' })
  pointerMove()
  await userEvent.click(screen.getByRole('button', { name: 'Install' }))
  expect(installApp).toHaveBeenCalledWith({ url: 'http://nas.local:8080', permissions: ['read', 'write', 'import', 'notifications'], grant: ['notifications'], notify: { send: true, dot: true } })
})
