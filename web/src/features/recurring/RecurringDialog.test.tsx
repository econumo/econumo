import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureCategories, fixtureFolders, fixtureLabels, fixturePayees, fixtureTags } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { formatDateTime, formatShortDay } from '@/lib/datetime'
import { useUiStore } from '@/app/uiStore'
import type { RecurringDto } from '@/api/dto/recurring'
import { RecurringDialog } from './RecurringDialog'

function mockMatchMedia() {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

function renderDialog() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  // In the real app the dialog only becomes reachable once the app shell has
  // finished its initial load, so accounts/categories/etc. are already cached
  // by the time RecurringDialog mounts — prime the cache here to match.
  queryClient.setQueryData(queryKeys.accounts, fixtureAccounts)
  queryClient.setQueryData(queryKeys.folders, fixtureFolders)
  queryClient.setQueryData(queryKeys.categories, fixtureCategories)
  queryClient.setQueryData(queryKeys.payees, fixturePayees)
  queryClient.setQueryData(queryKeys.tags, fixtureTags)
  queryClient.setQueryData(queryKeys.labels, fixtureLabels)
  const router = createMemoryRouter([{ path: '/', element: <RecurringDialog /> }], { initialEntries: ['/'] })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return queryClient
}

// a year out, so the "future" assumptions this fixture relies on never age into failures
const futurePaymentAt = formatDateTime(new Date(Date.now() + 365 * 24 * 3600 * 1000))

const wireRecurringAsDto = {
  id: 'r1', ownerUserId: 'u1', type: 'expense', accountId: 'a1', accountRecipientId: null,
  amount: 50.5, categoryId: 'cat-food', payeeId: null, tagId: null, description: 'rent',
  schedule: 'weekly', nextPaymentAt: futurePaymentAt,
} as unknown as RecurringDto

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  server.use(...coreHandlers())
  mockMatchMedia()
  useUiStore.setState({ recurringModal: null })
})

it('creates a template', async () => {
  server.use(
    http.post('*/api/v1/recurring/create-recurring-transaction', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { ...body, ownerUserId: 'u1', amount: String(body.amount) } } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({})
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  await user.type(await screen.findByLabelText('Amount'), '10')
  await user.click(screen.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByText('Food'))
  await user.click(screen.getByRole('button', { name: 'Add' }))

  await waitFor(() => expect(useUiStore.getState().recurringModal).toBeNull())
})

it('edit mode prefills the amount and schedule, under the mode-less header', async () => {
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  // one header for both modes; the footer button carries Add vs Update
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  expect(screen.getByRole('button', { name: 'Update' })).toBeInTheDocument()
  expect(screen.getByLabelText('Amount')).toHaveValue('50.5')
  expect(screen.getByRole('combobox', { name: 'Repeats' })).toHaveTextContent('Weekly')
})

it('editing offers a hidden-folder account only to a search of three characters', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await screen.findByRole('option', { name: /Bank/ })
  expect(screen.queryByRole('option', { name: /Under the mattress/ })).not.toBeInTheDocument()

  await user.keyboard('und')
  expect(await screen.findByRole('option', { name: /Under the mattress.*Hidden folder/ })).toBeInTheDocument()
})

it('disables an account the user can only read', async () => {
  const user = userEvent.setup()
  const queryClient = renderDialog()
  const partner = { id: 'u2', avatar: 'pets:sky', name: 'Partner' }
  const owner = fixtureAccounts[0].owner
  queryClient.setQueryData(queryKeys.accounts, [
    ...fixtureAccounts,
    { ...fixtureAccounts[1], id: 'a-ro', name: 'Partner cash', owner: partner, sharedAccess: [{ user: owner, role: 'guest', isAccepted: 1 }] },
  ])
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  await user.click(screen.getByRole('combobox', { name: 'account' }))
  await waitFor(() => expect(screen.getByRole('option', { name: /Bank/ })).not.toHaveAttribute('aria-disabled', 'true'))
  expect(screen.getByRole('option', { name: /Partner cash/ })).toHaveAttribute('aria-disabled', 'true')
})

it('a template already on a hidden-folder account keeps it, marked', async () => {
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, accountId: 'a-hidden' } })
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  expect(screen.getByRole<HTMLInputElement>('combobox', { name: 'account' }).value).toContain('Under the mattress')
  expect(screen.getByRole('img', { name: 'Hidden folder' })).toBeInTheDocument()
})

