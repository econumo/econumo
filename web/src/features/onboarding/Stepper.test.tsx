import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Stepper } from './Stepper'
import type { OnboardingStep } from './useOnboardingSteps'

function mockViewport(compact: boolean) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: q.includes('1023') ? compact : false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

const steps: OnboardingStep[] = [
  { key: 'categories', state: 'done' },
  { key: 'accounts', state: 'skipped' },
  { key: 'plan', state: 'open' },
  { key: 'notifications', state: 'open' },
]

it('desktop shows every step with its state and marks the selected one current', () => {
  mockViewport(false)
  render(<Stepper steps={steps} current="plan" onSelect={() => undefined} />)
  const item = (name: string) => screen.getByRole('button', { name: new RegExp(name) })
  expect(item('Categories')).toHaveAttribute('data-state', 'done')
  expect(screen.getByTestId('step-check-categories')).toBeInTheDocument()
  expect(item('Accounts')).toHaveAttribute('data-state', 'skipped')
  expect(item('Budget & plan')).toHaveAttribute('data-state', 'current')
  expect(item('Budget & plan')).toHaveAttribute('aria-current', 'step')
  expect(item('Notifications')).toHaveAttribute('data-state', 'open')
  // the state is spoken, not only coloured
  expect(item('Categories')).toHaveAccessibleName(/Categories.*, done/)
  expect(item('Accounts')).toHaveAccessibleName(/Accounts.*, skipped/)
  expect(item('Budget & plan')).not.toHaveAccessibleName(/done|skipped/)
  expect(screen.queryByText('optional')).not.toBeInTheDocument()
  expect(screen.queryByText(/Getting started ·/)).not.toBeInTheDocument()
})

it('selecting a step reports its key', async () => {
  mockViewport(false)
  const onSelect = vi.fn()
  render(<Stepper steps={steps} current="plan" onSelect={onSelect} />)
  await userEvent.click(screen.getByRole('button', { name: /Accounts/ }))
  expect(onSelect).toHaveBeenCalledWith('accounts')
})

it('a done step is read-only: it keeps its tick and says done, but cannot be selected', async () => {
  mockViewport(false)
  const onSelect = vi.fn()
  render(<Stepper steps={steps} current="plan" onSelect={onSelect} />)
  const done = screen.getByRole('button', { name: /Categories/ })
  expect(done).toHaveAttribute('aria-disabled', 'true')
  expect(done).not.toHaveClass('hover:text-foreground')
  expect(done).toHaveAccessibleName(/, done/)
  expect(screen.getByRole('button', { name: /Accounts/ })).not.toHaveAttribute('aria-disabled')
  await userEvent.click(done)
  expect(onSelect).not.toHaveBeenCalled()
})

it('a skipped Notifications step is locked like a done one; other skipped steps stay selectable', async () => {
  mockViewport(false)
  const onSelect = vi.fn()
  const withSkippedNotifications: OnboardingStep[] = [...steps.slice(0, 3), { key: 'notifications', state: 'skipped' }]
  render(<Stepper steps={withSkippedNotifications} current="plan" onSelect={onSelect} />)
  const notifications = screen.getByRole('button', { name: /Notifications/ })
  expect(notifications).toHaveAttribute('aria-disabled', 'true')
  expect(notifications).toHaveAttribute('data-state', 'skipped')
  await userEvent.click(notifications)
  expect(onSelect).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: /Accounts/ }))
  expect(onSelect).toHaveBeenCalledWith('accounts')
})

it('compact shows the position and a segmented bar that also selects', async () => {
  mockViewport(true)
  const onSelect = vi.fn()
  render(<Stepper steps={steps} current="plan" onSelect={onSelect} />)
  expect(screen.getByText('Getting started · 3 of 4')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Budget & plan' })).toHaveAttribute('data-state', 'current')
  expect(screen.getByRole('button', { name: 'Categories, done' })).toHaveAttribute('data-state', 'done')
  expect(screen.getByRole('button', { name: 'Accounts, skipped' })).toHaveAttribute('data-state', 'skipped')
  // a 24px tall tap target around the thin bar
  expect(screen.getByRole('button', { name: 'Budget & plan' })).toHaveClass('h-6')
  await userEvent.click(screen.getByRole('button', { name: 'Categories, done' }))
  expect(onSelect).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole('button', { name: 'Accounts, skipped' }))
  expect(onSelect).toHaveBeenCalledWith('accounts')
})

it('with no step current (waiting on the phone), none is marked current', () => {
  mockViewport(false)
  const answered: OnboardingStep[] = steps.map((s) => ({ ...s, state: s.state === 'open' ? 'skipped' : s.state }))
  render(<Stepper steps={answered} current={null} onSelect={() => undefined} />)
  expect(screen.queryByRole('button', { current: 'step' })).not.toBeInTheDocument()
})
