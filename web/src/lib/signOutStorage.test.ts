import { clearSignedOutStorage } from './signOutStorage'

beforeEach(() => localStorage.clear())

it('clears stop and repair keys', () => {
  localStorage.setItem('econumo-app-stop:a', '{}')
  localStorage.setItem('econumo-app-repair:a', 'r1')
  localStorage.setItem('econumo-app-reset:https://x', '1')
  localStorage.setItem('econumo-app-reset-done:https://x', '1')
  clearSignedOutStorage()
  expect(localStorage.getItem('econumo-app-stop:a')).toBeNull()
  expect(localStorage.getItem('econumo-app-repair:a')).toBeNull()
  expect(localStorage.getItem('econumo-app-reset:https://x')).toBe('1')
  expect(localStorage.getItem('econumo-app-reset-done:https://x')).toBe('1')
})
