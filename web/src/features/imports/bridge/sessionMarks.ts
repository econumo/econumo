import type { Id } from '@/api/types'
import type { EBridgeProvider } from '@/api/dto/imports'
import { getSessionUserId } from '@/lib/storage'

// A bridge keeps a finished session's answer this long: within it the same
// request is answered again instead of starting another sign-in at the bank.
const JOIN_WINDOW_MS = 5 * 60_000
const PREFIX = 'econumo.bridgeSession.'

/** A session that has not ended yet, so that a reload goes on with it. */
export interface SessionMark {
  id: string
  provider: EBridgeProvider
  connectionId: string
  /** what the session does; only the same thing joins it */
  key: string
  /** ms of its last request */
  at: number
}

type Row = SessionMark & { userId: string }

function read(name: string): SessionMark | null {
  try {
    const row = JSON.parse(localStorage.getItem(name) ?? 'null') as Row | null
    const now = Date.now()
    if (!row || row.userId !== getSessionUserId() || now < row.at || now - row.at >= JOIN_WINDOW_MS) {
      return null
    }
    const { userId: _user, ...mark } = row
    return mark
  } catch {
    return null
  }
}

/** Kept in localStorage: a sign-out clears it, and a phone may close the app while the user
 *  confirms at the bank. An id is of no use without the user's own session at Econumo. */
export const sessionMarks = {
  get(sourceId: Id): SessionMark | null {
    return read(PREFIX + sourceId)
  },

  put(sourceId: Id, mark: SessionMark): void {
    try {
      localStorage.setItem(PREFIX + sourceId, JSON.stringify({ ...mark, userId: getSessionUserId() ?? '' } satisfies Row))
    } catch {
      // without it a reload starts over
    }
  },

  remove(sourceId: Id): void {
    try {
      localStorage.removeItem(PREFIX + sourceId)
    } catch {
      // it expires by itself
    }
  },

  /** the source of an interrupted first sign-in at this service; `known` ones have a page of their own */
  unfinished(provider: EBridgeProvider, known: Id[]): Id | null {
    try {
      for (const name of Object.keys(localStorage).filter((k) => k.startsWith(PREFIX))) {
        const sourceId = name.slice(PREFIX.length)
        if (!known.includes(sourceId) && read(name)?.provider === provider) {
          return sourceId
        }
      }
    } catch {
      // no storage, nothing to go on with
    }
    return null
  },
}
