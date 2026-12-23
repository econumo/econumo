import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { toast } from 'sonner'
import { removeToken, setToken } from '@/lib/storage'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { fixtureUser } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { InboxChannelDto, NotificationChannelDto, NotificationSettingsDto, TelegramChannelDto, UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { queryKeys } from '@/app/queryKeys'
import { rangeValid } from './queries'
import { NotificationsPage } from './NotificationsPage'
import { formatHour } from './formatHour'

vi.mock('sonner', () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

vi.mock('@/lib/metrics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/metrics')>()
  return { ...actual, trackEvent: vi.fn() }
})

const noTelegram: TelegramChannelDto = {
  provider: 'telegram',
  kind: 'link',
  available: false,
  connected: false,
  displayName: '',
  connectedAt: '',
  reconnectNeeded: false,
  checking: false,
  pending: null,
}

function inboxChannel(enabled = true): InboxChannelDto {
  return { provider: 'inbox', kind: 'toggle', toggleable: true, enabled }
}

/** like the server: telegram is listed only when the installation offers it (or a link is stored) */
function settings(telegram?: Partial<TelegramChannelDto>, inbox = true): NotificationSettingsDto {
  const channels: NotificationChannelDto[] = [inboxChannel(inbox)]
  if (telegram) channels.push({ ...noTelegram, ...telegram })
  return { range: { from: 9, to: 22 }, lowBalance: { enabled: true }, channels }
}

function telegramOf(s: NotificationSettingsDto): TelegramChannelDto {
  return s.channels.find((c) => c.provider === 'telegram') as TelegramChannelDto
}

function applied(prev: NotificationSettingsDto, body: UpdateNotificationSettingsDto): NotificationSettingsDto {
  return {
    ...prev,
    range: { from: body.from, to: body.to },
    lowBalance: { enabled: body.lowBalance },
    channels: prev.channels.map((c) => (c.provider === 'inbox' ? { ...c, enabled: body.inbox } : c)),
  }
}

const lowBalanceSwitch = { name: 'Low balance' }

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

/** the Telegram row opens its sheet; fireEvent so it works under fake timers too */
function openTelegram() {
  fireEvent.click(screen.getByTestId('telegram-row'))
  return screen.findByRole('dialog', { name: 'Telegram' })
}

async function findAndOpenTelegram() {
  await screen.findByTestId('telegram-row')
  return openTelegram()
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  mockViewport()
  vi.mocked(trackEvent).mockClear()
  vi.mocked(toast.error).mockClear()
  vi.mocked(toast.success).mockClear()
  current = settings()
  settingsReads = 0
  server.use(
    http.get('*/api/v1/notification/get-settings', () => {
      settingsReads++
      return ok(current)
    }),
  )
})

