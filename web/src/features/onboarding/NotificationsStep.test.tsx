import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { removeToken, setToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { NotificationSettingsDto, WebPushChannelDto } from '@/api/dto/notification'
import { isAppInstalled, shouldShowInstallPopup, useInstallMode, useStepInstallMode } from '@/features/install/installPrompt'
import { turnOnPush, type TurnOnResult } from '@/features/notifications/push/operations'
import { formatHour } from '@/features/notifications/formatHour'
import { userWith } from './onboardingRoutes.test-utils'
import { useNotificationsStep, type NotificationsStepView } from './useNotificationsStep'
import { HANDOFF_SLOW_MS, NotificationsStep } from './NotificationsStep'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))
vi.mock('@/features/install/installPrompt', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/install/installPrompt')>()),
  useStepInstallMode: vi.fn(() => 'ios'),
  useInstallMode: vi.fn(() => 'ios'),
  isAppInstalled: vi.fn(() => false),
}))
vi.mock('@/features/notifications/push/operations', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/notifications/push/operations')>()),
  turnOnPush: vi.fn(),
}))
vi.mock('@/features/notifications/push/support', () => ({ pushSupport: vi.fn(() => 'supported'), workerSupportsPush: vi.fn(async () => true), upcomingWorker: async () => null, isBrave: async () => false }))
vi.mock('./useNotificationsStep', async (importOriginal) => ({ ...(await importOriginal<typeof import('./useNotificationsStep')>()), useNotificationsStep: vi.fn() }))

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'
const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36'

const ua = vi.spyOn(navigator, 'userAgent', 'get')
const requestPermission = vi.fn(async (): Promise<NotificationPermission> => 'granted')

let view: NotificationsStepView
let paused: '' | 'noAccount' = ''
let posts: { state?: string; path: string }[]
let reminderStored: boolean
let failSave = 0
let range = { from: 9, to: 22 }
let reminderUnset = false
let settingsGate: Promise<void> | null = null

const channel: WebPushChannelDto = { provider: 'webpush', kind: 'device', available: true, publicKey: 'KEY', devices: [] }

function viewWith(over: Partial<NotificationsStepView> = {}): NotificationsStepView {
  return {
    status: 'shown',
    screen: 'install',
    handoffPending: false,
    reminderOn: false,
    reminderHour: 20,
    pushOnHere: false,
    channel,
    refreshChannel: vi.fn(async () => {}),
    retry: vi.fn(),
    ...over,
  }
}

function settings(): NotificationSettingsDto {
  return {
    range,
    lowBalance: { enabled: true },
    reminder: reminderUnset ? undefined : { enabled: reminderStored, hour: 20, paused },
    channels: [channel],
  }
}

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function renderStep(props: { onDone?: () => Promise<void>; onSkip?: () => Promise<void> } = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(queryKeys.user, userWith('categories'))
  const onDone = props.onDone ?? vi.fn(async () => {})
  const onSkip = props.onSkip ?? vi.fn(async () => {})
  const utils = render(
    <QueryClientProvider client={queryClient}>
      <NotificationsStep onDone={onDone} onSkip={onSkip} />
    </QueryClientProvider>,
  )
  return { ...utils, onDone, onSkip, queryClient }
}

