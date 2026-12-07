import { useState } from 'react'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { readMultipart, server } from '@/test/msw'
import { api } from '@/api/client'
import { coreHandlers, fixtureAccounts, fixtureUser } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cancelAiRefresh } from '@/features/onboarding/finishImport'
import { ImportResultDialog } from '@/features/transactions/ImportResultDialog'
import { ImportWizard, type RetryFailedChunks } from '../ImportWizard'
import type { ImportResult } from '../upload'
import type { ClassifyRowResultDto, ClassifyRowsRequestDto, ClassifyRowsResultDto } from '@/api/dto/imports'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const csv = (text: string, name = 'statement.csv') => new File([text], name, { type: 'text/csv' })

// The chunk files as handed to the HTTP client, in send order. Node 26's fetch sends a jsdom File
// as an empty multipart part, so a handler cannot read the rows off the wire.
function captureUploads(): File[] {
  const files: File[] = []
  const post = api.post.bind(api)
  const spy = vi.spyOn(api, 'post').mockImplementation((url: string, body?: unknown, config?: Parameters<typeof api.post>[2]) => {
    if (body instanceof FormData) files.push(body.get('file') as File)
    return post(url, body, config)
  })
  onTestFinished(() => spy.mockRestore())
  return files
}

const GOOD_DATES = ['2026-01-02', '2026-01-03', '2026-01-04', '2026-01-05', '2026-01-06', '2026-01-07', '2026-01-08', '2026-01-09']
// row 4 of the file (the third transaction) has no readable date, row 7 no amount
const PROBLEMS =
  'Date,Amount,Details\n' +
  '2026-01-02,-5.50,Coffee\n' +
  '2026-01-03,-3.00,Tea\n' +
  'someday,-2.00,Cake\n' +
  '2026-01-04,10.00,Refund\n' +
  '2026-01-05,-1.00,Gum\n' +
  '2026-01-06,,Nothing\n' +
  '2026-01-07,-4.00,Bus\n' +
  '2026-01-08,-6.00,Lunch\n' +
  '2026-01-09,-7.00,Dinner\n'

// The wizard with the result screen behind it, wired as Settings → Data wires them.
function Harness({ file }: { file: File }) {
  const [result, setResult] = useState<ImportResult | null>(null)
  const [retry, setRetry] = useState<RetryFailedChunks | null>(null)
  const [open, setOpen] = useState(true)
  return (
    <>
      <ImportWizard
        open={open}
        initialFile={file}
        onClose={() => setOpen(false)}
        onComplete={(r, again) => {
          setResult(r)
          setRetry(() => again ?? null)
        }}
      />
      <ImportResultDialog
        open={result !== null}
        result={result}
        onClose={() => setResult(null)}
        onRetry={retry ? async () => setResult(await retry()) : undefined}
      />
    </>
  )
}

// The wizard assigns no column of a bank statement itself; these tests take the AI's reading of
// the headers they use. Pass null to keep a handler the test set up itself.
const HEADER_ROLES: Record<string, string> = { Date: 'date', Datum: 'date', Amount: 'amount', Betrag: 'amount', Details: 'description', Text: 'description' }
const headerRoles = (text: string) =>
  Object.fromEntries(text.split('\n')[0].split(/[,;]/).flatMap((h) => (HEADER_ROLES[h] ? [[HEADER_ROLES[h], h]] : [])))

function renderWizard(text: string, roles: Record<string, string> | null = headerRoles(text)) {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  if (roles !== null) server.use(http.get('*/api/v1/transaction/suggest-import-columns', () => ok({ roles })))
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <Harness file={csv(text)} />
    </QueryClientProvider>,
  )
}

async function openCheck(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByRole('heading', { name: /Which account|Here is what/ })
  const name = screen.queryByLabelText('Account name')
  if (name) await user.type(name, 'statement')
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  const heading = await screen.findByRole('heading', { name: "Here is what will be added" })
  // Import waits for the rules' answer
  await waitFor(() => expect(screen.queryByText(/^Finding categories and payees/)).not.toBeInTheDocument())
  return heading
}

const importButton = () => screen.getByRole('button', { name: /^Import \d+ transactions?$/ })

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(...coreHandlers({ accounts: [] }))
  vi.mocked(trackEvent).mockClear()
})

afterEach(() => {
  cancelAiRefresh()
  onlineManager.setOnline(true)
})

const listItems = () => within(screen.getByRole('list', { name: 'Transactions to add' })).getAllByRole('listitem')
const problemRow = (text: string) => listItems().find((li) => li.textContent?.includes(text)) as HTMLElement

