import { onlineManager } from '@tanstack/react-query'
import { v4 as uuidv4 } from 'uuid'
import { FRAME_SANDBOX, isCanonicalAppOrigin, isShellOrigin, shellOrigins } from './protocol'

export const RESET_TIMEOUT_MS = 10_000
export const RESET_LOCK_TIMEOUT_MS = 15_000
// A reset page that never answers in the browser must not delay every open for good.
export const RESET_OPEN_ATTEMPTS = 3
// A worker may have been registering while the page cleared; one more pass catches it.
const RETRY_DELAY_MS = 500

export type ResetResult = 'done' | 'failed'

const requestedKey = (origin: string) => `econumo-app-reset:${origin}`
const completedKey = (origin: string) => `econumo-app-reset-done:${origin}`
const failuresKey = (origin: string) => `econumo-app-reset-failures:${origin}`
const lockName = (origin: string) => `econumo-app-reset:${origin}`

// Stands in for localStorage when it cannot be written: a reset is then
// neither kept past this page nor seen by other tabs.
const memory = new Map<string, string>()
const running = new Map<string, Promise<ResetResult>>()

function read(key: string): string | null {
  const kept = memory.get(key)
  if (kept !== undefined) {
    return kept
  }
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
    memory.delete(key)
  } catch {
    memory.set(key, value)
  }
}

function owedId(origin: string): string | null {
  const requested = read(requestedKey(origin))
  return requested !== null && requested !== read(completedKey(origin)) ? requested : null
}

/** Records that the origin's code cache must be cleared before the app next opens. */
export function oweReset(origin: string): void {
  write(requestedKey(origin), uuidv4())
}

export function isResetOwed(origin: string): boolean {
  return owedId(origin) !== null
}

/** Whether an open waits for the owed reset first: not once the owed id has failed RESET_OPEN_ATTEMPTS times. */
export function resetBeforeOpen(origin: string): boolean {
  const id = owedId(origin)
  return id !== null && failures(origin, id) < RESET_OPEN_ATTEMPTS
}

function failures(origin: string, id: string): number {
  const parts = (read(failuresKey(origin)) ?? '').split(' ')
  return parts.length === 2 && parts[0] === id && /^\d+$/.test(parts[1]) ? Number(parts[1]) : 0
}

/** Clears what is owed, in one tab at a time; 'done' at once when nothing is. Never rejects. */
export function runOwedReset(origin: string): Promise<ResetResult> {
  let run = running.get(origin)
  if (run === undefined) {
    if (!isCanonicalAppOrigin(origin) || isShellOrigin(origin, shellOrigins())) {
      return Promise.resolve('failed')
    }
    if (!isResetOwed(origin)) {
      return Promise.resolve('done')
    }
    if (isOffline()) {
      return Promise.resolve('failed')
    }
    run = withLock(origin, () => clearOwed(origin))
      .catch((): ResetResult => 'failed')
      .finally(() => running.delete(origin))
    running.set(origin, run)
  }
  // The run reads the ids for the last time a few steps before it settles;
  // a reset asked for in between must not end with its 'done'.
  return run.then((result) => (result === 'done' && isResetOwed(origin) ? runOwedReset(origin) : result))
}

function withLock(origin: string, fn: () => Promise<ResetResult>): Promise<ResetResult> {
  const locks = typeof navigator === 'undefined' ? undefined : navigator.locks
  if (!locks) {
    return fn()
  }
  return new Promise((resolve) => {
    // The signal only ends the wait: once granted, the reset runs to its own limit.
    const waiting = new AbortController()
    let gaveUp = false
    const giveUp = () => {
      ended()
      gaveUp = true
      waiting.abort()
      resolve('failed')
    }
    // A wait left running after the connection dropped would hand its late
    // result to a Try again that joins it.
    const ended = () => {
      clearTimeout(timer)
      stopWatching()
    }
    const timer = setTimeout(giveUp, RESET_LOCK_TIMEOUT_MS)
    const stopWatching = onlineManager.subscribe((online) => {
      if (!online) {
        giveUp()
      }
    })
    locks.request(lockName(origin), { signal: waiting.signal }, async () => {
      ended()
      if (!gaveUp) {
        resolve(await fn())
      }
    }).catch(() => {
      ended()
      resolve('failed')
    })
  })
}