let handoffGate: Promise<void> | null
let handoffFails: number

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('tok', 'u1')
  ua.mockReturnValue(IPHONE)
  onlineManager.setOnline(true)
  view = viewWith()
  vi.mocked(useNotificationsStep).mockImplementation(() => view)
  vi.mocked(useStepInstallMode).mockReturnValue('ios')
  vi.mocked(useInstallMode).mockReturnValue('ios')
  vi.mocked(isAppInstalled).mockReturnValue(false)
  vi.mocked(turnOnPush).mockReset()
  vi.mocked(trackEvent).mockClear()
  requestPermission.mockClear()
  Object.defineProperty(globalThis, 'Notification', {
    configurable: true,
    writable: true,
    value: { requestPermission, permission: 'default' },
  })
  paused = ''
  posts = []
  reminderStored = false
  failSave = 0
  range = { from: 9, to: 22 }
  reminderUnset = false
  settingsGate = null
  handoffGate = null
  handoffFails = 0
  server.use(
    http.get('*/api/v1/notification/get-settings', async () => {
      if (settingsGate) await settingsGate
      return ok(settings())
    }),
    http.get('*/api/v1/user/get-user-data', () => ok({ user: userWith('categories') })),
    http.post('*/api/v1/onboarding/set-notifications-step', async ({ request }) => {
      const body = (await request.json()) as { state: string }
      posts.push({ path: 'set-notifications-step', state: body.state })
      if (body.state === 'handoff') {
        if (handoffGate) await handoffGate
        if (handoffFails > 0) {
          handoffFails--
          return HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
        }
        return ok({ user: userWith('~notifications,categories') })
      }
      if (body.state === 'done' && failSave > 0) {
        failSave--
        return HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
      }
      return ok({ user: userWith(body.state === 'done' ? 'notifications,categories' : '!notifications,categories') })
    }),
    http.post('*/api/v1/onboarding/turn-on-reminder', () => {
      posts.push({ path: 'turn-on-reminder' })
      if (failSave > 0) {
        failSave--
        return HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
      }
      reminderStored = true
      return ok({ user: userWith('notifications,categories'), turnedOn: true })
    }),
  )
})

afterEach(() => {
  onlineManager.setOnline(true)
})

