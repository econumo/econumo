import { act, render, screen, waitFor, within } from '@testing-library/react'
import { delay, http, HttpResponse } from 'msw'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { readMultipart, server } from '@/test/msw'
import { coreHandlers, fixtureAccounts, fixtureEur, fixtureUsd, fixtureUser } from '@/test/fixtures'
import { METRICS, trackEvent } from '@/lib/metrics'
import { queryKeys } from '@/app/queryKeys'
import { beginAccountsWrite } from '@/features/transactions/revisionTracking'
import { finalizeImport, resetImportFinalizeMemory } from '@/features/onboarding/importFinalize'
import { ImportWizard } from './ImportWizard'
import { setToken } from '@/lib/storage'
import { appRow } from '@/test/sidebarRows'
import { xlsxFile } from '@/test/xlsx'
import { STATEMENT_ACCEPT, TABLE_ACCEPT } from './statement'
import type { ClassifyRowResultDto, ClassifyRowsRequestDto, ClassifyRowsResultDto } from '@/api/dto/imports'

vi.mock('@/features/onboarding/importFinalize', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/onboarding/importFinalize')>()
  return { ...actual, finalizeImport: vi.fn(actual.finalizeImport) }
})
vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const BANK = 'Booking date,Amount,Details\n2026-01-02,-5.50,Coffee\n2026-01-03,100.00,Salary\n'
const EXPORT =
  'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
  'a1,Cash,USD,Food,Lunch,,,Cafe,-4.5,2026-03-04 14:05:09\n' +
  'a2,Bank,EUR,Salary,,,,,1000,2026-03-05 09:00:00\n'

const csv = (text: string, name = 'statement.csv') => new File([text], name, { type: 'text/csv' })

// The wizard assigns no column of a bank statement itself: with AI on, the AI's roles are the answers.
function withAi(roles: Record<string, string>) {
  window.econumoConfig = { AI_ENABLED: true }
  server.use(http.get('*/api/v1/transaction/suggest-import-columns', () => HttpResponse.json({ success: true, message: '', data: { roles } })))
}
// payees are matched by the decision model: AI payee matching needs it too
function withAiDecisions(roles: Record<string, string>) {
  withAi(roles)
  window.econumoConfig = { ...window.econumoConfig, AI_DECISIONS_ENABLED: true }
}
const BANK_ROLES = { date: 'Booking date', amount: 'Amount', description: 'Details' }

// what Check's list of rows shows
const checkText = () => screen.queryByRole('list', { name: 'Transactions to add' })?.textContent ?? ''

function renderWizard(props: { initialFile?: File; onClose?: () => void; client?: QueryClient } = {}) {
  const queryClient = props.client ?? new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportWizard open onClose={props.onClose ?? (() => {})} onComplete={vi.fn()} initialFile={props.initialFile} />
    </QueryClientProvider>,
  )
}

const currentStep = () => screen.getByRole('navigation').querySelector('[aria-current="step"]')

// Import waits for the rules' answer on Check
async function clickImport(user: ReturnType<typeof userEvent.setup>, name: string) {
  await waitFor(() => expect(screen.getByRole('button', { name })).toBeEnabled())
  await user.click(screen.getByRole('button', { name }))
}

beforeEach(() => {
  localStorage.clear()
  resetImportFinalizeMemory()
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  server.use(...coreHandlers())
  vi.mocked(trackEvent).mockClear()
})

it('a bank statement given on open lands on the Account step', async () => {
  renderWizard({ initialFile: csv(BANK) })
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
  expect(currentStep()).toHaveAccessibleName(/^Account/)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_OPEN, { withFile: true })
})

it('the step list is locked until a file is loaded', async () => {
  renderWizard()
  expect(await screen.findByRole('button', { name: /^Amount/ })).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

it('picking a file in the dialog moves on to the Account step', async () => {
  renderWizard()
  const user = userEvent.setup()
  await user.upload(await screen.findByLabelText('Choose a file'), csv(BANK))
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
})

it('with AI on, the file step says the first row goes to AI; with AI off it says nothing', async () => {
  const notice = "To recognize the columns, Econumo sends the file's first row to AI."
  window.econumoConfig = { AI_ENABLED: true }
  const { unmount } = render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ImportWizard open onClose={() => {}} onComplete={vi.fn()} />
    </QueryClientProvider>,
  )
  expect(await screen.findByText(notice)).toBeInTheDocument()
  unmount()
  window.econumoConfig = {}
  renderWizard()
  expect(await screen.findByLabelText('Choose a file')).toBeInTheDocument()
  expect(screen.queryByText(notice)).not.toBeInTheDocument()
})

it('with "Analyze import files" off, the wizard asks no AI and says nothing about it', async () => {
  const notice = "To recognize the columns, Econumo sends the file's first row to AI."
  let asked = 0
  window.econumoConfig = { AI_ENABLED: true }
  server.use(
    ...coreHandlers({ user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_import_files', value: '0' }] } }),
    http.get('*/api/v1/transaction/suggest-import-columns', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { roles: BANK_ROLES } })
    }),
  )
  renderWizard({ initialFile: csv(BANK) })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.queryByText(notice)).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: /^Date.*needs your attention/ })).toBeInTheDocument()
  expect(asked).toBe(0)
})

