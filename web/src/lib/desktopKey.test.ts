import { captureDesktopKey, desktopKey, hasDesktopProfiles } from './desktopKey'

beforeEach(() => {
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop' }
  history.replaceState(null, '', '/')
})

it('stores the key from the hash and strips it, keeping path and search', () => {
  history.replaceState(null, '', '/login?x=1#desktop-key=abc_-123')
  captureDesktopKey()
  expect(desktopKey()).toBe('abc_-123')
  expect(location.hash).toBe('')
  expect(location.pathname).toBe('/login')
  expect(location.search).toBe('?x=1')
})

it('keeps a stored key when the hash is absent', () => {
  history.replaceState(null, '', '/#desktop-key=k1')
  captureDesktopKey()
  captureDesktopKey()
  expect(desktopKey()).toBe('k1')
})

it('leaves other hashes alone', () => {
  history.replaceState(null, '', '/#other')
  captureDesktopKey()
  expect(desktopKey()).toBeNull()
  expect(location.hash).toBe('#other')
})

it('hasDesktopProfiles needs desktop mode and a key', () => {
  expect(hasDesktopProfiles()).toBe(false)
  sessionStorage.setItem('econumo.desktopKey', 'k')
  expect(hasDesktopProfiles()).toBe(true)
  window.econumoConfig = {}
  expect(hasDesktopProfiles()).toBe(false)
})

it('strips an empty key and keeps the stored one', () => {
  sessionStorage.setItem('econumo.desktopKey', 'kept')
  history.replaceState(null, '', '/#desktop-key=')
  captureDesktopKey()
  expect(desktopKey()).toBe('kept')
  expect(location.hash).toBe('')
})

it('keeps other hash params when stripping the key', () => {
  history.replaceState(null, '', '/#a=1&desktop-key=k2&b=2')
  captureDesktopKey()
  expect(desktopKey()).toBe('k2')
  expect(location.hash).toBe('#a=1&b=2')
})