it('NotificationsPage shows the range, the Low balance toggle and the channels, without a look-ahead', async () => {
  renderPage()
  expect(await screen.findByText('Send notifications between')).toBeInTheDocument()
  expect(screen.getByRole('combobox', { name: 'Start time' })).toHaveTextContent(formatHour(9))
  expect(screen.getByRole('combobox', { name: 'End time' })).toHaveTextContent(formatHour(22))
  expect(screen.getByText('What to notify about')).toBeInTheDocument()
  const lowBalance = screen.getByRole('switch', lowBalanceSwitch)
  expect(lowBalance).toBeChecked()
  expect(lowBalance).toHaveAccessibleDescription("An account can't cover an upcoming payment")
  expect(screen.getByText('Channels')).toBeInTheDocument()
  expect(screen.getByRole('switch', { name: 'Inbox' })).toBeChecked()
  expect(screen.queryByText(/look ahead/i)).not.toBeInTheDocument()
  expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  // range first, then the use case, then the channels
  const order = ['Send notifications between', 'What to notify about', 'Channels'].map((text) => screen.getByText(text))
  expect(order[0].compareDocumentPosition(order[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(order[1].compareDocumentPosition(order[2]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
})

it('reflects stored settings', async () => {
  current = { ...settings(undefined, false), range: { from: 7, to: 20 }, lowBalance: { enabled: false } }
  renderPage()
  expect(await screen.findByRole('switch', lowBalanceSwitch)).not.toBeChecked()
  expect(screen.getByRole('switch', { name: 'Inbox' })).not.toBeChecked()
  expect(screen.getByRole('combobox', { name: 'Start time' })).toHaveTextContent(formatHour(7))
  expect(screen.getByRole('combobox', { name: 'End time' })).toHaveTextContent(formatHour(20))
})

it('NotificationsPage hides Telegram when unavailable', async () => {
  renderPage()
  expect(await screen.findByRole('switch', lowBalanceSwitch)).toBeChecked()
  expect(screen.getByText('Inbox')).toBeInTheDocument()
  expect(screen.queryByText('Telegram')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
})

it('shows Disconnect for a stored link when unavailable', async () => {
  current = settings({ connected: true, displayName: 'Dmitry' })
  let disconnected = false
  server.use(
    http.post('*/api/v1/notification/disconnect-channel', () => {
      disconnected = true
      current = settings()
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  const sheet = await findAndOpenTelegram()
  expect(within(sheet).getByText('Connected · Dmitry')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
  await user.click(within(sheet).getByRole('button', { name: 'Disconnect' }))
  const dialog = await screen.findByRole('dialog', { name: 'Disconnect Telegram? Econumo will stop sending notifications to this chat.' })
  await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(disconnected).toBe(true))
  await waitFor(() => expect(screen.queryByText('Telegram')).not.toBeInTheDocument())
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'telegram' })
})

it('a Telegram row that comes back after being hidden keeps its sheet closed', async () => {
  current = settings({ connected: true, displayName: 'Dmitry' })
  server.use(
    http.post('*/api/v1/notification/disconnect-channel', () => {
      current = settings()
      return ok({})
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  const sheet = await findAndOpenTelegram()
  await user.click(within(sheet).getByRole('button', { name: 'Disconnect' }))
  const dialog = await screen.findByRole('dialog', { name: 'Disconnect Telegram? Econumo will stop sending notifications to this chat.' })
  await user.click(within(dialog).getByRole('button', { name: 'Disconnect' }))
  await waitFor(() => expect(screen.queryByTestId('telegram-row')).not.toBeInTheDocument())
  current = settings({ available: true })
  await act(async () => {
    await queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
  })
  expect(await screen.findByTestId('telegram-row')).toHaveTextContent('Not connected')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('clicking a time label opens its picker on a desktop', async () => {
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByText('End time'))
  expect(await screen.findByRole('listbox')).toBeInTheDocument()
})

it('shows Reconnect needed with both Connect and Disconnect for a link of another bot', async () => {
  // the server keeps connected on such a link and adds reconnectNeeded
  current = settings({ available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=r', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup()
  renderPage()
  expect(await screen.findByTestId('telegram-row')).toHaveTextContent('Reconnect needed · Dmitry')
  await openTelegram()
  expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText('Reconnect needed · Dmitry')).toBeInTheDocument()
  expect(screen.getByText('The Telegram bot has changed. Connect Telegram again to keep getting notifications there.')).toBeInTheDocument()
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
  expect(await screen.findByRole('switch', lowBalanceSwitch)).toBeInTheDocument()
  expect(screen.queryByTestId('telegram-row')).not.toBeInTheDocument()

  const readsBefore = settingsReads
  current = settings({ available: true })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_100)
  })
  expect(settingsReads).toBe(readsBefore + 1)
  await findAndOpenTelegram()
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()

  // settled: only the slow 30 s poll
  await act(async () => {
    await vi.advanceTimersByTimeAsync(29_000)
  })
  expect(settingsReads).toBe(readsBefore + 1)
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2_000)
  })
  expect(settingsReads).toBe(readsBefore + 2)
})

it('an open page notices a bot change on a settled link within 30 s', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true, connected: true, displayName: 'Dmitry' })
  renderPage()
  await findAndOpenTelegram()
  expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText('Connected · Dmitry')).toBeInTheDocument()

  current = settings({ available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_100)
  })
  expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText('Reconnect needed · Dmitry')).toBeInTheDocument()
})

it('an open page notices a newly configured bot within 30 s', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings()
  renderPage()
  expect(await screen.findByRole('switch', lowBalanceSwitch)).toBeInTheDocument()
  expect(screen.queryByText('Telegram')).not.toBeInTheDocument()

  current = settings({ available: true })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(30_100)
  })
  expect(await screen.findByTestId('telegram-row')).toHaveTextContent('Not connected')
  await openTelegram()
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
})

it('a link shown as connected while checking turns into Reconnect needed once the bot is known', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ checking: true, connected: true, displayName: 'Dmitry' })
  renderPage()
  await findAndOpenTelegram()
  expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText(/Dmitry/)).toBeInTheDocument()

  current = settings({ available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_100)
  })
  expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText(/^Reconnect needed/)).toBeInTheDocument()
})

it('connect opens the deep link and shows code entry when pending appears', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  const url = 'https://t.me/econumo_bot?start=abc'
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url, expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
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

it('drops the 2 s poll back to the slow one ten minutes after the link was created', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=x', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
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
  // at most the page's 30 s poll, not five 2 s ones
  expect(settingsReads - readsAfter).toBeLessThanOrEqual(1)
})