it('any step opens from the step list, and Back and Continue walk the steps in order', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Amount/ }))
  expect(screen.getByRole('heading', { name: 'How much was each payment?' })).toBeInTheDocument()
  expect(currentStep()).toHaveAccessibleName(/^Amount/)
  await user.click(screen.getByRole('button', { name: 'Back' }))
  expect(screen.getByRole('heading', { name: 'When did each payment happen?' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('heading', { name: 'How are the payments sorted?' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('heading', { name: 'What was each payment for?' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('heading', { name: 'Who was paid, or who paid you?' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('heading', { name: 'Here is what will be added' })).toBeInTheDocument()
})

it('lists Category between Amount and Description, and Payee after Description', async () => {
  renderWizard({ initialFile: csv('Booking date,Amount,Details,Trip\n2026-01-02,-5.50,Coffee,Rome\n') })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  const titles = screen.getAllByRole('button', { name: /^(Account|Date|Amount|Category|Description|Payee|Tags|Check and import)/ })
  const order = ['Account', 'Date', 'Amount', 'Category', 'Description', 'Payee', 'Tags', 'Check and import']
  expect(titles.map((b) => b.textContent)).toEqual(order.map((title) => expect.stringMatching(new RegExp(`^\\d*${title}`))))
})

it('a file with no category or payee answers both calmly; they never need attention', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: 'Category' })).toHaveAccessibleDescription('None')
  expect(screen.getByRole('button', { name: 'Payee' })).toHaveAccessibleDescription('None')
  await user.click(screen.getByRole('button', { name: 'Category' }))
  expect(screen.getByText('Your file has no categories. You can sort transactions into categories later.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Payee' }))
  expect(screen.getByText('Your file doesn’t say who was paid. You can add payees later.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

it('picking the amount as the category moves it: Amount loses it and needs an answer, Import waits', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: 'Category' }))
  await user.click(screen.getByRole('button', { name: 'Change' }))
  await user.click(screen.getByRole('radio', { name: /from “Amount”/ }))
  expect(screen.getByRole('button', { name: /^Amount.*needs your attention/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /^Category/ })).toHaveAccessibleDescription('-5.50 · 100.00')
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  expect(screen.getByRole('button', { name: /^Import/ })).toBeDisabled()
})

it('picking the date as the description moves it: Date loses it and needs an answer', async () => {
  renderWizard({ initialFile: csv('Booking date,Amount\n2026-01-02,-5.50\n2026-01-03,100.00\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Description/ }))
  await user.click(screen.getByRole('radio', { name: /from “Booking date”/ }))
  expect(screen.getByRole('button', { name: /^Date.*needs your attention/ })).toBeInTheDocument()
})

it('picking the description as the date moves it: Description is left empty', async () => {
  withAi({ description: 'Details' })
  renderWizard({ initialFile: csv('When,Amount,Details\nsoon,-5.50,Coffee\nlater,100.00,Salary\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  await user.click(screen.getByRole('radio', { name: /from “Details”/ }))
  // the AI's description went to Date: it is the user's to pick again
  expect(screen.getByRole('button', { name: /^Description/ })).toHaveAccessibleDescription('Not chosen yet')
})

it('on Check a row is one button (it opens the row editor); the steps open from the step list', async () => {
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  const list = within(await screen.findByRole('list', { name: /transactions/i }))
  for (const item of list.getAllByRole('listitem')) expect(within(item).getAllByRole('button')).toHaveLength(1)
  expect(checkText()).toContain('Food')
  await user.click(screen.getByRole('button', { name: /^Category/ }))
  expect(screen.getByRole('heading', { name: 'How are the payments sorted?' })).toBeInTheDocument()
})

it('Category and Payee left as None never block Import', async () => {
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  expect(screen.getByRole('button', { name: 'Category' })).toHaveAccessibleDescription('Food · Salary')
  expect(screen.getByRole('button', { name: 'Payee' })).toHaveAccessibleDescription('Cafe')
  for (const step of ['Category', 'Payee']) {
    await user.click(screen.getByRole('button', { name: step }))
    await user.click(screen.getByRole('button', { name: 'Change' }))
    await user.click(screen.getByRole('radio', { name: step === 'Category' ? 'The file has no category' : 'The file has no payee' }))
    expect(screen.getByRole('button', { name: step })).toHaveAccessibleDescription('None')
  }
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  expect(await screen.findByRole('button', { name: 'Import 2 transactions' })).toBeEnabled()
})

it('a guessed step opens on its answer with Continue in the footer; Change puts the choices in its place', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: 'Date' }))
  expect(within(screen.getByText('from “Booking date”').parentElement as HTMLElement).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Jan 2, 2026', 'Jan 3, 2026'])
  expect(screen.getByText('from “Booking date”')).toBeInTheDocument()
  expect(screen.queryByRole('radio')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Change' }))
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_CHANGE_ANSWER, { step: 'date' })
  expect(screen.getByRole('radiogroup', { name: 'Which of these is the date?' })).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: /from “Booking date”/ })).toBeChecked()
  // the answer row gives way to the list
  expect(screen.queryByText('from “Booking date”', { selector: 'div' })).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Change' })).not.toBeInTheDocument()
  // the list stays open after leaving the step and coming back
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  await user.click(screen.getByRole('button', { name: 'Back' }))
  expect(screen.getByRole('radiogroup', { name: 'Which of these is the date?' })).toBeInTheDocument()
})

it('a step with nothing guessed opens on its question, and picking an answer shows it', async () => {
  renderWizard({ initialFile: csv('Day,Amount,Details\n2026-01-02,-5.50,Coffee\nnot a day,1.00,x\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  expect(screen.getByRole('radiogroup', { name: 'Which of these is the date?' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
  await user.click(screen.getByRole('radio', { name: /from “Day”/ }))
  expect(screen.queryByRole('radiogroup', { name: 'Which of these is the date?' })).not.toBeInTheDocument()
  expect(screen.getByText('from “Day”')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

const marker = (name: RegExp) => screen.getByRole('button', { name }).querySelector('span.rounded-full')

it('a guessed step keeps its number until it is seen and left; a missing answer keeps its mark; Import is not held back', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv('Booking date,Amount,Details\n2026-01-02,-5.50,Coffee\n2026-01-03,100.00,Salary\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(marker(/^Date/)).toHaveTextContent('2')
  expect(marker(/^Date/)?.querySelector('svg')).toBeNull()
  expect(screen.getByRole('button', { name: /^Date/ })).toHaveAccessibleDescription(/^Jan 2, 2026/)
  expect(screen.getByRole('button', { name: /^Account.*needs your attention/ })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(marker(/^Date/)?.querySelector('svg.lucide-check')).not.toBeNull()
  expect(marker(/^Description/)).toHaveTextContent(/\d/)
  // left the account step without an answer: the mark stays
  expect(screen.getByRole('button', { name: /^Account.*needs your attention/ })).toBeInTheDocument()
})

// the wizard opens on Account; on a wide screen it is on screen from the start, so Continue leaves it seen
it('the Account step the wizard opens on is checked once answered and left with Continue', async () => {
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('radio', { name: 'A new account' }))
  await user.type(screen.getByLabelText('Account name'), 'statement')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(marker(/^Account/)?.querySelector('svg.lucide-check')).not.toBeNull()
})

it('steps never opened stay numbered and do not hold back Import', async () => {
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  for (const name of [/^Account/, /^Date/, /^Amount/]) expect(marker(name)?.querySelector('svg')).toBeNull()
  expect(await screen.findByRole('button', { name: 'Import 2 transactions' })).toBeEnabled()
})

it('with AI on, Your file waits for its answer, then every step opens with what it assigned', async () => {
  let reply: () => void = () => {}
  const replied = new Promise<void>((resolve) => (reply = resolve))
  window.econumoConfig = { AI_ENABLED: true }
  server.use(
    http.get('*/api/v1/transaction/suggest-import-columns', async () => {
      await replied
      return HttpResponse.json({ success: true, message: '', data: { roles: { date: 'Booking date', amount: 'Amount', payee: 'Who' } } })
    }),
  )
  renderWizard({ initialFile: csv('Booking date,Amount,Details,Who\n2026-01-02,-5.50,Coffee,Kiosk\n2026-01-03,100.00,Refund,Shop\n') })
  expect(await screen.findByRole('status')).toHaveTextContent('Reading your file…')
  expect(currentStep()).toHaveAccessibleName(/^Your file/)
  expect(screen.getByRole('button', { name: /^Account/ })).toBeDisabled()
  reply()
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Date' })).toHaveAccessibleDescription('Jan 2, 2026')
  expect(screen.getByRole('button', { name: 'Payee' })).toHaveAccessibleDescription('Kiosk · Shop')
  // what the AI left alone is the user's to pick
  expect(screen.getByRole('button', { name: 'Description' })).toHaveAccessibleDescription('Not chosen yet')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_AI_GUESS)
})

it('without AI, nothing is assigned: required steps are marked and hold Continue, optional ones are not chosen yet', async () => {
  renderWizard({ initialFile: csv('Booking date,Amount,Details,Who\n2026-01-02,-5.50,Coffee,Kiosk\n2026-01-03,100.00,Refund,Shop\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.queryByText('Reading your file…')).not.toBeInTheDocument()
  for (const step of [/^Account/, /^Date/, /^Amount/]) expect(screen.getByRole('button', { name: new RegExp(`${step.source}.*needs your attention`) })).toBeInTheDocument()
  for (const step of ['Category', 'Description', 'Payee']) expect(screen.getByRole('button', { name: step })).toHaveAccessibleDescription('Not chosen yet')
  // with accounts, none is picked for the user
  expect(screen.getByRole('radio', { name: 'An account I already have' })).toBeChecked()
  expect(screen.getAllByRole('radio').filter((r) => r.getAttribute('aria-checked') === 'true' || (r as HTMLInputElement).checked)).toHaveLength(1)
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()

  await user.click(screen.getByRole('button', { name: /^Date/ }))
  expect(screen.getByRole('radiogroup', { name: 'Which of these is the date?' })).toBeInTheDocument()
  expect(screen.queryByRole('radio', { checked: true })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
  await user.click(screen.getByRole('radio', { name: /from “Booking date”/ }))
  expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()

  // an optional step asks with nothing picked, None included, and lets the user go on without a pick
  await user.click(screen.getByRole('button', { name: /^Description/ }))
  expect(screen.getByRole('radiogroup', { name: 'Which of these says what it was for?' })).toBeInTheDocument()
  expect(screen.queryByRole('radio', { checked: true })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('button', { name: /^Description/ })).toHaveAccessibleDescription('No description')

  await user.click(screen.getByRole('button', { name: /^Check/ }))
  expect(screen.getByRole('button', { name: /^Import/ })).toBeDisabled()
})

it('money in and money out keep the list open after the first pick and fold it after the second', async () => {
  renderWizard({ initialFile: csv('Booking date,Foo,Bar,Details\n2026-01-02,,5.50,Coffee\n2026-01-03,100.00,,Salary\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Amount/ }))
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
  await user.click(screen.getByRole('radio', { name: 'Money in and money out' }))
  const moneyIn = () => screen.getByRole('radiogroup', { name: 'Which of these is money in?' })
  const moneyOut = () => screen.getByRole('radiogroup', { name: 'Which of these is money out?' })
  await user.click(within(moneyIn()).getByRole('radio', { name: /from “Foo”/ }))
  expect(moneyOut()).toBeInTheDocument()
  await user.click(within(moneyOut()).getByRole('radio', { name: /from “Bar”/ }))
  expect(screen.queryByRole('radiogroup', { name: 'Which of these is money out?' })).not.toBeInTheDocument()
  expect(screen.getByText('from “Foo” · from “Bar”')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

it('Tags is left out when every column is already used', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.queryByRole('button', { name: /^Tags/ })).not.toBeInTheDocument()
})

it('Tags is offered when the file has a column no step uses', async () => {
  renderWizard({ initialFile: csv('Booking date,Amount,Details,Merchant,Trip\n2026-01-02,-5.50,Coffee,Cafe,Rome\n') })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: /^Tags/ })).toBeInTheDocument()
})

it('Tags is left out when Category and Payee read the only columns left', async () => {
  withAi({ ...BANK_ROLES, payee: 'Merchant' })
  renderWizard({ initialFile: csv('Booking date,Amount,Details,Merchant\n2026-01-02,-5.50,Coffee at the corner,Cafe\n2026-01-03,-3.00,Tea in the afternoon,Shop\n') })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: 'Payee' })).toHaveAccessibleDescription(/^Cafe/)
  expect(screen.queryByRole('button', { name: /^Tags/ })).not.toBeInTheDocument()
})

it('marks an unanswered account and date; an answered amount carries no mark', async () => {
  withAi({ amount: 'Amount', description: 'Details' })
  renderWizard({ initialFile: csv('Booking date,Amount,Details\n2026-01-02,-5.50,Coffee\nnot a day,1.00,x\n') })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: /^Account.*needs your attention/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /^Date.*needs your attention/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Amount' })).toBeInTheDocument()
})

it('with no date chosen yet, Amount still answers with the amounts the file reads', async () => {
  withAi({ amount: 'Amount', description: 'Details' })
  renderWizard({ initialFile: csv('Day,Amount,Details\n2026-01-02,-5.50,Coffee\n2026-01-03,1.00,x\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: 'Amount' })).toHaveAccessibleDescription('−5.50 · +1.00')
  await user.click(screen.getByRole('button', { name: 'Amount' }))
  const items = screen.getAllByRole('listitem')
  expect(items.map((item) => item.textContent)).toEqual(expect.arrayContaining([expect.stringMatching(/^−5\.5/), expect.stringMatching(/^\+1/)]))
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

it('choosing a different date column on its step clears the warning', async () => {
  renderWizard({ initialFile: csv('Day,Amount,Details\n2026-01-02,-5.50,Coffee\nnot a day,1.00,x\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: /^Date.*needs your attention/ })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  await user.click(screen.getByRole('radio', { name: /from “Day”/ }))
  expect(screen.getByRole('button', { name: 'Date' })).toBeInTheDocument()
})

it('rows that will be skipped never mark a step; the step says so quietly', async () => {
  withAi({ date: 'Date', amount: 'Amount' })
  const days = Array.from({ length: 9 }, (_, i) => `2026-01-0${i + 1},-1.00,x`).join('\n')
  renderWizard({ initialFile: csv(`Date,Amount,Details\n${days}\nsoon,1.00,y\n`) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: 'Date' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Date' }))
  expect(screen.getByText('1 row has no readable date and will be skipped')).toBeInTheDocument()
})

it('each step shows its answer in plain words under its name', async () => {
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: 'Date' })).toHaveAccessibleDescription('Jan 2, 2026')
  expect(screen.getByRole('button', { name: 'Amount' })).toHaveAccessibleDescription('−5.50 · +100.00')
  expect(screen.getByRole('button', { name: 'Description' })).toHaveAccessibleDescription('Coffee')
  expect(screen.getByRole('button', { name: /^Check/ })).toHaveAccessibleDescription('2 to import · 0 left out')
  expect(screen.getByText('2 transactions ready · 0 left out')).toBeInTheDocument()
})

it('a column given on the Payee step carries a “used for payee” tag on Description', async () => {
  renderWizard({ initialFile: csv('Booking date,Amount,Note\n2026-01-02,-5.50,Cafe\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Payee/ }))
  await user.click(screen.getByRole('radio', { name: 'Cafe from “Note”' }))
  expect(screen.getByRole('button', { name: 'Payee' })).toHaveAccessibleDescription('Cafe')
  await user.click(screen.getByRole('button', { name: 'Description' }))
  // nothing else looks like a description, so the whole file is listed, with what each part is used for
  expect(screen.getByRole('radio', { name: 'Cafe from “Note”' })).toHaveAccessibleDescription('used for payee')
})

it('an Econumo export goes straight to Check', async () => {
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  expect(await screen.findByRole('heading', { name: "Here is what will be added" })).toBeInTheDocument()
  expect(currentStep()).toHaveAccessibleName(/^Check/)
})

it('an Econumo export’s Account step answers with the accounts the file names', async () => {
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  expect(screen.getByRole('button', { name: 'Account' })).toHaveAccessibleDescription('From Cash and 1 more account')
  await user.click(screen.getByRole('button', { name: 'Account' }))
  const list = screen.getByRole('list', { name: 'Accounts in your file' })
  expect(list).toHaveAccessibleName('Accounts in your file')
  expect(list).toHaveTextContent('Cash · 1 transaction')
  expect(list).toHaveTextContent('Bank · 1 transaction')
  expect(screen.queryByRole('radio', { name: /from “account_name”/ })).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

it('closing on the Date step reports the step it was closed on', async () => {
  const onClose = vi.fn()
  renderWizard({ initialFile: csv(BANK), onClose })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('button', { name: /^Date/ }))
  await user.keyboard('{Escape}')
  expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_CLOSE, { step: 'date' })
  expect(onClose).toHaveBeenCalled()
})

it('a file over 10 MB says so and stays on Your file', async () => {
  renderWizard()
  const user = userEvent.setup()
  await user.upload(await screen.findByLabelText('Choose a file'), new File([new Uint8Array(10485761)], 'big.csv', { type: 'text/csv' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('This file is larger than 10 MB')
  expect(currentStep()).toHaveAccessibleName(/^Your file/)
  expect(screen.getByRole('button', { name: /^Account/ })).toBeDisabled()
})

it('an empty file says so', async () => {
  renderWizard()
  const user = userEvent.setup()
  await user.upload(await screen.findByLabelText('Choose a file'), csv('Date,Amount\n'))
  expect(await screen.findByRole('alert')).toHaveTextContent('This file is empty')
})

it('on a phone the step list comes first; a step opens over it and the arrow goes back', async () => {
  withAi(BANK_ROLES)
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q === '(max-width: 639px)', media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  expect(await screen.findByText('Tap a step to answer it or change its answer.')).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Which account are these transactions from?' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Amount' }))
  expect(screen.getByRole('heading', { name: 'How much was each payment?' })).toBeInTheDocument()
  expect(screen.getByText('Step 3 of 7 · Amount')).toBeInTheDocument()
  expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'All steps' }))
  await user.click(screen.getByRole('button', { name: 'Check 2 transactions' }))
  expect(screen.getByRole('heading', { name: 'Here is what will be added' })).toBeInTheDocument()
})

it('on a phone, before a file is read, the dialog asks for one', async () => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q === '(max-width: 639px)', media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
  renderWizard()
  expect(await screen.findByRole('heading', { name: 'Choose a file from your bank or another app' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
})

const toCheckWithNewAccount = async (user: ReturnType<typeof userEvent.setup>) => {
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  await user.click(screen.getByRole('radio', { name: 'A new account' }))
  await user.type(screen.getByLabelText('Account name'), 'statement')
  await user.click(screen.getByRole('button', { name: /^Check/ }))
}

it('closing the wizard stops the classification it sent', async () => {
  withAi(BANK_ROLES)
  let aborted = false
  let sent = 0
  server.use(
    http.post('*/api/v1/import/classify-rows', async ({ request }) => {
      sent++
      request.signal.addEventListener('abort', () => (aborted = true))
      await delay('infinite')
      return HttpResponse.json({})
    }),
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const tree = (open: boolean) => (
    <QueryClientProvider client={queryClient}>
      <ImportWizard open={open} onClose={() => {}} onComplete={vi.fn()} initialFile={csv(BANK)} />
    </QueryClientProvider>
  )
  const { rerender } = render(tree(true))
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await waitFor(() => expect(sent).toBe(1))
  rerender(tree(false))
  await waitFor(() => expect(aborted).toBe(true))
})

// the server invents a folder only for a user who has none and refuses a blank one otherwise
it('a new account goes into the user’s first folder and the rows into the account the server made', async () => {
  withAi(BANK_ROLES)
  let created: Record<string, unknown> | null = null
  let accountId: string | undefined
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-by-server', folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', async ({ request }) => {
      accountId = (await readMultipart(request)).accountId
      return HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } })
    }),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(accountId).toBe('made-by-server'))
  expect(created).toMatchObject({ name: 'statement', folderId: 'f1' })
  expect(created!.id).not.toBe('made-by-server')
})

// the wizard creates its accounts itself, so it asks for their icons as it creates them
it('a new account is created with the icon the AI suggests for its name', async () => {
  withAi(BANK_ROLES)
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  let created: Record<string, unknown> | null = null
  const asked: Record<string, string>[] = []
  let imported = false
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
      asked.push(Object.fromEntries(new URL(request.url).searchParams))
      return HttpResponse.json({ success: true, message: '', data: { icon: 'account_balance' } })
    }),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-by-server', folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () => {
      imported = true
      return HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } })
    }),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(imported).toBe(true))
  expect(asked).toEqual([{ kind: 'account', name: 'statement', currency: expect.any(String) }])
  expect(created).toMatchObject({ name: 'statement', icon: 'account_balance' })
})

it('without AI decisions a new account is created on the placeholder and nothing is asked', async () => {
  withAi(BANK_ROLES)
  let created: Record<string, unknown> | null = null
  let asked = 0
  let imported = false
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { icon: 'account_balance' } })
    }),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-by-server', folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () => {
      imported = true
      return HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } })
    }),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(imported).toBe(true))
  expect(asked).toBe(0)
  expect(created).toMatchObject({ name: 'statement', icon: 'radio_button_unchecked' })
})