describe('NotificationsStep, install screen', () => {
  it('shows no install steps until the hand-off marker write resolves', async () => {
    const gate = deferred<void>()
    handoffGate = gate.promise
    renderStep()
    await waitFor(() => expect(posts).toEqual([{ path: 'set-notifications-step', state: 'handoff' }]))
    expect(screen.queryByRole('heading', { name: 'Install Econumo' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Add to Home Screen/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Skip' })).not.toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.ONBOARDING_INSTALL_SHOWN, expect.anything())
    gate.resolve()
    expect(await screen.findByRole('heading', { name: 'Install Econumo' })).toBeInTheDocument()
    expect(screen.getByText("Install the app so Econumo can remind you in the evening to record the day's spending. You'll choose whether to turn the reminder on next.")).toBeInTheDocument()
    expect(screen.getByText(/Add to Home Screen/)).toBeInTheDocument()
    expect(screen.getByText(/Open as Web App/)).toBeInTheDocument()
    // one closing line on an iPhone, for the just-installed and the already-installed case alike
    expect(screen.getByText('Once installed, open Econumo from your Home Screen to continue. If asked, sign in with the same account.')).toBeInTheDocument()
    expect(screen.queryByText(/Already installed\?/)).not.toBeInTheDocument()
    expect(screen.getAllByText(/Home Screen to continue/)).toHaveLength(1)
    // fired from an effect after the steps render, which a loaded runner may flush later
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_INSTALL_SHOWN, { mode: 'ios' }))
    expect(posts.filter((p) => p.state === 'handoff')).toHaveLength(1)
  })

  it('a hung marker write offers Skip after a while', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      handoffGate = new Promise(() => {})
      const { onSkip } = renderStep()
      await waitFor(() => expect(posts).toHaveLength(1))
      expect(screen.queryByRole('button', { name: 'Skip' })).not.toBeInTheDocument()
      act(() => vi.advanceTimersByTime(HANDOFF_SLOW_MS))
      await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: 'Skip' }))
      await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
      expect(screen.queryByText(/Add to Home Screen/)).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('a failed marker write offers Retry and Skip and no install steps; Retry writes it again', async () => {
    handoffFails = 1
    renderStep()
    const retry = await screen.findByRole('button', { name: 'Try again' })
    expect(screen.getByRole('button', { name: 'Skip' })).toBeInTheDocument()
    expect(screen.queryByText(/Add to Home Screen/)).not.toBeInTheDocument()
    await userEvent.setup().click(retry)
    expect(await screen.findByText(/Add to Home Screen/)).toBeInTheDocument()
    expect(posts.filter((p) => p.state === 'handoff')).toHaveLength(2)
  })

  it('Skip answers the step as skipped, marks the install popup shown, then moves on', async () => {
    const { onSkip, onDone } = renderStep()
    await screen.findByRole('heading', { name: 'Install Econumo' })
    expect(shouldShowInstallPopup()).toBe(true)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Skip' }))
    await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
    expect(posts.map((p) => p.state)).toEqual(['handoff', 'skipped'])
    expect(shouldShowInstallPopup()).toBe(false)
    expect(onDone).not.toHaveBeenCalled()
  })

  it('Android with a prompt offers Install app; accepting it does not answer the step', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(useStepInstallMode).mockReturnValue('prompt')
    vi.mocked(useInstallMode).mockReturnValue('prompt')
    const installPrompt = await import('@/features/install/installPrompt')
    const prompt = vi.spyOn(installPrompt, 'promptInstall').mockResolvedValue(true)
    const { onDone, onSkip } = renderStep()
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Install app' }))
    await waitFor(() => expect(prompt).toHaveBeenCalledTimes(1))
    expect(onDone).not.toHaveBeenCalled()
    expect(onSkip).not.toHaveBeenCalled()
    expect(posts.map((p) => p.state)).toEqual(['handoff'])
    prompt.mockRestore()
  })

  it('Android with no prompt shows the menu steps', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(useStepInstallMode).mockReturnValue('android_chrome')
    renderStep()
    expect(await screen.findByText(/Add to Home screen/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Install app' })).not.toBeInTheDocument()
  })

  it('Android after appinstalled shows the installed line', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(useStepInstallMode).mockReturnValue(null)
    vi.mocked(isAppInstalled).mockReturnValue(true)
    renderStep()
    expect(await screen.findByText('Installed. Open Econumo from your home screen.')).toBeInTheDocument()
    expect(screen.queryByText(/Already installed\?/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Install app' })).not.toBeInTheDocument()
  })

  it('a browser it cannot guide still gets the already-installed line and Skip', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(useStepInstallMode).mockReturnValue(null)
    renderStep()
    expect(await screen.findByText('Already installed? Open Econumo from your home screen to continue.')).toBeInTheDocument()
    expect(screen.queryByText('Installed. Open Econumo from your home screen.')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Skip' })).toBeInTheDocument()
  })

  it('offline disables every button', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(useStepInstallMode).mockReturnValue('prompt')
    vi.mocked(useInstallMode).mockReturnValue('prompt')
    renderStep()
    await screen.findByRole('button', { name: 'Install app' })
    act(() => onlineManager.setOnline(false))
    for (const button of screen.getAllByRole('button')) expect(button).toBeDisabled()
  })
})