it('confirm sends the provider, verificationId and code and fires appNotificationChannelConnected', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/confirm-channel-link', async ({ request }) => {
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
  expect(await screen.findByTestId('telegram-row')).toHaveTextContent('Enter the code')
  await openTelegram()
  const input = await screen.findByRole('textbox', { name: 'Code' })
  const confirm = screen.getByRole('button', { name: 'Confirm' })
  expect(confirm).toBeDisabled()

  await user.type(input, '000000')
  await user.click(confirm)
  expect(await screen.findByText('The code is incorrect.')).toBeInTheDocument()
  expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_CONNECT, { provider: 'telegram' })

  await user.clear(input)
  await user.type(input, '12a3456')
  expect(input).toHaveValue('123456')
  await user.click(confirm)
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toEqual({ provider: 'telegram', verificationId: 'pairing-1', code: '123456' })
  expect(await screen.findByRole('button', { name: 'Disconnect' })).toBeInTheDocument()
  expect(within(screen.getByRole('dialog', { name: 'Telegram' })).getByText('Connected · Dmitry')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_CHANNEL_CONNECT, { provider: 'telegram' })
})

it('cancel sends the pairing id', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  let body: unknown
  server.use(
    http.post('*/api/v1/notification/cancel-channel-link', async ({ request }) => {
      body = await request.json()
      current = settings({ available: true })
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await findAndOpenTelegram()
  await user.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(body).toEqual({ provider: 'telegram', verificationId: 'pairing-1' })
})

it('saves the settings as a whole and fires appNotificationSettingsUpdated', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as UpdateNotificationSettingsDto
      bodies.push(body)
      current = applied(current, body)
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('combobox', { name: 'Start time' }))
  await user.click(await screen.findByRole('option', { name: formatHour(7) }))
  await waitFor(() => expect(bodies).toEqual([{ from: 7, to: 22, lowBalance: true, inbox: true }]))

  await user.click(screen.getByRole('combobox', { name: 'End time' }))
  await user.click(await screen.findByRole('option', { name: formatHour(20) }))
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toEqual({ from: 7, to: 20, lowBalance: true, inbox: true })

  await user.click(screen.getByRole('switch', lowBalanceSwitch))
  await waitFor(() => expect(bodies).toHaveLength(3))
  expect(bodies[2]).toEqual({ from: 7, to: 20, lowBalance: false, inbox: true })

  await user.click(screen.getByRole('switch', { name: 'Inbox' }))
  await waitFor(() => expect(bodies).toHaveLength(4))
  expect(bodies[3]).toEqual({ from: 7, to: 20, lowBalance: false, inbox: false })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_SETTINGS_UPDATE)
})

it('offers only end hours after the start and moves the end past a later start', async () => {
  const bodies: unknown[] = []
  current = { ...settings(), range: { from: 9, to: 12 } }
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as UpdateNotificationSettingsDto
      bodies.push(body)
      current = applied(current, body)
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await user.click(await screen.findByRole('combobox', { name: 'Start time' }))
  const starts = (await screen.findAllByRole('option')).map((o) => o.textContent)
  expect(starts[0]).toBe(formatHour(5))
  expect(starts.at(-1)).toBe(formatHour(22))
  expect(starts).toHaveLength(18)
  await user.click(screen.getByRole('option', { name: formatHour(15) }))
  await waitFor(() => expect(bodies).toEqual([{ from: 15, to: 16, lowBalance: true, inbox: true }]))
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'End time' })).toHaveTextContent(formatHour(16)))

  await user.click(screen.getByRole('combobox', { name: 'End time' }))
  const ends = (await screen.findAllByRole('option')).map((o) => o.textContent)
  expect(ends[0]).toBe(formatHour(16))
  expect(ends.at(-1)).toBe(formatHour(23))
  expect(ends).toHaveLength(8)
})

it('validates the range like the server', () => {
  expect(rangeValid({ from: 5, to: 6 })).toBe(true)
  expect(rangeValid({ from: 22, to: 23 })).toBe(true)
  expect(rangeValid({ from: 9, to: 22 })).toBe(true)
  expect(rangeValid({ from: 4, to: 22 })).toBe(false)
  expect(rangeValid({ from: 23, to: 23 })).toBe(false)
  expect(rangeValid({ from: 9, to: 24 })).toBe(false)
  expect(rangeValid({ from: 12, to: 12 })).toBe(false)
  expect(rangeValid({ from: 20, to: 10 })).toBe(false)
  expect(rangeValid({ from: 9.5, to: 22 })).toBe(false)
})

it('controls disabled offline', async () => {
  current = settings({ available: true, connected: true, displayName: 'Dmitry' })
  renderPage()
  await screen.findByTestId('telegram-row')
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => act(() => onlineManager.setOnline(true)))
  expect(screen.getByRole('switch', lowBalanceSwitch)).toBeDisabled()
  expect(screen.getByRole('switch', { name: 'Inbox' })).toBeDisabled()
  expect(screen.getByRole('combobox', { name: 'Start time' })).toBeDisabled()
  expect(screen.getByRole('combobox', { name: 'End time' })).toBeDisabled()
  expect(screen.getByTestId('offline-notice')).toBeInTheDocument()
  // the sheet still opens offline, to show the state; its writes are disabled
  const sheet = await openTelegram()
  expect(within(sheet).getByRole('button', { name: 'Disconnect' })).toBeDisabled()
  expect(within(sheet).getByRole('button', { name: 'Send test' })).toBeDisabled()
})