it('a failed icon suggestion still creates the account on the placeholder and imports', async () => {
  withAi(BANK_ROLES)
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  let created: Record<string, unknown> | null = null
  let accountId: string | undefined
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', () => HttpResponse.json({ success: false, message: 'down', code: 0 }, { status: 500 })),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-by-server', folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', async ({ request }) => {
      accountId = (await readMultipart(request)).accountId
      return HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } })
    }),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(accountId).toBe('made-by-server'))
  expect(created).toMatchObject({ name: 'statement', icon: 'radio_button_unchecked' })
})

it('an Econumo export makes each new account in the currency its rows name', async () => {
  const made: Record<string, unknown>[] = []
  const cad = { ...fixtureUsd, id: 'cur-cad', code: 'CAD', name: 'Canadian Dollar', symbol: 'C$' }
  server.use(
    ...coreHandlers({ currencies: [fixtureUsd, fixtureEur, cad] }),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>
      made.push(body)
      return HttpResponse.json({ success: true, message: '', data: { item: { id: `made-${made.length}`, folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } }),
    ),
  )
  renderWizard({
    initialFile: csv(
      'transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' +
        'a1,WS Cash,CAD,Interest,,,,WealthSimple,-4.5,2026-11-08 14:05:09\n' +
        'a2,Cash,USD,Strata,,,,ICBC,100,2026-11-07 09:00:00\n',
    ),
  })
  const user = userEvent.setup()
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(made).toHaveLength(1))
  // "Cash" is the user's own account; only WS Cash is made, in CAD
  expect(made[0]).toMatchObject({ name: 'WS Cash', currencyId: 'cur-cad' })
})

