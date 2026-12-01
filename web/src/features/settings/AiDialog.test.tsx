import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import '@/app/i18n'
import { AiDialog } from './AiDialog'

// The props stay as they were before both clicks (the page has not rendered the first change
// yet): each switch must report only its own change, never a stale copy of the others.
it('each suggestion switch reports only its own change', async () => {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  window.matchMedia = ((query: string) => ({ matches: false, media: query, addEventListener: () => {}, removeEventListener: () => {} })) as unknown as typeof window.matchMedia
  const onSuggestionsChange = vi.fn()
  const user = userEvent.setup()
  render(<AiDialog open onClose={() => {}} enabled onChange={() => {}} suggestRules suggestFill suggestIcons importFiles onSuggestionsChange={onSuggestionsChange} />)
  const dialog = await screen.findByRole('dialog')
  await user.click(within(dialog).getByRole('switch', { name: 'Suggest rules' }))
  await user.click(within(dialog).getByRole('switch', { name: 'Auto-categorize' }))
  await user.click(within(dialog).getByRole('switch', { name: 'Suggest icons' }))
  await user.click(within(dialog).getByRole('switch', { name: 'Analyze import files' }))
  expect(onSuggestionsChange.mock.calls).toEqual([[{ suggestRules: false }], [{ suggestFill: false }], [{ suggestIcons: false }], [{ importFiles: false }]])
})