it('the list shows each transaction the way it will be imported, read with a decimal comma', async () => {
  renderWizard('Datum;Betrag;Text\n2026-01-02;-4,50;Kaffee\n2026-01-03;100,00;Lohn\n')
  const user = userEvent.setup()
  await openCheck(user)
  const amount = screen.getByRole('button', { name: /^−4\.50/ })
  expect(amount).not.toHaveClass('text-income')
  expect(screen.getByRole('button', { name: /^\+100\.00/ })).toHaveClass('text-income')
  expect(screen.getByRole('button', { name: 'Kaffee' }).closest('li')).toHaveAttribute('title', '2026-01-02;-4,50;Kaffee')
  expect(screen.getByRole('button', { name: 'Jan 2, 2026' })).toHaveTextContent('Jan 2')
  expect(screen.getByText('Transactions').nextSibling).toHaveTextContent('2')
  expect(screen.queryByText('Money in')).not.toBeInTheDocument()
  expect(screen.queryByText('Money out')).not.toBeInTheDocument()
  expect(screen.getByText('Jan 2, 2026 to Jan 3, 2026')).toBeInTheDocument()
  expect(importButton()).toHaveTextContent('Import 2 transactions')
})

it('a row shows only the names that will land on it, and a row with too many labels is left out', async () => {
  const many = Array.from({ length: 51 }, (_, i) => 'x' + i).join(';')
  // the values alone do not say which parts are tags, so they come from the AI's reading of the headers
  server.use(http.get('*/api/v1/transaction/suggest-import-columns', () => ok({ roles: { date: 'Date', amount: 'Amount', description: 'Details', tag: 'tag', labels: 'labels' } })))
  renderWizard('Date,Amount,Details,tag,labels\n2026-01-02,-4.50,Kaffee,health,vacation;Fun\n2026-01-03,-1.00,Tee,,' + many + '\n', null)
  const user = userEvent.setup()
  await openCheck(user)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Kaffee' }).closest('li')).toHaveTextContent(/Kaffee\s*Fun/))
  // "health" is a label and "vacation" a tag already: both are left out of the row
  expect(screen.getByRole('button', { name: 'Kaffee' }).closest('li')).toHaveTextContent(/Kaffee\s*Fun/)
  expect(screen.getByRole('button', { name: 'Kaffee' }).closest('li')).not.toHaveTextContent(/health|vacation/)
  expect(problemRow('Tee')).toHaveTextContent('More than 50 labels')
  expect(within(problemRow('Tee')).queryByRole('button', { name: 'Skip this row' })).not.toBeInTheDocument()
  expect(importButton()).toHaveTextContent('Import 1 transaction')
})

it('rows that will be left out follow the transactions in file order, with the reason and the line from the file', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  expect(screen.getByText('2 will be skipped (No readable date: 1, No readable amount: 1)')).toBeInTheDocument()
  const items = listItems()
  expect(items).toHaveLength(9)
  expect(items[7]).toHaveTextContent('Row 4: Cake')
  expect(within(items[7]).getByText('No readable date')).toBeInTheDocument()
  expect(within(items[7]).getByText('someday,-2.00,Cake')).toBeInTheDocument()
  expect(items[8]).toHaveTextContent('Row 7: Nothing')
  expect(within(items[8]).getByText('No readable amount')).toBeInTheDocument()
})

it('the list shows the newest first, a day in file order, and the upload keeps the file order', async () => {
  const uploads = captureUploads()
  const posted: string[] = []
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => ok({ item: { id: ((await request.json()) as { id: string }).id } })),
    http.post('*/api/v1/transaction/import-transaction-list', async () => {
      posted.push(await uploads[posted.length].text())
      return ok({ imported: 5, skipped: 0, errors: {} })
    }),
  )
  renderWizard('Date,Amount,Details\n2026-01-05,-1.00,Card fee\n2026-01-02,-2.00,Grocer\n2026-01-09,-3.00,Payment A\n2026-01-05,-4.00,Taxi\n2026-01-09,-5.00,Payment B\n')
  const user = userEvent.setup()
  await openCheck(user)
  const order = listItems().map((li) => within(li).getAllByRole('button')[1].textContent)
  expect(order).toEqual(['Payment A', 'Payment B', 'Card fee', 'Taxi', 'Grocer'])
  await user.click(importButton())
  await waitFor(() => expect(posted).toHaveLength(1))
  const sent = posted[0].trim().split('\n').slice(1).map((line) => ['Card fee', 'Grocer', 'Payment A', 'Taxi', 'Payment B'].find((d) => line.includes(d)))
  expect(sent).toEqual(['Card fee', 'Grocer', 'Payment A', 'Taxi', 'Payment B'])
})

