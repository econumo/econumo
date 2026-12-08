import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { xlsxFile } from '@/test/xlsx'
import { queryKeys } from '@/app/queryKeys'
import { ImportStep } from './ImportStep'

const CSV = 'Account,Date,Amount\nCash,2026-01-02,-5.5\n'

let queryClient: QueryClient

function renderStep(onSkip = vi.fn().mockResolvedValue(undefined)) {
  server.use(...coreHandlers())
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <ImportStep onDone={vi.fn()} onSkip={onSkip} />
    </QueryClientProvider>,
  )
  return screen.getByRole('button', { name: 'Import your data' })
}

const files = (file: File) => ({ dataTransfer: { files: [file], types: ['Files'], dropEffect: 'none' } })

beforeEach(() => {
  window.econumoConfig = {}
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('highlights the zone while a file is dragged over it', () => {
  const zone = renderStep()
  const file = new File([CSV], 'bank.csv', { type: 'text/csv' })
  fireEvent.dragOver(zone, files(file))
  expect(zone).toHaveAttribute('data-dragging', 'true')
  fireEvent.dragLeave(zone, { relatedTarget: document.body })
  expect(zone).not.toHaveAttribute('data-dragging')
})

it('a dropped CSV opens the import dialog with the file already parsed', async () => {
  const zone = renderStep()
  fireEvent.drop(zone, files(new File([CSV], 'bank.csv', { type: 'text/csv' })))
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
})

it('a dropped CSV reported as text/plain is accepted with statements off', async () => {
  const zone = renderStep()
  fireEvent.drop(zone, files(new File([CSV], 'bank.csv', { type: 'text/plain' })))
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
})

it('a dropped Excel workbook opens the import dialog with statements off', async () => {
  const zone = renderStep()
  const workbook = await xlsxFile({ rows: [['Account', 'Date', 'Amount'], ['Cash', '2026-01-02', -5.5]] }, 'bank.xlsx')
  fireEvent.drop(zone, files(workbook))
  expect(await screen.findByRole('heading', { name: 'Which account are these transactions from?' })).toBeInTheDocument()
  expect(screen.queryByText('Only CSV and Excel (.xlsx) files can be imported here.')).not.toBeInTheDocument()
})

it('a dropped old .xls gets the hint', () => {
  const zone = renderStep()
  fireEvent.drop(zone, files(new File(['x'], 'old.xls', { type: 'application/vnd.ms-excel' })))
  expect(screen.getByRole('alert')).toHaveTextContent('Only CSV and Excel (.xlsx) files can be imported here.')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('ignores a dropped file that is not a CSV, with a hint', () => {
  const zone = renderStep()
  fireEvent.drop(zone, files(new File(['x'], 'photo.png', { type: 'image/png' })))
  expect(screen.getByRole('alert')).toHaveTextContent('Only CSV and Excel (.xlsx) files can be imported here.')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('a click on the zone opens the dialog with the file picker', async () => {
  const zone = renderStep()
  await userEvent.setup().click(zone)
  expect(await screen.findByLabelText('Choose a file')).toBeInTheDocument()
  expect(screen.queryByRole('heading', { name: 'Which account are these transactions from?' })).not.toBeInTheDocument()
})

it('the footer has Skip on the left and "I don\'t have one" on the right, both skipping the step, and no Import button', async () => {
  const onSkip = vi.fn().mockResolvedValue(undefined)
  renderStep(onSkip)
  const user = userEvent.setup()
  const skipButton = screen.getByRole('button', { name: 'Skip' })
  const none = screen.getByRole('button', { name: "I don't have one" })
  expect(skipButton.parentElement).toBe(none.parentElement)
  expect(skipButton.compareDocumentPosition(none) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Import' })).not.toBeInTheDocument()
  await user.click(skipButton)
  await user.click(none)
  expect(onSkip).toHaveBeenCalledTimes(2)
})

it('a dropped PDF opens the import dialog when statements are offered', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_STATEMENTS_ENABLED: true }
  const zone = renderStep()
  // statements are offered once the user's settings have loaded
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.user)).toBeDefined())
  fireEvent.drop(zone, files(new File(['%PDF-1.4'], 'march.pdf', { type: 'application/pdf' })))
  expect(await screen.findByRole('dialog', { name: 'Read this statement with AI?' })).toBeInTheDocument()
  expect(screen.queryByText('Only CSV and Excel (.xlsx) files can be imported here.')).not.toBeInTheDocument()
})

it('without statements a dropped PDF gets the not-CSV hint', () => {
  window.econumoConfig = { AI_ENABLED: true }
  const zone = renderStep()
  fireEvent.drop(zone, files(new File(['%PDF-1.4'], 'march.pdf', { type: 'application/pdf' })))
  expect(screen.getByRole('alert')).toHaveTextContent('Only CSV and Excel (.xlsx) files can be imported here.')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('with AI on but statements off, a dropped text file is refused and nothing is asked', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_STATEMENTS_ENABLED: false }
  let asked = 0
  const zone = renderStep()
  server.use(
    http.get('*/api/v1/transaction/suggest-import-columns', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { roles: {} } })
    }),
    http.post('*/api/v1/transaction/read-statement', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { rows: [], currency: null, complete: 1 } })
    }),
  )
  fireEvent.drop(zone, files(new File(['Date,Amount,Details\n2026-01-02,-5.50,Coffee\n'], 'bank.txt', { type: 'text/plain' })))
  expect(screen.getByRole('alert')).toHaveTextContent('Only CSV and Excel (.xlsx) files can be imported here.')
  await new Promise((resolve) => setTimeout(resolve, 20))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(asked).toBe(0)
})
