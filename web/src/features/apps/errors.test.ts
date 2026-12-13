import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import { appRefusalOf, isActivityCursorInvalid, type AppRefusal } from './errors'

function refusal(status: number, data: unknown): AxiosError {
  const response = { status, data, statusText: '', headers: {}, config: { headers: new AxiosHeaders() } } as AxiosResponse
  return new AxiosError('Request failed', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

const coded = (messageCode: string) =>
  refusal(400, { success: false, message: 'Translated text', code: 400, errors: {}, messageCode })

test.each<[string, AppRefusal]>([
  ['authserver.app_not_approved', 'not_approved'],
  ['authserver.manifest_changed', 'manifest_changed'],
  ['authserver.app_not_found', 'not_found'],
  ['authserver.app_not_installed', 'not_installed'],
  ['authserver.app_busy', 'busy'],
  ['authserver.too_many_apps', 'too_many'],
  ['authserver.disabled', 'disabled'],
  ['authserver.app_not_for_server', 'not_for_server'],
  ['authserver.manifest_unavailable', 'invalid'],
  ['authserver.manifest_invalid', 'invalid'],
  ['authserver.app_install_disabled', 'invalid'],
  ['authserver.app_global', 'invalid'],
  ['authserver.something_new', 'invalid'],
])('messageCode %s maps to %s', (code, want) => {
  expect(appRefusalOf(coded(code))).toBe(want)
})

test('a 400 with no messageCode is invalid, never not_approved', () => {
  expect(appRefusalOf(refusal(400, {
    success: false, message: 'This app needs your approval before it can open.', code: 400, errors: {},
  }))).toBe('invalid')
  expect(appRefusalOf(refusal(400, {
    success: false, message: 'Form validation error', code: 400, errors: { id: ['This value is not a valid UUID.'] },
  }))).toBe('invalid')
})

test('429 is rate_limited; no response, 500, 401 and 402 are failed', () => {
  expect(appRefusalOf(refusal(429, { success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} }))).toBe('rate_limited')
  expect(appRefusalOf(new AxiosError('Network Error', 'ERR_NETWORK'))).toBe('failed')
  expect(appRefusalOf(refusal(500, { success: false, message: 'x', code: 0 }))).toBe('failed')
  expect(appRefusalOf(refusal(401, { success: false, message: 'Invalid access token', code: 0, errors: {} }))).toBe('failed')
  expect(appRefusalOf(refusal(402, { success: false, message: 'Read-only', code: 402, errors: {} }))).toBe('failed')
  expect(appRefusalOf(new Error('boom'))).toBe('failed')
  // a messageCode only counts on the 400 the server writes it with
  expect(appRefusalOf(refusal(500, { messageCode: 'authserver.app_not_approved' }))).toBe('failed')
})

test('recognises the activity cursor refusal', () => {
  expect(isActivityCursorInvalid(coded('authserver.activity_cursor_invalid'))).toBe(true)
  expect(isActivityCursorInvalid(coded('authserver.app_not_found'))).toBe(false)
  expect(isActivityCursorInvalid(refusal(400, { success: false, message: 'x', code: 400, errors: {} }))).toBe(false)
  expect(isActivityCursorInvalid(refusal(500, { messageCode: 'authserver.activity_cursor_invalid' }))).toBe(false)
  expect(isActivityCursorInvalid(new AxiosError('Network Error', 'ERR_NETWORK'))).toBe(false)
  expect(isActivityCursorInvalid(new Error('authserver.activity_cursor_invalid'))).toBe(false)
})
