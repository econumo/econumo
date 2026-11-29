import { toast } from 'sonner'
import { apiErrorMessage, apiFieldErrors, toastRefusal, toastWriteError } from './apiError'
import i18n from '@/app/i18n'

vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

beforeEach(() => vi.mocked(toast.error).mockClear())

function axiosErr(data: unknown) {
  return { isAxiosError: true, response: { data } }
}

it('renders the server-translated message', () => {
  const msg = apiErrorMessage(
    axiosErr({ success: false, message: 'Неверные учётные данные.', code: 0, errors: {} }),
  )
  expect(msg).toBe('Неверные учётные данные.')
})

it('prefers the first field error over the generic form label', () => {
  const msg = apiErrorMessage(
    axiosErr({
      success: false,
      message: 'Form validation error',
      code: 400,
      errors: { name: ['Название категории должно содержать от 3 до 64 символов.'] },
    }),
  )
  expect(msg).toBe('Название категории должно содержать от 3 до 64 символов.')
})

it('falls back to a generic message when there is no envelope', () => {
  expect(apiErrorMessage(new Error('boom'))).toBe(i18n.t('common.app.error'))
})

it('apiFieldErrors returns the field messages', () => {
  const err = axiosErr({
    success: false,
    message: 'Form validation error',
    code: 400,
    errors: { name: ['Это значение слишком длинное.'] },
  })
  expect(apiFieldErrors(err, 'name')).toEqual(['Это значение слишком длинное.'])
  expect(apiFieldErrors(err, 'other')).toBeUndefined()
})

describe('toastWriteError', () => {
  const withStatus = (status: number) => ({ isAxiosError: true, response: { status, data: { success: false, message: 'Refused', code: 0, errors: {} } } })

  it('shows the server message for a refusal', () => {
    toastWriteError(withStatus(400))
    expect(toast.error).toHaveBeenCalledWith('Refused')
  })

  it('shares the no-response toast id when nothing answered', () => {
    toastWriteError({ isAxiosError: true })
    expect(toast.error).toHaveBeenCalledWith(expect.any(String), { id: 'no-response' })
  })

  it.each([401, 402])('leaves a %i to the API client', (status) => {
    toastWriteError(withStatus(status))
    expect(toast.error).not.toHaveBeenCalled()
  })
})

it('toastRefusal leaves a 402 to the client read-only toast', () => {
  toastRefusal({ isAxiosError: true, response: { status: 402, data: { success: false, message: 'Read only', errors: {} } } })
  expect(toast.error).not.toHaveBeenCalled()
  toastRefusal({ isAxiosError: true, response: { status: 400, data: { success: false, message: 'Refused', errors: {} } } })
  expect(toast.error).toHaveBeenCalledWith('Refused')
})