// Another tab may have cleared while this one waited, and a reset may be asked
// for while one runs: the ids are read again before every frame and before 'done'.
async function clearOwed(origin: string): Promise<ResetResult> {
  for (;;) {
    const id = owedId(origin)
    if (id === null) {
      return 'done'
    }
    const outcome = await resetOnce(origin, id)
    if (outcome === 'offline') {
      return 'failed'
    }
    if (outcome === 'failed') {
      write(failuresKey(origin), `${id} ${failures(origin, id) + 1}`)
      // A reset asked for during the run is a new request: it gets its own frame.
      if (owedId(origin) === id) {
        return 'failed'
      }
      continue
    }
    // Only the id this frame cleared: a newer request stays owed.
    write(completedKey(origin), id)
  }
}

// 'offline': the connection was missing or dropped, which says nothing about
// the page, so it is no failure of the request.
function resetOnce(origin: string, id: string): Promise<'ok' | 'failed' | 'offline'> {
  if (isOffline()) {
    return Promise.resolve('offline')
  }
  return new Promise((resolve) => {
    const frame = document.createElement('iframe')
    // A frame that loads twice is sent the command twice; a second ok: false
    // that comes before the retry was sent is no answer to the retry.
    let retry: 'none' | 'waiting' | 'sent' = 'none'
    let retryTimer: ReturnType<typeof setTimeout> | null = null

    const post = () => {
      frame.contentWindow?.postMessage({ econumo: 1, type: 'reset', id }, origin)
    }
    const finish = (outcome: 'ok' | 'failed' | 'offline') => {
      clearTimeout(limit)
      if (retryTimer !== null) {
        clearTimeout(retryTimer)
      }
      window.removeEventListener('message', onMessage)
      stopWatching()
      frame.remove()
      resolve(outcome === 'failed' && isOffline() ? 'offline' : outcome)
    }
    const onMessage = (event: MessageEvent) => {
      if (event.source === null || event.source !== frame.contentWindow || event.origin !== origin) {
        return
      }
      const data: unknown = event.data
      if (typeof data !== 'object' || data === null) {
        return
      }
      const answer = data as Record<string, unknown>
      if (answer.econumo !== 1 || answer.type !== 'reset' || answer.id !== id || typeof answer.ok !== 'boolean') {
        return
      }
      if (answer.ok) {
        finish('ok')
      } else if (retry === 'none') {
        retry = 'waiting'
        retryTimer = setTimeout(() => {
          retry = 'sent'
          post()
        }, RETRY_DELAY_MS)
      } else if (retry === 'sent') {
        finish('failed')
      }
    }

    window.addEventListener('message', onMessage)
    const stopWatching = onlineManager.subscribe((online) => {
      if (!online) {
        finish('offline')
      }
    })
    frame.addEventListener('load', post)
    frame.setAttribute('src', `${origin}/.well-known/econumo-reset.html`)
    frame.setAttribute('sandbox', FRAME_SANDBOX)
    frame.setAttribute('referrerpolicy', 'no-referrer')
    frame.setAttribute('aria-hidden', 'true')
    frame.setAttribute('tabindex', '-1')
    frame.style.display = 'none'
    const limit = setTimeout(() => finish('failed'), RESET_TIMEOUT_MS)
    document.body.appendChild(frame)
  })
}

// The connection as the rest of the shell sees it: on desktop the manager
// stays online whatever the WebView reports, as the local server is reachable.
function isOffline(): boolean {
  return !onlineManager.isOnline()
}

export function resetCodeResetForTests(): void {
  memory.clear()
  running.clear()
}