it('a long file shows its first rows and every row that will be left out; the rest on request', async () => {
  const good = Array.from({ length: 150 }, (_, i) => `${GOOD_DATES[i % GOOD_DATES.length]},-1.00,Row${i}`)
  renderWizard('Date,Amount,Details\n' + good.join('\n') + '\nsomeday,-2.00,Late\n')
  const user = userEvent.setup()
  await openCheck(user)
  expect(listItems()).toHaveLength(101)
  expect(problemRow('Late')).toHaveTextContent('No readable date')
  await user.click(screen.getByRole('button', { name: 'Show 50 more rows' }))
  expect(listItems()).toHaveLength(151)
})

it('typing a date on a row without one brings it into the import', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  expect(importButton()).toHaveTextContent('Import 7 transactions')
  fireEvent.change(screen.getByLabelText('Date for this row'), { target: { value: '2026-01-03' } })
  expect(importButton()).toHaveTextContent('Import 8 transactions')
  expect(screen.getByRole('button', { name: 'Cake' })).toBeInTheDocument()
})

it('typing an amount on a row without one brings it into the import', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  const input = screen.getByLabelText('Amount for this row')
  await user.type(input, 'abc')
  expect(screen.getByText("Can't read this amount")).toBeInTheDocument()
  await user.type(input, '{Enter}')
  expect(importButton()).toHaveTextContent('Import 7 transactions')
  await user.clear(input)
  // read like the file's amounts: a point for decimals, commas group thousands
  await user.type(input, '-1,234.50{Enter}')
  expect(importButton()).toHaveTextContent('Import 8 transactions')
  expect(screen.getByRole('button', { name: /^−1,234\.50/ })).toBeInTheDocument()
})

it('Skip this row keeps the row out, and Don’t skip offers it again', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(within(problemRow('Cake')).getByRole('button', { name: 'Skip this row' }))
  expect(within(problemRow('Cake')).getByText('Skipped by you')).toBeInTheDocument()
  expect(importButton()).toHaveTextContent('Import 7 transactions')
  await user.click(within(problemRow('Cake')).getByRole('button', { name: "Don't skip" }))
  expect(screen.getByLabelText('Date for this row')).toBeInTheDocument()
})

it('Something looks wrong? goes back to the Date step', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(screen.getByRole('button', { name: 'Something looks wrong?' }))
  expect(await screen.findByRole('heading', { name: 'When did each payment happen?' })).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_LOOKS_WRONG)
})

it('a value in the list opens its step', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(screen.getByRole('button', { name: /^−5\.50/ }))
  expect(await screen.findByRole('heading', { name: 'How much was each payment?' })).toBeInTheDocument()
})

it('importing into a new account creates it once, then imports into it', async () => {
  const created: { id: string; name: string }[] = []
  const posted: { accountId: string | undefined; file: string }[] = []
  const uploads = captureUploads()
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      const body = (await request.json()) as { id: string; name: string }
      created.push(body)
      return ok({ item: { id: body.id } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', async ({ request }) => {
      const form = await readMultipart(request)
      posted.push({ accountId: form.accountId, file: await uploads[posted.length].text() })
      return ok({ imported: 7, skipped: 0, errors: {} })
    }),
  )
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(importButton())
  expect(await screen.findByText('Import completed with errors')).toBeInTheDocument()
  expect(created).toHaveLength(1)
  expect(created[0].name).toBe('statement')
  expect(posted).toHaveLength(1)
  expect(posted[0].accountId).toBe(created[0].id)
  expect(posted[0].file.trim().split('\n')).toHaveLength(8)
  expect(screen.getByText('7 transactions imported')).toBeInTheDocument()
  expect(screen.getByText('No readable date')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT, { imported: 7, failed: 2 })
})

it('when the new account cannot be made, nothing is sent and the dialog says why', async () => {
  const posted = vi.fn()
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: false, message: 'Name taken', code: 400, errors: {} }, { status: 400 }),
    ),
    http.post('*/api/v1/transaction/import-transaction-list', () => {
      posted()
      return ok({ imported: 0, skipped: 0, errors: {} })
    }),
  )
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(importButton())
  expect(await screen.findByRole('alert')).toHaveTextContent('Name taken')
  expect(posted).not.toHaveBeenCalled()
  expect(importButton()).toBeEnabled()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_FAIL, { failed: 7 })
})

it('while the import runs, the steps and their answers are locked', async () => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => ok({ item: { id: ((await request.json()) as { id: string }).id } })),
    http.post('*/api/v1/transaction/import-transaction-list', async () => {
      await gate
      return ok({ imported: 7, skipped: 0, errors: {} })
    }),
  )
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
  await user.click(importButton())
  await waitFor(() => expect(screen.getByRole('button', { name: /^Date/ })).toBeDisabled())
  expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Something looks wrong?' })).toBeDisabled()
  expect(screen.getByRole('button', { name: /^−5\.50/ })).toBeDisabled()
  expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument()
  await user.keyboard('{Escape}')
  expect(screen.getByRole('heading', { name: "Here is what will be added" })).toBeInTheDocument()
  release()
  expect(await screen.findByText('7 transactions imported')).toBeInTheDocument()
})