it('the next payment is the header date chip, not a separate row', async () => {
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  // same control as the add-transaction dialog: a chip plus a back-a-day arrow
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent(wireRecurringAsDto.nextPaymentAt.slice(0, 10))
  expect(screen.getByRole('button', { name: 'previous day' })).toBeInTheDocument()
  expect(screen.queryByLabelText('Next payment')).toBeNull()
})

it('the back-a-day arrow moves the next payment date', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  const chip = await screen.findByRole('button', { name: 'date' })
  const before = chip.textContent
  await user.click(screen.getByRole('button', { name: 'previous day' }))
  await waitFor(() => expect(screen.getByRole('button', { name: 'date' }).textContent).not.toBe(before))
})

it('the calendar opens at the planned month, not today', async () => {
  const user = userEvent.setup()
  const year = new Date().getFullYear() + 2
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, nextPaymentAt: `${year}-08-20 00:00:00` } })
  await user.click(await screen.findByRole('button', { name: 'date' }))
  expect(screen.getByRole('combobox', { name: 'Choose the Year' })).toHaveValue(String(year))
  expect(screen.getByRole('combobox', { name: 'Choose the Month' })).toHaveValue('7')
  await user.click(screen.getByRole('button', { name: new RegExp(`August 25th, ${year}`) }))
  expect(screen.getByRole('button', { name: 'date' })).toHaveTextContent(`${year}-08-25`)
})

it('tags render as the transaction dialog pill row, toggling the template tag', async () => {
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  // a pill (role=checkbox), not an option in a select
  const pill = await screen.findByRole('checkbox', { name: /^vacation\b/ })
  expect(pill).toHaveAttribute('aria-checked', 'false')
  await user.click(pill)
  expect(await screen.findByRole('checkbox', { name: /^vacation\b/ })).toHaveAttribute('aria-checked', 'true')
  await user.click(pill)
  expect(await screen.findByRole('checkbox', { name: /^vacation\b/ })).toHaveAttribute('aria-checked', 'false')
})

it('Repeats is the only row the add-transaction dialog does not have', async () => {
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  const labels = Array.from(document.querySelectorAll('form label')).map((el) => el.textContent)
  expect(labels).toContain('Repeats')
  expect(labels).not.toContain('Next payment')
})

it('editing a template round-trips its labels and toggles them independently of the tag', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/recurring/update-recurring-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurringAsDto, amount: '50.5' } } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, labelIds: ['label1'] } })
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  // update-recurring-transaction REPLACES the label set: the attached one has
  // to come back on the wire or the save silently detaches it
  const label = await screen.findByRole('checkbox', { name: /^health\b/ })
  expect(label).toHaveAttribute('aria-checked', 'true')
  await user.click(screen.getByRole('checkbox', { name: /^vacation\b/ }))
  await user.click(screen.getByRole('button', { name: 'Update' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.labelIds).toEqual(['label1'])
  expect(body!.tagId).toBe('tag1')
})

it('a transfer template posts an empty label set', async () => {
  let body: Record<string, unknown> | undefined
  server.use(
    http.post('*/api/v1/recurring/update-recurring-transaction', async ({ request }) => {
      body = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurringAsDto, amount: '50.5' } } })
    }),
  )
  const user = userEvent.setup()
  renderDialog()
  useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, labelIds: ['label1'] } })
  await screen.findByRole('heading', { name: 'Recurring transaction' })

  await user.click(screen.getByRole('radio', { name: 'Transfer' }))
  await user.click(screen.getByRole('combobox', { name: 'to account' }))
  await user.click(await screen.findByText(/Bank/))
  await user.click(screen.getByRole('button', { name: 'Update' }))

  await waitFor(() => expect(body).toBeDefined())
  expect(body!.labelIds).toEqual([])
})

