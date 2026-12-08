import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { NotificationSettingsDto, PushDeviceDto, WebPushChannelDto } from '@/api/dto/notification'
import { PushRow } from './PushRow'
import { PushPromptCard } from './PushPromptCard'
import { resetPushChannelForTests } from './push/usePushChannel'
import { queryKeys } from '@/app/queryKeys'
import { repairPush, turnOffPush, turnOnPush } from './push/operations'
import { readPushState, writePushState } from './push/store'
import { pushSupport, workerSupportsPush } from './push/support'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))
vi.mock('./push/support', () => ({ pushSupport: vi.fn(() => 'supported'), workerSupportsPush: vi.fn(async () => true) }))
vi.mock('./push/operations', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./push/operations')>()),
  turnOnPush: vi.fn(async () => 'on'),
  turnOffPush: vi.fn(async () => {}),
  repairPush: vi.fn(async () => {}),
}))

const device = (over: Partial<PushDeviceDto>): PushDeviceDto => ({ id: 'd2', label: 'Firefox on Linux', connectedAt: '2026-12-01 10:00:00', state: 'active', thisSession: false, ...over })
let channel: WebPushChannelDto | null
let reads = 0
let permission: NotificationPermission
const requestPermission = vi.fn()

function body(): NotificationSettingsDto {
  return { range: { from: 9, to: 22 }, lowBalance: { enabled: true }, channels: channel ? [channel] : [] }
}

function renderWith(ui: React.ReactNode, client = new QueryClient()) {
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  localStorage.clear()
  resetPushChannelForTests()
  setToken('tok', 'u1')
  onlineManager.setOnline(true)
  reads = 0
  permission = 'default'
  requestPermission.mockReset().mockResolvedValue('granted')
  const Fake = function () {}
  Object.defineProperty(Fake, 'permission', { get: () => permission })
  Object.defineProperty(Fake, 'requestPermission', { value: requestPermission })
  vi.stubGlobal('Notification', Fake)
  channel = { provider: 'webpush', kind: 'device', available: true, publicKey: 'KEY', devices: [] }
  vi.mocked(pushSupport).mockReturnValue('supported')
  vi.mocked(workerSupportsPush).mockResolvedValue(true)
  vi.mocked(trackEvent).mockClear()
  vi.mocked(turnOnPush).mockClear().mockResolvedValue('on')
  vi.mocked(turnOffPush).mockClear().mockResolvedValue()
  server.use(http.get('*/api/v1/notification/get-settings', () => {
    reads++
    return HttpResponse.json({ success: true, message: '', data: body() })
  }))
})

afterEach(() => vi.unstubAllGlobals())