it('code entry is disabled offline', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  renderPage()
  await findAndOpenTelegram()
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
    http.post('*/api/v1/notification/confirm-channel-link', () => {
      current = settings({ available: true })
      return HttpResponse.json({ success: false, message: expired, code: 400, errors: {} }, { status: 400 })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await findAndOpenTelegram()
  await user.type(await screen.findByRole('textbox', { name: 'Code' }), '123456')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(screen.queryByRole('textbox', { name: 'Code' })).not.toBeInTheDocument()
  expect(screen.getByText(expired)).toBeInTheDocument()

  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=y', expiresAt: utcIn(600_000) })),
  )
  await user.click(screen.getByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  expect(screen.queryByText(expired)).not.toBeInTheDocument()
})

it('drops a pairing back to Connect ten minutes after it appeared', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(30_000) } })
  renderPage()
  await findAndOpenTelegram()
  await screen.findByRole('textbox', { name: 'Code' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10 * 60_000 + 1_000)
  })
  expect(screen.queryByRole('textbox', { name: 'Code' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  expect(screen.getByText('This connection request has expired. Connect Telegram again.')).toBeInTheDocument()
  const reads = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(11_000)
  })
  // at most the page's 30 s poll, not the 5 s pairing one
  expect(settingsReads - reads).toBeLessThanOrEqual(1)
})

it('Connect after a locally expired pairing waits for the new pairing', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  // the server has not dropped the old pairing yet when it expires on screen
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(30_000) } })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=z', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
  await screen.findByRole('textbox', { name: 'Code' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10 * 60_000 + 1_000)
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
    http.post('*/api/v1/notification/confirm-channel-link', () =>
      HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { code: ['The code is incorrect.'] } }, { status: 400 })),
    http.post('*/api/v1/notification/cancel-channel-link', () => {
      current = settings({ available: true })
      return ok({})
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await findAndOpenTelegram()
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
      current = applied(current, (await request.json()) as UpdateNotificationSettingsDto)
      return ok(current)
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  queryClient.setQueryData(queryKeys.notifications, [])
  await user.click(await screen.findByRole('switch', lowBalanceSwitch))
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.notifications)!.isInvalidated).toBe(true))
})

it('a replaced pairing updates the bound pairing id', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  let body: unknown
  server.use(
    http.post('*/api/v1/notification/confirm-channel-link', async ({ request }) => {
      body = await request.json()
      return ok({})
    }),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
  await screen.findByText('Enter the code Telegram sent to Dmitry')
  current = settings({ available: true, pending: { id: 'pairing-2', displayName: 'Family chat', expiresAt: utcIn(600_000) } })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5_100)
  })
  expect(await screen.findByText('Enter the code Telegram sent to Family chat')).toBeInTheDocument()
  await user.type(screen.getByRole('textbox', { name: 'Code' }), '654321')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(body).toEqual({ provider: 'telegram', verificationId: 'pairing-2', code: '654321' }))
})

it('stops polling when the page unmounts', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=x', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  const { unmount } = renderPageWithUnmount()
  await findAndOpenTelegram()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  unmount()
  const reads = settingsReads
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_000)
  })
  expect(settingsReads).toBe(reads)
})

it('a saved rule keeps a newer link channel state a poll stored meanwhile', async () => {
  current = settings({})
  let release!: () => void
  const held = new Promise<void>((resolve) => { release = resolve })
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as UpdateNotificationSettingsDto
      const answer = applied(current, body)
      await held
      return ok(answer)
    }),
  )
  const user = userEvent.setup()
  const queryClient = renderPage()
  await user.click(await screen.findByRole('switch', lowBalanceSwitch))
  const pending = { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) }
  act(() => {
    queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => ({
      ...prev!,
      channels: prev!.channels.map((c) => (c.provider === 'telegram' ? { ...c, available: true, pending } : c)),
    }))
  })
  release()
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_SETTINGS_UPDATE))
  const cached = queryClient.getQueryData<NotificationSettingsDto>(queryKeys.notificationSettings)!
  expect(cached.lowBalance.enabled).toBe(false)
  expect(telegramOf(cached).pending).toEqual(pending)
})