describe('Ends on', () => {
  const year = new Date().getFullYear() + 2
  const endsAt = `${year}-03-15 00:00:00`

  function captureUpdate() {
    const bodies: Record<string, unknown>[] = []
    server.use(
      http.post('*/api/v1/recurring/update-recurring-transaction', async ({ request }) => {
        const body = (await request.json()) as Record<string, unknown>
        bodies.push(body)
        return HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurringAsDto, ...body, amount: '50.5' } } })
      }),
    )
    return bodies
  }

  it('an untouched edit sends the stored end date back', async () => {
    const bodies = captureUpdate()
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, endsAt } })
    expect(await screen.findByRole('button', { name: 'Ends on' })).toHaveTextContent(formatShortDay(endsAt, 'en'))
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0].endsAt).toBe(endsAt)
  })

  it('a date picked in the calendar is sent as a day', async () => {
    const bodies = captureUpdate()
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, endsAt } })
    await user.click(await screen.findByRole('button', { name: 'Ends on' }))
    await user.click(screen.getByRole('button', { name: new RegExp(`March 20th, ${year}`) }))
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0].endsAt).toBe(`${year}-03-20 00:00:00`)
  })

  it('clearing the field sends endsAt: null', async () => {
    const bodies = captureUpdate()
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openRecurringModal({ recurring: { ...wireRecurringAsDto, endsAt } })
    await user.click(await screen.findByRole('button', { name: 'Clear end date' }))
    expect(screen.getByRole('button', { name: 'Ends on' })).toHaveTextContent('Never')
    expect(screen.queryByRole('button', { name: 'Clear end date' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toHaveProperty('endsAt', null)
  })

  it('a template without an end date reads "Never" and sends null', async () => {
    const bodies = captureUpdate()
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
    expect(await screen.findByRole('button', { name: 'Ends on' })).toHaveTextContent('Never')
    await user.click(screen.getByRole('button', { name: 'Update' }))
    await waitFor(() => expect(bodies).toHaveLength(1))
    expect(bodies[0]).toHaveProperty('endsAt', null)
  })

  it('shows the server refusal of the end date on the field', async () => {
    server.use(
      http.post('*/api/v1/recurring/create-recurring-transaction', () =>
        HttpResponse.json(
          { success: false, message: 'Validation failed', code: 400, errors: { endsAt: ['The end date must be on or after the next payment.'] } },
          { status: 400 },
        )),
    )
    const user = userEvent.setup()
    renderDialog()
    useUiStore.getState().openRecurringModal({})
    await user.type(await screen.findByLabelText('Amount'), '10')
    await user.click(screen.getByRole('button', { name: 'Add' }))
    expect(await screen.findByText('The end date must be on or after the next payment.')).toBeInTheDocument()
    expect(useUiStore.getState().recurringModal).not.toBeNull()
  })
})

it('editing offers Complete or Uncomplete; creating offers neither', async () => {
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.recurring, [{ ...wireRecurringAsDto, endsAt: null, completedAt: '2026-06-02 01:00:00' }])
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  await screen.findByRole('heading', { name: 'Recurring transaction' })
  expect(await screen.findByTestId('recurring-status-action')).toHaveTextContent('Uncomplete')

  act(() => useUiStore.setState({ recurringModal: null }))
  act(() => useUiStore.getState().openRecurringModal({}))
  await screen.findByRole('button', { name: 'Add' })
  expect(screen.queryByTestId('recurring-status-action')).toBeNull()
})

it('Complete now asks first, then completes the series and closes the dialog', async () => {
  let completedId: string | null = null
  server.use(http.post('*/api/v1/recurring/complete-recurring-transaction', async ({ request }) => {
    completedId = ((await request.json()) as { id: string }).id
    return HttpResponse.json({ success: true, message: '', data: { item: { ...wireRecurringAsDto, completedAt: '2026-11-29 10:00:00' } } })
  }))
  const user = userEvent.setup()
  const queryClient = renderDialog()
  queryClient.setQueryData(queryKeys.recurring, [{ ...wireRecurringAsDto, endsAt: null, completedAt: null }])
  useUiStore.getState().openRecurringModal({ recurring: wireRecurringAsDto })
  const action = await screen.findByTestId('recurring-status-action')
  expect(action).toHaveTextContent('Complete now')
  await user.click(action)
  expect(completedId).toBeNull()
  await user.click(await screen.findByRole('button', { name: 'Complete' }))
  await waitFor(() => expect(completedId).toBe('r1'))
  await waitFor(() => expect(useUiStore.getState().recurringModal).toBeNull())
})