it('a new account never goes into a hidden folder', async () => {
  withAi(BANK_ROLES)
  let created: Record<string, unknown> | null = null
  server.use(
    http.get('*/api/v1/account/get-folder-list', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: { items: [{ id: 'f-hidden', name: 'Hidden', position: 0, isVisible: 0 }, { id: 'f2', name: 'Savings', position: 1, isVisible: 1 }] },
      }),
    ),
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      created = (await request.json()) as Record<string, unknown>
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-by-server', folderId: 'f2' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { imported: 2, skipped: 0, errors: {} } }),
    ),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(created).toMatchObject({ folderId: 'f2' }))
})

describe('beside a folder that holds only apps', () => {
  const appsFolder = { id: 'f-apps', name: 'Apps', position: 0, isVisible: 1 }
  let release = () => {}
  let listed = Promise.resolve()
  beforeEach(() => {
    listed = new Promise<void>((resolve) => { release = resolve })
  })
  const serve = (folders: unknown[], accounts?: unknown[]) => {
    window.econumoConfig = { ...window.econumoConfig, APPS: true, MCP_URL: `${window.location.origin}/mcp` }
    setToken('tok', 'u1')
    const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
    server.use(
      http.get('*/api/v1/account/get-folder-list', () => ok({ items: folders })),
      http.get('*/api/v1/apps/get-app-list', async () => {
        await listed
        return ok([appRow({ folderId: 'f-apps' })])
      }),
      ...(accounts ? [http.get('*/api/v1/account/get-account-list', () => ok({ items: accounts }))] : []),
    )
  }
  const importTravel = async () => {
    renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
    // everything else is ready; which folder holds only apps is not known yet
    const button = await screen.findByRole('button', { name: 'Import 1 transaction' })
    await new Promise((r) => setTimeout(r, 100))
    expect(button).toBeDisabled()
    release()
    await clickImport(userEvent.setup(), 'Import 1 transaction')
  }

  it('a new account goes into the next folder', async () => {
    const made = recordCreates()
    serve([appsFolder, { id: 'f2', name: 'Savings', position: 1, isVisible: 1 }])
    await importTravel()
    await waitFor(() => expect(made[0]).toMatchObject({ name: 'Travel', folderId: 'f2' }))
  })

  it.each([['the first account of all', []], ['another account', undefined]])('%s goes into it when no other is visible, and no folder is made', async (_which, accounts) => {
    const made = recordCreates()
    const createFolder = vi.fn()
    serve([{ id: 'f-hidden', name: 'Hidden', position: 1, isVisible: 0 }, appsFolder], accounts)
    server.use(http.post('*/api/v1/account/create-folder', () => {
      createFolder()
      return new HttpResponse(null, { status: 500 })
    }))
    await importTravel()
    await waitFor(() => expect(made[0]).toMatchObject({ name: 'Travel', folderId: 'f-apps' }))
    expect(createFolder).not.toHaveBeenCalled()
  })
})

it('Import waits until the user’s folders are known', async () => {
  withAi(BANK_ROLES)
  server.use(http.get('*/api/v1/account/get-folder-list', async () => {
    await delay('infinite')
    return HttpResponse.json({})
  }))
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  expect(await screen.findByRole('button', { name: 'Import 2 transactions' })).toBeDisabled()
})

// a new file or a reopened dialog forgets the accounts this one made, so the lists must know them
it('a failed account create reads the accounts and folders again', async () => {
  withAi(BANK_ROLES)
  const reads = { accounts: 0, folders: 0 }
  const count = ({ request }: { request: Request }) => {
    if (request.url.includes('/get-account-list')) reads.accounts++
    if (request.url.includes('/get-folder-list')) reads.folders++
  }
  server.events.on('request:start', count)
  onTestFinished(() => server.events.removeListener('request:start', count))
  server.use(
    http.post('*/api/v1/account/create-account', () =>
      HttpResponse.json({ success: false, message: 'Nope', code: 400, errors: {} }, { status: 400 }),
    ),
  )
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await toCheckWithNewAccount(user)
  const before = { ...reads }
  await clickImport(user, 'Import 2 transactions')
  expect(await screen.findByRole('alert')).toHaveTextContent('Nope')
  expect(reads.accounts).toBeGreaterThan(before.accounts)
  expect(reads.folders).toBeGreaterThan(before.folders)
})

it('Import stays disabled until the new account is named, and typing a name enables it', async () => {
  server.use(...coreHandlers({ accounts: [] }))
  withAi(BANK_ROLES)
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByLabelText('Account name')).toHaveValue('')
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  expect(await screen.findByRole('button', { name: /^Import/ })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: /^Account/ }))
  await user.type(screen.getByLabelText('Account name'), 'Everyday')
  await user.click(screen.getByRole('button', { name: /^Check/ }))
  expect(await screen.findByRole('button', { name: 'Import 2 transactions' })).toBeEnabled()
})

it('an unnamed new account holds Continue; Continue right after typing a name goes on', async () => {
  server.use(...coreHandlers({ accounts: [] }))
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  expect(screen.getByRole('button', { name: /^Account.*needs your attention/ })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
  await user.type(screen.getByLabelText('Account name'), 'Everyday')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByRole('heading', { name: 'When did each payment happen?' })).toBeInTheDocument()
})

const PER_ROW = (rows: string) => csv('transaction_id,account_name,account_currency,category,description,tag,labels,payee,amount,date\n' + rows)

function recordCreates() {
  const made: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      made.push((await request.json()) as Record<string, unknown>)
      return HttpResponse.json({ success: true, message: '', data: { item: { id: `made-${made.length}`, folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { imported: 1, skipped: 0, errors: {} } }),
    ),
  )
  return made
}

it('a per-row account made on another device after the list was read is not made again', async () => {
  const made = recordCreates()
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  const importButton = await screen.findByRole('button', { name: 'Import 1 transaction' })
  const travel = { ...fixtureAccounts[0], id: 'a-travel', name: 'Travel' }
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, travel] }))
  await user.click(importButton)
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT, expect.anything()))
  expect(made).toHaveLength(0)
})

