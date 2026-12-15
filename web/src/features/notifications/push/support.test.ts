import { backendHost, clearBackendHost, selfHosted } from '@/lib/config'
import { pushSupport, workerSupportsPush } from './support'

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1'

function define(target: object, name: string, value: unknown) {
  Object.defineProperty(target, name, { value, configurable: true, writable: true })
}

function allPresent() {
  define(window, 'isSecureContext', true)
  define(window, 'Notification', class {})
  define(window, 'PushManager', class {})
  define(navigator, 'serviceWorker', {})
  define(navigator, 'locks', {})
}

afterEach(() => {
  for (const [t, n] of [[window, 'isSecureContext'], [window, 'Notification'], [window, 'PushManager'], [navigator, 'serviceWorker'], [navigator, 'locks']] as const) {
    delete (t as unknown as Record<string, unknown>)[n]
  }
  define(navigator, 'userAgent', 'jsdom')
  define(window, 'matchMedia', undefined)
  clearBackendHost()
  localStorage.clear()
})

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  allPresent()
})

describe('pushSupport', () => {
  test('all present', () => {
    expect(pushSupport()).toBe('supported')
  })
  test('insecure context', () => {
    define(window, 'isSecureContext', false)
    expect(pushSupport()).toBe('unsupported')
  })
  test('desktop', () => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    expect(pushSupport()).toBe('unsupported')
  })
  test('another API host', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true }
    selfHosted(true)
    backendHost('https://other.example')
    expect(pushSupport()).toBe('unsupported')
  })
  test('malformed stored host', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true }
    selfHosted(true)
    backendHost('not a url')
    expect(pushSupport()).toBe('unsupported')
  })
  test('no navigator.locks', () => {
    delete (navigator as unknown as Record<string, unknown>).locks
    expect(pushSupport()).toBe('unsupported')
  })
  test('iOS Safari outside an installed app', () => {
    define(navigator, 'userAgent', IPHONE)
    delete (window as unknown as Record<string, unknown>).PushManager
    expect(pushSupport()).toBe('ios-install')
  })
  test('iOS installed to the home screen', () => {
    define(navigator, 'userAgent', IPHONE)
    define(window, 'matchMedia', () => ({ matches: true }))
    expect(pushSupport()).toBe('supported')
  })
})

describe('workerSupportsPush', () => {
  function worker(reply: ((port: MessagePort) => void) | null) {
    const active = { postMessage: (_m: unknown, ports: MessagePort[]) => reply?.(ports[0]) }
    define(navigator, 'serviceWorker', { getRegistration: async () => ({ active }) })
  }
  test('no registration', async () => {
    define(navigator, 'serviceWorker', { getRegistration: async () => undefined })
    expect(await workerSupportsPush(20)).toBe(false)
  })
  test('a worker that never answers', async () => {
    worker(null)
    expect(await workerSupportsPush(20)).toBe(false)
  })
  test('an answer without push', async () => {
    worker((p) => p.postMessage({ ok: true }))
    expect(await workerSupportsPush(200)).toBe(false)
  })
  test('push: 1', async () => {
    worker((p) => p.postMessage({ push: 1 }))
    expect(await workerSupportsPush(200)).toBe(true)
  })
  test('the default timeout is 2000 ms', async () => {
    vi.useFakeTimers()
    try {
      worker(null)
      let result: boolean | undefined
      void workerSupportsPush().then((r) => { result = r })
      await vi.advanceTimersByTimeAsync(1999)
      expect(result).toBeUndefined()
      await vi.advanceTimersByTimeAsync(1)
      expect(result).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })
})

test('inside the desktop window, Cloud included', () => {
  define(navigator, 'userAgent', 'Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)')
  expect(pushSupport()).toBe('unsupported')
})
