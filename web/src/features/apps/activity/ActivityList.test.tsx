import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { AppActivityItemDto, AppActivityListDto } from '@/api/dto/apps'
import { ActivityList } from './ActivityList'
import type { useAppActivity } from './queries'

type Query = ReturnType<typeof useAppActivity>

const APP = 'e1000000-0000-0000-0000-000000000003'
const ACCOUNT = 'a1000000-0000-0000-0000-000000000001'

function write(over: Partial<Extract<AppActivityItemDto, { type: 'write' }>> = {}): AppActivityItemDto {
  return {
    type: 'write', clientId: APP, appName: 'Notes', source: 'app', subject: 'transaction', verb: 'added', day: '2026-12-08',
    at: '2026-12-08 10:05:00', outcome: 'ok', count: 1, counts: null, link: null, ...over,
  }
}

function reads(over: Partial<Extract<AppActivityItemDto, { type: 'reads' }>> = {}): AppActivityItemDto {
  return {
    type: 'reads', clientId: APP, appName: 'Notes', source: 'app', subject: 'transaction', verb: 'read', day: '2026-12-08',
    at: '2026-12-08 09:30:00', outcome: null, count: 14, counts: { ok: 12, refused: 1, failed: 1 }, link: null, ...over,
  }
}

function page(items: AppActivityItemDto[], nextCursor: string | null = null): AppActivityListDto {
  return { items, apps: [{ id: APP, name: 'Notes', source: 'app' }], timezone: 'UTC', nextCursor }
}

function query(over: Partial<Query> & { pages?: AppActivityListDto[] } = {}): Query {
  const { pages, ...rest } = over
  return {
    data: pages ? { pages, pageParams: pages.map(() => undefined) } : undefined,
    error: null,
    isError: false,
    isLoading: false,
    isFetching: false,
    isFetchNextPageError: false,
    isFetchingNextPage: false,
    hasNextPage: false,
    refetch: vi.fn(),
    fetchNextPage: vi.fn(),
    ...rest,
  } as unknown as Query
}