it('a chunk that failed is offered again, and only that chunk is sent', async () => {
  const lines = Array.from({ length: 600 }, (_, i) => `${GOOD_DATES[i % GOOD_DATES.length]},-${i + 1}.00`)
  const sent: number[] = []
  let calls = 0
  const uploads = captureUploads()
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => ok({ item: { id: ((await request.json()) as { id: string }).id } })),
    http.post('*/api/v1/transaction/import-transaction-list', async () => {
      calls++
      const rows = (await uploads[calls - 1].text()).trim().split('\n').length - 1
      if (calls === 2) return HttpResponse.json({ success: false, message: 'Server down', code: 0, exceptionType: 'x' }, { status: 500 })
      sent.push(rows)
      return ok({ imported: rows, skipped: 0, errors: {} })
    }),
  )
  renderWizard('Date,Amount\n' + lines.join('\n') + '\n')
  const user = userEvent.setup()
  await openCheck(user)
  await user.click(importButton())
  expect(await screen.findByText('500 transactions imported')).toBeInTheDocument()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT, { imported: 500, failed: 100 })
  await user.click(screen.getByRole('button', { name: 'Try the rest again' }))
  expect(await screen.findByText('600 transactions imported')).toBeInTheDocument()
  expect(sent).toEqual([500, 100])
  expect(screen.getByText('Import complete')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Try the rest again' })).not.toBeInTheDocument()
})

it('the AI reads only headers and types, and its answer is in every step it names when the steps open', async () => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => (release = resolve))
  let asked: unknown = null
  server.use(
    http.get('*/api/v1/transaction/suggest-import-columns', async ({ request }) => {
      asked = JSON.parse(new URL(request.url).searchParams.get('columns') ?? 'null')
      await gate
      return ok({ roles: { date: 'Booking date', amount: 'Amount', description: 'Info' } })
    }),
  )
  renderWizard(
    'Booking date,Value date,Amount,Info,Note\n2026-01-02,2026-01-03,-5.50,Coffee,Card payment at the corner shop\n2026-01-04,2026-01-05,100.00,Salary,Monthly transfer from the employer\n',
    null,
  )
  const user = userEvent.setup()
  expect(await screen.findByText('Reading your file…')).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Which account are these transactions from?' })).not.toBeInTheDocument()
  release()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_AI_GUESS)
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  expect(screen.getByText('from “Booking date”')).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /^Description/ }))
  expect(within(screen.getByText('from “Info”').parentElement as HTMLElement).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Coffee', 'Salary'])
  expect(screen.getByText('from “Info”')).toBeInTheDocument()
  expect(asked).toEqual([
    { name: 'Booking date', type: 'date', negatives: false },
    { name: 'Value date', type: 'date', negatives: false },
    { name: 'Amount', type: 'number', negatives: true },
    { name: 'Info', type: 'text', negatives: false },
    { name: 'Note', type: 'text', negatives: false },
  ])
})

