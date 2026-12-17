import { bindSession, liveOwner } from './sessionBinding'
import { rememberSessionUser } from './storage'

beforeEach(() => localStorage.clear())

it('a session signed in before its user was kept stays the same session once the user is recorded', () => {
  localStorage.setItem('token', 'eco_ses_legacy')
  const binding = bindSession()
  try {
    const before = binding.current()
    rememberSessionUser('u1')
    const after = binding.current()
    expect(after).toBe(before)
    expect(after.userId).toBe('u1')
    expect(liveOwner(after)).toBe('u1')
  } finally {
    binding.dispose()
  }
})

it('another user recorded under another token is no longer the session', () => {
  localStorage.setItem('token', 'eco_ses_legacy')
  const binding = bindSession()
  try {
    const before = binding.current()
    localStorage.setItem('token', 'eco_ses_other')
    localStorage.setItem('sessionUserId', 'u2')
    expect(binding.current()).not.toBe(before)
    expect(liveOwner(binding.current())).toBeUndefined()
  } finally {
    binding.dispose()
  }
})