it('two quick changes each build on the one before', async () => {
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/update-settings', async ({ request }) => {
      const body = (await request.json()) as UpdateNotificationSettingsDto
      bodies.push(body)
      current = applied(current, body)
      return ok(current)
    }),
  )
  renderPage()
  const toggle = await screen.findByRole('switch', lowBalanceSwitch)
  const inbox = screen.getByRole('switch', { name: 'Inbox' })
  // no await between them: the first save's optimistic write has not landed yet
  fireEvent.click(toggle)
  fireEvent.click(inbox)
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies).toEqual([
    { from: 9, to: 22, lowBalance: false, inbox: true },
    { from: 9, to: 22, lowBalance: false, inbox: false },
  ])
})

it('the deep link is offered for ten minutes measured on this device', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=s', expiresAt: utcIn(10 * 60_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  // the row owns the link, so it keeps waiting with the sheet closed
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  const row = screen.getByTestId('telegram-row')
  await act(async () => {
    await vi.advanceTimersByTimeAsync(9 * 60_000)
  })
  expect(row).toHaveTextContent('Waiting for Telegram')
  await act(async () => {
    await vi.advanceTimersByTimeAsync(70_000)
  })
  expect(row).toHaveTextContent('Not connected')
  await findAndOpenTelegram()
  expect(screen.queryByRole('link', { name: 'Open Telegram' })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
  // ten simulated minutes of the 2 s poll are some 300 mocked requests
}, 15_000)

it('renders the channel rows the server lists, in its order, and skips unknown providers', async () => {
  current = {
    ...settings(),
    channels: [
      inboxChannel(),
      { provider: 'carrier-pigeon', kind: 'link' },
      { ...noTelegram, available: true },
    ],
  }
  renderPage()
  const inbox = await screen.findByRole('switch', { name: 'Inbox' })
  const telegram = await screen.findByTestId('telegram-row')
  expect(inbox.compareDocumentPosition(telegram) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByText(/pigeon/i)).not.toBeInTheDocument()
})

it('shows no Inbox row when the server lists none', async () => {
  current = { ...settings({ available: true }), channels: [{ ...noTelegram, available: true }] }
  renderPage()
  expect(await screen.findByTestId('telegram-row')).toBeInTheDocument()
  expect(screen.queryByRole('switch', { name: 'Inbox' })).not.toBeInTheDocument()
})

it('keeps the link and the code entry while the device clock runs 30 minutes ahead of the server', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  onTestFinished(() => { vi.useRealTimers() })
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=f', expiresAt: utcIn(600_000 - 30 * 60_000) })),
  )
  const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  renderPage()
  await findAndOpenTelegram()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5_000)
  })
  expect(screen.getByRole('link', { name: 'Open Telegram' })).toBeInTheDocument()

  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000 - 30 * 60_000) } })
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5_000)
  })
  expect(await screen.findByRole('textbox', { name: 'Code' })).toBeInTheDocument()
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5_000)
  })
  expect(screen.getByRole('textbox', { name: 'Code' })).toBeInTheDocument()
})

it.each([
  ['Connected · Dmitry', { available: true, connected: true, displayName: 'Dmitry' }],
  ['Not connected', { available: true }],
])('the Telegram row reads %s', async (summary, telegram) => {
  current = settings(telegram)
  renderPage()
  const row = await screen.findByTestId('telegram-row')
  await waitFor(() => expect(row).toHaveTextContent(`Telegram${summary}`))
  // the sheet is closed until the row is tapped
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
})

it('closing and reopening the Telegram sheet keeps the link wait', async () => {
  current = settings({ available: true })
  server.use(
    http.post('*/api/v1/notification/start-channel-link', () => ok({ provider: 'telegram', url: 'https://t.me/b?start=k', expiresAt: utcIn(600_000) })),
  )
  const user = userEvent.setup()
  renderPage()
  await findAndOpenTelegram()
  await user.click(await screen.findByRole('button', { name: 'Connect Telegram' }))
  await screen.findByRole('link', { name: 'Open Telegram' })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.getByTestId('telegram-row')).toHaveTextContent('Waiting for Telegram')
  await openTelegram()
  expect(await screen.findByRole('link', { name: 'Open Telegram' })).toHaveAttribute('href', 'https://t.me/b?start=k')
  expect(screen.queryByRole('button', { name: 'Connect Telegram' })).not.toBeInTheDocument()
})

it('closing and reopening the Telegram sheet keeps the pairing, the typed code and a wrong-code notice', async () => {
  current = settings({ available: true, pending: { id: 'pairing-1', displayName: 'Dmitry', expiresAt: utcIn(600_000) } })
  const bodies: unknown[] = []
  server.use(
    http.post('*/api/v1/notification/confirm-channel-link', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: false, message: 'Form validation error', code: 400, errors: { code: ['The code is incorrect.'] } }, { status: 400 })
    }),
  )
  const user = userEvent.setup()
  renderPage()
  await findAndOpenTelegram()
  await user.type(await screen.findByRole('textbox', { name: 'Code' }), '000000')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByText('The code is incorrect.')).toBeInTheDocument()
  await user.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(screen.getByTestId('telegram-row')).toHaveTextContent('Enter the code')

  await openTelegram()
  expect(await screen.findByText('Enter the code Telegram sent to Dmitry')).toBeInTheDocument()
  expect(screen.getByText('The code is incorrect.')).toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'Code' })).toHaveValue('000000')
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1]).toEqual({ provider: 'telegram', verificationId: 'pairing-1', code: '000000' })
})

