import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { isCursorInvalid } from './errors'

function refusal(status: number, data: unknown): AxiosError {
  const response = { status, data, statusText: '', headers: {}, config: { headers: new AxiosHeaders() } } as AxiosResponse
  return new AxiosError('Request failed', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

const coded = (messageCode: string) =>
  refusal(400, { success: false, message: 'Translated text', code: 400, errors: {}, messageCode })

test('recognises the cursor refusal', () => {
  expect(isCursorInvalid(coded('audit.cursor_invalid'))).toBe(true)
  expect(isCursorInvalid(coded('authserver.app_not_found'))).toBe(false)
  expect(isCursorInvalid(refusal(400, { success: false, message: 'x', code: 400, errors: {} }))).toBe(false)
  expect(isCursorInvalid(refusal(500, { messageCode: 'audit.cursor_invalid' }))).toBe(false)
  expect(isCursorInvalid(new AxiosError('Network Error', 'ERR_NETWORK'))).toBe(false)
  expect(isCursorInvalid(new Error('audit.cursor_invalid'))).toBe(false)
})
