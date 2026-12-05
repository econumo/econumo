import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { NotificationSettingsDto, TelegramStatusDto } from '@/api/dto/notification'
import { queryKeys } from '@/app/queryKeys'
import { lowBalanceInRange } from './queries'
import { NotificationsPage } from './NotificationsPage'

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

const noTelegram: TelegramStatusDto = {
  available: false,
  connected: false,
  displayName: '',
  connectedAt: '',
  reconnectNeeded: false,
  checking: false,
  pending: null,
}

function settings(telegram: Partial<TelegramStatusDto> = {}): NotificationSettingsDto {
  return { lowBalance: { enabled: true, days: 3, hour: 9 }, telegram: { ...noTelegram, ...telegram } }
}

function ok<T>(data: T) {
  return HttpResponse.json({ success: true, message: '', data })
}

let current: NotificationSettingsDto
let settingsReads = 0

function mockViewport() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderPage() {
  return renderPageWithUnmount().queryClient
}

function renderPageWithUnmount() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const router = createMemoryRouter(
    [{ path: '/settings/profile/notifications', element: <NotificationsPage /> }],
    { initialEntries: ['/settings/profile/notifications'] },
  )
  const view = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { ...view, queryClient }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  mockViewport()
  vi.mocked(trackEvent).mockClear()
  current = settings()
  settingsReads = 0
  server.use(
    http.get('*/api/v1/notification/get-settings', () => {
      settingsReads++
      return ok(current)
    }),
  )
})

it('NotificationsPage hides Telegram when unavailable', async () => {
  renderPage()
  expect(await screen.findByRole('switch', { name: "Warn when an account can't cover a payment" })).toBeChecked()
  expect(screen.getByText('Inbox')).toBeInTheDocument()
  expect(screen.queryByText('Telegram')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
})

it('shows Disconnect for a stored link when unavailable', async () => {
  current = settings({ connected: true, displayName: 'Dmitry' })
  let disconnected = false
  server.use(
    http.post('*/api/v1/notification/disconnect-telegram', () => {
      disconnected = true
      current = settings()
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Dmitry')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Disconnect' }))
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(disconnected).toBe(true))
  await waitFor(() => expect(screen.queryByText('Telegram')).not.toBeInTheDocument())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TELEGRAM_DISCONNECT)
})

it('shows Reconnect needed with both Connect and Disconnect for a link of another bot', async () => {
  // the server keeps connected on such a link and adds reconnectNeeded
  current = settings({ available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' })
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=r', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByText('Reconnect needed')).toBeInTheDocument()
  expect(screen.queryByText('Connected')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Disconnect' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Connect Telegram' }))
  expect(await screen.findByRole('link', { name: 'Open Telegram' })).toBeInTheDocument()
})

it('keeps asking while the server is still reaching the bot, then shows Connect', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ checking: true })
  renderPage()
  expect(await screen.findByRole('switch', { name: "Warn when an account can't cover a payment" })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()

  const readsBefore = settingsReads
  current = settings({ available: true })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_100)
  })
  expect(settingsReads).toBe(readsBefore + 1)
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()

  // settled: no more polling
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_000)
  })
  expect(settingsReads).toBe(readsBefore + 1)
})

it('a link shown as connected while checking turns into Reconnect needed once the bot is known', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ checking: true, connected: true, displayName: 'Dmitry' })
  renderPage()
  expect(await screen.findByText('Dmitry')).toBeInTheDocument()

  current = settings({ available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_100)
  })
  expect(await screen.findByText('Reconnect needed')).toBeInTheDocument()
})

it('connect opens the deep link and shows code entry when pending appears', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  const url = 'https://t.me/econumo_bot?start=abc'
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url, expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  const link = await screen.findByRole('link', { name: 'Open Telegram' })
  expect(link).toHaveAttribute('href', url)
  expect(link).toHaveAttribute('target', '_blank')
  expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'))

  const readsBefore = settingsReads
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2_100)
  })
  expect(settingsReads).toBeGreaterThan(readsBefore)
  expect(await screen.findByText('Enter the code Telegram sent to Dmitry')).toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'Code' })).toHaveAttribute('autocomplete', 'one-time-code')
  expect(screen.queryByRole('link', { name: 'Open Telegram' })).not.toBeInTheDocument()

  // with the pairing shown, polling slows from 2 s to 5 s
  const readsAtPending = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(4_000)
  })
  expect(settingsReads).toBe(readsAtPending)
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1_500)
  })
  expect(settingsReads).toBeGreaterThan(readsAtPending)
})

it('stops polling ten minutes after the link was created', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=x', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  // jump the wall clock past the deadline without firing 300 polls, then let the pending timers run
  vi.setSystemTime(Date.now() + 10 * 60_000)
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10 * 60_000 + 1_000)
  })
  expect(screen.queryByRole('link', { name: 'Open Telegram' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  const readsAfter = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_000)
  })
  expect(settingsReads).toBe(readsAfter)
})

