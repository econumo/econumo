import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { BridgeQuestionDto } from '@/api/dto/imports'
import { BridgeQuestion } from './BridgeQuestion'
import { offerCallback } from './callback'

const question = (over: Partial<BridgeQuestionDto> = {}): BridgeQuestionDto => ({
  id: 'q1', title: '', text: '', error: '', fields: [], ok: false, image: '', resend: false, link: null, ...over,
})
const field = (over: Partial<BridgeQuestionDto['fields'][number]> = {}) => ({ id: 'login', type: 'text' as const, label: 'Login', hint: '', options: [], ...over })

function setup(over: Partial<BridgeQuestionDto>) {
  const onAnswer = vi.fn()
  const onCancel = vi.fn()
  const user = userEvent.setup()
  const view = render(<BridgeQuestion question={question(over)} onAnswer={onAnswer} onCancel={onCancel} />)
  return { user, onAnswer, onCancel, ...view }
}

it('sends a login and a password exactly as typed, and a password manager knows both', async () => {
  const { user, onAnswer } = setup({ fields: [field(), field({ id: 'pw', type: 'password', label: 'Password' })] })
  const login = screen.getByLabelText('Login')
  const password = screen.getByLabelText('Password')
  expect(login).toHaveAttribute('autocomplete', 'username')
  expect(password).toHaveAttribute('autocomplete', 'current-password')
  expect(password).toHaveAttribute('type', 'password')
  await user.type(login, ' anna.k ')
  await user.type(password, 'pä ss"wörd')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(onAnswer.mock.calls).toEqual([[{ login: ' anna.k ', pw: 'pä ss"wörd' }]])
})

it('empties the fields once they are sent and sends only once', async () => {
  const { user, onAnswer } = setup({ fields: [field({ id: 'pw', type: 'password', label: 'Password' })] })
  await user.type(screen.getByLabelText('Password'), 'secret{Enter}')
  expect(onAnswer).toHaveBeenCalledTimes(1)
  expect(screen.getByLabelText('Password')).toHaveValue('')
  expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
})

it('keeps the zeros of a code and offers to send it again', async () => {
  const { user, onAnswer } = setup({ fields: [field({ id: 'code', type: 'code', label: 'Code' })], resend: true })
  const code = screen.getByLabelText('Code')
  expect(code).toHaveAttribute('autocomplete', 'one-time-code')
  await user.type(code, '004217')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(onAnswer).toHaveBeenCalledWith({ code: '004217' })
})

it('asks for the code again', async () => {
  const { user, onAnswer } = setup({ fields: [field({ id: 'code', type: 'code', label: 'Code' })], resend: true })
  await user.click(screen.getByRole('button', { name: 'Send the code again' }))
  expect(onAnswer).toHaveBeenCalledWith({ resend: '1' })
})

it('offers a choice and a date', async () => {
  const { user, onAnswer } = setup({
    fields: [
      field({ id: 'kind', type: 'choice', label: 'Account type', options: [{ value: 'personal', label: 'Personal' }, { value: 'business', label: 'Business' }] }),
      field({ id: 'born', type: 'date', label: 'Date of birth' }),
    ],
  })
  await user.click(screen.getByRole('radio', { name: 'Business' }))
  const born = screen.getByLabelText('Date of birth')
  expect(born).toHaveAttribute('type', 'date')
  await user.type(born, '1990-04-02')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(onAnswer).toHaveBeenCalledWith({ kind: 'business', born: '1990-04-02' })
})

it("shows the bridge's texts as characters, never as HTML", () => {
  const { container } = setup({ title: '<i>Title</i>', text: 'Use <b>this</b> <a href="https://evil.example">link</a>', fields: [field({ label: '<b>Login</b>', hint: '<u>hint</u>' })] })
  expect(screen.getByText('Use <b>this</b> <a href="https://evil.example">link</a>')).toBeInTheDocument()
  expect(screen.getByText('<i>Title</i>')).toBeInTheDocument()
  expect(screen.getByText('<u>hint</u>')).toBeInTheDocument()
  expect(container.querySelector('b, i, u, a')).toBeNull()
})