describe('Telegram Send test', () => {
  const sent = 'Test sent. It should arrive in a few seconds.'
  let tests: unknown[]
  let answer: () => Response | Promise<Response>

  beforeEach(() => {
    tests = []
    answer = () => ok({ result: 'sent' })
    server.use(http.post('*/api/v1/notification/send-test-notification', async ({ request }) => {
      tests.push(await request.json())
      return answer()
    }))
  })

  async function clickSendTest() {
    await findAndOpenTelegram()
    const button = await screen.findByRole('button', { name: 'Send test' })
    await waitFor(() => expect(button).toBeEnabled())
    await userEvent.setup().click(button)
  }

  it('sends a test to the linked chat and fires the event on sent', async () => {
    current = settings({ available: true, connected: true, displayName: 'Dmitry' })
    renderPage()
    await clickSendTest()
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(sent))
    expect(tests).toEqual([{ provider: 'telegram' }])
    expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_TEST_SENT, { provider: 'telegram' })
  })

  it('is offered while the server is still reaching the bot', async () => {
    current = settings({ checking: true, connected: true, displayName: 'Dmitry' })
    renderPage()
    await findAndOpenTelegram()
    expect(await within(await screen.findByRole('dialog', { name: 'Telegram' })).findByText(/Dmitry/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send test' })).toBeInTheDocument()
  })

  it.each([
    ['not connected', { available: true }],
    ['reconnect needed', { available: true, connected: true, reconnectNeeded: true, displayName: 'Dmitry' }],
  ])('is not offered while %s', async (_n, telegram) => {
    current = settings(telegram)
    renderPage()
    await findAndOpenTelegram()
    expect(await screen.findByRole('button', { name: 'Connect Telegram' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Send test' })).toBeNull()
  })

  it.each([
    ['unreachable', "Telegram can't reach you. Check that you haven't blocked the bot."],
    ['failed', "Couldn't confirm the test was delivered. Try again later."],
  ])('toasts an %s result without the event', async (result, text) => {
    current = settings({ available: true, connected: true, displayName: 'Dmitry' })
    answer = () => ok({ result })
    renderPage()
    await clickSendTest()
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(text))
    expect(trackEvent).not.toHaveBeenCalled()
  })

  it('a not-connected answer shows the server message and reads the settings again', async () => {
    const message = 'This channel is not connected. Connect it and try again.'
    current = settings({ available: true, connected: true, displayName: 'Dmitry' })
    answer = () => HttpResponse.json({ success: false, message, code: 400, errors: {} }, { status: 400 })
    renderPage()
    await screen.findByTestId('telegram-row')
    const reads = settingsReads
    await clickSendTest()
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(message))
    await waitFor(() => expect(settingsReads).toBe(reads + 1))
  })

  it('shows nothing and fires nothing when the answer comes after a session switch', async () => {
    setToken('tok1', 'u1')
    current = settings({ available: true, connected: true, displayName: 'Dmitry' })
    answer = () => {
      setToken('tok2', 'u2')
      return ok({ result: 'sent' })
    }
    renderPage()
    await clickSendTest()
    await waitFor(() => expect(tests).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 50))
    expect(toast.success).not.toHaveBeenCalled()
    expect(trackEvent).not.toHaveBeenCalled()
  })

  it('is disabled while a test is in flight', async () => {
    let release!: () => void
    current = settings({ available: true, connected: true, displayName: 'Dmitry' })
    answer = () => new Promise<Response>((resolve) => {
      release = () => resolve(ok({ result: 'sent' }))
    })
    renderPage()
    await clickSendTest()
    await waitFor(() => expect(tests).toHaveLength(1))
    expect(screen.getByRole('button', { name: 'Send test' })).toBeDisabled()
    release()
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith(sent))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send test' })).toBeEnabled())
  })
})

