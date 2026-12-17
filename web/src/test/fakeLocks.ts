type Callback = (lock: { name: string } | null) => unknown

interface Waiter {
  name: string
  cb: Callback
  resolve: (v: unknown) => void
  reject: (e: unknown) => void
}

export type FakeLockMode = 'grant' | 'reject' | 'never'

// An exclusive Web Locks stand-in: one holder per name, a FIFO queue, `ifAvailable` answered with
// null while held, `signal` honoured while queued. A test holds a name the way another tab would.
export function fakeLocks(mode: FakeLockMode = 'grant') {
  const held = new Set<string>()
  const queue: Waiter[] = []
  const requested: { name: string; ifAvailable: boolean }[] = []

  function grant(w: Waiter) {
    held.add(w.name)
    void Promise.resolve()
      .then(() => w.cb({ name: w.name }))
      .then(w.resolve, w.reject)
      .finally(() => {
        held.delete(w.name)
        pump(w.name)
      })
  }

  function pump(name: string) {
    if (held.has(name)) {
      return
    }
    const i = queue.findIndex((w) => w.name === name)
    if (i >= 0) {
      grant(queue.splice(i, 1)[0])
    }
  }

  return {
    requested,
    held,
    hold(name: string): () => void {
      let release!: () => void
      const done = new Promise<void>((r) => {
        release = r
      })
      const w: Waiter = { name, cb: () => done, resolve: () => {}, reject: () => {} }
      if (held.has(name)) {
        queue.push(w)
      } else {
        grant(w)
      }
      return release
    },
    request(name: string, a: unknown, b?: unknown): Promise<unknown> {
      const opts = (typeof a === 'function' ? {} : a) as { ifAvailable?: boolean; signal?: AbortSignal }
      const cb = (typeof a === 'function' ? a : b) as Callback
      requested.push({ name, ifAvailable: !!opts.ifAvailable })
      if (mode === 'reject') {
        return Promise.reject(new DOMException('no locks here', 'SecurityError'))
      }
      return new Promise((resolve, reject) => {
        if (opts.ifAvailable && (held.has(name) || mode === 'never')) {
          void Promise.resolve().then(() => cb(null)).then(resolve, reject)
          return
        }
        const w: Waiter = { name, cb, resolve, reject }
        opts.signal?.addEventListener('abort', () => {
          const i = queue.indexOf(w)
          if (i >= 0) {
            queue.splice(i, 1)
            reject(new DOMException('aborted', 'AbortError'))
          }
        })
        if (mode === 'never' || held.has(name)) {
          queue.push(w)
        } else {
          grant(w)
        }
      })
    },
  }
}

export function installLocks(locks: unknown): void {
  Object.defineProperty(navigator, 'locks', { value: locks, configurable: true, writable: true })
}

export function removeLocks(): void {
  delete (navigator as unknown as Record<string, unknown>).locks
}
