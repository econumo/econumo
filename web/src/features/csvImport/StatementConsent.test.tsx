import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { StatementConsent } from './StatementConsent'

beforeEach(() => {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})
afterEach(() => act(() => onlineManager.setOnline(true)))

function setup(eligible = true) {
  const onCancel = vi.fn()
  const onConfirm = vi.fn()
  render(<StatementConsent open fileName="march.pdf" eligible={eligible} onCancel={onCancel} onConfirm={onConfirm} />)
  return { onCancel, onConfirm }
}

describe('StatementConsent', () => {
  it('says what the AI will see', () => {
    setup()
    expect(screen.getByText(/The AI will see the whole file/)).toBeInTheDocument()
    expect(screen.getByText('march.pdf')).toBeInTheDocument()
  })

  it('cancel calls only onCancel', async () => {
    const { onCancel, onConfirm } = setup()
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(onCancel).toHaveBeenCalledTimes(1)
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it('confirm calls onConfirm', async () => {
    const { onConfirm } = setup()
    await userEvent.click(screen.getByRole('button', { name: 'Read with AI' }))
    expect(onConfirm).toHaveBeenCalledTimes(1)
  })

  it('confirm is disabled when not eligible', () => {
    setup(false)
    expect(screen.getByRole('button', { name: 'Read with AI' })).toBeDisabled()
  })

  it('confirm is disabled offline', () => {
    act(() => onlineManager.setOnline(false))
    setup()
    expect(screen.getByRole('button', { name: 'Read with AI' })).toBeDisabled()
  })
})
