import { act, render, screen } from '@testing-library/react'
import { StepFooter } from './StepFooter'
import { StepFooterNote } from './stepFooterNote'

it('pins the buttons to the bottom and shows its border only while content runs under it', () => {
  let report: (entries: { isIntersecting: boolean }[]) => void = () => undefined
  const observe = vi.fn()
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: typeof report) {
        report = cb
      }
      observe = observe
      disconnect = vi.fn()
    },
  )
  render(
    <StepFooter>
      <button type="button">Skip</button>
      <button type="button">Save and continue</button>
    </StepFooter>,
  )
  const footer = screen.getByTestId('step-footer')
  expect(footer).toHaveClass('sticky', '-bottom-4')
  expect(footer).toContainElement(screen.getByRole('button', { name: 'Save and continue' }))
  expect(observe).toHaveBeenCalledTimes(1)
  expect(footer).not.toHaveAttribute('data-stuck')
  act(() => report([{ isIntersecting: false }]))
  expect(footer).toHaveAttribute('data-stuck', 'true')
  act(() => report([{ isIntersecting: true }]))
  expect(footer).not.toHaveAttribute('data-stuck')
  vi.unstubAllGlobals()
})

it('shows the page\'s note right above the bar, and a spacer before both only when pinned', () => {
  const { rerender } = render(
    <StepFooterNote.Provider value={<p>Setup is incomplete.</p>}>
      <StepFooter>
        <span />
      </StepFooter>
    </StepFooterNote.Provider>,
  )
  expect(screen.getByText('Setup is incomplete.').nextElementSibling).toBe(screen.getByTestId('step-footer'))
  expect(screen.queryByTestId('step-footer-spacer')).not.toBeInTheDocument()
  rerender(
    <StepFooterNote.Provider value={<p>Setup is incomplete.</p>}>
      <StepFooter pinned>
        <span />
      </StepFooter>
    </StepFooterNote.Provider>,
  )
  expect(screen.getByTestId('step-footer-spacer').nextElementSibling).toBe(screen.getByText('Setup is incomplete.'))
})
