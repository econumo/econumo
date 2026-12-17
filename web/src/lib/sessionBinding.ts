import { getSessionUserId, getToken, lastTabSession } from './storage'

export interface PersistSession {
  token: string | null
  userId: string | null
}

function storedSession(): PersistSession {
  return { token: getToken(), userId: getSessionUserId() }
}

// The stored session's user when the cache bound to `session` may be written
// under it: the same user (signed in again in another tab, with a new token,
// is still the same data), or a session bound before its user was recorded.
// Undefined when it may not; signed out, nothing is written: the memory may
// still hold the previous user's lists until the sign-out clears it.
export function liveOwner(session: PersistSession): string | null | undefined {
  const token = getToken()
  const userId = getSessionUserId()
  if (token === null || session.token === null) {
    return undefined
  }
  if (session.userId === null ? session.token === token : session.userId === userId) {
    return userId
  }
  return undefined
}

export interface SessionBinding {
  rebind: () => void
  current: () => PersistSession
  dispose: () => void
}

const SIGNED_OUT: PersistSession = { token: null, userId: null }

// The session the in-memory data (the query cache, the transaction list)
// belongs to. A sign-in in another tab changes
// the stored token and user under this tab, whose cache still holds the
// previous user's lists, so the session is read when the cache is restored and
// moves on only with this tab's own sign-in or sign-out, as this tab stored it.
// Once another session was seen in between, the binding stays void even if the
// first user comes back: meanwhile this tab's queries ran under the other
// token, and the cache may hold that user's lists too.
export function bindSession(): SessionBinding {
  let generation = lastTabSession().generation
  let session = storedSession()
  // The event's own value counts, not only what is stored when it is handled:
  // a suspended tab may get a whole sign-out and sign-in back at once.
  const watch = (event: StorageEvent) => {
    if (event.storageArea !== null && event.storageArea !== localStorage) {
      return
    }
    const signedOut = event.key === null || (event.key === 'token' && event.newValue === null)
    const otherUser = event.key === 'sessionUserId' && event.newValue !== null
      && session.userId !== null && event.newValue !== session.userId
    if (signedOut || otherUser) {
      session = SIGNED_OUT
    } else if (event.key === 'token' || event.key === 'sessionUserId') {
      current()
    }
  }
  const current = () => {
    const moved = lastTabSession()
    // A session signed in before its user was kept learns it once recorded,
    // in place: writes queued and syncs started under it are still its own.
    const learns = (token: string | null, userId: string | null) =>
      session.userId === null && userId !== null && session.token !== null && session.token === token
    if (moved.generation !== generation) {
      generation = moved.generation
      if (learns(moved.token, moved.userId)) {
        session.userId = moved.userId
      } else {
        session = { token: moved.token, userId: moved.userId }
      }
    }
    if (learns(getToken(), getSessionUserId())) {
      session.userId = getSessionUserId()
    }
    if (session !== SIGNED_OUT && liveOwner(session) === undefined) {
      session = SIGNED_OUT
    }
    return session
  }
  window.addEventListener('storage', watch)
  return {
    rebind: () => {
      generation = lastTabSession().generation
      session = storedSession()
    },
    current,
    dispose: () => window.removeEventListener('storage', watch),
  }
}