it.each([
  ['wrong_answer', 'This was not accepted. Check it and try again.'],
  ['code_expired', 'This code has expired. Enter the new one.'],
] as const)('words %s itself', (error, text) => {
  setup({ error, fields: [field()] })
  expect(screen.getByRole('alert')).toHaveTextContent(text)
})

it('shows a captcha', () => {
  setup({ image: 'data:image/png;base64,AAAA', fields: [field({ id: 'c', label: 'Characters' })] })
  expect(screen.getByRole('img', { name: 'Picture with the characters to type' })).toHaveAttribute('src', 'data:image/png;base64,AAAA')
})

it('a message is answered with OK', async () => {
  const { user, onAnswer } = setup({ text: 'Set a new password in the app.', ok: true })
  await user.click(screen.getByRole('button', { name: 'OK' }))
  expect(onAnswer).toHaveBeenCalledWith({})
})

it('while the bank is busy it shows the text and only Cancel', async () => {
  const { user, onCancel } = setup({ text: "Open your bank's app and approve the sign-in." })
  expect(screen.getByText('Waiting for an answer. This goes on by itself.')).toBeInTheDocument()
  expect(screen.getAllByRole('button')).toHaveLength(1)
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(onCancel).toHaveBeenCalled()
})

it('a waiting question may show a picture to scan and a page to open', () => {
  setup({ text: 'Scan this with the app or approve on the site.', image: 'data:image/png;base64,AAAA', link: { url: 'https://hub.example.com/approve', returns: false } })
  expect(document.querySelector('img')).toHaveAttribute('src', 'data:image/png;base64,AAAA')
  expect(screen.getByRole('link', { name: 'Open hub.example.com' })).toHaveAttribute('href', 'https://hub.example.com/approve')
  expect(screen.getByText('Waiting for an answer. This goes on by itself.')).toBeInTheDocument()
  expect(screen.getAllByRole('button')).toHaveLength(1)
})

describe("the bank's own page", () => {
  const STATE = 'Zk3aaaaaaaaaaaaaaaaaaaaaaa'
  const link = { url: `https://login.lakeside.example/authorize?state=${STATE}`, returns: true }
  const back = `https://econumo.example.com/import/bridge-callback?code=demo&state=${STATE}`

  it('names the site and opens it without a way back to this window', () => {
    setup({ link })
    const open = screen.getByRole('link', { name: 'Open login.lakeside.example' })
    expect(open).toHaveAttribute('href', link.url)
    expect(open).toHaveAttribute('target', '_blank')
    expect(open.getAttribute('rel')).toBe('noopener noreferrer')
  })

  it('takes the address from the callback page', async () => {
    const { onAnswer } = setup({ link })
    await act(async () => {
      await expect(offerCallback(back, 1000)).resolves.toBe(true)
    })
    expect(onAnswer.mock.calls).toEqual([[{ callback_url: back }]])
  })

  it('takes a pasted address with the same state only', async () => {
    const { user, onAnswer } = setup({ link })
    const paste = screen.getByLabelText('Nothing happened? Paste the address of the page you ended on')
    await user.click(paste)
    await user.paste('https://econumo.example.com/import/bridge-callback?code=demo&state=other')
    expect(screen.getByRole('alert')).toHaveTextContent('This address does not belong to this sign-in.')
    expect(onAnswer).not.toHaveBeenCalled()
    await user.clear(paste)
    await user.paste(` ${back} `)
    expect(onAnswer.mock.calls).toEqual([[{ callback_url: back }]])
  })

  it('a link that does not return goes with the question', async () => {
    const { user, onAnswer } = setup({ link: { url: 'https://hub.example.com/token', returns: false }, fields: [field({ id: 'token', label: 'Token' })] })
    expect(screen.getByRole('link', { name: 'Open hub.example.com' })).toBeInTheDocument()
    expect(screen.queryByText('Waiting for you to come back from that page.')).toBeNull()
    await user.type(screen.getByLabelText('Token'), 'demo-token{Enter}')
    expect(onAnswer).toHaveBeenCalledWith({ token: 'demo-token' })
  })
})
