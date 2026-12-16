import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { onlineManager } from '@tanstack/react-query'
import { isResetOwed, oweReset, resetBeforeOpen, resetCodeResetForTests, RESET_LOCK_TIMEOUT_MS, RESET_OPEN_ATTEMPTS, RESET_TIMEOUT_MS, runOwedReset, type ResetResult } from './codeReset'
import { backendHost, clearBackendHost, selfHosted } from '@/lib/config'
import { FRAME_SANDBOX } from './protocol'

const ORIGIN = 'https://app.test'
const REQUESTED = `econumo-app-reset:${ORIGIN}`
const COMPLETED = `econumo-app-reset-done:${ORIGIN}`
const FAILURES = `econumo-app-reset-failures:${ORIGIN}`

type LockMode = 'grant' | 'never' | 'reject'

function define(target: object, name: string, value: unknown) {
  Object.defineProperty(target, name, { value, configurable: true, writable: true })
}

function fakeLocks(mode: LockMode = 'grant') {
  const tails = new Map<string, Promise<unknown>>()
  const requested: { name: string; signal?: AbortSignal }[] = []
  return {
    requested,
    request<T>(name: string, opts: { signal?: AbortSignal }, cb: () => Promise<T>): Promise<T> {
      requested.push({ name, signal: opts.signal })
      if (mode === 'reject') {
        return Promise.reject(new DOMException('no locks here', 'SecurityError'))
      }
      if (mode === 'never') {
        return new Promise<T>((_, reject) => {
          opts.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
        })
      }
      const run = (tails.get(name) ?? Promise.resolve()).then(() => cb())
      tails.set(name, run.catch(() => {}))
      return run
    },
  }
}

function frames(): HTMLIFrameElement[] {
  return [...document.querySelectorAll('iframe')]
}

function onlyFrame(): HTMLIFrameElement {
  const all = frames()
  expect(all).toHaveLength(1)
  return all[0]
}

// The frame is inserted after the lock's microtasks; flush them without moving the clock.
async function settle(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0)
}

function loadFrame(frame = onlyFrame()) {
  const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
  frame.dispatchEvent(new Event('load'))
  return post
}

function sentId(post: ReturnType<typeof loadFrame>, call = 0): string {
  return (post.mock.calls[call][0] as { id: string }).id
}

function answer(frame: HTMLIFrameElement, data: object, opts: { origin?: string; source?: MessageEventSource | null } = {}) {
  window.dispatchEvent(new MessageEvent('message', {
    data: { econumo: 1, type: 'reset', ...data },
    origin: opts.origin ?? ORIGIN,
    source: opts.source === undefined ? frame.contentWindow : opts.source,
  }))
}

function track(p: Promise<ResetResult>) {
  const state: { result?: ResetResult } = {}
  void p.then((r) => {
    state.result = r
  })
  return state
}

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  resetCodeResetForTests()
  define(navigator, 'locks', fakeLocks())
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
  frames().forEach((f) => f.remove())
  delete (navigator as unknown as Record<string, unknown>).locks
  onlineManager.setOnline(true)
})

function goOffline(): void {
  onlineManager.setOnline(false)
}

// The manager's own browser listener, as tests start with it.
function browserListener(setOnline: (online: boolean) => void): () => void {
  const on = () => setOnline(true)
  const off = () => setOnline(false)
  window.addEventListener('online', on)
  window.addEventListener('offline', off)
  return () => {
    window.removeEventListener('online', on)
    window.removeEventListener('offline', off)
  }
}

describe('owed resets', () => {
  test('each request writes a new id and is owed until that id is completed', () => {
    expect(isResetOwed(ORIGIN)).toBe(false)
    oweReset(ORIGIN)
    const first = localStorage.getItem(REQUESTED)
    expect(first).toBeTruthy()
    expect(isResetOwed(ORIGIN)).toBe(true)
    oweReset(ORIGIN)
    const second = localStorage.getItem(REQUESTED)
    expect(second).not.toBe(first)
    localStorage.setItem(COMPLETED, first!)
    expect(isResetOwed(ORIGIN)).toBe(true)
    localStorage.setItem(COMPLETED, second!)
    expect(isResetOwed(ORIGIN)).toBe(false)
    expect(isResetOwed('https://other.test')).toBe(false)
  })

  test('nothing owed is done at once, without the lock or a frame', async () => {
    const locks = fakeLocks()
    define(navigator, 'locks', locks)
    await expect(runOwedReset(ORIGIN)).resolves.toBe('done')
    expect(locks.requested).toHaveLength(0)
    expect(frames()).toHaveLength(0)
  })
})

