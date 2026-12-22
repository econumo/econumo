import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { AxiosError } from 'axios'
import { approveApp, getAppList, setAppNotifications } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { useAccessState } from '@/features/user/queries'
import { removeToken, setToken } from '@/lib/storage'
import { ApproveAppPanel } from './ApproveAppPanel'
import { useApp } from './queries'
import { authorityTick } from './appKeys'
import { listRecovery, recoveryActive, requestFreshAnswer } from './connectivity'
import { moveDrop } from './listState'

vi.mock('@/api/apps')
vi.mock('@/features/user/queries', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/user/queries')>()),
  useAccessState: vi.fn(),
}))

const app: AppDto = {
  id: '0193a1b2-0000-7000-8000-000000000001', name: 'Notes', description: 'Notes next to your money.', logo: '', icon: 'note',
  origin: 'https://notes.example.test', page: '/', website: '', permissions: ['read'], granted: [],
  launcherText: '', isGlobal: false, isInstalled: true, isApproved: false, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: '',
}

function refusal(status: number, data: Record<string, unknown>) {
  return new AxiosError('failed', String(status), undefined, undefined, {
    status,
    data: { success: false, code: status, errors: {}, ...data },
  } as never)
}

const coded = (messageCode: string) => refusal(400, { message: 'Translated text', messageCode })

function accessState(state: 'full_access' | 'readonly'): ReturnType<typeof useAccessState> {
  return { state, accessUntil: '', daysLeft: null, renewing: false, renewsAt: '', endsAt: '', onTrial: false, billingSettled: true, billingEnabled: false }
}

function pointerMove(dx: number) {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: dx, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

function allowButton() {
  return screen.getByRole('button', { name: 'Allow' })
}

function renderPanel() {
  const onApproved = vi.fn()
  const onGone = vi.fn()
  const onNotNow = vi.fn()
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  queryClient.setQueryDefaults(['apps'], { retryDelay: 0 })
  function Host() {
    const { app: shown } = useApp(app.id)
    return shown ? <ApproveAppPanel app={shown} onApproved={onApproved} onGone={onGone} onNotNow={onNotNow} /> : null
  }
  render(
    <QueryClientProvider client={queryClient}>
      <Host />
    </QueryClientProvider>,
  )
  return { onApproved, onGone, onNotNow, queryClient }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  onlineManager.setOnline(true)
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  vi.mocked(getAppList).mockReset().mockResolvedValue([app])
  vi.mocked(approveApp).mockReset()
  vi.mocked(setAppNotifications).mockReset()
  vi.mocked(useAccessState).mockReturnValue(accessState('full_access'))
})

afterEach(() => {
  removeToken()
  vi.restoreAllMocks()
})

test('Allow sends approve-app with the shown origin and permissions and no grant', async () => {
  const approved = { ...app, isApproved: true }
  vi.mocked(approveApp).mockResolvedValue(approved)
  const { onApproved } = renderPanel()
  expect(await screen.findByText('Notes')).toBeInTheDocument()
  expect(allowButton()).toBeDisabled()
  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(onApproved).toHaveBeenCalledTimes(1))
  expect(onApproved.mock.calls[0]).toEqual([approved])
  expect(approveApp).toHaveBeenCalledWith({ id: app.id, origin: 'https://notes.example.test', permissions: ['read'], grant: [] })
})

test('Allow grants the optional permissions by default', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'notifications'] }])
  vi.mocked(approveApp).mockResolvedValue({ ...app, permissions: ['read', 'notifications'], granted: ['read', 'notifications'], isApproved: true })
  const { onApproved } = renderPanel()
  expect(await screen.findByTestId('app-permission-notifications')).toBeInTheDocument()
  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(onApproved).toHaveBeenCalledTimes(1))
  expect(vi.mocked(approveApp).mock.calls[0][0]).toEqual({ id: app.id, origin: app.origin, permissions: ['read', 'notifications'], grant: ['notifications'] })
})

test('Allow sends the list as shown: a name this build does not know is left out', async () => {
  const facing = { ...app, permissions: ['read', 'admin'] as AppDto['permissions'] }
  vi.mocked(getAppList).mockResolvedValue([facing])
  vi.mocked(approveApp).mockResolvedValue({ ...facing, granted: ['read'], isApproved: true })
  const { onApproved } = renderPanel()
  await screen.findByText('Notes')
  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(onApproved).toHaveBeenCalledTimes(1))
  expect(vi.mocked(approveApp).mock.calls[0][0]).toEqual({ id: app.id, origin: app.origin, permissions: ['read'], grant: [] })
})

test('Allow grants no notifications once its switch is turned off', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'notifications'] }])
  vi.mocked(approveApp).mockResolvedValue({ ...app, permissions: ['read', 'notifications'], granted: ['read'], isApproved: true })
  const { onApproved } = renderPanel()
  expect(await screen.findAllByRole('switch')).toHaveLength(1)
  await userEvent.click(screen.getByRole('switch', { name: 'Send you notifications' }))
  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(onApproved).toHaveBeenCalledTimes(1))
  expect(vi.mocked(approveApp).mock.calls[0][0]).toEqual({
    id: app.id, origin: app.origin, permissions: ['read', 'notifications'], grant: [],
  })
  expect(setAppNotifications).not.toHaveBeenCalled()
})