it('an Econumo export asks the AI nothing and goes to the Check step', async () => {
  const asked = vi.fn()
  server.use(http.get('*/api/v1/transaction/suggest-import-columns', () => {
    asked()
    return ok({ roles: {} })
  }))
  renderWizard(
    'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
      'a1,Wallet,EUR,Food,Lunch,,,Cafe,-4.5,2026-03-04 14:05:09\n',
    null,
  )
  await screen.findByRole('heading', { name: "Here is what will be added" })
  expect(screen.queryByText('Accounts in your file')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Mar 4, 2026 14:05:09' })).toHaveTextContent('Mar 4')
  expect(screen.getByRole('button', { name: 'Lunch' }).closest('li')).toHaveTextContent('Wallet · Cafe · Food')
  expect(screen.getByRole('button', { name: /^−4\.50/ })).toBeInTheDocument()
  expect(asked).not.toHaveBeenCalled()
})

it('the tiles count the categories and payees that will be imported and how many are new', async () => {
  renderWizard(
    'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
      'a1,Wallet,EUR,Food,Kaffee,,,Cafe,-4.5,2026-03-04 14:05:09\n' +
      'a2,Wallet,EUR,food,Tee,,,Bar,-1,2026-03-05 10:00:00\n' +
      'a3,Wallet,EUR,Travel,Bus,,,,-2,2026-03-06 10:00:00\n' +
      'a4,Wallet,EUR,Sweets,Cake,,,Shop,-3,someday\n',
  )
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  expect(screen.getByText('Transactions').nextSibling).toHaveTextContent('3')
  const categories = screen.getByText('Categories').parentElement as HTMLElement
  expect(within(categories).getByText('2')).toBeInTheDocument()
  expect(within(categories).getByText('2 new')).toBeInTheDocument()
  const payees = screen.getByText('Payees').parentElement as HTMLElement
  expect(within(payees).getByText('2')).toBeInTheDocument()
  expect(within(payees).getByText('2 new')).toBeInTheDocument()
})

describe('the Accounts tile', () => {
  const tile = () => screen.getByText('Accounts', { selector: 'div' }).parentElement as HTMLElement
  const tileLabels = () => Array.from(screen.getByText('Transactions').parentElement!.parentElement!.children).map((c) => c.firstElementChild?.textContent)

  it('counts the accounts a per-row file names, and how many are new', async () => {
    server.use(...coreHandlers({ accounts: [{ ...fixtureAccounts[0], name: 'wallet' }] }))
    renderWizard(
      'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
        'a1,Wallet,EUR,Food,Kaffee,,,Cafe,-4.5,2026-03-04 14:05:09\n' +
        'a2,Card,EUR,Food,Tee,,,Bar,-1,2026-03-05 10:00:00\n' +
        'a3,Cash,EUR,Food,Bus,,,Bar,-2,2026-03-06 10:00:00\n' +
        'a4,Gone,EUR,Food,Cake,,,Shop,-3,someday\n',
    )
    await screen.findByRole('heading', { name: 'Here is what will be added' })
    expect(tileLabels()).toEqual(['Transactions', 'Accounts', 'Categories', 'Payees'])
    expect(within(tile()).getByText('3')).toBeInTheDocument()
    expect(within(tile()).getByText('2 new')).toBeInTheDocument()
  })

  it('is one new account for A new account', async () => {
    renderWizard(PROBLEMS)
    await openCheck(userEvent.setup())
    expect(within(tile()).getByText('1')).toBeInTheDocument()
    expect(within(tile()).getByText('1 new')).toBeInTheDocument()
  })

  it('is one existing account for An account I already have', async () => {
    server.use(...coreHandlers({ accounts: [fixtureAccounts[0]] }))
    renderWizard(PROBLEMS)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: /Which account/ })
    await user.click(within(await screen.findByRole('radiogroup', { name: 'Account' })).getAllByRole('radio')[0])
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await screen.findByRole('heading', { name: 'Here is what will be added' })
    expect(within(tile()).getByText('1')).toBeInTheDocument()
    expect(within(tile()).getByText('all existing')).toBeInTheDocument()
  })
})

it('a file without categories or payees shows zero and a dash under them', async () => {
  renderWizard(
    'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
      'a1,Wallet,EUR,,Kaffee,,,,-4.5,2026-03-04 14:05:09\n',
  )
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  for (const label of ['Categories', 'Payees']) {
    const tile = screen.getByText(label).parentElement as HTMLElement
    expect(within(tile).getByText('0')).toBeInTheDocument()
    expect(within(tile).getByText('—')).toBeInTheDocument()
  }
})

it('rows going to accounts in different currencies are listed like any other', async () => {
  renderWizard(
    'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
      'a1,Wallet,EUR,Food,Lunch,,,Cafe,-4.5,2026-03-04 14:05:09\n' +
      'a2,Purse,USD,Food,Tea,,,Cafe,-2,2026-03-05 10:00:00\n',
  )
  await screen.findByRole('heading', { name: "Here is what will be added" })
  expect(screen.getByText('Mar 4, 2026 to Mar 5, 2026')).toBeInTheDocument()
  expect(screen.getByText('Transactions').nextSibling).toHaveTextContent('2')
  expect(screen.queryByText(/Money in/)).not.toBeInTheDocument()
  expect(screen.getByText('Categories')).toBeInTheDocument()
})

it('offline, Import is disabled', async () => {
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  expect(importButton()).toBeEnabled()
  act(() => onlineManager.setOnline(false))
  expect(importButton()).toBeDisabled()
})

it('without an account answer, Import is disabled', async () => {
  server.use(...coreHandlers())
  renderWizard(PROBLEMS)
  const user = userEvent.setup()
  await openCheck(user)
  expect(importButton()).toBeDisabled()
  expect(within(screen.getByRole('dialog')).getByRole('button', { name: /^Account.*needs your attention/ })).toHaveAccessibleDescription('Not chosen')
})