describe('the reset frame', () => {
  test('loads the reset page hidden and sandboxed, and sends the id to the origin after load', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    expect(frame.getAttribute('src')).toBe(`${ORIGIN}/.well-known/econumo-reset.html`)
    expect(frame.getAttribute('sandbox')).toBe(FRAME_SANDBOX)
    expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(frame.style.display).toBe('none')
    const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
    expect(post).not.toHaveBeenCalled()
    frame.dispatchEvent(new Event('load'))
    expect(post).toHaveBeenCalledWith({ econumo: 1, type: 'reset', id: localStorage.getItem(REQUESTED) }, ORIGIN)
    expect(state.result).toBeUndefined()
  })

  test('ok: true writes the completed id and removes the frame', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(localStorage.getItem(COMPLETED)).toBe(sentId(post))
    expect(isResetOwed(ORIGIN)).toBe(false)
    expect(frames()).toHaveLength(0)
  })

  test('ok: false is sent once more after 500 ms; a second ok: false fails and stays owed', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    const id = sentId(post)
    answer(frame, { id, ok: false })
    await vi.advanceTimersByTimeAsync(499)
    expect(post).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenLastCalledWith({ econumo: 1, type: 'reset', id }, ORIGIN)
    answer(frame, { id, ok: false })
    await settle()
    expect(state.result).toBe('failed')
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(localStorage.getItem(COMPLETED)).toBeNull()
    expect(frames()).toHaveLength(0)
  })

  test('a frame that loads twice gets the command twice, and two early ok: false answers count as one', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    frame.dispatchEvent(new Event('load'))
    expect(post).toHaveBeenCalledTimes(2)
    const id = sentId(post)
    answer(frame, { id, ok: false })
    answer(frame, { id, ok: false })
    await settle()
    expect(state.result).toBeUndefined()
    expect(frames()).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(500)
    expect(post).toHaveBeenCalledTimes(3)
    answer(frame, { id, ok: false })
    await settle()
    expect(state.result).toBe('failed')
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('ok: true after the retry is done', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: false })
    await vi.advanceTimersByTimeAsync(500)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('ten seconds from inserting the frame without ok: true fail, the retry included', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS - 1000)
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: false })
    await vi.advanceTimersByTimeAsync(999)
    expect(state.result).toBeUndefined()
    await vi.advanceTimersByTimeAsync(1)
    expect(state.result).toBe('failed')
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(frames()).toHaveLength(0)
  })

  test('an answer after the time limit changes nothing and finds no listener', async () => {
    const added = vi.spyOn(window, 'addEventListener')
    const removed = vi.spyOn(window, 'removeEventListener')
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const listener = added.mock.calls.find(([type]) => type === 'message')![1]
    const post = loadFrame(frame)
    const id = sentId(post)
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
    expect(state.result).toBe('failed')
    expect(removed).toHaveBeenCalledWith('message', listener)
    answer(frame, { id, ok: true })
    await settle()
    expect(localStorage.getItem(COMPLETED)).toBeNull()
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('a frame that never loads fails after ten seconds', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    expect(frames()).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
    expect(state.result).toBe('failed')
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(frames()).toHaveLength(0)
  })

  test('an answer with another id, origin or source, or no boolean ok, is ignored', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    const id = sentId(post)
    answer(frame, { id: 'another', ok: true })
    answer(frame, { id, ok: true }, { origin: 'https://evil.test' })
    answer(frame, { id, ok: true }, { source: window })
    answer(frame, { id, ok: true }, { source: null })
    answer(frame, { id, ok: 'yes' })
    answer(frame, { id, ok: true, type: 'ready' })
    window.dispatchEvent(new MessageEvent('message', { data: { type: 'reset', id, ok: true }, origin: ORIGIN, source: frame.contentWindow }))
    await settle()
    expect(state.result).toBeUndefined()
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(frames()).toHaveLength(1)
    answer(frame, { id, ok: true })
    await settle()
    expect(state.result).toBe('done')
  })
})

