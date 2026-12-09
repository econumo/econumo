import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { waitFor } from '@testing-library/react'
import * as metrics from '@/lib/metrics'
import { server } from '@/test/msw'
import { coreHandlers } from '@/test/fixtures'
import { EnvelopeDialog } from './EnvelopeDialog'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { EN_US_RECIPE, recipeJson } from '@/lib/numberFormat/recipe'

function renderDialog() {
  const onSubmit = vi.fn()
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <EnvelopeDialog open budgetCurrencyId="cur-usd" side="expense" onClose={() => {}} onSubmit={onSubmit} />
    </QueryClientProvider>,
  )
  return { onSubmit, queryClient }
}

// a capture answer landing while the form is being edited: the user object changes, nothing else
async function landCapture(queryClient: QueryClient) {
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)!
  await act(async () => {
    writeUser(queryClient, { ...user, options: [...user.options, { name: 'number_format', value: recipeJson(EN_US_RECIPE) }] }, { format: beginUserWrite() })
    // the query observers notify on a timer
    await new Promise((r) => setTimeout(r, 20))
  })
}


beforeEach(() => {
  server.use(...coreHandlers())
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('a capture answer landing while the name is typed keeps the typed name', async () => {
  const user = userEvent.setup()
  const { queryClient } = renderDialog()
  await waitFor(() => expect(queryClient.getQueryData(queryKeys.user)).toBeDefined())
  await user.type(screen.getByLabelText('Name'), 'Groceries')
  await landCapture(queryClient)
  expect(screen.getByLabelText('Name')).toHaveValue('Groceries')
})

// the categories sit behind a picker row, as a budget's accounts do: the form
// keeps its size however many categories there are
it('the categories row opens a checklist of the side’s categories; the ticked ones are submitted', async () => {
  const user = userEvent.setup()
  const { onSubmit } = renderDialog()
  const row = await screen.findByTestId('envelope-categories-field')
  expect(row).toHaveTextContent('0 selected')

  await user.click(row)
  const picker = await screen.findByRole('dialog', { name: 'Categories' })
  expect(within(picker).queryByRole('option', { name: 'Salary' })).not.toBeInTheDocument()
  await user.click(await within(picker).findByRole('option', { name: 'Food' }))
  await user.click(within(picker).getByRole('button', { name: 'OK' }))
  expect(screen.getByTestId('envelope-categories-field')).toHaveTextContent('Food')

  await user.type(screen.getByLabelText('Name'), 'Groceries')
  await user.click(screen.getByRole('button', { name: 'Create' }))
  expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ name: 'Groceries', categories: ['cat-food'] }))
})

// a short checklist has no search: its list takes focus, so a keyboard alone can
// tick categories, and each row reports whether it is ticked
it('the checklist works from the keyboard and reports each row’s tick', async () => {
  const user = userEvent.setup()
  renderDialog()
  await user.click(await screen.findByTestId('envelope-categories-field'))
  const picker = await screen.findByRole('dialog', { name: 'Categories' })
  const food = await within(picker).findByRole('option', { name: 'Food' })
  expect(food).toHaveAttribute('aria-checked', 'false')
  expect(within(picker).getByRole('listbox').closest('[cmdk-root]')).toHaveFocus()

  await user.keyboard('{Enter}')
  expect(food).toHaveAttribute('aria-checked', 'true')
})

describe('icon suggestion', () => {
  let asked: URLSearchParams[]
  beforeEach(() => {
    window.econumoConfig = { AI_DECISIONS_ENABLED: true }
    asked = []
    server.use(
      http.get('*/api/v1/onboarding/suggest-icon', ({ request }) => {
        asked.push(new URL(request.url).searchParams)
        return HttpResponse.json({ success: true, message: '', data: { icon: 'beach_access' } })
      }),
    )
  })
  afterEach(() => {
    window.econumoConfig = {}
    vi.restoreAllMocks()
  })

  const renderNew = (props: Partial<React.ComponentProps<typeof EnvelopeDialog>> = {}) => {
    const onSubmit = vi.fn()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={queryClient}>
        <EnvelopeDialog open budgetCurrencyId="cur-usd" side="expense" onClose={() => {}} onSubmit={onSubmit} {...props} />
      </QueryClientProvider>,
    )
    return onSubmit
  }

  it('a new envelope takes the icon suggested for its name, avoiding the budget’s other envelopes', async () => {
    const track = vi.spyOn(metrics, 'trackEvent').mockImplementation(() => undefined)
    const user = userEvent.setup()
    const onSubmit = renderNew({ takenIcons: ['home', 'radio_button_unchecked', 'savings'] })
    await user.type(screen.getByLabelText('Name'), 'Holidays')
    await waitFor(() => expect(asked).toHaveLength(1), { timeout: 3000 })
    expect(Object.fromEntries(asked[0])).toEqual({ kind: 'envelope', name: 'Holidays', exclude: 'home,savings' })
    await waitFor(() => expect(track.mock.calls.filter(([n]) => n === metrics.METRICS.ICON_SUGGESTION_APPLIED)).toHaveLength(1))
    expect(track).toHaveBeenCalledWith(metrics.METRICS.ICON_SUGGESTION_APPLIED, { kind: 'envelope', source: 'dialog' })
    await user.click(screen.getByRole('button', { name: 'Create' }))
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ name: 'Holidays', icon: 'beach_access' }))
  })

  it('an icon the user picked is never replaced, and an existing envelope asks nothing', async () => {
    const user = userEvent.setup()
    renderNew()
    await user.click(screen.getByRole('option', { name: 'wallet' }))
    await user.type(screen.getByLabelText('Name'), 'Holidays')
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(asked).toHaveLength(0)
  })

  it('asks nothing while the icons to avoid are not known yet', async () => {
    const user = userEvent.setup()
    renderNew({ takenIcons: null })
    await user.type(screen.getByLabelText('Name'), 'Holidays')
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(asked).toHaveLength(0)
  })

  it('without AI nothing is asked', async () => {
    window.econumoConfig = {}
    const user = userEvent.setup()
    renderNew()
    await user.type(screen.getByLabelText('Name'), 'Holidays')
    await new Promise((resolve) => setTimeout(resolve, 900))
    expect(asked).toHaveLength(0)
  })
})