it('a transaction saved while Import reads the accounts does not hide an account made on another device', async () => {
  const made = recordCreates()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  renderWizard({ client, initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  const importButton = await screen.findByRole('button', { name: 'Import 1 transaction' })
  let release: () => void = () => {}
  const gate = new Promise<void>((r) => { release = r })
  let asked = 0
  server.use(http.get('*/api/v1/account/get-account-list', async () => {
    asked++
    await gate
    return HttpResponse.json({ success: true, message: '', data: { items: [...fixtureAccounts, { ...fixtureAccounts[0], id: 'a-travel', name: 'Travel' }] } })
  }))
  await user.click(importButton)
  await waitFor(() => expect(asked).toBe(1))
  await act(async () => beginAccountsWrite(client))
  release()
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT, expect.anything()))
  expect(made).toHaveLength(0)
})

it('Import tries a failed accounts read again, as the client is set up to', async () => {
  const made = recordCreates()
  const client = new QueryClient({ defaultOptions: { queries: { retry: 1, retryDelay: 1 }, mutations: { retry: false } } })
  renderWizard({ client, initialFile: PER_ROW('a1,Cash,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  const importButton = await screen.findByRole('button', { name: 'Import 1 transaction' })
  server.use(http.get('*/api/v1/account/get-account-list', () =>
    HttpResponse.json({ success: false, message: 'down', code: 0 }, { status: 500 }), { once: true }))
  await user.click(importButton)
  await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT, expect.anything()))
  expect(made).toHaveLength(0)
})

it('a failed accounts read never starts the steps from no accounts; picking the file again tries again', async () => {
  let fail = true
  server.use(http.get('*/api/v1/account/get-account-list', () =>
    fail ? HttpResponse.json({ success: false, message: 'down', code: 0 }, { status: 500 }) : HttpResponse.json({ success: true, message: '', data: { items: fixtureAccounts } }),
  ))
  renderWizard({ initialFile: csv(BANK) })
  const user = userEvent.setup()
  expect(await screen.findByRole('alert')).toHaveTextContent('Your accounts couldn’t be loaded')
  expect(screen.getByRole('button', { name: /^Amount/ })).toBeDisabled()
  fail = false
  await user.upload(screen.getByLabelText('Choose a file'), csv(BANK))
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: 'An account I already have' })).toBeChecked()
})

it('a currency added since the currencies were read still names a new account’s currency', async () => {
  const made = recordCreates()
  const cad = { ...fixtureUsd, id: 'cur-cad', code: 'CAD', name: 'Canadian Dollar', symbol: 'C$' }
  server.use(...coreHandlers({ currencies: [fixtureUsd, fixtureEur, cad] }))
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  client.setQueryData(queryKeys.currencies, [fixtureUsd, fixtureEur])
  renderWizard({ client, initialFile: PER_ROW('a1,WS Cash,CAD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 1 transaction')
  await waitFor(() => expect(made).toHaveLength(1))
  expect(made[0]).toMatchObject({ name: 'WS Cash', currencyId: 'cur-cad' })
})

it('Import into accounts that all exist does not wait for the folders', async () => {
  server.use(http.get('*/api/v1/account/get-folder-list', async () => {
    await delay('infinite')
    return HttpResponse.json({})
  }))
  renderWizard({ initialFile: PER_ROW('a1,Cash,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  expect(await screen.findByRole('button', { name: 'Import 1 transaction' })).toBeEnabled()
})

it('with every folder hidden, a new account goes into a visible folder made for it', async () => {
  const made = recordCreates()
  const folders: string[] = []
  server.use(
    http.get('*/api/v1/account/get-folder-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'f-hidden', name: 'Hidden', position: 0, isVisible: 0 }] } }),
    ),
    http.post('*/api/v1/account/create-folder', async ({ request }) => {
      folders.push(((await request.json()) as { name: string }).name)
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'f-new', name: 'All accounts', position: 1, isVisible: 1 } } })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 1 transaction')
  await waitFor(() => expect(made).toHaveLength(1))
  expect(folders).toEqual(['All accounts'])
  expect(made[0]).toMatchObject({ name: 'Travel', folderId: 'f-new' })
})

it('the accounts in the file leave out a name only skipped rows carry', async () => {
  renderWizard({ initialFile: PER_ROW('a1,Cash,USD,Food,,,,,-4.5,2026-11-08 14:05:09\na2,Ghost,USD,Food,,,,,oops,2026-11-09 14:05:09\n') })
  const user = userEvent.setup()
  await screen.findByRole('heading', { name: 'Here is what will be added' })
  await user.click(screen.getByRole('button', { name: /^Account/ }))
  expect(await screen.findByText('Cash')).toBeInTheDocument()
  expect(screen.queryByText('Ghost')).not.toBeInTheDocument()
})

const onboardingUser = (value: string) => ({ ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value } : o)) })

// a chunk the server took before its answer was lost comes back as a replay: those rows landed
it('rows answered as a replay are finalised during onboarding like imported ones', async () => {
  vi.mocked(finalizeImport).mockClear()
  const bodies: unknown[] = []
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: false, message: 'Operation is locked', code: 409, errors: {} }, { status: 409 }),
    ),
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories,import'), budgetId: 'b1' } })
    }),
  )
  renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(finalizeImport).toHaveBeenCalledWith(expect.anything(), 'u1', expect.any(String), [], true)
})

it('an upload that created an account but landed no rows is still finalised during onboarding', async () => {
  vi.mocked(finalizeImport).mockClear()
  recordCreates()
  const bodies: unknown[] = []
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 }),
    ),
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories,import'), budgetId: 'b1' } })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 1 transaction')
  await waitFor(() => expect(bodies).toEqual([{ accountIds: ['made-1'] }]))
  expect(finalizeImport).toHaveBeenCalledWith(expect.anything(), 'u1', expect.any(String), ['made-1'], false)
})