describe('rules and AI on Check', () => {
  // the server's answer per row, by the row's description
  const answerBy =
    (byText: Record<string, Partial<ClassifyRowResultDto>>, over: Partial<ClassifyRowsResultDto> = {}) =>
    (req: ClassifyRowsRequestDto): ClassifyRowsResultDto => ({
      rows: req.rows.map((row) => ({ key: row.key, skip: false, skipRuleId: null, category: null, payee: null, tag: null, labels: [], ...byText[row.text] })),
      aiSkipped: '',
      aiCapped: 0,
      canCreate: true,
      ...over,
    })

  function onClassify(answer: (req: ClassifyRowsRequestDto, n: number) => ClassifyRowsResultDto | Response | Promise<ClassifyRowsResultDto | Response>) {
    const seen: ClassifyRowsRequestDto[] = []
    server.use(
      http.post('*/api/v1/import/classify-rows', async ({ request }) => {
        const req = (await request.json()) as ClassifyRowsRequestDto
        seen.push(req)
        const answered = await answer(req, seen.length)
        return answered instanceof Response ? answered : ok(answered)
      }),
    )
    return seen
  }

  function onImport() {
    const uploads = captureUploads()
    const posted: string[] = []
    server.use(
      http.post('*/api/v1/account/create-account', async ({ request }) => ok({ item: { id: ((await request.json()) as { id: string }).id } })),
      http.post('*/api/v1/transaction/import-transaction-list', async () => {
        posted.push(await uploads[posted.length].text())
        return ok({ imported: 1, skipped: 0, errors: {} })
      }),
    )
    return posted
  }

  const BANK = 'Date,Amount,Details\n2026-01-02,-5.50,COFFEE SHOP\n2026-01-03,-12.00,UBER TRIP\n2026-01-04,100.00,Salary\n'

  it('each value says whether a rule or the AI filled it in, and the summary counts them', async () => {
    onClassify(
      answerBy({
        'COFFEE SHOP': {
          category: { id: 'c1', name: 'Food', by: 'rule', isNew: false },
          payee: { id: null, name: 'Starbucks', by: 'ai', isNew: true },
          labels: [{ id: 'l9', name: 'Work; travel' }],
        },
        'UBER TRIP': { category: { id: 'c-tr', name: 'Transport', by: 'ai', isNew: false } },
      }),
    )
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    const coffee = screen.getByRole('button', { name: 'COFFEE SHOP' }).closest('li') as HTMLElement
    expect(coffee).toHaveTextContent(/Starbucks.*Food.*Work; travel/)
    expect(within(coffee).getAllByRole('img', { name: 'Set by your rule' })).toHaveLength(2)
    expect(within(coffee).getByRole('img', { name: 'Set by AI' })).toBeInTheDocument()
    const salary = screen.getByRole('button', { name: 'Salary' }).closest('li') as HTMLElement
    expect(within(salary).queryByRole('img')).not.toBeInTheDocument()
    // the banner says it is done for a moment, then settles into the summary line
    expect(screen.getByRole('status')).toHaveTextContent('Done · 1 by your rules · 2 by AI')
    expect(await screen.findByText('Filled in automatically: 1 by your rules · 2 by AI', {}, { timeout: 4500 })).toBeInTheDocument()
    expect(screen.queryByText(/^Done/)).not.toBeInTheDocument()
    // the step list says the payees are matched (the off case below must not)
    expect(screen.getAllByText('Matched with AI').length).toBeGreaterThan(0)
  })

  it('skip rule rows are not uploaded unless imported anyway', async () => {
    const file = 'Date,Amount,Details\n2026-01-02,-5.50,"Coffee\nshop"\n2026-01-03,-3.00,Transfer from savings\n2026-01-04,-1.00,Gum\n'
    onClassify(answerBy({ 'Transfer from savings': { skip: true, skipRuleId: 'r1' } }))
    const posted = onImport()
    renderWizard(file)
    const user = userEvent.setup()
    await openCheck(user)
    const skipped = problemRow('Transfer from savings')
    expect(skipped).toHaveTextContent('Row 4: Transfer from savings')
    expect(skipped).toHaveTextContent('Skipped by your rule')
    expect(screen.getByText('1 will be skipped (Skipped by your rule: 1)')).toBeInTheDocument()
    expect(importButton()).toHaveTextContent('Import 2 transactions')
    await user.click(importButton())
    await waitFor(() => expect(posted).toHaveLength(1))
    expect(posted[0]).toContain('"Coffee\nshop"')
    expect(posted[0]).toContain('Gum')
    expect(posted[0]).not.toContain('Transfer from savings')
  })

  it('Import anyway brings a row a skip rule matched into the upload', async () => {
    const file = 'Date,Amount,Details\n2026-01-02,-5.50,"Coffee\nshop"\n2026-01-03,-3.00,Transfer from savings\n2026-01-04,-1.00,Gum\n'
    const seen = onClassify(answerBy({ 'Transfer from savings': { skip: true, skipRuleId: 'r1' } }))
    const posted = onImport()
    renderWizard(file)
    const user = userEvent.setup()
    await openCheck(user)
    await user.click(within(problemRow('Transfer from savings')).getByRole('button', { name: 'Import anyway' }))
    expect(screen.getByRole('button', { name: 'Transfer from savings' })).toBeInTheDocument()
    expect(importButton()).toHaveTextContent('Import 3 transactions')
    await user.click(importButton())
    await waitFor(() => expect(posted).toHaveLength(1))
    expect(posted[0]).toContain('Transfer from savings')
    expect(posted[0]).toContain('"Coffee\nshop"')
    // overriding the rule asks the server nothing again
    expect(seen).toHaveLength(1)
  })

  it('Skip again puts a row imported anyway back under its rule', async () => {
    const file = 'Date,Amount,Details\n2026-01-02,-5.50,"Coffee\nshop"\n2026-01-03,-3.00,Transfer from savings\n2026-01-04,-1.00,Gum\n'
    onClassify(answerBy({ 'Transfer from savings': { skip: true, skipRuleId: 'r1' } }))
    renderWizard(file)
    const user = userEvent.setup()
    await openCheck(user)
    await user.click(within(problemRow('Transfer from savings')).getByRole('button', { name: 'Import anyway' }))
    const restored = screen.getByRole('button', { name: 'Transfer from savings' }).closest('li') as HTMLElement
    await user.click(within(restored).getByRole('button', { name: 'Skip again' }))
    expect(problemRow('Transfer from savings')).toHaveTextContent('Skipped by your rule')
    expect(importButton()).toHaveTextContent('Import 2 transactions')
  })

  it('off Check, the counts still leave out what a rule skipped', async () => {
    onClassify(answerBy({ 'UBER TRIP': { skip: true, skipRuleId: 'r1' } }))
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByText('2 transactions ready · 1 left out')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^Date/ }))
    expect(screen.getByText('2 transactions ready · 1 left out')).toBeInTheDocument()
  })

  it('offline, Retry is disabled', async () => {
    onClassify(answerBy({}, { aiSkipped: 'failed' }))
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
    act(() => onlineManager.setOnline(false))
    expect(screen.getByRole('button', { name: 'Retry' })).toBeDisabled()
  })

  it('failure keeps rules and offers retry', async () => {
    const seen = onClassify(
      answerBy({ 'COFFEE SHOP': { category: { id: 'c1', name: 'Food', by: 'rule', isNew: false } } }, { aiSkipped: 'failed' }),
    )
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByText(/AI couldn’t categorize this time\. Your rules were applied\./)).toBeInTheDocument()
    expect(within(screen.getByRole('button', { name: 'COFFEE SHOP' }).closest('li') as HTMLElement).getByRole('img', { name: 'Set by your rule' })).toBeInTheDocument()
    expect(importButton()).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1].runId).not.toBe(seen[0].runId)
  })

  it('a request that fails says so and offers Retry; the import is not held', async () => {
    const seen = onClassify((req, n) => (n === 1 ? HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }) : answerBy({})(req)))
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(await screen.findByText(/Couldn’t categorize automatically\./)).toBeInTheDocument()
    expect(importButton()).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.queryByText(/Couldn’t categorize automatically\./)).not.toBeInTheDocument())
    expect(seen).toHaveLength(2)
  })

  it('says when the AI was paused, and how many rows it left for too many merchants', async () => {
    onClassify(answerBy({}, { aiSkipped: 'limited', aiCapped: 2 }))
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByText('AI is paused for a while after many requests. Your rules were applied.')).toBeInTheDocument()
    expect(screen.getByText('2 rows weren’t categorized by AI: the file has too many different merchants.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Filled in automatically/)).not.toBeInTheDocument()
  })

  it('says when the server does not use the AI for the account, and the step list does not claim it', async () => {
    onClassify(answerBy({ 'COFFEE SHOP': { category: { id: 'c1', name: 'Food', by: 'rule', isNew: false } } }, { aiSkipped: 'off' }))
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByText('AI isn’t used for this account. Your rules were applied.')).toBeInTheDocument()
    expect(screen.queryByText('Matched with AI')).not.toBeInTheDocument()
    expect(screen.getByText('Done · 1 by your rules')).toBeInTheDocument()
  })

  it('with the AI not used, a payee column is read as names again and imported as such', async () => {
    onClassify(answerBy({}, { aiSkipped: 'off' }))
    const posted = onImport()
    renderWizard('Date,Amount,Details,Shop\n2026-01-02,-5.50,CARD 1,Starbucks NYC\n', { date: 'Date', amount: 'Amount', description: 'Details', payee: 'Shop' })
    const user = userEvent.setup()
    await openCheck(user)
    expect(screen.getByText('AI isn’t used for this account. Your rules were applied, and the payee column is imported as payee names.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'CARD 1' }).closest('li')).toHaveTextContent('Starbucks NYC')
    await user.click(importButton())
    await waitFor(() => expect(posted).toHaveLength(1))
    const [header, row] = posted[0].trim().split('\n')
    expect(row.split(',')[header.split(',').indexOf('payee')]).toBe('Starbucks NYC')
  })

  it('while the answer is pending, a banner says what runs and the empty payees, categories and their tiles are placeholders', async () => {
    let release: () => void = () => {}
    onClassify((req) => new Promise((resolve) => (release = () => resolve(answerBy({ 'COFFEE SHOP': { category: { id: 'c1', name: 'Food', by: 'rule', isNew: false } } })(req)))))
    renderWizard(BANK)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: /Which account|Here is what/ })
    const name = screen.queryByLabelText('Account name')
    if (name) await user.type(name, 'statement')
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    const banner = await screen.findByRole('status')
    expect(banner).toHaveTextContent('Finding categories and payees with AI…')
    expect(banner).toHaveClass('bg-primary/5', 'border-primary')
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument()
    const coffee = screen.getByRole('button', { name: 'COFFEE SHOP' }).closest('li') as HTMLElement
    expect(coffee.querySelectorAll('[data-pending]')).toHaveLength(2)
    expect(coffee.querySelector('[data-pending]')).toHaveClass('motion-reduce:animate-none')
    for (const label of ['Categories', 'Payees']) {
      const tile = screen.getByText(label).parentElement as HTMLElement
      expect(tile.querySelector('[data-pending]')).not.toBeNull()
      expect(within(tile).queryByText('0')).not.toBeInTheDocument()
    }
    act(() => release())
    expect(await screen.findByRole('button', { name: 'Food' })).toBeInTheDocument()
    expect(document.querySelector('[data-pending]')).toBeNull()
    expect(within(screen.getByText('Categories').parentElement as HTMLElement).getByText('1')).toBeInTheDocument()
  })

  it('with the AI not asked, the banner says the rules are applied', async () => {
    let release: () => void = () => {}
    server.use(...coreHandlers({ accounts: [], user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_fill', value: '0' }] } }))
    onClassify((req) => new Promise((resolve) => (release = () => resolve(answerBy({})(req)))))
    renderWizard(BANK)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: /Which account|Here is what/ })
    const name = screen.queryByLabelText('Account name')
    if (name) await user.type(name, 'statement')
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    expect(await screen.findByRole('status')).toHaveTextContent('Finding categories and payees with your rules…')
    act(() => release())
    expect(await screen.findByText('Done')).toBeInTheDocument()
  })

  it('shows how far a classification sent in chunks has got', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i}`).join('\n')
    const releases: (() => void)[] = []
    onClassify((req) => new Promise((resolve) => releases.push(() => resolve(answerBy({})(req)))))
    renderWizard(`Date,Amount,Details\n${lines}\n`)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: /Which account|Here is what/ })
    const name = screen.queryByLabelText('Account name')
    if (name) await user.type(name, 'statement')
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    expect(await screen.findByText('Finding categories and payees with AI… (1 of 2)')).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toBeInTheDocument()
    act(() => releases[0]())
    expect(await screen.findByText('Finding categories and payees with AI… (2 of 2)')).toBeInTheDocument()
    await waitFor(() => expect(releases).toHaveLength(2))
    act(() => releases[1]())
    await waitFor(() => expect(screen.queryByText(/Finding categories and payees/)).not.toBeInTheDocument())
  })

  it('existing names go up by id and new ones by name', async () => {
    onClassify(
      answerBy({
        'COFFEE SHOP': { category: { id: 'c1', name: 'Food', by: 'rule', isNew: false }, payee: { id: null, name: 'Starbucks', by: 'ai', isNew: true } },
      }),
    )
    const posted = onImport()
    renderWizard(BANK)
    const user = userEvent.setup()
    await openCheck(user)
    await user.click(importButton())
    await waitFor(() => expect(posted).toHaveLength(1))
    const [header, coffee] = posted[0].trim().split('\n')
    expect(header.split(',')).toEqual(expect.arrayContaining(['payee', 'categoryId']))
    expect(header.split(',')).not.toContain('category')
    expect(coffee).toContain('Starbucks')
    expect(coffee).toContain('c1')
  })
})
