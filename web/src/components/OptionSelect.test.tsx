import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { OptionSelect } from './OptionSelect'

function mockPhone(matches: boolean) {
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
}

const OPTIONS = [
  { value: 'monthly', label: 'Monthly' },
  { value: 'weekly', label: 'Weekly' },
]

function renderSelect() {
  const onValueChange = vi.fn()
  render(<OptionSelect aria-label="Schedule" title="Schedule" value="monthly" onValueChange={onValueChange} options={OPTIONS} />)
  return { onValueChange }
}

it('on a phone it opens the picker sheet, with no search, and a pick closes it', async () => {
  mockPhone(true)
  const user = userEvent.setup()
  const { onValueChange } = renderSelect()
  // the visible choice is part of the name: an aria-label alone would hide it
  const trigger = screen.getByRole('button', { name: 'Schedule, Monthly' })
  expect(trigger).toHaveTextContent('Monthly')
  await user.click(trigger)
  const sheet = await screen.findByRole('dialog', { name: 'Schedule' })
  expect(within(sheet).queryByRole('textbox')).not.toBeInTheDocument()
  expect(within(sheet).getByRole('option', { name: 'Monthly' })).toHaveAttribute('data-checked', 'true')
  await user.click(within(sheet).getByRole('option', { name: 'Weekly' }))
  expect(onValueChange).toHaveBeenCalledWith('weekly')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('on a desktop it is the dropdown', () => {
  mockPhone(false)
  renderSelect()
  expect(screen.getByRole('combobox', { name: 'Schedule' })).toHaveTextContent('Monthly')
})

// a short list has no search: the list takes focus, so a hardware keyboard works
it('on a phone ↓ and Enter pick from the sheet without a search', async () => {
  mockPhone(true)
  const user = userEvent.setup()
  const { onValueChange } = renderSelect()
  await user.click(screen.getByRole('button', { name: 'Schedule, Monthly' }))
  await screen.findByRole('dialog', { name: 'Schedule' })
  await user.keyboard('{ArrowDown}{Enter}')
  expect(onValueChange).toHaveBeenCalledWith('weekly')
})

// as a dropdown does: the highlight starts at the current choice, so opening
// and pressing Enter keeps it rather than picking the first option
it('on a phone Enter right after opening keeps the current choice', async () => {
  mockPhone(true)
  const user = userEvent.setup()
  const onValueChange = vi.fn()
  render(<OptionSelect aria-label="Schedule" title="Schedule" value="weekly" onValueChange={onValueChange} options={OPTIONS} />)
  await user.click(screen.getByRole('button', { name: 'Schedule, Weekly' }))
  await screen.findByRole('dialog', { name: 'Schedule' })
  await user.keyboard('{Enter}')
  expect(onValueChange).toHaveBeenCalledWith('weekly')
  expect(onValueChange).not.toHaveBeenCalledWith('monthly')
})

it('on a phone the trigger is named by its label alone while nothing is chosen', () => {
  mockPhone(true)
  render(<OptionSelect aria-label="Schedule" title="Schedule" value="" onValueChange={vi.fn()} options={OPTIONS} />)
  expect(screen.getByRole('button', { name: 'Schedule' })).toBeInTheDocument()
})

it('a controlled open state opens the picker on both layouts', async () => {
  for (const phone of [true, false]) {
    mockPhone(phone)
    const onOpenChange = vi.fn()
    const { unmount } = render(
      <OptionSelect aria-label="Schedule" title="Schedule" value="monthly" onValueChange={vi.fn()} options={OPTIONS} open onOpenChange={onOpenChange} />,
    )
    expect(await screen.findByRole(phone ? 'dialog' : 'listbox')).toBeInTheDocument()
    unmount()
  }
})
