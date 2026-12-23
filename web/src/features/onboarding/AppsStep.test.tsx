import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { getAppList, installApp } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { METRICS, trackEvent } from '@/lib/metrics'
import { removeToken, setToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import { AppsStep } from './AppsStep'

vi.mock('@/api/apps')
vi.mock('@/api/user', () => ({ getUserData: () => new Promise(() => {}), getBillingAccess: () => new Promise(() => {}) }))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

function makeApp(id: string, over: Partial<AppDto> = {}): AppDto {
  return {
    id, name: `App ${id}`, description: `About ${id}`, logo: '', icon: 'apps', origin: `https://${id}.test`, page: '/', website: '',
    permissions: ['read'], granted: [], launcherText: '', isGlobal: true, isInstalled: false, isApproved: false, approvedByOperator: false,
    notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: '', ...over,
  }
}

const offered = makeApp('a')
const other = makeApp('b')
const installed = makeApp('c', { isInstalled: true })

function renderStep() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const onDone = vi.fn(() => Promise.resolve())
  const onSkip = vi.fn(() => Promise.resolve())
  render(
    <QueryClientProvider client={client}>
      <AppsStep onDone={onDone} onSkip={onSkip} />
    </QueryClientProvider>,
  )
  return { onDone, onSkip, client }
}

beforeEach(() => {
  window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
  setToken('t1', 'u1')
  onlineManager.setOnline(true)
  vi.mocked(trackEvent).mockClear()
  vi.mocked(getAppList).mockReset().mockResolvedValue([offered, installed, other])
  vi.mocked(installApp).mockReset()
})

afterEach(() => removeToken())

test('lists the official apps not installed yet, each with Install', async () => {
  renderStep()
  expect(await screen.findByText('App a')).toBeInTheDocument()
  expect(screen.getByText('App b')).toBeInTheDocument()
  expect(screen.queryByText('App c')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Install App a' })).toBeEnabled()
})

test('Install installs the app by id and marks it installed in place', async () => {
  vi.mocked(installApp).mockResolvedValue({ ...offered, isInstalled: true })
  vi.mocked(getAppList).mockResolvedValueOnce([offered, installed, other]).mockResolvedValue([{ ...offered, isInstalled: true }, installed, other])
  renderStep()
  await userEvent.click(await screen.findByRole('button', { name: 'Install App a' }))
  expect(installApp).toHaveBeenCalledWith({ id: 'a' })
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Install App a' })).not.toBeInTheDocument())
  expect(screen.getByTestId('onboarding-app-a')).toHaveTextContent('Installed')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.APP_INSTALL, expect.anything())
  expect(screen.getByRole('button', { name: 'Install App b' })).toBeEnabled()
})

test('drops an offered app that a refreshed list marks not for this server', async () => {
  const { client } = renderStep()
  await screen.findByText('App a')
  act(() => client.setQueryData(queryKeys.apps, [makeApp('a', { notForServer: true }), other, installed]))
  await waitFor(() => expect(screen.queryByText('App a')).not.toBeInTheDocument())
  expect(screen.getByText('App b')).toBeInTheDocument()
})

test('Install, Skip and Continue are disabled offline', async () => {
  renderStep()
  await screen.findByText('App a')
  act(() => onlineManager.setOnline(false))
  expect(screen.getByRole('button', { name: 'Install App a' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Skip' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

test('Continue answers the step done and Skip skips it', async () => {
  const { onDone, onSkip } = renderStep()
  await screen.findByText('App a')
  await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
  expect(onDone).toHaveBeenCalledTimes(1)
  await userEvent.click(screen.getByRole('button', { name: 'Skip' }))
  expect(onSkip).toHaveBeenCalledTimes(1)
})
