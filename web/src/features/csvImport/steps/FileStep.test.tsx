import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { FileStep } from './FileStep'

const base = { fileName: null, error: null, onFile: () => {} }

describe('FileStep', () => {
  it('passes accept to the input and defaults to CSV and Excel', () => {
    const { rerender } = render(<FileStep {...base} />)
    expect(screen.getByLabelText('Choose a file')).toHaveAttribute('accept', '.csv,text/csv,.xlsx,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')
    rerender(<FileStep {...base} accept=".csv,.pdf" />)
    expect(screen.getByLabelText('Choose a file')).toHaveAttribute('accept', '.csv,.pdf')
  })

  it('swaps the hint for statements', () => {
    const { rerender } = render(<FileStep {...base} />)
    expect(screen.getByText('A CSV or Excel (.xlsx) file, up to 10 MB')).toBeInTheDocument()
    rerender(<FileStep {...base} statements />)
    expect(screen.getByText('CSV, Excel, PDF, a photo of a statement or a text file')).toBeInTheDocument()
  })

  it('renders the server error and the unsupported error in the alert', () => {
    const { rerender } = render(<FileStep {...base} serverError="The AI is busy" />)
    expect(screen.getByRole('alert')).toHaveTextContent('The AI is busy')
    rerender(<FileStep {...base} error="unsupported" />)
    expect(screen.getByRole('alert')).toHaveTextContent("This file can't be read.")
    rerender(<FileStep {...base} error="too_many_cells" />)
    expect(screen.getByRole('alert')).toHaveTextContent('This spreadsheet is too large to import. Try a sheet with fewer rows or columns.')
  })

  it('offers Cancel while reading', async () => {
    const onCancelReading = vi.fn()
    const { rerender } = render(<FileStep {...base} fileName="a.pdf" onCancelReading={onCancelReading} />)
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull()
    rerender(<FileStep {...base} fileName="a.pdf" reading onCancelReading={onCancelReading} />)
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(onCancelReading).toHaveBeenCalledTimes(1)
  })
})
