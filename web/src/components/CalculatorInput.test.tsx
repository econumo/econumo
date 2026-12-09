import { useState, type ReactNode } from 'react'
import { fireEvent, render as rtlRender, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { fixtureUser } from '@/test/fixtures'
import { recipeJson, type NumberRecipe } from '@/lib/numberFormat/recipe'
import { CalculatorInput } from './CalculatorInput'

const RU: NumberRecipe = { locale: 'ru-RU', decimal: ',', group: '\u00a0', groupSizes: [3], minGrouping: 2, symbol: 'after', space: true }

function render(ui: ReactNode, recipe?: NumberRecipe) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const options = fixtureUser.options.filter((o) => o.name !== 'number_format')
  queryClient.setQueryData(queryKeys.user, {
    ...fixtureUser,
    options: recipe ? [...options, { name: 'number_format', value: recipeJson(recipe) }] : options,
  } as CurrentUserDto)
  return rtlRender(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
}

function mockViewport(mobile: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query.includes('767') ? mobile : false,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

function Harness({ onSubmit = () => {}, initial = '', labels }: { onSubmit?: () => void; initial?: string; labels?: string[] }) {
  const [value, setValue] = useState(initial)
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        onSubmit()
      }}
    >
      <CalculatorInput aria-label="Amount" value={value} onChange={setValue} labels={labels} />
      <button type="submit">save</button>
    </form>
  )
}

it('evaluates when the user types =', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  render(<Harness />)
  await user.type(screen.getByLabelText('Amount'), '5+3*2=')
  expect(screen.getByLabelText('Amount')).toHaveValue('11')
})

it('Enter evaluates a pending formula instead of submitting', async () => {
  mockViewport(false)
  const onSubmit = vi.fn()
  const user = userEvent.setup()
  render(<Harness onSubmit={onSubmit} />)
  await user.type(screen.getByLabelText('Amount'), '5+5{Enter}')
  expect(screen.getByLabelText('Amount')).toHaveValue('10')
  expect(onSubmit).not.toHaveBeenCalled()
})

it('Enter on a plain number submits the form', async () => {
  mockViewport(false)
  const onSubmit = vi.fn()
  const user = userEvent.setup()
  render(<Harness onSubmit={onSubmit} />)
  await user.type(screen.getByLabelText('Amount'), '42{Enter}')
  expect(onSubmit).toHaveBeenCalled()
})

it('leaves an invalid trailing-operator value as typed', async () => {
  mockViewport(false)
  const user = userEvent.setup()
  render(<Harness />)
  await user.type(screen.getByLabelText('Amount'), '5+')
  expect(screen.getByLabelText('Amount')).toHaveValue('5+')
})

it('keypad is always mounted — hiding it on blur shifted the layout and ate the first tap below', () => {
  render(<Harness />)
  // no focus at all: the operator row must still be there
  expect(screen.getByRole('button', { name: '×' })).toBeInTheDocument()
})

it('mobile keypad appends operators and = evaluates', async () => {
  mockViewport(true)
  const user = userEvent.setup()
  render(<Harness />)
  const input = screen.getByLabelText('Amount')
  await user.type(input, '6')
  await user.click(screen.getByRole('button', { name: '×' }))
  await user.type(input, '7')
  await user.click(screen.getByRole('button', { name: '=' }))
  expect(input).toHaveValue('42')
})

describe('a plain literal keeps every digit', () => {
  const literal = '-1000000000.00000001'

  it('Enter submits it unchanged', async () => {
    mockViewport(false)
    const onSubmit = vi.fn()
    const user = userEvent.setup()
    render(<Harness initial={literal} onSubmit={onSubmit} />)
    await user.type(screen.getByLabelText('Amount'), '{Enter}')
    expect(screen.getByLabelText('Amount')).toHaveValue(literal)
    expect(onSubmit).toHaveBeenCalled()
  })

  it('typed = keeps it', async () => {
    mockViewport(false)
    const user = userEvent.setup()
    render(<Harness initial={literal} />)
    await user.type(screen.getByLabelText('Amount'), '=')
    expect(screen.getByLabelText('Amount')).toHaveValue(literal)
  })

  it('keypad = keeps it', async () => {
    mockViewport(true)
    const user = userEvent.setup()
    render(<Harness initial={literal} />)
    await user.click(screen.getByRole('button', { name: '=' }))
    expect(screen.getByLabelText('Amount')).toHaveValue(literal)
  })
})

describe('paste reads the number format', () => {
  function paste(input: HTMLElement, text: string) {
    return fireEvent.paste(input, { clipboardData: { getData: (type: string) => (type === 'text/plain' ? text : ''), types: ['text/plain'] } })
  }

  it('a display amount with the field label lands as its plain value', () => {
    render(<Harness labels={['€', 'EUR']} />, RU)
    const input = screen.getByLabelText('Amount')
    expect(paste(input, '−12,50 €')).toBe(false)
    expect(input).toHaveValue('-12.5')
  })

  it('a short form or a foreign label is refused and leaves the field as it was', () => {
    render(<Harness initial="7" labels={['€', 'EUR']} />, RU)
    const input = screen.getByLabelText('Amount')
    expect(paste(input, '1,2 млн')).toBe(false)
    expect(paste(input, '12 $')).toBe(false)
    expect(input).toHaveValue('7')
  })

  it('a formula is pasted as text', () => {
    render(<Harness />, RU)
    const input = screen.getByLabelText('Amount')
    expect(paste(input, '5+5')).toBe(true)
  })
})