it('accounts made before a later account create failed are still finalised during onboarding', async () => {
  vi.mocked(finalizeImport).mockClear()
  const bodies: unknown[] = []
  let creates = 0
  let imports = 0
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
    http.post('*/api/v1/account/create-account', () => {
      creates++
      if (creates > 1) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'made-1', folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () => {
      imports++
      return HttpResponse.json({ success: true, message: '', data: { imported: 1, skipped: 0, errors: {} } })
    }),
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      bodies.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories,import'), budgetId: 'b1' } })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\na2,Savings,USD,Food,,,,,-2,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(bodies).toEqual([{ accountIds: ['made-1'] }]))
  expect(finalizeImport).toHaveBeenCalledWith(expect.anything(), 'u1', expect.any(String), ['made-1'], false)
  expect(creates).toBe(2)
  expect(imports).toBe(0)
})

it('pressing Import again after the accounts step and its setup failed leaves no stale setup failure', async () => {
  const bodies: unknown[] = []
  let creates = 0
  let failing = true
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
    http.post('*/api/v1/account/create-account', () => {
      creates++
      if (creates === 2 && failing) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      return HttpResponse.json({ success: true, message: '', data: { item: { id: `made-${creates}`, folderId: 'f1' }, transaction: null } })
    }),
    http.post('*/api/v1/transaction/import-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { imported: 1, skipped: 0, errors: {} } }),
    ),
    http.post('*/api/v1/onboarding/finish-import', async ({ request }) => {
      bodies.push(await request.json())
      if (failing) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      return HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories,import'), budgetId: 'b1' } })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\na2,Savings,USD,Food,,,,,-2,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(bodies).toEqual([{ accountIds: ['made-1'] }]))
  await waitFor(() => expect(localStorage.getItem('econumo-import-finalize:u1')).toContain('"failed"'))
  failing = false
  await user.click(screen.getByRole('button', { name: 'Import 2 transactions' }))
  await waitFor(() => expect(bodies).toEqual([{ accountIds: ['made-1'] }, { accountIds: ['made-1', 'made-3'] }]))
  await waitFor(() => expect(localStorage.getItem('econumo-import-finalize:u1')).toBeNull())
})

it('a failed setup of an upload that landed no rows does not say transactions are in', async () => {
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
  )
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up0', ids: ['a9'], key: 'key-0', state: 'failed', noRows: true }]))
  renderWizard()
  expect(await screen.findByRole('alert')).toHaveTextContent("Setting up your import didn't finish.")
  expect(screen.queryByText(/Your transactions are in/)).not.toBeInTheDocument()
})

it('an import after onboarding finalises nothing', async () => {
  vi.mocked(finalizeImport).mockClear()
  const onComplete = vi.fn()
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportWizard open onClose={() => {}} onComplete={onComplete} initialFile={csv(EXPORT, 'econumo.csv')} />
    </QueryClientProvider>,
  )
  const user = userEvent.setup()
  await clickImport(user, 'Import 2 transactions')
  await waitFor(() => expect(onComplete).toHaveBeenCalled())
  await new Promise((resolve) => setTimeout(resolve, 50))
  expect(finalizeImport).not.toHaveBeenCalled()
})

it('a failed onboarding setup of an earlier upload holds the file picker until its retry lands', async () => {
  let fail = true
  const keys: string[] = []
  server.use(
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories') } })),
    http.post('*/api/v1/onboarding/finish-import', ({ request }) => {
      keys.push(request.headers.get('Idempotency-Key') ?? '')
      if (fail) return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      return HttpResponse.json({ success: true, message: '', data: { user: onboardingUser('categories,import'), budgetId: 'b1' } })
    }),
  )
  localStorage.setItem('econumo-import-finalize:u1', JSON.stringify([{ uploadId: 'up0', ids: ['a9'], key: 'key-0', state: 'failed' }]))
  renderWizard()
  const user = userEvent.setup()
  expect(await screen.findByRole('alert')).toHaveTextContent('Transactions imported. Setup is incomplete.')
  expect(screen.getByRole('button', { name: /Choose a file/ })).toBeDisabled()
  fail = false
  await user.click(screen.getByRole('button', { name: 'Retry setup' }))
  await waitFor(() => expect(screen.getByRole('button', { name: /Choose a file/ })).toBeEnabled())
  expect(keys).toEqual(['key-0'])
})

it('a retry after a lost answer sends nothing once another account has signed in', async () => {
  setToken('eco_ses_a', 'u1')
  let creates = 0
  server.use(
    http.post('*/api/v1/account/create-account', () => {
      creates++
      return HttpResponse.json({ success: false, message: 'Lost', code: 0 }, { status: 500 })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  const importButton = await screen.findByRole('button', { name: 'Import 1 transaction' })
  await user.click(importButton)
  await screen.findByRole('alert')
  await waitFor(() => expect(importButton).toBeEnabled())
  setToken('eco_ses_b', 'u2')
  await user.click(importButton)
  expect(await screen.findByText("Another account has signed in, so this form can't be saved here.")).toBeInTheDocument()
  expect(creates).toBe(1)
})

it('a visible folder made by an attempt whose answer was lost is not made again', async () => {
  const made = recordCreates()
  let folderMade = false
  let creates = 0
  server.use(
    http.get('*/api/v1/account/get-folder-list', () =>
      HttpResponse.json({
        success: true,
        message: '',
        data: { items: [{ id: 'f-hidden', name: 'Hidden', position: 0, isVisible: 0 }, ...(folderMade ? [{ id: 'f-new', name: 'All accounts', position: 1, isVisible: 1 }] : [])] },
      }),
    ),
    http.post('*/api/v1/account/create-folder', () => {
      creates++
      folderMade = true
      return HttpResponse.json({ success: false, message: 'Lost', code: 0 }, { status: 500 })
    }),
  )
  renderWizard({ initialFile: PER_ROW('a1,Travel,USD,Food,,,,,-4.5,2026-11-08 14:05:09\n') })
  const user = userEvent.setup()
  const importButton = await screen.findByRole('button', { name: 'Import 1 transaction' })
  await user.click(importButton)
  await screen.findByRole('alert')
  await waitFor(() => expect(importButton).toBeEnabled())
  await user.click(importButton)
  await waitFor(() => expect(made).toHaveLength(1))
  expect(creates).toBe(1)
  expect(made[0]).toMatchObject({ folderId: 'f-new' })
})

describe('Excel workbooks', () => {
  const BANK_SHEET = {
    xfs: [0, 14],
    columnStyles: { 0: 1 },
    rows: [
      ['Booking date', 'Amount', 'Details'],
      [46024, -5.5, 'Coffee'],
      [46025, 100, 'Salary'],
    ],
  }

  it('a workbook lands on the Account step like a CSV, read on the device, and is counted', async () => {
    renderWizard({ initialFile: await xlsxFile(BANK_SHEET, 'bank.xlsx') })
    expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_XLSX_READ)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_READ, expect.anything())
  })

  it('with AI on, a workbook takes the CSV path: the column guess is asked, never a statement read', async () => {
    window.econumoConfig = { AI_ENABLED: true, AI_STATEMENTS_ENABLED: true }
    const calls = { read: 0, columns: 0 }
    let sent = ''
    server.use(
      http.get('*/api/v1/transaction/suggest-import-columns', ({ request }) => {
        calls.columns++
        sent = new URL(request.url).searchParams.get('columns') ?? ''
        return HttpResponse.json({ success: true, message: '', data: { roles: BANK_ROLES } })
      }),
      http.post('*/api/v1/transaction/read-statement', () => {
        calls.read++
        return HttpResponse.json({ success: false, message: '', code: 400, errors: {} }, { status: 400 })
      }),
    )
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    client.setQueryData(queryKeys.user, fixtureUser)
    renderWizard({ client, initialFile: await xlsxFile(BANK_SHEET, 'bank.xlsx') })
    await waitFor(() => expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_AI_GUESS))
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls).toEqual({ read: 0, columns: 1 })
    // the date column is sent as a date, its serial number never
    const columns = JSON.parse(sent) as { name: string; type: string }[]
    expect(columns.map((c) => c.name)).toEqual(['Booking date', 'Amount', 'Details'])
    expect(columns[0].type).toBe('date')
  })

  it('reads a workbook offline', async () => {
    renderWizard()
    const input = await screen.findByLabelText('Choose a file')
    act(() => onlineManager.setOnline(false))
    onTestFinished(() => act(() => onlineManager.setOnline(true)))
    await userEvent.setup().upload(input, await xlsxFile(BANK_SHEET, 'bank.xlsx'))
    expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_XLSX_READ)
  })

  it('a broken workbook says it could not be read and is not counted', async () => {
    renderWizard({ initialFile: new File(['not a zip'], 'bank.xlsx') })
    expect(await screen.findByRole('alert')).toHaveTextContent("This file couldn't be read as a spreadsheet (CSV or Excel)")
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_XLSX_READ)
  })

  it('an old .xls is not read', async () => {
    const xls = new File([new Uint8Array([0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1, 0, 0, 0, 0])], 'old.xls', { type: 'application/vnd.ms-excel' })
    renderWizard({ initialFile: xls })
    expect(await screen.findByRole('alert')).toHaveTextContent("This file couldn't be read as a spreadsheet (CSV or Excel)")
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_XLSX_READ)
  })
})

