export type Locked<T> = { ran: true; value: T } | { ran: false }

const chains = new Map<string, Promise<unknown>>()

interface LockOptions {
  /** gives up waiting; work that has begun goes on */
  signal?: AbortSignal
  /** do not wait at all */
  skipIfBusy?: boolean
}

// A browser without Web Locks still runs one request at a time in this tab.
async function inThisTab<T>(name: string, { signal, skipIfBusy }: LockOptions, run: () => Promise<T>): Promise<Locked<T>> {
  const before = chains.get(name)
  if (before && skipIfBusy) {
    return { ran: false }
  }
  const work = (async (): Promise<Locked<T>> => {
    await before
    return signal?.aborted ? { ran: false } : { ran: true, value: await run() }
  })()
  const settled = work.catch(() => undefined).then(() => {
    if (chains.get(name) === settled) {
      chains.delete(name)
    }
  })
  chains.set(name, settled)
  return work
}

/** One run at a time per name, over all tabs. */
export async function withSourceLock<T>(name: string, options: LockOptions, run: () => Promise<T>): Promise<Locked<T>> {
  const locks = typeof navigator === 'undefined' ? undefined : navigator.locks
  if (!locks) {
    return inThisTab(name, options, run)
  }
  let began = false
  try {
    // the browser rejects ifAvailable together with signal
    return await locks.request(name, options.skipIfBusy ? { ifAvailable: true } : { signal: options.signal }, async (lock): Promise<Locked<T>> => {
      if (!lock) {
        return { ran: false }
      }
      began = true
      return { ran: true, value: await run() }
    })
  } catch (err) {
    if (!began && options.signal?.aborted) {
      return { ran: false }
    }
    throw err
  }
}