it('confirm sends pairingId and code and fires appTelegramConnected', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/confirm-telegram-link', async ({ request }) => {
      const body = await request.json()
      bodies.push(body)
      if ((body as { code: string }).code === '000000') {
        return HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { code: ['The code is incorrect.'] } }, { status: 400 })
      }
      current = settings({ available: true, connected: true, displayName: 'Dmitry', connectedAt: '2026-12-05 10:01:00' })
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const input = await screen.findByRole('textbox', { name: 'Code' })
  const confirm = screen.getByRole('button', { name: 'Confirm' })
  expect(confirm).toBeDisabled()

  await user.type(input, '000000')
  await user.click(confirm)
  expect(await screen.findByText('The code is incorrect.')).toBeInTheDocument()
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TELEGRAM_CONNECT)

  await user.clear(input)
  await user.type(input, '12a3456')
  expect(input).toHaveValue('123456')
  await user.click(confirm)
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toEqual({ pairingId: 'pairing-1', code: '123456' })
  expect(await screen.findByRole('button', { name: 'Disconnect' })).toBeInTheDocument()
  expect(screen.getByText('Dmitry')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TELEGRAM_CONNECT)
})

it('cancel sends the pairing id', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  let body: unknown
  server.use(
    http.post('*/api/v1/notification/cancel-telegram-link', async ({ request }) => {
      body = await request.json()
      current = settings({ available: true })
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(body).toEqual({ pairingId: 'pairing-1' })
})

it('saves the low-balance settings as a whole and fires appNotificationSettingsUpdated', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as NotificationSettingsDto['lowBalance']
      bodies.push(body)
      current = { ...current, lowBalance: body }
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const days = await screen.findByRole('textbox', { name: 'Look ahead, days' })
  await user.clear(days)
  await user.type(days, '7{Enter}')
  await waitFor(() => expect(bodies).toEqual([{ enabled: true, days: 7, hour: 9 }]))

  await user.click(screen.getByRole('combobox', { name: 'Send notifications from' }))
  await user.click(await screen.findByRole('option', { name: '20:00' }))
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toEqual({ enabled: true, days: 7, hour: 20 })

  await user.click(screen.getByRole('switch', { name: "Warn when an account can't cover a payment" }))
  await waitFor(() => expect(bodies).toHaveLength(3))
  expect(bodies[2]).toEqual({ enabled: false, days: 7, hour: 20 })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_SETTINGS_UPDATE)
})

it('rejects out-of-range days/hour before submit', async () => {
  let posts = 0
  server.use(
    http.post('*/api/v1/notification/update-settings', () => {
      posts++
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const days = await screen.findByRole('textbox', { name: 'Look ahead, days' })
  for (const value of ['15', '0', 'x']) {
    await user.clear(days)
    await user.type(days, `${value}{Enter}`)
    expect(await screen.findByText('Enter a number from 1 to 14')).toBeInTheDocument()
  }
  await user.tab()
  expect(posts).toBe(0)

  await user.click(screen.getByRole('combobox', { name: 'Send notifications from' }))
  const options = (await screen.findAllByRole('option')).map((o) => o.textContent)
  expect(options[0]).toBe('05:00')
  expect(options.at(-1)).toBe('21:00')
  expect(options).toHaveLength(17)

  expect(lowBalanceInRange({ days: 3, hour: 4 })).toBe(false)
  expect(lowBalanceInRange({ days: 3, hour: 22 })).toBe(false)
  expect(lowBalanceInRange({ days: 15, hour: 9 })).toBe(false)
  expect(lowBalanceInRange({ days: 1, hour: 5 })).toBe(true)
  expect(lowBalanceInRange({ days: 14, hour: 21 })).toBe(true)
})

it('controls disabled offline', async () => {
  current = settings({ available: true, connected: true, displayName: 'Dmitry' })
  renderPage()
  await screen.findByText('Dmitry')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('switch', { name: "Warn when an account can't cover a payment" })).toBeDisabled()
  expect(screen.getByRole('textbox', { name: 'Look ahead, days' })).toBeDisabled()
  expect(screen.getByRole('combobox', { name: 'Send notifications from' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Disconnect' })).toBeDisabled()
  expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
})

it('code entry is disabled offline', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  renderPage()
  await screen.findByRole('textbox', { name: 'Code' })
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('textbox', { name: 'Code' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Confirm' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled()
})

function utcIn(ms: number): string {
  return new Date(Date.now() + ms).toISOString().slice(0, 19).replace('T', ' ')
}

it('an expired pairing on confirm leaves the server notice above Connect', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  const expired = 'This connection request has expired. Connect Telegram again.'
  server.use(
    http.post('*/api/v1/notification/confirm-telegram-link', () => {
      current = settings({ available: true })
      return HttpResponse.json({ success: false, message: expired, code: 400, errors: {} }, { status: 400 })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.type(await screen.findByRole('textbox', { name: 'Code' }), '123456')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: 'Code' })).not.toBeInTheDocument()
  expect(screen.getByText(expired)).toBeInTheDocument()

  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=y', expiresAt: utcIn(600_000) })),
  )
  await user.click(screen.getByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  expect(screen.queryByText(expired)).not.toBeInTheDocument()
})

it('drops an expired pairing back to Connect at its expiry time', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(30_000) } })
  renderPage()
  await screen.findByRole('textbox', { name: 'Code' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(31_000)
  })
  expect(screen.queryByRole('textbox', { name: 'Code' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(screen.getByText('This connection request has expired. Connect Telegram again.')).toBeInTheDocument()
  const reads = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(11_000)
  })
  expect(settingsReads).toBe(reads)
})

it('Connect after a locally expired pairing waits for the new pairing', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  // the server has not dropped the old pairing yet when it expires on screen
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(30_000) } })
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=z', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await screen.findByRole('textbox', { name: 'Code' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(31_000)
  })
  await user.click(screen.getByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })

  current = settings({ available: true, pending: { id: 'pairing-2', displayName: 'Family chat', expiresAt: utcIn(600_000) } })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2_100)
  })
  expect(await screen.findByText('Enter the code Telegram sent to Family chat')).toBeInTheDocument()
})

