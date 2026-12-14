import { beforeEach, expect, test, vi } from 'vitest'
import { RouterPage } from '@/app/router-pages'
import { appSearchParams } from '@/features/apps/protocol'
import { removeToken, setToken } from '@/lib/storage'
import { clearAddTransactionLink, clearPostLoginRedirect, rebuildAppDeepLink, rememberPostLoginRedirect, takePostLoginRedirect } from './postLoginRedirect'

const ID = '0190c4c2-7a3b-7c8d-9e0f-123456789abc'

function plant(path: string): void {
  sessionStorage.setItem('econumo.postLoginRedirect', JSON.stringify({ path, at: Date.now() }))
}

beforeEach(() => {
  removeToken()
  sessionStorage.clear()
  vi.useRealTimers()
})

test('returns the consent URL once', () => {
  rememberPostLoginRedirect('/oauth/authorize?client_id=a&state=b')
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?client_id=a&state=b')
  expect(takePostLoginRedirect()).toBe('/')
})

test('ignores anything but the consent route', () => {
  for (const p of ['//evil.test/oauth/authorize', 'https://evil.test', '/settings', '/oauth/authorizex']) {
    rememberPostLoginRedirect(p)
    expect(takePostLoginRedirect()).toBe('/')
  }
})

test('expires after 10 minutes', () => {
  vi.useFakeTimers()
  rememberPostLoginRedirect('/oauth/authorize?x=1')
  vi.advanceTimersByTime(10 * 60 * 1000 + 1)
  expect(takePostLoginRedirect()).toBe('/')
})

test('clearing forgets the remembered URL', () => {
  rememberPostLoginRedirect('/oauth/authorize?x=1')
  clearPostLoginRedirect()
  expect(takePostLoginRedirect()).toBe('/')
})

test('survives corrupt storage', () => {
  sessionStorage.setItem('econumo.postLoginRedirect', '{not json')
  expect(takePostLoginRedirect()).toBe('/')
  sessionStorage.setItem('econumo.postLoginRedirect', JSON.stringify({ path: 'https://evil.test', at: Date.now() }))
  expect(takePostLoginRedirect()).toBe('/')
})

test('remembers an app deep link with a valid p', () => {
  rememberPostLoginRedirect(`/apps/${ID}?p=%2Fx`)
  expect(takePostLoginRedirect()).toBe(`/apps/${ID}?p=%2Fx`)
})

test('remembers an app deep link without p', () => {
  rememberPostLoginRedirect(`/apps/${ID}`)
  expect(takePostLoginRedirect()).toBe(`/apps/${ID}`)
})

test.each([
  '/apps/x',
  `/apps/${ID}?p=%2F%2Fevil.test`,
  `/apps/${ID}?p=%2Fa&p=%2Fb`,
  `/apps/${ID}?q=1`,
  `/apps/${ID}?p=%2Fx&q=1`,
  `/apps/${ID}#x`,
  `/apps/${ID}#`,
  `/apps/${ID}/more`,
  `/apps/x/../${ID}`,
  `/apps/%2e%2e/${ID}`,
  `/settings/apps/${ID}`,
  `/apps/${ID}?p=%2Fa%2F..%2Fb`,
])('does not remember %s', (path) => {
  expect(rebuildAppDeepLink(path)).toBeNull()
  rememberPostLoginRedirect(path)
  expect(sessionStorage.getItem('econumo.postLoginRedirect')).toBeNull()
  plant(path)
  expect(takePostLoginRedirect()).toBe('/')
})

test.each([
  `https://evil.test/apps/${ID}`,
  `//evil.test/apps/${ID}`,
  `/\\evil.test/apps/${ID}`,
  `\\\\evil.test/apps/${ID}`,
  `/\t/evil.test/apps/${ID}`,
  `/\n/evil.test/apps/${ID}`,
  `javascript:/apps/${ID}`,
  `/apps/${ID}?p=%2Fx\\y`,
  '',
  '/',
])('refuses %j when storing and when taking', (path) => {
  expect(rebuildAppDeepLink(path)).toBeNull()
  rememberPostLoginRedirect(path)
  expect(sessionStorage.getItem('econumo.postLoginRedirect')).toBeNull()
  plant(path)
  expect(takePostLoginRedirect()).toBe('/')
})