test('when the list refetches with notifications asked, the row appears before Allow can be pressed again', async () => {
  vi.mocked(approveApp).mockResolvedValue({ ...app, permissions: ['read', 'notifications'], granted: ['read'], isApproved: true })
  const { queryClient } = renderPanel()
  await screen.findByText('Notes')
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
  expect(screen.queryByTestId('app-permission-notifications')).not.toBeInTheDocument()

  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'notifications'] }])
  await act(() => queryClient.refetchQueries({ queryKey: ['apps'] }))
  expect(await screen.findByTestId('app-permission-notifications')).toBeInTheDocument()
  expect(allowButton()).toBeDisabled()

  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(approveApp).toHaveBeenCalledTimes(1))
  expect(vi.mocked(approveApp).mock.calls[0][0]).toEqual({ id: app.id, origin: app.origin, permissions: ['read', 'notifications'], grant: ['notifications'] })
})

test('manifest_changed refetches the list, shows the changed line and the new facts, and re-arms', async () => {
  const changedApp: AppDto = { ...app, permissions: ['read', 'write', 'notifications'] }
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed')).mockResolvedValueOnce({ ...changedApp, isApproved: true })
  renderPanel()
  await screen.findByText('Notes')
  vi.mocked(getAppList).mockResolvedValue([changedApp])
  pointerMove(4)
  await userEvent.click(allowButton())

  expect(await screen.findByText(/This app changed since you looked at it/)).toBeInTheDocument()
  expect(await screen.findByText('Add and change transactions')).toBeInTheDocument()
  expect(getAppList).toHaveBeenCalledTimes(2)
  expect(screen.queryByText('Translated text')).not.toBeInTheDocument()
  expect(allowButton()).toBeDisabled()

  pointerMove(4)
  expect(allowButton()).toBeEnabled()
  await userEvent.click(allowButton())
  await waitFor(() => expect(approveApp).toHaveBeenCalledTimes(2))
  expect(approveApp).toHaveBeenLastCalledWith({ id: app.id, origin: app.origin, permissions: ['read', 'write', 'notifications'], grant: ['notifications'] })
})

test('after manifest_changed Allow stays disabled until the refreshed facts arrived and were re-armed', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed'))
  renderPanel()
  await screen.findByText('Notes')
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  pointerMove(4)
  await userEvent.click(allowButton())
  await screen.findByText(/This app changed since you looked at it/)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(2))

  pointerMove(4)
  expect(allowButton()).toBeDisabled()

  await act(async () => {
    release([{ ...app, permissions: ['read', 'write'] }])
  })
  await screen.findByText('Add and change transactions')
  expect(allowButton()).toBeDisabled()
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
})

test('after manifest_changed a refetch with the same facts lets Allow be armed and pressed again', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed')).mockResolvedValueOnce({ ...app, isApproved: true })
  renderPanel()
  await screen.findByText('Notes')
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  pointerMove(4)
  await userEvent.click(allowButton())
  await screen.findByText(/This app changed since you looked at it/)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(2))
  pointerMove(4)
  expect(allowButton()).toBeDisabled()

  await act(async () => {
    release([app])
  })
  pointerMove(4)
  await waitFor(() => expect(allowButton()).toBeEnabled())
  await userEvent.click(allowButton())
  await waitFor(() => expect(approveApp).toHaveBeenCalledTimes(2))
  expect(approveApp).toHaveBeenLastCalledWith({ id: app.id, origin: app.origin, permissions: app.permissions, grant: [] })
})

test('the readonly note shows only for an app that asks for write or import on a readonly account', async () => {
  vi.mocked(useAccessState).mockReturnValue(accessState('readonly'))
  renderPanel()
  await screen.findByText('Notes')
  expect(screen.queryByText(/Your account is read-only/)).not.toBeInTheDocument()
  cleanup()

  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'write'] }])
  renderPanel()
  expect(await screen.findByText(/Your account is read-only/)).toBeInTheDocument()
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
  cleanup()

  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'import'] }])
  renderPanel()
  expect(await screen.findByText(/Your account is read-only/)).toBeInTheDocument()
})

test('the readonly note stays hidden for a write app on a full account', async () => {
  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'write'] }])
  renderPanel()
  await screen.findByText('Add and change transactions')
  expect(screen.queryByText(/Your account is read-only/)).not.toBeInTheDocument()
})

test('Allow is disabled offline', async () => {
  renderPanel()
  await screen.findByText('Notes')
  act(() => onlineManager.setOnline(false))
  pointerMove(4)
  expect(allowButton()).toBeDisabled()
  act(() => {
    allowButton().click()
  })
  expect(approveApp).not.toHaveBeenCalled()
  expect(screen.getByRole('button', { name: 'Not now' })).toBeEnabled()
})

