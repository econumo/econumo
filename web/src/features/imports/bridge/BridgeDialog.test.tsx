import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { BridgeQuestionDto } from '@/api/dto/imports'
import { BridgeDialog } from './BridgeDialog'

vi.mock('@/hooks/useIsCompact', () => ({ useIsCompact: () => false }))

const field = (id: string, type: BridgeQuestionDto['fields'][number]['type'], label: string) => ({ id, type, label, hint: '', options: [] })
const credentials = [field('login', 'text', 'Login'), field('pw', 'password', 'Password')]
const question = (over: Partial<BridgeQuestionDto> = {}): BridgeQuestionDto => ({
  id: 'q1', title: '', text: 'Sign in', error: '', fields: credentials, ok: false, image: '', resend: false, link: null, ...over,
})

// answers q1, then shows what the bridge asks next
async function answerThen(next: Partial<BridgeQuestionDto>) {
  const user = userEvent.setup()
  const answer = vi.fn()
  const dialog = (q: BridgeQuestionDto) => <BridgeDialog view={{ kind: 'ask', name: 'City Bank', question: q, answer }} onClose={() => {}} />
  const { rerender } = render(dialog(question()))
  await user.type(screen.getByLabelText('Login'), 'anna.k')
  await user.type(screen.getByLabelText('Password'), 'typo{Enter}')
  rerender(<BridgeDialog view={{ kind: 'working', name: 'City Bank' }} onClose={() => {}} />)
  rerender(dialog(question({ id: 'q2', ...next })))
  return { user, answer, rerender }
}

it('keeps what was typed when it was not accepted, to correct it', async () => {
  const { user, answer } = await answerThen({ error: 'wrong_answer' })
  expect(screen.getByLabelText('Login')).toHaveValue('anna.k')
  expect(screen.getByLabelText('Password')).toHaveValue('typo')
  await user.type(screen.getByLabelText('Password'), '2{Enter}')
  expect(answer).toHaveBeenLastCalledWith({ login: 'anna.k', pw: 'typo2' })
})

it.each<[string, Partial<BridgeQuestionDto>]>([
  ['the question is not a repeat', {}],
  ['a code has expired', { error: 'code_expired' }],
  ['a new picture came', { error: 'wrong_answer', image: 'data:image/png;base64,AAAA' }],
])('starts empty when %s', async (_name, next) => {
  await answerThen(next)
  expect(screen.getByLabelText('Login')).toHaveValue('')
  expect(screen.getByLabelText('Password')).toHaveValue('')
})

it('never puts a value into another field', async () => {
  await answerThen({ error: 'wrong_answer', fields: [field('login', 'text', 'Login'), field('pw', 'text', 'City of birth')] })
  expect(screen.getByLabelText('Login')).toHaveValue('anna.k')
  expect(screen.getByLabelText('City of birth')).toHaveValue('')
})

it('forgets everything when the dialog closes', async () => {
  const { rerender } = await answerThen({ error: 'wrong_answer' })
  rerender(<BridgeDialog view={null} onClose={() => {}} />)
  rerender(<BridgeDialog view={{ kind: 'ask', name: 'City Bank', question: question({ id: 'q3', error: 'wrong_answer' }), answer: vi.fn() }} onClose={() => {}} />)
  expect(screen.getByLabelText('Login')).toHaveValue('')
})