test('take returns the rebuilt destination, not the stored string', () => {
  const upper = ID.toUpperCase()
  plant(`/apps/${upper}?p=/x`)
  const expected = `${RouterPage.APP(upper)}?${appSearchParams('/x').toString()}`
  expect(expected).toBe(`/apps/${upper}?p=%2Fx`)
  expect(takePostLoginRedirect()).toBe(expected)
})

test('remember stores the rebuilt destination', () => {
  rememberPostLoginRedirect(`/apps/${ID}?p=/x`)
  const stored = JSON.parse(sessionStorage.getItem('econumo.postLoginRedirect') ?? '{}') as { path?: string }
  expect(stored.path).toBe(`/apps/${ID}?p=%2Fx`)
})

test('the consent route is still remembered as before', () => {
  rememberPostLoginRedirect('/oauth/authorize?client_id=a&redirect_uri=https%3A%2F%2Fc.test%2Fcb')
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?client_id=a&redirect_uri=https%3A%2F%2Fc.test%2Fcb')
})

test('keeps a reminder link rebuilt from its two known parameters', () => {
  rememberPostLoginRedirect('/?add=transaction&src=push')
  expect(takePostLoginRedirect()).toBe('/?add=transaction&src=push')
  rememberPostLoginRedirect('/?src=telegram&add=transaction&next=https://evil.test')
  expect(takePostLoginRedirect()).toBe('/?add=transaction&src=telegram')
})

test('ignores reminder-like links outside the allowlist', () => {
  for (const p of ['/?add=transaction&src=email', '/?add=transaction', '/?add=account&src=push', '/budget?add=transaction&src=push', '//evil.test/?add=transaction&src=push']) {
    rememberPostLoginRedirect(p)
    expect(takePostLoginRedirect()).toBe('/')
  }
})

test('a rejected link leaves the remembered consent URL alone', () => {
  rememberPostLoginRedirect('/oauth/authorize?x=1')
  rememberPostLoginRedirect('/?add=transaction&src=email')
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?x=1')
})

test('restores no stored link the allowlist would not have kept', () => {
  sessionStorage.setItem('econumo.postLoginRedirect', JSON.stringify({ path: '/?add=transaction&src=push&x=1', at: Date.now() }))
  expect(takePostLoginRedirect()).toBe('/')
})

test('clearing the reminder link forgets it but keeps a consent URL', () => {
  rememberPostLoginRedirect('/?add=transaction&src=push')
  clearAddTransactionLink()
  expect(takePostLoginRedirect()).toBe('/')
  rememberPostLoginRedirect('/oauth/authorize?x=1')
  clearAddTransactionLink()
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?x=1')
})

test('an app link left by one user is dropped when another user signs in', () => {
  setToken('t1', 'u1')
  rememberPostLoginRedirect(`/apps/${ID}?p=%2Fx`)
  removeToken()
  setToken('t2', 'u2')
  expect(takePostLoginRedirect()).toBe('/')
})

test('an app link left by one user is kept for the same user signing in again', () => {
  setToken('t1', 'u1')
  rememberPostLoginRedirect(`/apps/${ID}?p=%2Fx`)
  removeToken()
  setToken('t2', 'u1')
  expect(takePostLoginRedirect()).toBe(`/apps/${ID}?p=%2Fx`)
})

test('an app link opened in a fresh tab while signed out goes to whoever signs in, and the consent URL is never bound', () => {
  rememberPostLoginRedirect(`/apps/${ID}`)
  setToken('t2', 'u2')
  expect(takePostLoginRedirect()).toBe(`/apps/${ID}`)
  setToken('t1', 'u1')
  rememberPostLoginRedirect('/oauth/authorize?x=1')
  setToken('t2', 'u2')
  expect(takePostLoginRedirect()).toBe('/oauth/authorize?x=1')
})

test('an app link remembered after the session ended in this tab stays bound to that user', () => {
  setToken('t1', 'u1')
  removeToken()
  rememberPostLoginRedirect(`/apps/${ID}`)
  setToken('t2', 'u2')
  expect(takePostLoginRedirect()).toBe('/')
  removeToken()
  rememberPostLoginRedirect(`/apps/${ID}`)
  setToken('t3', 'u2')
  expect(takePostLoginRedirect()).toBe(`/apps/${ID}`)
})