test.each(['authserver.app_not_found', 'authserver.app_not_installed'])('%s calls onGone', async (code) => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded(code))
  const { onGone, onApproved } = renderPanel()
  await screen.findByText('Notes')
  pointerMove(4)
  await userEvent.click(allowButton())
  await waitFor(() => expect(onGone).toHaveBeenCalledTimes(1))
  expect(onApproved).not.toHaveBeenCalled()
  expect(screen.queryByText('Translated text')).not.toBeInTheDocument()
})

test('a 400 without messageCode shows the server message and stays on the screen', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(refusal(400, { message: 'Something is wrong with this app.' }))
  const { onGone, onApproved } = renderPanel()
  await screen.findByText('Notes')
  pointerMove(4)
  await userEvent.click(allowButton())
  expect(await screen.findByText('Something is wrong with this app.')).toBeInTheDocument()
  expect(screen.queryByText(/This app changed since you looked at it/)).not.toBeInTheDocument()
  expect(onGone).not.toHaveBeenCalled()
  expect(onApproved).not.toHaveBeenCalled()
  expect(getAppList).toHaveBeenCalledTimes(1)
  expect(screen.getByText('Notes')).toBeInTheDocument()
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
})

test('Not now calls onNotNow', async () => {
  const { onNotNow } = renderPanel()
  await screen.findByText('Notes')
  await userEvent.click(screen.getByRole('button', { name: 'Not now' }))
  expect(onNotNow).toHaveBeenCalledTimes(1)
  expect(approveApp).not.toHaveBeenCalled()
})

test('a list refetch that fails after manifest_changed offers Try again instead of a disabled Allow', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed'))
  renderPanel()
  await screen.findByText('Notes')
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  pointerMove(4)
  await userEvent.click(allowButton())

  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Allow' })).not.toBeInTheDocument()

  vi.mocked(getAppList).mockResolvedValue([{ ...app, permissions: ['read', 'write'] }])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByText('Add and change transactions')
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
})

test('approve: manifest_changed, the refetch fails, Try again, the next fetch succeeds with identical facts: Allow is enabled', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed'))
  renderPanel()
  await screen.findByText('Notes')
  vi.mocked(getAppList).mockRejectedValue(new Error('down'))
  pointerMove(4)
  await userEvent.click(allowButton())
  expect(await screen.findByText("Your apps couldn't be loaded.")).toBeInTheDocument()

  vi.mocked(getAppList).mockResolvedValue([app])
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByRole('button', { name: 'Allow' })
  pointerMove(4)
  await waitFor(() => expect(allowButton()).toBeEnabled())
})

test('a manual cache edit while awaiting the answer does not count', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed'))
  const { queryClient } = renderPanel()
  await screen.findByText('Notes')
  let release: (apps: AppDto[]) => void = () => {}
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { release = resolve }))
  pointerMove(4)
  await userEvent.click(allowButton())
  await screen.findByText(/This app changed since you looked at it/)
  await waitFor(() => expect(getAppList).toHaveBeenCalledTimes(2))

  act(() => queryClient.setQueryData<AppDto[]>(['apps'], [{ ...app }]))
  pointerMove(4)
  expect(allowButton()).toBeDisabled()

  await act(async () => {
    release([app])
  })
  pointerMove(4)
  await waitFor(() => expect(allowButton()).toBeEnabled())
})

test('manifest_changed during list recovery, with a request from before the refusal on the wire: a newer request follows and Allow re-arms', async () => {
  vi.mocked(approveApp).mockRejectedValueOnce(coded('authserver.manifest_changed'))
  const { queryClient } = renderPanel()
  await screen.findByText('Notes')
  const releases: Array<(apps: AppDto[]) => void> = []
  vi.mocked(getAppList).mockImplementation(() => new Promise((resolve) => { releases.push(resolve) }))
  // an app view retained offline: recovery owns every list request
  const release = listRecovery(queryClient).retain(app.id)
  onTestFinished(release)
  act(() => moveDrop())
  expect(recoveryActive(queryClient)).toBe(true)
  // a recovery request goes out before the refusal
  act(() => requestFreshAnswer(queryClient, authorityTick()))
  await waitFor(() => expect(releases).toHaveLength(1))
  pointerMove(4)
  await userEvent.click(allowButton())
  await screen.findByText(/This app changed since you looked at it/)
  const changedApp: AppDto = { ...app, permissions: ['read', 'write'] }
  await act(async () => {
    releases[0]([changedApp])
  })
  // that answer started before the refusal: a newer one is asked for
  await waitFor(() => expect(releases).toHaveLength(2))
  await act(async () => {
    releases[1]([changedApp])
  })
  pointerMove(4)
  await waitFor(() => expect(allowButton()).toBeEnabled())
})
