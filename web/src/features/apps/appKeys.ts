export const STOP_KEY_PREFIX = 'econumo-app-stop:'
export const REPAIR_KEY_PREFIX = 'econumo-app-repair:'

export function removeAllStopKeys(): void {
  try {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith(STOP_KEY_PREFIX)) {
        try {
          localStorage.removeItem(key)
        } catch {
          // the next key still goes
        }
      }
    }
  } catch {
    // storage unavailable: no key can have been written either
  }
}

// Per tab: while a deletion schedule request of this session is unanswered,
// nothing may recreate an authority or save for it (the sidebar keeps polling).
const pendingDeletions = new Map<string, number>()

export function beginDeletionPending(token: string): () => void {
  pendingDeletions.set(token, (pendingDeletions.get(token) ?? 0) + 1)
  let ended = false
  return () => {
    if (ended) {
      return
    }
    ended = true
    const left = (pendingDeletions.get(token) ?? 1) - 1
    if (left > 0) {
      pendingDeletions.set(token, left)
    } else {
      pendingDeletions.delete(token)
    }
  }
}

export function deletionPending(token: string | null): boolean {
  return token !== null && pendingDeletions.has(token)
}
