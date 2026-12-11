import { beforeEach, expect, test, vi } from 'vitest'
import { clearAddTransactionLink, clearPostLoginRedirect, rememberPostLoginRedirect, takePostLoginRedirect } from './postLoginRedirect'

beforeEach(() => {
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