describe('NotificationsStep, turn-on screen', () => {
  beforeEach(() => {
    view = viewWith({ screen: 'turnOn', handoffPending: true })
  })

  it('shows the heading, the reminder time, the consent line, and no hand-off write', async () => {
    renderStep()
    expect(screen.getByRole('heading', { name: 'Get a daily reminder' })).toBeInTheDocument()
    expect(screen.getByText(`On days with no new transactions, we'll remind you after ${formatHour(20)} here and anywhere else you get Econumo notifications.`)).toBeInTheDocument()
    expect(screen.getByText('This phone will get your other Econumo notifications too, such as low-balance warnings.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on daily reminder' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Skip' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_REMINDER_SHOWN, { action: 'turn_on' })
    await act(async () => {})
    expect(posts).toEqual([])
  })

  it('Skip answers the step as skipped and marks the install popup shown, as on the install screen', async () => {
    const { onSkip } = renderStep()
    expect(shouldShowInstallPopup()).toBe(true)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Skip' }))
    await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
    expect(posts).toEqual([{ path: 'set-notifications-step', state: 'skipped' }])
    expect(shouldShowInstallPopup()).toBe(false)
  })

  it('moves the default hour into the notification hours, and shows no time before the settings load', async () => {
    view = viewWith({ screen: 'turnOn', reminderHour: null })
    reminderUnset = true
    range = { from: 8, to: 18 }
    const gate = deferred<void>()
    settingsGate = gate.promise
    renderStep()
    expect(screen.getByTestId('reminder-text-loading')).toBeInTheDocument()
    expect(screen.queryByText(/we'll remind you after/)).not.toBeInTheDocument()
    gate.resolve()
    expect(await screen.findByText(new RegExp(`remind you after ${formatHour(17)} here`))).toBeInTheDocument()
  })

  it('a double click asks for permission once and saves once', async () => {
    const enrol = deferred<TurnOnResult>()
    vi.mocked(turnOnPush).mockReturnValue(enrol.promise)
    const { onDone } = renderStep()
    await userEvent.setup().dblClick(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    await act(async () => enrol.resolve('on'))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(turnOnPush).toHaveBeenCalledTimes(1)
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
  })

  it('a rejected onDone after the save offers Try again, which re-runs only onDone', async () => {
    view = viewWith({ screen: 'turnOn', pushOnHere: true })
    const onDone = vi.fn().mockRejectedValueOnce(new Error('x')).mockResolvedValue(undefined)
    renderStep({ onDone })
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    const retry = await screen.findByRole('button', { name: 'Try again' })
    expect(retry).toBeEnabled()
    await user.click(retry)
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(2))
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
  })

  it('no push context: the failed state with Try again and Continue', async () => {
    removeToken()
    renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_PUSH_PERMISSION, { result: 'failed' })
    expect(requestPermission).not.toHaveBeenCalled()
    expect(posts).toEqual([])
  })

  it('says reminders wait for an account when there is none to log to', async () => {
    paused = 'noAccount'
    renderStep()
    expect(await screen.findByText('Reminders start when you add an account you can record transactions in.')).toBeInTheDocument()
  })

  it('says the reminder is already on when only this phone is left to add', async () => {
    view = viewWith({ screen: 'turnOn', reminderOn: true })
    renderStep()
    expect(await screen.findByRole('button', { name: 'Notify this phone' })).toBeInTheDocument()
    expect(screen.getByText('Your daily reminder is already on. Add this phone to receive it here.')).toBeInTheDocument()
  })

  it('does not say the reminder is already on while it is off', async () => {
    renderStep()
    expect(await screen.findByRole('button', { name: 'Turn on daily reminder' })).toBeInTheDocument()
    expect(screen.queryByText(/already on/)).not.toBeInTheDocument()
  })

  it('pins the footer to the bottom on phones: the section grows and a spacer sits before the footer', async () => {
    const { container } = renderStep()
    await screen.findByRole('button', { name: 'Turn on daily reminder' })
    expect(container.querySelector('section')).toHaveClass('max-sm:flex-1')
    expect(screen.getByTestId('step-footer-spacer')).toHaveClass('max-sm:flex-1')
    expect(screen.getByTestId('step-footer-spacer').nextElementSibling).toBe(screen.getByTestId('step-footer'))
  })

  it('a delayed enrolment: turn-on-reminder is posted once, after it, then the step is done', async () => {
    const enrol = deferred<TurnOnResult>()
    vi.mocked(turnOnPush).mockReturnValue(enrol.promise)
    const { onDone, rerender, queryClient } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(posts).toEqual([])
    // the enrolment flips the live view under the step: it must keep its screen and its save
    view = viewWith({ screen: 'turnOn', pushOnHere: true, status: 'hidden' })
    rerender(
      <QueryClientProvider client={queryClient}>
        <NotificationsStep onDone={onDone} onSkip={vi.fn()} />
      </QueryClientProvider>,
    )
    expect(screen.getByRole('heading', { name: 'Get a daily reminder' })).toBeInTheDocument()
    await act(async () => enrol.resolve('on'))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_PUSH_PERMISSION, { result: 'on' })
  })

  it('push already on here: one tap saves the reminder without asking for permission', async () => {
    view = viewWith({ screen: 'turnOn', pushOnHere: true })
    const { onDone } = renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(requestPermission).not.toHaveBeenCalled()
    expect(turnOnPush).not.toHaveBeenCalled()
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
  })

  it('a turn-on answered as a no-op over a skip stored meanwhile moves on as skipped, not done', async () => {
    view = viewWith({ screen: 'turnOn', pushOnHere: true })
    server.use(
      http.post('*/api/v1/onboarding/turn-on-reminder', () => {
        posts.push({ path: 'turn-on-reminder' })
        return ok({ user: userWith('!notifications,categories'), turnedOn: false })
      }),
    )
    const { onDone, onSkip } = renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
    expect(onDone).not.toHaveBeenCalled()
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_ON, expect.anything())
  })

  it('a turn-on that finds the reminder already on (turnedOn false) still answers the step done', async () => {
    view = viewWith({ screen: 'turnOn', pushOnHere: true })
    server.use(
      http.post('*/api/v1/onboarding/turn-on-reminder', () => {
        posts.push({ path: 'turn-on-reminder' })
        return ok({ user: userWith('notifications,categories'), turnedOn: false })
      }),
    )
    const { onDone, onSkip } = renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(onSkip).not.toHaveBeenCalled()
  })

  it('enrolment succeeds but the save fails: Try again retries only the save', async () => {
    failSave = 1
    vi.mocked(turnOnPush).mockResolvedValue('on')
    const { onDone } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    const retry = await screen.findByRole('button', { name: 'Try again' })
    expect(onDone).not.toHaveBeenCalled()
    await user.click(retry)
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(turnOnPush).toHaveBeenCalledTimes(1)
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(posts).toEqual([{ path: 'turn-on-reminder' }, { path: 'turn-on-reminder' }])
  })

  it('denied: the blocked line, How to allow, and Continue skips the step', async () => {
    vi.mocked(turnOnPush).mockResolvedValue('denied')
    const { onSkip, onDone } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(await screen.findByText('Notifications are blocked on this phone')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'How to allow notifications' }))
    expect(screen.getByTestId('notifications-allow-help')).toHaveTextContent('Then come back to Econumo to finish setting up this phone.')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
    expect(posts).toEqual([{ path: 'set-notifications-step', state: 'skipped' }])
    expect(onDone).not.toHaveBeenCalled()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_PUSH_PERMISSION, { result: 'denied' })
  })

  it('denied, then allowed in the system settings: coming back offers the action again, asked only by its tap', async () => {
    vi.mocked(turnOnPush).mockResolvedValueOnce('denied').mockResolvedValueOnce('on')
    const { onDone } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(await screen.findByText('Notifications are blocked on this phone')).toBeInTheDocument()
    // a focus while still blocked changes nothing
    act(() => window.dispatchEvent(new Event('focus')))
    expect(screen.getByText('Notifications are blocked on this phone')).toBeInTheDocument()
    Object.defineProperty(globalThis, 'Notification', { configurable: true, writable: true, value: { requestPermission, permission: 'granted' } })
    act(() => document.dispatchEvent(new Event('visibilitychange')))
    const again = await screen.findByRole('button', { name: 'Turn on daily reminder' })
    expect(screen.queryByText('Notifications are blocked on this phone')).not.toBeInTheDocument()
    expect(requestPermission).toHaveBeenCalledTimes(1)
    await user.click(again)
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(requestPermission).toHaveBeenCalledTimes(2)
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
  })

  it('denied with the reminder already on: coming back with permission offers Notify this phone', async () => {
    reminderStored = true
    view = viewWith({ screen: 'turnOn', reminderOn: true })
    vi.mocked(turnOnPush).mockResolvedValueOnce('denied')
    renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Notify this phone' }))
    expect(await screen.findByText('Notifications are blocked on this phone')).toBeInTheDocument()
    Object.defineProperty(globalThis, 'Notification', { configurable: true, writable: true, value: { requestPermission, permission: 'granted' } })
    act(() => window.dispatchEvent(new Event('focus')))
    expect(await screen.findByRole('button', { name: 'Notify this phone' })).toBeInTheDocument()
    expect(requestPermission).toHaveBeenCalledTimes(1)
  })

  it('dismissed: Try again asks once more, one permission request per tap', async () => {
    vi.mocked(turnOnPush).mockResolvedValueOnce('dismissed').mockResolvedValueOnce('on')
    const { onDone } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    const again = await screen.findByRole('button', { name: 'Try again' })
    expect(requestPermission).toHaveBeenCalledTimes(1)
    expect(posts).toEqual([])
    await user.click(again)
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(requestPermission).toHaveBeenCalledTimes(2)
    expect(turnOnPush).toHaveBeenCalledTimes(2)
    expect(posts).toEqual([{ path: 'turn-on-reminder' }])
  })

  it('failed: Try again and Continue', async () => {
    vi.mocked(turnOnPush).mockResolvedValue('failed')
    renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(posts).toEqual([])
  })

  it('refused by the push service: says why, offers Try again and Continue, reports failed', async () => {
    vi.mocked(turnOnPush).mockResolvedValue('service')
    renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on daily reminder' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/couldn't reach its push service/)
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.ONBOARDING_PUSH_PERMISSION, { result: 'failed' })
    expect(posts).toEqual([])
  })

  it('Notify this phone after a remote opt-out: done is written, never turn-on-reminder', async () => {
    reminderStored = true
    view = viewWith({ screen: 'turnOn', reminderOn: true })
    const enrol = deferred<TurnOnResult>()
    vi.mocked(turnOnPush).mockReturnValue(enrol.promise)
    const { onDone, rerender, queryClient } = renderStep()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Notify this phone' }))
    // the reminder is switched off elsewhere while this phone enrols
    reminderStored = false
    view = viewWith({ screen: 'turnOn', reminderOn: false, pushOnHere: true })
    rerender(
      <QueryClientProvider client={queryClient}>
        <NotificationsStep onDone={onDone} onSkip={vi.fn()} />
      </QueryClientProvider>,
    )
    await act(async () => enrol.resolve('on'))
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1))
    expect(posts).toEqual([{ path: 'set-notifications-step', state: 'done' }])
    expect(reminderStored).toBe(false)
  })

  it('a failed settings read shows the heading with no placeholder for the time, and Try again and Continue', async () => {
    server.use(
      http.get('*/api/v1/notification/get-settings', () =>
        HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 }),
      ),
    )
    view = viewWith({ screen: 'turnOn', status: 'error', reminderHour: null })
    renderStep()
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Get a daily reminder' })).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByTestId('reminder-text-loading')).not.toBeInTheDocument()
  })

  it('a capability error offers Try again and Continue', async () => {
    view = viewWith({ screen: 'turnOn', status: 'error' })
    const { onSkip } = renderStep()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(view.retry).toHaveBeenCalledTimes(1)
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(onSkip).toHaveBeenCalledTimes(1))
  })

  it('offline disables every button', async () => {
    onlineManager.setOnline(false)
    renderStep()
    const buttons = screen.getAllByRole('button')
    expect(buttons.length).toBeGreaterThan(0)
    for (const button of buttons) expect(button).toBeDisabled()
  })
})
