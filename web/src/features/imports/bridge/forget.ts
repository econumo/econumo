import { STORE_TIMEOUT_MS } from '@/lib/transactionStore'
import { connectionStore } from './connectionStore'

// A slow or broken IndexedDB must not hold up a sign-out or a sign-in.
function bounded(work: Promise<void>): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, STORE_TIMEOUT_MS)
    work.catch(() => undefined).finally(() => {
      clearTimeout(timer)
      resolve()
    })
  })
}

export function forgetBankConnections(stillRetired: () => boolean): Promise<void> {
  return bounded(connectionStore.clear(stillRetired))
}

/** An expired session keeps its connections for the same user's return, and for nobody else. */
export function forgetOtherUsersBankConnections(userId: string): Promise<void> {
  return bounded(connectionStore.dropOthers(userId))
}
