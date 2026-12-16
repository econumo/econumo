import { removeLegacyStores } from './legacyStorage'

beforeEach(() => localStorage.clear())

it('removes every store the Vue app kept and nothing else', () => {
  localStorage.setItem('store/transactions/transactions', '[]')
  localStorage.setItem('store/accounts/accounts_loaded_at', '1')
  localStorage.setItem('token', 'eco_ses_test')
  localStorage.setItem('econumo.query-cache', '{}')
  localStorage.setItem('locale', 'en')
  removeLegacyStores()
  expect(Object.keys(localStorage).sort()).toEqual(['econumo.query-cache', 'locale', 'token'])
})

it('does not throw when storage cannot be read', () => {
  const keys = vi.spyOn(Object, 'keys').mockImplementationOnce(() => {
    throw new DOMException('The operation is insecure.', 'SecurityError')
  })
  expect(() => removeLegacyStores()).not.toThrow()
  keys.mockRestore()
})
