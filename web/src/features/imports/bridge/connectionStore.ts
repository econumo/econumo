import { STORE_BRIDGE_CONNECTIONS, dbRequest, dbTransaction } from '@/lib/db'
import { getSessionUserId } from '@/lib/storage'

export interface BridgeSessionMark {
  id: string
  /** what the session does; only the same thing joins it */
  key: string
  /** ms of its last request */
  at: number
}

/** This device's sign-in at one bank. `connection` is the bridge's own encrypted text, null
 *  until it returned one and '' when accounts came without one; nothing else holds it. */
export interface StoredConnection {
  connectionId: string
  loginId: string
  connection: string | null
  session?: BridgeSessionMark
}

type Row = StoredConnection & { sourceId: string; userId: string }

const strip = ({ sourceId: _source, userId: _user, ...rest }: Row): StoredConnection => rest

async function rows(): Promise<Row[]> {
  return dbRequest<Row[]>(STORE_BRIDGE_CONNECTIONS, 'readonly', (s) => s.getAll())
}

export const connectionStore = {
  async get(sourceId: string): Promise<StoredConnection | null> {
    const row = await dbRequest<Row | undefined>(STORE_BRIDGE_CONNECTIONS, 'readonly', (s) => s.get(sourceId))
    return row && row.userId === getSessionUserId() ? strip(row) : null
  },

  /** the user's sources signed in on this device, each with the connection id it was for */
  async signedIn(): Promise<Map<string, string>> {
    const user = getSessionUserId()
    return new Map((await rows()).filter((r) => r.userId === user && r.connection !== null).map((r) => [r.sourceId, r.connectionId]))
  },

  /** a sign-in or sync begins: replaces whatever was there */
  async begin(sourceId: string, record: StoredConnection): Promise<void> {
    const userId = getSessionUserId()
    if (!userId) {
      throw new Error('no session')
    }
    await dbRequest(STORE_BRIDGE_CONNECTIONS, 'readwrite', (s) => s.put({ ...record, sourceId, userId } satisfies Row))
  },

  /** Writes only over the sign-in the record belongs to, so a late answer never brings back a
   *  removed copy or an earlier bank login. False: that sign-in is no longer here. */
  async put(sourceId: string, record: StoredConnection): Promise<boolean> {
    const userId = getSessionUserId()
    let written = false
    await dbTransaction([STORE_BRIDGE_CONNECTIONS], 'readwrite', (t) => {
      const store = t.objectStore(STORE_BRIDGE_CONNECTIONS)
      const read = store.get(sourceId)
      read.onsuccess = () => {
        const row = read.result as Row | undefined
        if (row && row.userId === userId && row.connectionId === record.connectionId && row.loginId === record.loginId) {
          store.put({ ...record, sourceId, userId } satisfies Row)
          written = true
        }
      }
    })
    return written
  },

  async remove(sourceId: string): Promise<void> {
    await dbRequest(STORE_BRIDGE_CONNECTIONS, 'readwrite', (s) => s.delete(sourceId))
  },

  /** `stillRetired`: a sign-out's clear, which leaves alone what a session stored since owns */
  async clear(stillRetired: () => boolean = () => true): Promise<void> {
    await dbTransaction([STORE_BRIDGE_CONNECTIONS], 'readwrite', (t) => {
      if (stillRetired()) {
        t.objectStore(STORE_BRIDGE_CONNECTIONS).clear()
      }
    })
  },

  /** a sign-in after an expired session of somebody else */
  async dropOthers(userId: string): Promise<void> {
    await dbTransaction([STORE_BRIDGE_CONNECTIONS], 'readwrite', (t) => {
      const cursor = t.objectStore(STORE_BRIDGE_CONNECTIONS).openCursor()
      cursor.onsuccess = () => {
        const at = cursor.result
        if (at) {
          if ((at.value as Row).userId !== userId) {
            at.delete()
          }
          at.continue()
        }
      }
    })
  },
}