describe('statement files', () => {
  const STATEMENT = {
    rows: [['2026-01-02', 'Coffee', '-5.50'], ['2026-01-03', 'Salary', '100.00']] as [string, string, string][],
    currency: 'USD',
    complete: 1,
  }
  const UNREADABLE = 'The statement could not be read. Try another file or enter the transactions another way.'
  const pdf = (name = 'march.pdf') => new File(['%PDF-1.4 fake'], name, { type: 'application/pdf' })
  const txt = (text: string, name = 'statement.txt') => new File([text], name, { type: 'text/plain' })
  const consent = () => screen.findByRole('dialog', { name: 'Read this statement with AI?' })
  const failure = (status: number, message: string) => () => HttpResponse.json({ success: false, message, code: status, errors: {} }, { status })

  function withStatements(reply: () => Response | Promise<Response> = () => HttpResponse.json({ success: true, message: '', data: STATEMENT })) {
    window.econumoConfig = { AI_ENABLED: true, AI_STATEMENTS_ENABLED: true }
    const calls = { read: 0, columns: 0 }
    server.use(
      http.get('*/api/v1/transaction/suggest-import-columns', () => {
        calls.columns++
        return HttpResponse.json({ success: true, message: '', data: { roles: {} } })
      }),
      http.post('*/api/v1/transaction/read-statement', () => {
        calls.read++
        return reply()
      }),
    )
    return calls
  }

  // the user is known before a file arrives, as in the app; a statement is never offered to an unknown user
  function known(user: unknown = fixtureUser) {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    client.setQueryData(queryKeys.user, user)
    return client
  }

  function deferred() {
    let release: () => void = () => {}
    const gate = new Promise<void>((resolve) => (release = resolve))
    return { gate, release }
  }

  it('a PDF asks for consent before anything is sent', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: pdf() })
    const dialog = await consent()
    expect(within(dialog).getByText('march.pdf')).toBeInTheDocument()
    expect(calls.read).toBe(0)
  })

  it('an empty text file shows the empty error, not the consent', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: txt('') })
    expect(await screen.findByRole('alert')).toHaveTextContent('This file is empty')
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls.read).toBe(0)
  })

  it('a one-record text file goes to the consent, not the empty error', async () => {
    withStatements()
    renderWizard({ client: known(), initialFile: txt('Date;Amount;Details\n') })
    await consent()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('a .csv reported as text/plain is read locally with no consent', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: new File(['Date,Amount,Details\n2026-01-02,-5.50,Coffee\n'], 'bank.csv', { type: 'text/plain' }) })
    await waitFor(() => expect(currentStep()).toHaveAccessibleName(/^Account/))
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls.read).toBe(0)
  })

  it('Cancel in the consent sends nothing and leaves an empty File step', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument())
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_DECLINED)
    expect(calls.read).toBe(0)
    expect(screen.getByLabelText('Choose a file')).toBeInTheDocument()
    expect(screen.queryByText('march.pdf')).not.toBeInTheDocument()
    expect(currentStep()).toHaveAccessibleName(/^Your file/)
  })

  it('Read with AI fills the steps from the statement and asks no column guess', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Date' })).toHaveAccessibleDescription('Jan 2, 2026')
    expect(screen.getByRole('button', { name: /^Description/ })).toHaveAccessibleDescription(/Coffee/)
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    const list = await screen.findByRole('list', { name: /transactions/i })
    expect(within(list).getByText('Coffee')).toBeInTheDocument()
    expect(within(list).getByText('Salary')).toBeInTheDocument()
    expect(calls.columns).toBe(0)
    expect(calls.read).toBe(1)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_READ, { kind: 'pdf', complete: true })
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_AI_GUESS)
    expect(screen.queryByText(/too long to read in full/)).not.toBeInTheDocument()
  })

  it('on a phone, Read with AI reads the statement and opens the step list', async () => {
    window.matchMedia = vi.fn().mockImplementation((q: string) => ({
      matches: q === '(max-width: 639px)', media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
    }))
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    expect(await screen.findByText('Tap a step to answer it or change its answer.')).toBeInTheDocument()
    expect(calls.read).toBe(1)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_DECLINED)
  })

  it('while a statement awaits consent or is read, the first-row notice is not shown', async () => {
    const { gate, release } = deferred()
    withStatements(async () => {
      await gate
      return HttpResponse.json({ success: true, message: '', data: STATEMENT })
    })
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    const dialog = await consent()
    expect(screen.queryByText("To recognize the columns, Econumo sends the file's first row to AI.")).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Read with AI' }))
    await screen.findByRole('status')
    expect(screen.queryByText("To recognize the columns, Econumo sends the file's first row to AI.")).not.toBeInTheDocument()
    release()
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
  })

  it('a statement read only in part says so on Check', async () => {
    withStatements(() => HttpResponse.json({ success: true, message: '', data: { ...STATEMENT, complete: 0 } }))
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    expect(await screen.findByText(/Only the first 2 transactions were read/)).toBeInTheDocument()
    expect(trackEvent).toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_READ, { kind: 'pdf', complete: false })
  })

  it('a statement cut short after one row says so in the singular', async () => {
    withStatements(() => HttpResponse.json({ success: true, message: '', data: { ...STATEMENT, rows: STATEMENT.rows.slice(0, 1), complete: 0 } }))
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    expect(await screen.findByText(/Only the first transaction was read;/)).toBeInTheDocument()
  })

  it('shows unreadable and stays on file', async () => {
    withStatements(failure(400, UNREADABLE))
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(UNREADABLE)
    expect(currentStep()).toHaveAccessibleName(/^Your file/)
    expect(screen.getByRole('button', { name: /^Account/ })).toBeDisabled()
  })

  it('a replayed read (409) says the statement could not be read, not that the operation is locked', async () => {
    withStatements(failure(409, 'Operation is locked'))
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(UNREADABLE)
    expect(screen.queryByText('Operation is locked')).not.toBeInTheDocument()
  })

  it('over the rate limit shows its message', async () => {
    withStatements(failure(429, 'Too many attempts. Try again later.'))
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts. Try again later.')
  })

  it('ignores a statement answer after cancel', async () => {
    const { gate, release } = deferred()
    withStatements(async () => {
      await gate
      return HttpResponse.json({ success: true, message: '', data: STATEMENT })
    })
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('Reading your file…')
    expect(screen.getByText('march.pdf')).toBeInTheDocument()
    await user.click(within(status).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    await act(async () => {
      release()
      await new Promise((resolve) => setTimeout(resolve, 20))
    })
    expect(screen.queryByRole('heading', { name: 'Which account are these transactions from?' })).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText('march.pdf')).not.toBeInTheDocument()
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_READ, expect.anything())
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.TRANSACTION_IMPORT_STATEMENT_DECLINED)
  })

  it('ignores a statement answer after close and reopen', async () => {
    const { gate, release } = deferred()
    withStatements(async () => {
      await gate
      return HttpResponse.json({ success: true, message: '', data: STATEMENT })
    })
    const client = known()
    const onClose = vi.fn()
    const view = (open: boolean, initialFile?: File) => (
      <QueryClientProvider client={client}>
        <ImportWizard open={open} onClose={onClose} onComplete={vi.fn()} initialFile={initialFile} />
      </QueryClientProvider>
    )
    const file = pdf()
    const { rerender } = render(view(true, file))
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    await screen.findByRole('status')
    await user.click(screen.getByRole('button', { name: 'Close' }))
    expect(onClose).toHaveBeenCalled()
    rerender(view(false))
    rerender(view(true))
    await screen.findByLabelText('Choose a file')
    await act(async () => {
      release()
      await new Promise((resolve) => setTimeout(resolve, 20))
    })
    expect(screen.queryByRole('heading', { name: 'Which account are these transactions from?' })).not.toBeInTheDocument()
    expect(screen.queryByText('march.pdf')).not.toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('while the user is not known yet, a PDF is not offered to AI and never read as a spreadsheet', async () => {
    const calls = withStatements()
    server.use(http.get('*/api/v1/user/get-user-data', async () => {
      await delay('infinite')
      return HttpResponse.json({})
    }))
    renderWizard({ initialFile: pdf() })
    expect(await screen.findByRole('alert')).toHaveTextContent("This file couldn't be read as a spreadsheet (CSV or Excel)")
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls.read).toBe(0)
  })

  it('switching "Analyze import files" off while the consent is open disables Read with AI', async () => {
    const calls = withStatements()
    const client = known()
    renderWizard({ client, initialFile: pdf() })
    const dialog = await consent()
    expect(within(dialog).getByRole('button', { name: 'Read with AI' })).toBeEnabled()
    act(() => client.setQueryData(queryKeys.user, { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_import_files', value: '0' }] }))
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Read with AI' })).toBeDisabled())
    expect(calls.read).toBe(0)
  })

  it('the picker takes statements only while they are offered', async () => {
    window.econumoConfig = { AI_ENABLED: true }
    const { unmount } = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ImportWizard open onClose={() => {}} onComplete={vi.fn()} />
      </QueryClientProvider>,
    )
    expect(await screen.findByLabelText('Choose a file')).toHaveAttribute('accept', TABLE_ACCEPT)
    expect(screen.getByText('A CSV or Excel (.xlsx) file, up to 10 MB')).toBeInTheDocument()
    unmount()
    withStatements()
    renderWizard()
    await waitFor(() => expect(screen.getByLabelText('Choose a file')).toHaveAttribute('accept', STATEMENT_ACCEPT))
    expect(screen.getByText('CSV, Excel, PDF, a photo of a statement or a text file')).toBeInTheDocument()
  })

  it('a new account for a USD statement is made in USD, whatever the user’s own currency', async () => {
    withStatements()
    const eurUser = { ...fixtureUser, options: fixtureUser.options.map((o) => (o.name === 'currency_id' ? { ...o, value: 'cur-eur' } : o.name === 'currency' ? { ...o, value: 'EUR' } : o)) }
    server.use(...coreHandlers({ user: eurUser }))
    const made = recordCreates()
    renderWizard({ client: known(eurUser), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    await toCheckWithNewAccount(user)
    await clickImport(user, 'Import 2 transactions')
    await waitFor(() => expect(made).toHaveLength(1))
    expect(made[0]).toMatchObject({ currencyId: 'cur-usd' })
  })

  it('an existing account in another currency gets a note; there is no per-row account', async () => {
    withStatements()
    renderWizard({ client: known(), initialFile: pdf() })
    const user = userEvent.setup()
    await user.click(within(await consent()).getByRole('button', { name: 'Read with AI' }))
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    expect(screen.queryByRole('radio', { name: 'Each row says which account' })).not.toBeInTheDocument()
    const note = 'This statement is in USD; the account is in EUR. Amounts are imported as they are.'
    await user.click(screen.getByRole('radio', { name: 'Bank' }))
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Euro Stash' }))
    expect(screen.getByText(note)).toBeInTheDocument()
  })

  it('a text file that reads as a table takes the CSV path', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: txt(BANK) })
    expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
    expect(calls.columns).toBe(1)
    expect(calls.read).toBe(0)
  })

  it('a plain text file asks for consent', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: txt('Statement for March\n02.01 Coffee 5.50\n03.01 Salary 100.00\n') })
    expect(await consent()).toBeInTheDocument()
    expect(calls.columns).toBe(0)
    expect(calls.read).toBe(0)
  })

  it('a prose statement whose first line holds a comma asks for consent', async () => {
    const calls = withStatements()
    renderWizard({ client: known(), initialFile: txt('ACME Bank, N.A.\nStatement for March\n02.01 Coffee 5.50\n03.01 Salary 100.00\n') })
    expect(await consent()).toBeInTheDocument()
    expect(calls.columns).toBe(0)
    expect(calls.read).toBe(0)
  })

  function withoutStatements() {
    window.econumoConfig = { AI_ENABLED: true }
    const calls = { read: 0 }
    server.use(
      http.get('*/api/v1/transaction/suggest-import-columns', () => HttpResponse.json({ success: true, message: '', data: { roles: {} } })),
      http.post('*/api/v1/transaction/read-statement', () => {
        calls.read++
        return HttpResponse.json({ success: true, message: '', data: STATEMENT })
      }),
    )
    return calls
  }

  it('with statements not offered a text table loads as before', async () => {
    const calls = withoutStatements()
    renderWizard({ client: known(), initialFile: txt(BANK) })
    expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls.read).toBe(0)
  })

  it('with statements not offered a prose text file is never read as a statement', async () => {
    const calls = withoutStatements()
    renderWizard({ client: known(), initialFile: txt('ACME Bank, N.A.\nStatement for March\n02.01 Coffee 5.50\n') })
    await screen.findByLabelText('Choose a file')
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 50))
    })
    expect(screen.queryByRole('dialog', { name: 'Read this statement with AI?' })).not.toBeInTheDocument()
    expect(calls.read).toBe(0)
  })
})