function refusal(messageCode?: string, status = 400): AxiosError {
  const response = {
    status, statusText: '', headers: {}, config: { headers: new AxiosHeaders() },
    data: { success: false, message: 'Translated', code: status, errors: {}, messageCode },
  } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function renderList(q: Query) {
  return render(
    <MemoryRouter>
      <ActivityList query={q} />
    </MemoryRouter>,
  )
}

beforeEach(() => {
  onlineManager.setOnline(true)
})

afterEach(() => {
  onlineManager.setOnline(true)
})

it('lists a write as "Transaction: added" with the app name and time', () => {
  renderList(query({ pages: [page([write({ appName: '<b>Notes</b>' })])] }))
  expect(screen.getByText('Transaction: added')).toBeInTheDocument()
  expect(screen.getByText('<b>Notes</b>')).toBeInTheDocument()
  expect(document.querySelector('b')).toBeNull()
  expect(screen.getByText('· 10:05')).toBeInTheDocument()
})

it('an entry standing for repeats shows their number and keeps its outcome', () => {
  renderList(query({ pages: [page([write({ outcome: 'refused', count: 3 })])] }))
  const row = screen.getByRole('listitem')
  expect(within(row).getByText('Transactions: added 3 times')).toBeInTheDocument()
  expect(within(row).getByText('Refused')).toBeInTheDocument()
  expect(within(row).getByText('· 10:05')).toBeInTheDocument()
})

it('takes the time as sent, with no browser zone conversion', () => {
  // 02:30 does not exist in many zones on a spring-forward day; the wire value is shown as is.
  renderList(query({ pages: [page([write({ day: '2026-03-29', at: '2026-03-29 02:30:00' })])] }))
  expect(screen.getByText('· 02:30')).toBeInTheDocument()
})

it('shows the outcome only when it is not ok', () => {
  renderList(query({ pages: [page([write(), write({ verb: 'deleted', outcome: 'refused' }), write({ verb: 'changed', outcome: 'failed' })])] }))
  const rows = screen.getAllByRole('listitem')
  expect(within(rows[0]).queryByText('Refused')).toBeNull()
  expect(within(rows[0]).queryByText('Failed')).toBeNull()
  expect(within(rows[1]).getByText('Refused')).toBeInTheDocument()
  expect(within(rows[2]).getByText('Failed')).toBeInTheDocument()
})

it('links an account entry and leaves an unlinked one as plain text', () => {
  const newer = write({ subject: 'budget', link: { type: 'budget', id: ACCOUNT } as unknown as { type: 'account'; id: string } })
  renderList(query({ pages: [page([write({ subject: 'account', link: { type: 'account', id: ACCOUNT } }), write(), newer])] }))
  const links = screen.getAllByRole('link')
  expect(links).toHaveLength(1)
  expect(links[0]).toHaveAttribute('href', `/account/${ACCOUNT}`)
  expect(links[0]).toHaveTextContent('Account: added')
  expect(screen.getByText('Transaction: added').closest('a')).toBeNull()
  expect(screen.getByText('Budget: added').closest('a')).toBeNull()
})

it('shows a read summary with counts per outcome', () => {
  renderList(query({ pages: [page([reads(), reads({ subject: 'account', count: 3, counts: { ok: 3, refused: 0, failed: 0 } })])] }))
  const rows = screen.getAllByRole('listitem')
  expect(within(rows[0]).getByText('Transactions: read 14 times')).toBeInTheDocument()
  expect(within(rows[0]).getByText('· last at 09:30')).toBeInTheDocument()
  expect(within(rows[0]).getByText('Refused: 1 · Failed: 1')).toBeInTheDocument()
  expect(within(rows[1]).getByText('Accounts: read 3 times')).toBeInTheDocument()
  expect(within(rows[1]).queryByText(/Refused|Failed/)).toBeNull()
})

it('a denial does not repeat Refused under "Request: denied"', () => {
  renderList(query({ pages: [page([
    write({ subject: 'request', verb: 'denied', outcome: 'refused' }),
    write({ subject: 'transaction', verb: 'added', outcome: 'refused' }),
  ])] }))
  const rows = screen.getAllByRole('listitem')
  expect(within(rows[0]).getByText('Request: denied')).toBeInTheDocument()
  expect(within(rows[0]).queryByText(/Refused/)).toBeNull()
  expect(within(rows[1]).getByText('Refused')).toBeInTheDocument()
})

it('a summary of denials all refused shows no Refused count; a partial one, a named read and Failed still show', () => {
  renderList(query({ pages: [page([
    reads({ subject: 'request', verb: 'denied', count: 6, counts: { ok: 0, refused: 6, failed: 0 } }),
    reads({ subject: 'request', verb: 'denied', count: 7, counts: { ok: 0, refused: 6, failed: 1 } }),
    reads({ count: 6, counts: { ok: 2, refused: 4, failed: 0 } }),
    reads({ subject: 'budget', count: 3, counts: { ok: 0, refused: 3, failed: 0 } }),
  ])] }))
  const rows = screen.getAllByRole('listitem')
  expect(within(rows[0]).getByText('Requests: denied 6 times')).toBeInTheDocument()
  expect(within(rows[0]).queryByText(/Refused|Failed/)).toBeNull()
  expect(within(rows[1]).getByText('Refused: 6 · Failed: 1')).toBeInTheDocument()
  expect(within(rows[2]).getByText('Refused: 4')).toBeInTheDocument()
  // A named read refused every time keeps its only refusal marker.
  expect(within(rows[3]).getByText('Budgets: read 3 times')).toBeInTheDocument()
  expect(within(rows[3]).getByText('Refused: 3')).toBeInTheDocument()
})

it('groups entries under day headings', () => {
  renderList(query({
    pages: [
      page([write(), write({ verb: 'changed' })], 'c1'),
      page([write({ verb: 'deleted' }), write({ day: '2026-12-07', at: '2026-12-07 23:59:00' })]),
    ],
  }))
  const headings = screen.getAllByRole('heading', { level: 2 })
  expect(headings.map((h) => h.textContent)).toEqual(['8th December 2026', '7th December 2026'])
  const [today, yesterday] = screen.getAllByRole('list')
  expect(within(today).getAllByRole('listitem')).toHaveLength(3)
  expect(within(yesterday).getAllByRole('listitem')).toHaveLength(1)
})

describe('states', () => {
  it('empty', () => {
    renderList(query({ pages: [page([])] }))
    expect(screen.getByText('No activity yet.')).toBeInTheDocument()
  })

  it('loading', () => {
    renderList(query({ isLoading: true, isFetching: true }))
    expect(screen.getByText('Loading your data')).toBeInTheDocument()
  })

  it('nothing while the query is disabled', () => {
    const { container } = renderList(query())
    expect(container).toBeEmptyDOMElement()
  })

  it('offline', () => {
    onlineManager.setOnline(false)
    renderList(query({ isLoading: true }))
    expect(screen.getByTestId('offline-unavailable')).toBeInTheDocument()
    expect(screen.queryByText('Loading your data')).toBeNull()
  })

  it('first-load error with Try again', async () => {
    const q = query({ isError: true, error: new Error('down') })
    renderList(q)
    expect(screen.getByText("Activity couldn't be loaded.")).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(q.refetch).toHaveBeenCalledTimes(1)
  })

  it('a refused first page is a first-load error, not a restart', () => {
    renderList(query({ isError: true, error: refusal('authserver.activity_cursor_invalid') }))
    expect(screen.getByText("Activity couldn't be loaded.")).toBeInTheDocument()
  })

  it('paging error with Try again under the list', async () => {
    const q = query({ pages: [page([write()], 'c1')], isError: true, error: refusal(undefined, 500), isFetchNextPageError: true, hasNextPage: true })
    renderList(q)
    expect(screen.getByText('Transaction: added')).toBeInTheDocument()
    expect(screen.getByText("More activity couldn't be loaded.")).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(q.fetchNextPage).toHaveBeenCalledTimes(1)
  })

  it('a refused next page shows loading while the list starts over, not a paging error', () => {
    renderList(query({ pages: [page([write()], 'c1')], isError: true, error: refusal('authserver.activity_cursor_invalid'), isFetchNextPageError: true, hasNextPage: true }))
    expect(screen.getByText('Loading your data')).toBeInTheDocument()
    expect(screen.queryByText("More activity couldn't be loaded.")).toBeNull()
    expect(screen.queryByText('Transaction: added')).toBeNull()
  })

  it('Show more fetches the next page', async () => {
    const q = query({ pages: [page([write()], 'c1')], hasNextPage: true })
    renderList(q)
    await userEvent.click(screen.getByRole('button', { name: 'Show more' }))
    expect(q.fetchNextPage).toHaveBeenCalledTimes(1)
  })
})

it('shows the offline state, not cached entries, after going offline', () => {
  renderList(query({ pages: [page([write()])] }))
  expect(screen.getByText('Transaction: added')).toBeInTheDocument()
  act(() => onlineManager.setOnline(false))
  expect(screen.getByTestId('offline-unavailable')).toBeInTheDocument()
  expect(screen.queryByText('Transaction: added')).toBeNull()
})

