import { isResetOwed, oweReset } from '@/features/apps/codeReset'
import { rememberPostLoginRedirect, takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { setToken } from '@/lib/storage'
import { retireSession } from '@/lib/retiredSession'
import { connectionStore } from '@/features/imports/bridge/connectionStore'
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
  expect(localStorage.getItem('econumo-other')).toBeNull()
})

it('keeps an owed app code reset: it names an origin, never a user', async () => {
  setToken('tok', 'u1')
  oweReset('https://app.test')
  const requested = localStorage.getItem('econumo-app-reset:https://app.test')
  await signOutLocally()
  expect(localStorage.getItem('econumo-app-reset:https://app.test')).toBe(requested)
  expect(isResetOwed('https://app.test')).toBe(true)
})

it('keeps only the remembered email and device-level keys', async () => {
  setToken('tok', 'u1')
  const kept = {
    rememberedEmail: '"me@example.test"',
    backendHost: '"https://e.example.test"',
    selfHosted: 'true',
    'econumo.desktopKey': 'k',
    locale: '"de"',
    'econumo.theme': 'dark',
    analyticsOptOut: 'true',
    'econumo.install-notice-dismissed': '1',
    'econumo.dismissed-update-version': '1.9.0',
    'econumo.push.https://e.example.test.u1': '{}',
    'econumo.deletionCleanupOwed': '1',
    'econumo-import-finalize:u1': '[]',
    'econumo.pendingCollapsed': '1',
    subscriptionBannerDismissedDay: '2026-12-16',
    'saleBannerDismissedDay:bf': '2026-12-16',
    'econumo.keyboardVisible': '{}',
    'econumo-onboarded:u1': '1',
    'appleWalletSetupReset:s1': '3',
    'econumo.pullSyncAt.s1': '1765900000000',
  }
  const dropped = ['store/transactions/transactions', 'authMethods', 'econumo.transaction-draft', 'settings.tags.activeOnly', 'econumo.reportTabs', 'econumo_visitor', 'twillingate_visitor']
  for (const [key, value] of Object.entries(kept)) localStorage.setItem(key, value)
  for (const key of dropped) localStorage.setItem(key, '1')
  await signOutLocally()
  for (const [key, value] of Object.entries(kept)) expect(localStorage.getItem(key)).toBe(value)
  for (const key of dropped) expect(localStorage.getItem(key)).toBeNull()
  expect(localStorage.getItem('token')).toBeNull()
  expect(localStorage.getItem('sessionUserId')).toBeNull()
})

it('keeps the app lock only for a sign-out that asks to', async () => {
  setToken('tok', 'u1')
  localStorage.setItem('econumo.appLock', '{"userId":"u1"}')
  await signOutLocally({ keepAppLock: true })
  expect(localStorage.getItem('econumo.appLock')).toBe('{"userId":"u1"}')
  await signOutLocally()
  expect(localStorage.getItem('econumo.appLock')).toBeNull()
})

it('retires when called with a token: stop keys, then the token', async () => {
  setToken('tok', 'u1')
  localStorage.setItem('econumo-app-stop:a', '{}')
  const order: string[] = []
  const real = Storage.prototype.removeItem
  const remove = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (this: Storage, key: string) {
    order.push(key)
    real.call(this, key)
  })
  try {
    await signOutLocally()
  } finally {
    remove.mockRestore()
  }
  expect(order.indexOf('econumo-app-stop:a')).toBeGreaterThanOrEqual(0)
  expect(order.indexOf('econumo-app-stop:a')).toBeLessThan(order.indexOf('token'))
  expect(localStorage.getItem('token')).toBeNull()
})

it('leaves a new session alone: a token stored between retirement and the awaits', async () => {
  setToken('tok', 'u1')
  const retired = retireSession()
  setToken('tok2', 'u2')
  localStorage.setItem('econumo.appLock', '{"userId":"u2"}')
  localStorage.setItem('econumo-day0:u2', '{}')
  localStorage.setItem('econumo.query-cache', '{"owner":"u2"}')
  localStorage.setItem('authMethods', '{"password":true}')
  await signOutLocally({ retired })
  expect(localStorage.getItem('token')).toBe('tok2')
  expect(localStorage.getItem('sessionUserId')).toBe('u2')
  expect(localStorage.getItem('econumo.appLock')).toBe('{"userId":"u2"}')
  expect(localStorage.getItem('econumo-day0:u2')).toBe('{}')
  expect(localStorage.getItem('econumo.query-cache')).toBe('{"owner":"u2"}')
  expect(localStorage.getItem('authMethods')).toBe('{"password":true}')
})

it('deletes the bank connections kept on this device', async () => {
  setToken('tok', 'u1')
  await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l1', connection: 'c1' })
  await signOutLocally()
  setToken('tok2', 'u1')
  expect(await connectionStore.get('s1')).toBeNull()
})
