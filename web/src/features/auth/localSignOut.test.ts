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
