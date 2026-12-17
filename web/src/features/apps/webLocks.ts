export const LOCK_DECISION_MS = 1_500

export interface HeldLock {
  release(): void
}

function lockManager(): LockManager | null {
  try {
    return typeof navigator !== 'undefined' && navigator.locks ? navigator.locks : null
  } catch {
    return null
  }
}

// The browser rejects `ifAvailable` together with `signal`, so a timer bounds the decision; a grant
// arriving after it returns at once, which releases the lock.
export function holdLockIfAvailable(name: string): Promise<HeldLock | null> {
  const locks = lockManager()
  if (locks === null) {
    return Promise.resolve(null)
  }
  return new Promise((resolve) => {
    let decided = false
    const timer = setTimeout(() => {
      decided = true
      resolve(null)
    }, LOCK_DECISION_MS)
    const decide = (value: HeldLock | null) => {
      decided = true
      clearTimeout(timer)
      resolve(value)
    }
    try {
      locks
        .request(name, { ifAvailable: true }, (lock) => {
          if (decided) {
            return undefined
          }
          if (lock === null) {
            decide(null)
            return undefined
          }
          return new Promise<void>((release) => {
            decide({ release: () => release() })
          })
        })
        .catch(() => {
          if (!decided) {
            decide(null)
          }
        })
    } catch {
      decide(null)
    }
  })
}

export function runUnderLock<T>(name: string, fn: () => T): Promise<{ ran: true; value: T } | { ran: false }> {
  const locks = lockManager()
  if (locks === null) {
    return Promise.resolve({ ran: false })
  }
  return new Promise((resolve, reject) => {
    let settled = false
    const abort = new AbortController()
    const timer = setTimeout(() => {
      settled = true
      abort.abort()
      resolve({ ran: false })
    }, LOCK_DECISION_MS)
    try {
      locks
        .request(name, { signal: abort.signal }, () => {
          if (settled) {
            return
          }
          settled = true
          clearTimeout(timer)
          try {
            resolve({ ran: true, value: fn() })
          } catch (e) {
            reject(e)
          }
        })
        .catch(() => {
          if (!settled) {
            settled = true
            clearTimeout(timer)
            resolve({ ran: false })
          }
        })
    } catch {
      settled = true
      clearTimeout(timer)
      resolve({ ran: false })
    }
  })
}