describe('a reset asked for during a run', () => {
  test('a request between the answer and the write stays owed and runs next with its own limit', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const first = onlyFrame()
    const firstPost = loadFrame(first)
    const firstId = sentId(firstPost)
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS - 100)
    oweReset(ORIGIN)
    answer(first, { id: firstId, ok: true })
    expect(isResetOwed(ORIGIN)).toBe(true)
    await settle()
    expect(localStorage.getItem(COMPLETED)).toBe(firstId)
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(state.result).toBeUndefined()
    const second = onlyFrame()
    expect(second).not.toBe(first)
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS - 1)
    expect(state.result).toBeUndefined()
    const secondPost = loadFrame(second)
    const secondId = sentId(secondPost)
    expect(secondId).toBe(localStorage.getItem(REQUESTED))
    expect(secondId).not.toBe(firstId)
    answer(second, { id: secondId, ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('a request after the last read reaches the only caller too', async () => {
    oweReset(ORIGIN)
    const first = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    for (let i = 0; i < 20 && localStorage.getItem(COMPLETED) === null; i++) {
      await Promise.resolve()
    }
    oweReset(ORIGIN)
    await settle()
    expect(first.result).toBeUndefined()
    const next = onlyFrame()
    const nextPost = loadFrame(next)
    answer(next, { id: sentId(nextPost), ok: true })
    await settle()
    expect(first.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('a request after the run\'s last read is cleared before either caller hears done', async () => {
    oweReset(ORIGIN)
    const first = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    // The completed id and the run's last read of the ids are one synchronous step; ask again
    // after it and before the run has settled.
    for (let i = 0; i < 20 && localStorage.getItem(COMPLETED) === null; i++) {
      await Promise.resolve()
    }
    expect(localStorage.getItem(COMPLETED)).not.toBeNull()
    expect(first.result).toBeUndefined()
    oweReset(ORIGIN)
    const joined = track(runOwedReset(ORIGIN))
    await settle()
    expect(first.result).toBeUndefined()
    expect(joined.result).toBeUndefined()
    const next = onlyFrame()
    const nextPost = loadFrame(next)
    answer(next, { id: sentId(nextPost), ok: true })
    await settle()
    expect(first.result).toBe('done')
    expect(joined.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('a failed run whose id was replaced meanwhile runs the newer one before answering', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const first = onlyFrame()
    const firstId = sentId(loadFrame(first))
    oweReset(ORIGIN)
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
    expect(first.isConnected).toBe(false)
    expect(state.result).toBeUndefined()
    const second = onlyFrame()
    const secondPost = loadFrame(second)
    expect(sentId(secondPost)).not.toBe(firstId)
    answer(second, { id: sentId(secondPost), ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('a run ended by a lost connection answers failed even with a newer id owed', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    loadFrame()
    oweReset(ORIGIN)
    goOffline()
    await settle()
    expect(state.result).toBe('failed')
    expect(frames()).toHaveLength(0)
  })
})

describe('a lost connection', () => {
  test('going offline ends the running frame at once as failed, uncounted, and leaves no run to join', async () => {
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    loadFrame(frame)
    goOffline()
    await settle()
    expect(state.result).toBe('failed')
    expect(frame.isConnected).toBe(false)
    expect(localStorage.getItem(FAILURES)).toBeNull()
    expect(isResetOwed(ORIGIN)).toBe(true)
    onlineManager.setOnline(true)
    const next = track(runOwedReset(ORIGIN))
    await settle()
    const again = onlyFrame()
    const post = loadFrame(again)
    answer(again, { id: sentId(post), ok: true })
    await settle()
    expect(next.result).toBe('done')
  })

  test('a run started offline fails at once, before the lock, without a frame, uncounted', async () => {
    const locks = fakeLocks()
    define(navigator, 'locks', locks)
    goOffline()
    oweReset(ORIGIN)
    await expect(runOwedReset(ORIGIN)).resolves.toBe('failed')
    expect(locks.requested).toHaveLength(0)
    expect(frames()).toHaveLength(0)
    expect(localStorage.getItem(FAILURES)).toBeNull()
  })

  test('going offline ends a lock wait at once', async () => {
    const locks = fakeLocks('never')
    define(navigator, 'locks', locks)
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    goOffline()
    await settle()
    expect(state.result).toBe('failed')
    expect(locks.requested[0].signal!.aborted).toBe(true)
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('on desktop a browser offline event changes nothing: the reset runs on and a missing answer counts', async () => {
    onlineManager.setEventListener(() => () => {})
    try {
      oweReset(ORIGIN)
      const state = track(runOwedReset(ORIGIN))
      await settle()
      const frame = onlyFrame()
      loadFrame(frame)
      window.dispatchEvent(new Event('offline'))
      await settle()
      expect(onlineManager.isOnline()).toBe(true)
      expect(frame.isConnected).toBe(true)
      expect(state.result).toBeUndefined()
      await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
      expect(state.result).toBe('failed')
      expect(localStorage.getItem(FAILURES)).toBe(`${localStorage.getItem(REQUESTED)} 1`)
    } finally {
      onlineManager.setEventListener(browserListener)
    }
  })
})

describe('one tab at a time', () => {
  test('two calls at once share one frame and one lock request', async () => {
    const locks = fakeLocks()
    define(navigator, 'locks', locks)
    oweReset(ORIGIN)
    const a = track(runOwedReset(ORIGIN))
    const b = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(a.result).toBe('done')
    expect(b.result).toBe('done')
    expect(post).toHaveBeenCalledTimes(1)
    expect(locks.requested).toHaveLength(1)
  })

  test('two calls at once share one frame without navigator.locks', async () => {
    delete (navigator as unknown as Record<string, unknown>).locks
    expect(navigator.locks).toBeUndefined()
    oweReset(ORIGIN)
    const a = track(runOwedReset(ORIGIN))
    const b = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(a.result).toBe('done')
    expect(b.result).toBe('done')
  })

  test('the lock is named after the origin and its signal ends only the wait', async () => {
    const locks = fakeLocks()
    define(navigator, 'locks', locks)
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    expect(locks.requested).toHaveLength(1)
    expect(locks.requested[0].name).toBe(`econumo-app-reset:${ORIGIN}`)
    expect(locks.requested[0].signal).toBeInstanceOf(AbortSignal)
    await vi.advanceTimersByTimeAsync(RESET_LOCK_TIMEOUT_MS)
    expect(locks.requested[0].signal!.aborted).toBe(false)
    expect(state.result).toBe('failed')
  })

  test('another tab that cleared while this one waited: done without a frame', async () => {
    oweReset(ORIGIN)
    let release!: () => void
    void navigator.locks.request(`econumo-app-reset:${ORIGIN}`, {}, () => new Promise<void>((r) => {
      release = r
    }))
    const state = track(runOwedReset(ORIGIN))
    await settle()
    expect(frames()).toHaveLength(0)
    localStorage.setItem(COMPLETED, localStorage.getItem(REQUESTED)!)
    release()
    await settle()
    expect(state.result).toBe('done')
    expect(frames()).toHaveLength(0)
  })

  test('a lock never granted fails after 15 seconds and the reset stays owed', async () => {
    const locks = fakeLocks('never')
    define(navigator, 'locks', locks)
    oweReset(ORIGIN)
    const state = track(runOwedReset(ORIGIN))
    await vi.advanceTimersByTimeAsync(RESET_LOCK_TIMEOUT_MS - 1)
    expect(state.result).toBeUndefined()
    await vi.advanceTimersByTimeAsync(1)
    expect(state.result).toBe('failed')
    expect(locks.requested[0].signal!.aborted).toBe(true)
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(frames()).toHaveLength(0)
  })

  test('callers that join a run that fails all fail, with one frame', async () => {
    oweReset(ORIGIN)
    const a = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const b = track(runOwedReset(ORIGIN))
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
    expect(a.result).toBe('failed')
    expect(b.result).toBe('failed')
    expect(frame.isConnected).toBe(false)
    expect(frames()).toHaveLength(0)
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('a lock granted after the wait gave up runs no frame', async () => {
    oweReset(ORIGIN)
    let release!: () => void
    void navigator.locks.request(REQUESTED, {}, () => new Promise<void>((r) => {
      release = r
    }))
    const state = track(runOwedReset(ORIGIN))
    await vi.advanceTimersByTimeAsync(RESET_LOCK_TIMEOUT_MS)
    expect(state.result).toBe('failed')
    release()
    await settle()
    expect(frames()).toHaveLength(0)
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('a lock request that rejects fails', async () => {
    define(navigator, 'locks', fakeLocks('reject'))
    oweReset(ORIGIN)
    await expect(runOwedReset(ORIGIN)).resolves.toBe('failed')
    expect(isResetOwed(ORIGIN)).toBe(true)
    expect(frames()).toHaveLength(0)
  })
})

describe('origins that are never loaded', () => {
  test.each([
    ['not canonical', 'https://app.test/'],
    ['plain http', 'http://app.test'],
    ['not an origin', 'app.test'],
    ['Econumo itself', window.location.origin],
  ])('%s fails without a frame', async (_, origin) => {
    oweReset(origin)
    await expect(runOwedReset(origin)).resolves.toBe('failed')
    expect(frames()).toHaveLength(0)
    expect(isResetOwed(origin)).toBe(true)
  })
})

test('the configured backend host is Econumo\'s own origin too', async () => {
  const saved = window.econumoConfig
  try {
    window.econumoConfig = { ...saved, ALLOW_CUSTOM_API: true }
    selfHosted(true)
    backendHost('https://api.econumo.test')
    oweReset('https://api.econumo.test')
    await expect(runOwedReset('https://api.econumo.test')).resolves.toBe('failed')
    expect(frames()).toHaveLength(0)
  } finally {
    clearBackendHost()
    selfHosted(false)
    window.econumoConfig = saved
  }
})

describe('storage that cannot be written', () => {
  test('oweReset does not throw and the reset still clears in this tab', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    expect(() => oweReset(ORIGIN)).not.toThrow()
    expect(isResetOwed(ORIGIN)).toBe(true)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })

  test('getItem throwing reads as nothing owed and never throws', async () => {
    oweReset(ORIGIN)
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    expect(isResetOwed(ORIGIN)).toBe(false)
    await expect(runOwedReset(ORIGIN)).resolves.toBe('done')
    expect(frames()).toHaveLength(0)
  })

  test('with neither getItem nor setItem working, a reset owed in this tab still clears', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    oweReset(ORIGIN)
    expect(isResetOwed(ORIGIN)).toBe(true)
    const state = track(runOwedReset(ORIGIN))
    await settle()
    const frame = onlyFrame()
    const post = loadFrame(frame)
    answer(frame, { id: sentId(post), ok: true })
    await settle()
    expect(state.result).toBe('done')
    expect(isResetOwed(ORIGIN)).toBe(false)
  })
})

describe('failed runs of one request', () => {
  async function failOnce(): Promise<void> {
    const state = track(runOwedReset(ORIGIN))
    await settle()
    await vi.advanceTimersByTimeAsync(RESET_TIMEOUT_MS)
    expect(state.result).toBe('failed')
  }

  test('three failed runs stop the reset before an open, and the reset stays owed', async () => {
    expect(RESET_OPEN_ATTEMPTS).toBe(3)
    expect(resetBeforeOpen(ORIGIN)).toBe(false)
    oweReset(ORIGIN)
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
    await failOnce()
    await failOnce()
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
    await failOnce()
    expect(localStorage.getItem(FAILURES)).toBe(`${localStorage.getItem(REQUESTED)} 3`)
    expect(resetBeforeOpen(ORIGIN)).toBe(false)
    expect(isResetOwed(ORIGIN)).toBe(true)
  })

  test('a new request counts from nothing again', async () => {
    oweReset(ORIGIN)
    await failOnce()
    await failOnce()
    await failOnce()
    expect(resetBeforeOpen(ORIGIN)).toBe(false)
    oweReset(ORIGIN)
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
  })

  test('a failure without a connection does not count', async () => {
    goOffline()
    oweReset(ORIGIN)
    await failOnce()
    await failOnce()
    await failOnce()
    expect(localStorage.getItem(FAILURES)).toBeNull()
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
  })

  test('a lock wait given up does not count', async () => {
    define(navigator, 'locks', fakeLocks('never'))
    oweReset(ORIGIN)
    for (let i = 0; i < 3; i++) {
      const state = track(runOwedReset(ORIGIN))
      await vi.advanceTimersByTimeAsync(RESET_LOCK_TIMEOUT_MS)
      expect(state.result).toBe('failed')
    }
    expect(localStorage.getItem(FAILURES)).toBeNull()
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
  })

  test.each([
    ['garbage', 'garbage'],
    ['no count', 'ID'],
    ['a count that is no number', 'ID x'],
    ['a negative count', 'ID -5'],
    ['another id', 'other-id 9'],
  ])('%s reads as no failure', (_, value) => {
    oweReset(ORIGIN)
    localStorage.setItem(FAILURES, value.replace('ID', localStorage.getItem(REQUESTED)!))
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
  })

  test('a malformed value is replaced by a count of one', async () => {
    oweReset(ORIGIN)
    localStorage.setItem(FAILURES, 'garbage')
    await failOnce()
    expect(localStorage.getItem(FAILURES)).toBe(`${localStorage.getItem(REQUESTED)} 1`)
  })

  test('the count holds in memory when localStorage throws', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    oweReset(ORIGIN)
    await failOnce()
    await failOnce()
    expect(resetBeforeOpen(ORIGIN)).toBe(true)
    await failOnce()
    expect(resetBeforeOpen(ORIGIN)).toBe(false)
    expect(isResetOwed(ORIGIN)).toBe(true)
  })
})
