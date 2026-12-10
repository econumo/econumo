import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { useUiStore } from '@/app/uiStore'
import { METRICS, trackEvent } from '@/lib/metrics'
import { ReminderSection } from './ReminderSection'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const reminder = { id: 'r1', date: '2026-12-10', expiresAt: '2099-01-01 00:00:00' }

function renderCard() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(<QueryClientProvider client={queryClient}><ReminderSection reminder={reminder} /></QueryClientProvider>)
}

beforeEach(() => {
  onlineManager.setOnline(true)
  useUiStore.setState({ transactionModal: null })
  vi.mocked(trackEvent).mockClear()
})
afterEach(() => onlineManager.setOnline(true))

it('says what to do and offers both actions', () => {
  renderCard()
  expect(screen.getByText('Anything to log today?')).toBeInTheDocument()
  expect(screen.getByText("You haven't added any spending today. It takes a minute.")).toBeInTheDocument()
})

it('Add transaction opens the form, also offline, and counts the open', async () => {
  onlineManager.setOnline(false)
  renderCard()
  await userEvent.click(screen.getByRole('button', { name: 'Add transaction' }))
  expect(useUiStore.getState().transactionModal).toEqual({})
  expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'inbox' })
})

it('Dismiss for today dismisses the reminder by its id', async () => {
  const ids: unknown[] = []
  server.use(http.post('*/api/v1/notification/dismiss-notification', async ({ request }) => {
    ids.push(await request.json())
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  renderCard()
  await userEvent.click(screen.getByRole('button', { name: 'Dismiss for today' }))
  await waitFor(() => expect(ids).toEqual([{ id: 'r1' }]))
})

it('Dismiss for today is disabled offline', () => {
  onlineManager.setOnline(false)
  renderCard()
  expect(screen.getByRole('button', { name: 'Dismiss for today' })).toBeDisabled()
})