it('Cancel clears a wrong-code notice', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  server.use(
    http.post('*/api/v1/notification/confirm-telegram-link', () =>
      HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { code: ['The code is incorrect.'] } }, { status: 400 })),
    http.post('*/api/v1/notification/cancel-telegram-link', () => {
      current = settings({ available: true })
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.type(await screen.findByRole('textbox', { name: 'Code' }), '000000')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByText('The code is incorrect.')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(screen.queryByText('The code is incorrect.')).not.toBeInTheDocument()
})

it('a saved rule refetches the low-balance warnings', async () => {
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      current = { ...current, lowBalance: (await request.json()) as NotificationSettingsDto['lowBalance'] }
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  queryClient.setQueryData(queryKeys.notifications, [])
  await user.click(await screen.findByRole('switch', { name: "Warn when an account can't cover a payment" }))
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(true))
})

it('a replaced pairing updates the bound pairing id', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  let body: unknown
  server.use(
    http.post('*/api/v1/notification/confirm-telegram-link', async ({ request }) => {
      body = await request.json()
      return ok({})
    }),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await screen.findByText('Enter the code Telegram sent to Dmitry')
  current = settings({ available: true, pending: { id: 'pairing-2', displayName: 'Family chat', expiresAt: utcIn(600_000) } })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5_100)
  })
  expect(await screen.findByText('Enter the code Telegram sent to Family chat')).toBeInTheDocument()
  await user.type(screen.getByRole('textbox', { name: 'Code' }), '654321')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(body).toEqual({ pairingId: 'pairing-2', code: '654321' }))
})

it('stops polling when the page unmounts', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=x', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  const { unmount } = renderPageWithUnmount()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  unmount()
  const reads = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_000)
  })
  expect(settingsReads).toBe(reads)
})

it('a saved rule keeps a newer Telegram state a poll stored meanwhile', async () => {
  let release!: () => void
  const held = new Promise<void>((resolve) => { release = resolve })
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as NotificationSettingsDto['lowBalance']
      const answer = { ...current, lowBalance: body }
      await held
      return ok(answer)
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  await user.click(await screen.findByRole('switch', { name: "Warn when an account can't cover a payment" }))
  const pending = { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) }
  act(() => {
    queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => ({ ...prev!, telegram: { ...prev!.telegram, available: true, pending } }))
  })
  release()
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_SETTINGS_UPDATE))
  const cached = queryClient.getQueryData<NotificationSettingsDto>(queryKeys.notificationSettings)!
  expect(cached.lowBalance.enabled).toBe(false)
  expect(cached.telegram.pending).toEqual(pending)
})

it('two quick changes each build on the one before', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as NotificationSettingsDto['lowBalance']
      bodies.push(body)
      current = { ...current, lowBalance: body }
      return ok(current)
    }),
  )
  renderPage()
  const toggle = await screen.findByRole('switch', { name: "Warn when an account can't cover a payment" })
  const days = screen.getByRole('textbox', { name: 'Look ahead, days' })
  fireEvent.change(days, { target: { value: '7' } })
  // no await between them: the first save's optimistic write has not landed yet
  fireEvent.keyDown(days, { key: 'Enter' })
  fireEvent.click(toggle)
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies).toEqual([{ enabled: true, days: 7, hour: 9 }, { enabled: false, days: 7, hour: 9 }])
})

it('the deep link is offered until the expiry the server gave it', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/create-telegram-link', () => ok({ url: 'https://t.me/b?start=s', expiresAt: utcIn(3 * 60_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(150_000)
  })
  expect(screen.getByRole('link', { name: 'Open Telegram' })).toBeInTheDocument()
  await act(async () => {
    await vi.advanceTimersByTimeAsync(40_000)
  })
  expect(screen.queryByRole('link', { name: 'Open Telegram' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
})