describe('rules and AI', () => {
  const answerRows = (req: ClassifyRowsRequestDto, byText: Record<string, Partial<ClassifyRowResultDto>> = {}): ClassifyRowsResultDto => ({
    rows: req.rows.map((row) => ({ key: row.key, skip: false, skipRuleId: null, category: null, payee: null, tag: null, labels: [], ...byText[row.text] })),
    aiSkipped: '',
    aiCapped: 0,
    canCreate: true,
  })

  function onClassify(answer: (req: ClassifyRowsRequestDto, n: number) => ClassifyRowsResultDto | Promise<ClassifyRowsResultDto>) {
    const seen: ClassifyRowsRequestDto[] = []
    server.use(
      http.post('*/api/v1/import/classify-rows', async ({ request }) => {
        const req = (await request.json()) as ClassifyRowsRequestDto
        seen.push(req)
        return HttpResponse.json({ success: true, message: '', data: await answer(req, seen.length) })
      }),
    )
    return seen
  }

  const importButton = () => screen.getByRole('button', { name: /^Import \d+ transactions?$/ })
  const rule = (name: string) => ({ category: { id: `c-${name}`, name, by: 'rule' as const, isNew: false } })

  it('import waits for the current classification; an answer for an account no longer chosen never lands', async () => {
    withAi(BANK_ROLES)
    const releases: (() => void)[] = []
    const seen = onClassify(
      (req) => new Promise((resolve) => releases.push(() => resolve(answerRows(req, { Coffee: rule(req.accountId === null ? 'Old' : 'Newer') })))),
    )
    renderWizard({ initialFile: csv(BANK) })
    const user = userEvent.setup()
    await toCheckWithNewAccount(user)
    await waitFor(() => expect(seen).toHaveLength(1))
    expect(screen.getByRole('status')).toHaveTextContent(/^Finding categories and payees with/)
    expect(importButton()).toBeDisabled()

    await user.click(screen.getByRole('button', { name: /^Account/ }))
    await user.click(screen.getByRole('radio', { name: 'An account I already have' }))
    await user.click(screen.getByRole('radio', { name: 'Cash' }))
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1].accountId).toBe('a1')

    act(() => releases[0]())
    await new Promise((r) => setTimeout(r, 30))
    expect(checkText()).not.toContain('Old')
    expect(importButton()).toBeDisabled()
    act(() => releases[1]())
    await waitFor(() => expect(checkText()).toContain('Newer'))
    expect(importButton()).toBeEnabled()
  })

  it('nothing is asked before Check, and Check opened again with the same answers asks nothing again', async () => {
    withAi(BANK_ROLES)
    const seen = onClassify((req) => answerRows(req, { Coffee: rule('Food') }))
    renderWizard({ initialFile: csv(BANK) })
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    await user.click(screen.getByRole('radio', { name: 'A new account' }))
    await user.type(screen.getByLabelText('Account name'), 'statement')
    await user.click(screen.getByRole('button', { name: /^Payee/ }))
    await new Promise((r) => setTimeout(r, 30))
    expect(seen).toHaveLength(0)
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(checkText()).toContain('Food'))
    await user.click(screen.getByRole('button', { name: /^Date/ }))
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(checkText()).toContain('Food'))
    expect(seen).toHaveLength(1)
  })

  it('the metric counts what Check applies, once per landed answer', async () => {
    withAiDecisions(BANK_ROLES)
    onClassify((req) => answerRows(req, { Coffee: rule('Food'), Salary: { payee: { id: 'p1', name: 'Acme', by: 'ai', isNew: false } } }))
    renderWizard({ initialFile: csv(BANK) })
    const user = userEvent.setup()
    await toCheckWithNewAccount(user)
    await waitFor(() => expect(checkText()).toContain('Acme'))
    const classified = () => vi.mocked(trackEvent).mock.calls.filter(([name]) => name === METRICS.TRANSACTION_IMPORT_CLASSIFY)
    expect(classified()).toEqual([[METRICS.TRANSACTION_IMPORT_CLASSIFY, { rules: true, ai: true, rulesCount: '1-9', aiCount: '1-9' }]])
    await user.click(screen.getByRole('button', { name: /^Date/ }))
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(checkText()).toContain('Acme'))
    expect(classified()).toHaveLength(1)
  })

  it('with Auto-categorize off only the rules are asked, and the steps offer no AI', async () => {
    server.use(
      ...coreHandlers({ user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_fill', value: '0' }] } }),
    )
    withAi(BANK_ROLES)
    const seen = onClassify((req) => answerRows(req, { Coffee: rule('Food') }))
    renderWizard({ initialFile: csv(BANK) })
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    await user.click(screen.getByRole('radio', { name: 'A new account' }))
    await user.type(screen.getByLabelText('Account name'), 'statement')
    await user.click(screen.getByRole('button', { name: /^Payee/ }))
    expect(screen.queryByRole('checkbox', { name: 'Match my payees with AI' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^Category/ }))
    expect(screen.queryByRole('radio', { name: 'Match my categories with AI' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(checkText()).toContain('Food'))
    expect(seen[0].options).toEqual({ aiCategories: false, newCategories: false, aiPayees: false, newPayees: false })
  })

  it('choosing AI for categories asks for it, and says so in the step list', async () => {
    withAiDecisions(BANK_ROLES)
    const seen = onClassify((req) => answerRows(req))
    renderWizard({ initialFile: csv(BANK) })
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Which account are these transactions from?' })
    await user.click(screen.getByRole('radio', { name: 'A new account' }))
    await user.type(screen.getByLabelText('Account name'), 'statement')
    await user.click(screen.getByRole('button', { name: /^Category/ }))
    await user.click(screen.getByRole('radio', { name: 'Match my categories with AI' }))
    expect(screen.getByRole('checkbox', { name: 'Create new categories when none fits' })).toBeChecked()
    expect(screen.getByRole('button', { name: 'Category' })).toHaveAccessibleDescription('Matched with AI')
    await user.click(screen.getByRole('button', { name: /^Check/ }))
    await waitFor(() => expect(seen).toHaveLength(1))
    expect(seen[0].options).toEqual({ aiCategories: true, newCategories: true, aiPayees: true, newPayees: true })
  })

  it('accounts from a column ask nothing', async () => {
    const seen = onClassify((req) => answerRows(req))
    renderWizard({ initialFile: csv(EXPORT, 'econumo.csv') })
    expect(await screen.findByRole('button', { name: 'Import 2 transactions' })).toBeEnabled()
    await new Promise((r) => setTimeout(r, 30))
    expect(seen).toHaveLength(0)
  })
})