describe('PushRow', () => {
  it('keeps Turn on disabled until the channel is read, then turns on inside the click', async () => {
    const user = userEvent.setup()
    renderWith(<PushRow />)
    const button = await screen.findByRole('button', { name: 'Turn on' })
    await waitFor(() => expect(reads).toBe(1))
    await waitFor(() => expect(button).toBeEnabled())
    vi.mocked(turnOnPush).mockImplementation(async () => {
      expect(requestPermission).toHaveBeenCalledTimes(1)
      return 'on'
    })
    await user.click(button)
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_CONNECT, { provider: 'webpush' }))
    expect(turnOnPush).toHaveBeenCalledWith({ userId: 'u1', token: 'tok' }, expect.any(Promise))
  })

  it('is disabled while the worker check is pending and when it is false', async () => {
    vi.mocked(workerSupportsPush).mockResolvedValue(false)
    renderWith(<PushRow />)
    expect(await screen.findByRole('button', { name: 'Turn on' })).toBeDisabled()
    await waitFor(() => expect(screen.getByText("This browser can't show notifications.")).toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'Turn on' })).toBeDisabled()
  })

  it('checks the worker again when a new one takes control, and stops listening on unmount', async () => {
    const container = new EventTarget()
    Object.defineProperty(navigator, 'serviceWorker', { value: container, configurable: true })
    try {
      vi.mocked(workerSupportsPush).mockResolvedValue(false)
      const view = renderWith(<PushRow />)
      await waitFor(() => expect(screen.getByText("This browser can't show notifications.")).toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Turn on' })).toBeDisabled()

      vi.mocked(workerSupportsPush).mockResolvedValue(true)
      container.dispatchEvent(new Event('controllerchange'))
      await waitFor(() => expect(screen.getByRole('button', { name: 'Turn on' })).toBeEnabled())
      expect(screen.queryByText("This browser can't show notifications.")).toBeNull()

      const calls = vi.mocked(workerSupportsPush).mock.calls.length
      view.unmount()
      container.dispatchEvent(new Event('controllerchange'))
      expect(workerSupportsPush).toHaveBeenCalledTimes(calls)
    } finally {
      Reflect.deleteProperty(navigator, 'serviceWorker')
    }
  })

  it('shows On with Turn off for this device and fires the event only on success', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel!.devices = [device({ id: 'd1', thisSession: true })]
    const user = userEvent.setup()
    renderWith(<PushRow />)
    expect(await screen.findByText('On')).toBeInTheDocument()
    const off = screen.getByRole('button', { name: 'Turn off' })
    await waitFor(() => expect(off).toBeEnabled())
    vi.mocked(turnOffPush).mockRejectedValueOnce(new (await import('./push/operations')).PushOperationFailed())
    await user.click(off)
    await waitFor(() => expect(turnOffPush).toHaveBeenCalledTimes(1))
    expect(trackEvent).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn off' })).toBeEnabled())
    await user.click(screen.getByRole('button', { name: 'Turn off' }))
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'webpush' }))
  })

  it('offers Turn on again for a remembered device that is not active', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel!.devices = [device({ id: 'd1', thisSession: true, state: 'repair' })]
    renderWith(<PushRow />)
    expect(await screen.findByRole('button', { name: 'Turn on again' })).toBeInTheDocument()
  })

  it('removes another device even where push is unsupported, and fires the event', async () => {
    vi.mocked(pushSupport).mockReturnValue('unsupported')
    channel!.devices = [device({ state: 'expired' })]
    let removed: unknown
    server.use(http.post('*/api/v1/notification/remove-channel-device', async ({ request }) => {
      removed = await request.json()
      return HttpResponse.json({ success: true, message: '', data: {} })
    }))
    const user = userEvent.setup()
    renderWith(<PushRow />)
    expect(await screen.findByText('Not reachable')).toBeInTheDocument()
    expect(screen.getByText("This browser can't show notifications.")).toBeInTheDocument()
    const remove = screen.getByRole('button', { name: 'Remove' })
    await waitFor(() => expect(remove).toBeEnabled())
    await user.click(remove)
    await waitFor(() => expect(removed).toEqual({ provider: 'webpush', deviceId: 'd2' }))
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'webpush' }))
  })

  it.each(['unsupported', 'ios-install'] as const)('on a browser %s, removes the remembered device, then forgets it here; the event only on success', async (support) => {
    vi.mocked(pushSupport).mockReturnValue(support)
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' }, pending: { opId: 'op1', startedAt: 1 } })
    channel!.devices = [device({ id: 'd1', thisSession: true })]
    const removed: unknown[] = []
    let fail = true
    server.use(http.post('*/api/v1/notification/remove-channel-device', async ({ request }) => {
      removed.push(await request.json())
      if (fail) {
        fail = false
        return HttpResponse.json({ success: false, message: 'x', code: 0, exceptionType: 'x' }, { status: 500 })
      }
      return HttpResponse.json({ success: true, message: '', data: {} })
    }))
    const user = userEvent.setup()
    renderWith(<PushRow />)
    const row = await screen.findByTestId('push-device-d1')
    expect(within(row).queryByRole('button', { name: 'Turn off' })).toBeNull()
    const remove = within(row).getByRole('button', { name: 'Remove' })
    await waitFor(() => expect(remove).toBeEnabled())

    await user.click(remove)
    await waitFor(() => expect(removed).toHaveLength(1))
    await waitFor(() => expect(within(row).getByRole('button', { name: 'Remove' })).toBeEnabled())
    expect(trackEvent).not.toHaveBeenCalled()
    expect(readPushState('u1').remembered?.deviceId).toBe('d1')
    expect(turnOffPush).not.toHaveBeenCalled()

    await user.click(within(row).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'webpush' }))
    expect(removed).toEqual([{ provider: 'webpush', deviceId: 'd1' }, { provider: 'webpush', deviceId: 'd1' }])
    expect(readPushState('u1')).toEqual({})
    expect(turnOffPush).not.toHaveBeenCalled()
  })

  it('with push off on the server hides Turn on but keeps Turn off and Remove', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel = { ...channel!, available: false, publicKey: '', devices: [device({ id: 'd1', thisSession: true }), device({})] }
    renderWith(<PushRow />)
    const off = await screen.findByRole('button', { name: 'Turn off' })
    await waitFor(() => expect(off).toBeEnabled())
    expect(screen.queryByRole('button', { name: /Turn on/ })).toBeNull()
    expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled()
  })

  it('lists a row of this session that is not the remembered device, with its state and Remove', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel!.devices = [device({ id: 'd1', thisSession: true }), device({ id: 'd3', thisSession: true, state: 'expired' })]
    renderWith(<PushRow />)
    expect(await screen.findByText('On')).toBeInTheDocument()
    expect(screen.queryByTestId('push-device-d1')).toBeNull()
    const row = await screen.findByTestId('push-device-d3')
    expect(row).toHaveTextContent('Not reachable')
    await waitFor(() => expect(within(row).getByRole('button', { name: 'Remove' })).toBeEnabled())
    expect(screen.getAllByRole('button', { name: 'Turn off' })).toHaveLength(1)
  })

  it('lists the remembered device needing repair with Turn off while push is off on the server', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel = { ...channel!, available: false, publicKey: '', devices: [device({ id: 'd1', thisSession: true, state: 'repair' })] }
    const user = userEvent.setup()
    renderWith(<PushRow />)
    const row = await screen.findByTestId('push-device-d1')
    expect(row).toHaveTextContent('Needs to be turned on again')
    expect(within(row).queryByRole('button', { name: 'Remove' })).toBeNull()
    const off = within(row).getByRole('button', { name: 'Turn off' })
    await waitFor(() => expect(off).toBeEnabled())
    expect(screen.getAllByRole('button', { name: 'Turn off' })).toHaveLength(1)
    expect(screen.queryByRole('button', { name: /Turn on/ })).toBeNull()
    await user.click(off)
    await waitFor(() => expect(turnOffPush).toHaveBeenCalledTimes(1))
  })

  it('replays a pending enrolment every minute until it settles', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      writePushState('u1', { pending: { opId: 'op1', startedAt: 1 } })
      let calls = 0
      vi.mocked(repairPush).mockImplementation(async () => {
        if (++calls === 3) writePushState('u1', {})
      })
      renderWith(<PushRow />)
      await waitFor(() => expect(calls).toBe(1))
      expect(await screen.findByText('Checking…')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(60_000)
      expect(calls).toBe(2)
      expect(screen.getByText('Checking…')).toBeInTheDocument()
      await vi.advanceTimersByTimeAsync(60_000)
      expect(calls).toBe(3)
      await waitFor(() => expect(screen.queryByText('Checking…')).toBeNull())
      await vi.advanceTimersByTimeAsync(120_000)
      expect(calls).toBe(3)
    } finally {
      vi.useRealTimers()
    }
  })

  it('offers no Turn off for the remembered device while an enrolment is pending', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' }, pending: { opId: 'op1', startedAt: 1 } })
    channel!.devices = [device({ id: 'd1', thisSession: true, state: 'repair' }), device({})]
    renderWith(<PushRow />)
    expect(await screen.findByTestId('push-device-d1')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove' })).toBeEnabled())
    expect(screen.queryByRole('button', { name: 'Turn off' })).toBeNull()
  })

  it('shows the iOS and denied texts', async () => {
    vi.mocked(pushSupport).mockReturnValue('ios-install')
    renderWith(<PushRow />)
    expect(await screen.findByText('Add Econumo to your Home Screen to get notifications on this iPhone.')).toBeInTheDocument()
  })

  it('shows the denied text after a denied permission', async () => {
    vi.mocked(turnOnPush).mockResolvedValue('denied')
    const user = userEvent.setup()
    renderWith(<PushRow />)
    const button = await screen.findByRole('button', { name: 'Turn on' })
    await waitFor(() => expect(button).toBeEnabled())
    await user.click(button)
    expect(await screen.findByText(/blocked for Econumo/)).toBeInTheDocument()
  })

  it('disables every write offline', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel!.devices = [device({ id: 'd1', thisSession: true }), device({})]
    onlineManager.setOnline(false)
    renderWith(<PushRow />)
    await waitFor(() => expect(reads).toBe(0))
    expect(await screen.findByRole('button', { name: 'Remove' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeDisabled()
  })

  it('keeps Turn on visible but disabled offline', async () => {
    renderWith(<PushRow />)
    const button = await screen.findByRole('button', { name: 'Turn on' })
    await waitFor(() => expect(reads).toBe(1))
    await waitFor(() => expect(button).toBeEnabled())
    onlineManager.setOnline(false)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn on' })).toBeDisabled())
  })

  it('shows On after Turn on in the prompt card, without a remount', async () => {
    const user = userEvent.setup()
    vi.mocked(turnOnPush).mockImplementation(async () => {
      writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
      channel = { ...channel!, devices: [device({ id: 'd1', thisSession: true })] }
      return 'on'
    })
    renderWith(<><PushPromptCard /><PushRow /></>)
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Turn on' })).toHaveLength(2))
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Turn on' })[0]).toBeEnabled())
    await user.click(screen.getAllByRole('button', { name: 'Turn on' })[0])
    expect(await screen.findByText('On')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
  })
})

describe('PushPromptCard', () => {
  it('is hidden while the read is in flight', async () => {
    server.use(http.get('*/api/v1/notification/get-settings', () => new Promise(() => {})))
    renderWith(<PushPromptCard />)
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
    expect(localStorage.getItem('econumo.push.offered')).toBeNull()
  })

  it.each([
    ['fails', () => HttpResponse.json({}, { status: 500 })],
    ['answers available: false', () => HttpResponse.json({ success: true, message: '', data: { ...body(), channels: [{ ...channel!, available: false }] } })],
  ])('ignores persisted settings saying available when the guarded read %s', async (_n, answer) => {
    server.use(http.get('*/api/v1/notification/get-settings', answer))
    const client = new QueryClient()
    client.setQueryData(queryKeys.notificationSettings, body())
    renderWith(<PushPromptCard />, client)
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
    expect(localStorage.getItem('econumo.push.offered')).toBeNull()
  })

  it('ignores an optimistic settings update while no guarded read succeeded', async () => {
    server.use(http.get('*/api/v1/notification/get-settings', () => HttpResponse.json({}, { status: 500 })))
    const client = new QueryClient()
    renderWith(<PushPromptCard />, client)
    client.setQueryData(queryKeys.notificationSettings, body())
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
    expect(localStorage.getItem('econumo.push.offered')).toBeNull()
  })

  it('makes no request when it was offered before', async () => {
    localStorage.setItem('econumo.push.offered', '1')
    renderWith(<PushPromptCard />)
    await new Promise((r) => setTimeout(r, 50))
    expect(reads).toBe(0)
  })

  it.each([
    ['no webpush channel', () => { channel = null }],
    ['push off on the server', () => { channel!.available = false }],
    ['permission not default', () => { permission = 'granted' }],
    ['worker check false', () => { vi.mocked(workerSupportsPush).mockResolvedValue(false) }],
    ['unsupported', () => { vi.mocked(pushSupport).mockReturnValue('unsupported') }],
  ])('is hidden with %s and leaves the offered flag alone', async (_n, setup) => {
    setup()
    renderWith(<PushPromptCard />)
    await waitFor(() => expect(reads).toBe(1))
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
    expect(localStorage.getItem('econumo.push.offered')).toBeNull()
  })

  it('is hidden when this device is on', async () => {
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    channel!.devices = [device({ id: 'd1', thisSession: true })]
    renderWith(<PushPromptCard />)
    await waitFor(() => expect(reads).toBe(1))
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
  })

  it('shows once, marks itself offered after rendering, and Not now fires the metric', async () => {
    const user = userEvent.setup()
    const first = renderWith(<PushPromptCard />)
    expect(await screen.findByText('Get warnings on this device')).toBeInTheDocument()
    await waitFor(() => expect(localStorage.getItem('econumo.push.offered')).not.toBeNull())
    expect(screen.getByText('Get warnings on this device')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Not now' }))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_PUSH_PROMPT_DISMISS)
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
    first.unmount()
    renderWith(<PushPromptCard />)
    await new Promise((r) => setTimeout(r, 50))
    expect(screen.queryByText('Get warnings on this device')).toBeNull()
  })

  it('disables Turn on offline', async () => {
    renderWith(<PushPromptCard />)
    await screen.findByText('Get warnings on this device')
    onlineManager.setOnline(false)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Turn on' })).toBeDisabled())
  })
})