describe('the apps that may notify', () => {
  const ID1 = '0190c4c2-7a3b-7c8d-9e0f-000000000001'
  const ID2 = '0190c4c2-7a3b-7c8d-9e0f-000000000002'
  const base: AppDto = {
    id: ID1, name: 'Bills', description: '', logo: '', icon: 'apps', origin: 'https://app.test', page: '/embed',
    website: '', permissions: ['read', 'notifications'], granted: ['read', 'notifications'], launcherText: '', isGlobal: true,
    isInstalled: true, isApproved: true, approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false, offline: false, deletesData: false, approval: 'appr-1',
  }
  let apps: AppDto[]

  beforeEach(() => {
    window.econumoConfig = { APPS: true, MCP_URL: window.location.origin + '/mcp' }
    setToken('t1', 'u1')
    apps = []
    server.use(
      http.get('*/api/v1/apps/get-app-list', () => ok(apps)),
      http.get('*/api/v1/user/get-user-data', () => ok({ user: fixtureUser })),
      http.get('*/api/v1/oauth/get-identity-list', () => ok([])),
    )
  })

  afterEach(() => {
    removeToken()
  })

  it('apps that may notify are listed, each linking to its settings', async () => {
    apps = [
      base,
      { ...base, id: ID2, name: 'Notes', notificationSettings: { send: false, dot: false, status: false } },
      { ...base, id: '0190c4c2-7a3b-7c8d-9e0f-000000000003', name: 'Silent', permissions: ['read'], granted: ['read'] },
      { ...base, id: '0190c4c2-7a3b-7c8d-9e0f-000000000005', name: 'Withheld', approvedByOperator: true, granted: ['read'] },
      { ...base, id: '0190c4c2-7a3b-7c8d-9e0f-000000000004', name: 'Pending', isApproved: false },
    ]
    renderPage()
    expect(await screen.findByText('These apps may send you notifications. Open an app to change that.')).toBeInTheDocument()
    expect(screen.getByText('Apps')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Bills' })).toHaveAttribute('href', RouterPage.SETTINGS_APP(ID1))
    expect(screen.getByRole('link', { name: 'Notes' })).toHaveAttribute('href', RouterPage.SETTINGS_APP(ID2))
    expect(screen.queryByText('Silent')).not.toBeInTheDocument()
    expect(screen.queryByText('Pending')).not.toBeInTheDocument()
    // installed by the administrator without notifications, though its manifest asks
    expect(screen.queryByText('Withheld')).not.toBeInTheDocument()
    // below the channels
    const order = ['Channels', 'Apps'].map((text) => screen.getByText(text))
    expect(order[0].compareDocumentPosition(order[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('no apps block when no app may notify', async () => {
    apps = [{ ...base, permissions: ['read'], granted: ['read'] }, { ...base, id: ID2, isApproved: false }]
    const queryClient = renderPage()
    expect(await screen.findByText('Channels')).toBeInTheDocument()
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.apps)?.status).toBe('success'))
    expect(screen.queryByText('Apps')).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Bills' })).not.toBeInTheDocument()
  })

  it('no apps block when apps are unavailable', async () => {
    window.econumoConfig = {}
    apps = [base]
    const queryClient = renderPage()
    queryClient.setQueryData(queryKeys.apps, apps)
    expect(await screen.findByText('Channels')).toBeInTheDocument()
    expect(screen.queryByText('Apps')).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Bills' })).not.toBeInTheDocument()
  })

  it('an app name with a bidi override is rendered inside a bdi element as text', async () => {
    const name = '‮gnp.exe<b>x</b>'
    apps = [{ ...base, name }]
    renderPage()
    const link = await screen.findByRole('link', { name })
    const bdi = link.querySelector('bdi')
    expect(bdi).not.toBeNull()
    expect(bdi?.textContent).toBe(name)
    expect(link.querySelector('b')).toBeNull()
  })
})

describe('daily reminder', () => {
  type ReminderBody = { reminder?: boolean; reminderHour?: number }
  const reminderSwitch = { name: 'Daily reminder' }

  function withReminder(reminder: { enabled: boolean; hour: number; paused?: '' | 'readonly' | 'noAccount' }, range = { from: 9, to: 20 }): NotificationSettingsDto {
    return { ...settings(), range, reminder: { paused: '', ...reminder } }
  }

  function serveReminder(bodies: ReminderBody[]) {
    server.use(
      http.post('*/api/v1/notification/update-reminder', async ({ request }) => {
        const body = (await request.json()) as ReminderBody
        bodies.push(body)
        const prev = current.reminder!
        current = { ...current, reminder: { ...prev, enabled: body.reminder ?? prev.enabled, hour: body.reminderHour ?? prev.hour } }
        return ok(current)
      }),
    )
  }

  it('switching it on sends only reminder and fires ON with source settings', async () => {
    current = withReminder({ enabled: false, hour: 20 })
    const bodies: ReminderBody[] = []
    serveReminder(bodies)
    const user = userEvent.setup()
    renderPage()
    expect(screen.queryByRole('combobox', { name: 'Remind me after' })).not.toBeInTheDocument()
    const sw = await screen.findByRole('switch', reminderSwitch)
    expect(sw).toHaveAccessibleDescription('Only on days with no new transactions')
    await user.click(sw)
    await waitFor(() => expect(bodies).toEqual([{ reminder: true }]))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_ON, { source: 'settings' })
    expect(await screen.findByRole('combobox', { name: 'Remind me after' })).toHaveTextContent(formatHour(19))
  })

  it('switching it off fires OFF, and fires nothing when the answer did not flip it', async () => {
    current = withReminder({ enabled: true, hour: 20 })
    const bodies: ReminderBody[] = []
    serveReminder(bodies)
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('switch', reminderSwitch))
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_OFF, { source: 'settings' }))
    vi.mocked(trackEvent).mockClear()
    server.use(http.post('*/api/v1/notification/update-reminder', () => ok(current)))
    await user.click(screen.getByRole('switch', reminderSwitch))
    await waitFor(() => expect(screen.getByRole('switch', reminderSwitch)).not.toBeChecked())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_OFF, expect.anything())
  })

  it('an hour edit sends only reminderHour; an Inbox toggle sends no reminder fields', async () => {
    current = withReminder({ enabled: true, hour: 20 }, { from: 9, to: 20 })
    const bodies: ReminderBody[] = []
    serveReminder(bodies)
    const settingsBodies: Record<string, unknown>[] = []
    server.use(
      http.post('*/api/v1/notification/update-settings', async ({ request }) => {
        const body = (await request.json()) as UpdateNotificationSettingsDto
        settingsBodies.push(body as unknown as Record<string, unknown>)
        current = applied(current, body)
        return ok(current)
      }),
    )
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('combobox', { name: 'Remind me after' }))
    const options = (await screen.findAllByRole('option')).map((o) => o.textContent)
    expect(options).toEqual(Array.from({ length: 11 }, (_, i) => formatHour(9 + i)))
    await user.click(screen.getByRole('option', { name: formatHour(18) }))
    await waitFor(() => expect(bodies).toEqual([{ reminderHour: 18 }]))
    expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_HOUR)
    await user.click(screen.getByRole('switch', { name: 'Inbox' }))
    await waitFor(() => expect(settingsBodies).toHaveLength(1))
    expect(settingsBodies[0]).toEqual({ from: 9, to: 20, lowBalance: true, inbox: false })
    expect(bodies).toHaveLength(1)
  })

  it('fires the hour event only when the server\'s answer changes the hour', async () => {
    current = withReminder({ enabled: true, hour: 20 }, { from: 9, to: 21 })
    server.use(http.post('*/api/v1/notification/update-reminder', () => ok(current)))
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('combobox', { name: 'Remind me after' }))
    await user.click(screen.getByRole('option', { name: formatHour(18) }))
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Remind me after' })).toHaveTextContent(formatHour(20)))
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_HOUR)
  })

  it('shows the hour clamped into the range', async () => {
    current = withReminder({ enabled: true, hour: 22 }, { from: 9, to: 18 })
    renderPage()
    expect(await screen.findByRole('combobox', { name: 'Remind me after' })).toHaveTextContent(formatHour(17))
  })

  it('shows the paused line, keeps the switch usable, and warns when no channel is on', async () => {
    current = { ...withReminder({ enabled: true, hour: 20, paused: 'readonly' }), channels: [inboxChannel(false)] }
    renderPage()
    expect(await screen.findByText('The reminder is paused while your account is read-only.')).toBeInTheDocument()
    expect(screen.getByRole('switch', reminderSwitch)).toBeEnabled()
    expect(screen.getByText('No channel is on yet. Turn one on below to get this reminder.')).toBeInTheDocument()
  })

  it('shows the no-account paused line and no channel warning while the Inbox is on', async () => {
    current = withReminder({ enabled: true, hour: 20, paused: 'noAccount' })
    renderPage()
    expect(await screen.findByText('The reminder is paused until you have an account you can add transactions to.')).toBeInTheDocument()
    // read with the switch it qualifies
    expect(screen.getByRole('switch', reminderSwitch)).toHaveAccessibleDescription(expect.stringContaining('The reminder is paused until you have an account'))
    expect(screen.queryByText(/No channel is on yet/)).not.toBeInTheDocument()
  })

  it('disables its controls offline', async () => {
    current = withReminder({ enabled: true, hour: 20 })
    renderPage()
    await screen.findByRole('switch', reminderSwitch)
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    expect(screen.getByRole('switch', reminderSwitch)).toBeDisabled()
    expect(screen.getByRole('combobox', { name: 'Remind me after' })).toBeDisabled()
  })
})

it('shows no Push row inside the desktop window; the Inbox and Telegram rows stay', async () => {
  const ua = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)')
  try {
    current = settings({ available: true })
    current.channels.push({ provider: 'webpush', kind: 'device', available: true, publicKey: 'BKEY', devices: [] })
    renderPage()
    expect(await screen.findByTestId('telegram-row')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Inbox' })).toBeInTheDocument()
    expect(screen.queryByTestId('push-row')).not.toBeInTheDocument()
  } finally {
    ua.mockRestore()
  }
})
