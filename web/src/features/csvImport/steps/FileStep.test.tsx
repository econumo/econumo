import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { FileStep } from './FileStep'

const base = { fileName: null, error: null, onFile: () => {} }

describe('FileStep', () => {
  it('passes accept to the input and defaults to csv', () => {
    const { rerender } = render(<FileStep {...base} />)
    expect(screen.getByLabelText('Choose a file')).toHaveAttribute('accept', '.csv,text/csv')
    rerender(<FileStep {...base} accept=".csv,.pdf" />)
    expect(screen.getByLabelText('Choose a file')).toHaveAttribute('accept', '.csv,.pdf')
  })

  it('swaps the hint for statements', () => {
    const { rerender } = render(<FileStep {...base} />)
    expect(screen.getByText('A spreadsheet file (CSV), up to 10 MB')).toBeInTheDocument()
    rerender(<FileStep {...base} statements />)
    expect(screen.getByText('CSV, PDF, a photo of a statement or a text file')).toBeInTheDocument()
  })

  it('shows the incomplete notice with the count', () => {
    render(<FileStep {...base} incomplete={40} />)
    expect(screen.getByText(/Only the first 40 transactions were read/)).toBeInTheDocument()
  })

  it('renders the server error and the unsupported error in the alert', () => {
    const { rerender } = render(<FileStep {...base} serverError="The AI is busy" />)
    expect(screen.getByRole('alert')).toHaveTextContent('The AI is busy')
    rerender(<FileStep {...base} error="unsupported" />)
    expect(screen.getByRole('alert')).toHaveTextContent("This file can't be read.")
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
