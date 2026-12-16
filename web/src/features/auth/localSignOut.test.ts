import { isResetOwed, oweReset } from '@/features/apps/codeReset'
import { rememberPostLoginRedirect, takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { setToken } from '@/lib/storage'
import { signOutLocally } from './localSignOut'

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

it('forgets a remembered reminder link, so the next sign-in does not open its form', async () => {
  setToken('tok')
  rememberPostLoginRedirect('/?add=transaction&src=push')
  await signOutLocally()
  expect(takePostLoginRedirect()).toBe('/')
})

it('keeps an app authorization request remembered for after sign-in', async () => {
  setToken('tok')
  rememberPostLoginRedirect('/oauth/authorize?client_id=a')
  await signOutLocally()
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?client_id=a')
})

it('forgets every user\'s onboarding progress on this browser', async () => {
  setToken('tok', 'u1')
  localStorage.setItem('econumo-day0:u1', '{}')
  localStorage.setItem('econumo-day0:u2', '{}')
  localStorage.setItem('econumo-other', '1')
  await signOutLocally()
  expect(localStorage.getItem('econumo-day0:u1')).toBeNull()
  expect(localStorage.getItem('econumo-day0:u2')).toBeNull()
  expect(localStorage.getItem('econumo-other')).toBe('1')
})

it('keeps an owed app code reset: it names an origin, never a user', async () => {
  setToken('tok', 'u1')
  oweReset('https://app.test')
  const requested = localStorage.getItem('econumo-app-reset:https://app.test')
  await signOutLocally()
  expect(localStorage.getItem('econumo-app-reset:https://app.test')).toBe(requested)
  expect(isResetOwed('https://app.test')).toBe(true)
})
