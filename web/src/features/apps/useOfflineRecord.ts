import { useCallback, useEffect, useState, useSyncExternalStore } from 'react'
import type { AppDto } from '@/api/dto/apps'
import { useLockStore } from '@/features/appLock/lockStore'
import { appsAvailable, appsIssuer } from '@/lib/config'
import { useSessionSnapshot } from '@/lib/sessionSnapshot'
import { getSessionUserId, getToken } from '@/lib/storage'
import { onAppKeysChanged } from './appKeys'
import { SAVE_MAX_BYTES } from './protocol'
import { useAppList } from './queries'
import { keysNow, offlineOpenable, recordAsApp, recordCurrent, withinAge, type KeysNow } from './savedEligibility'
import { listRecords, readRecord, type SavedRecord } from './savedStore'
import { ensureSessionHash } from './sessionHash'
import { LOCK_DECISION_MS } from './webLocks'

const encoder = new TextEncoder()

function sameKeys(a: KeysNow, b: KeysNow): boolean {
  return a.sessionHash === b.sessionHash && a.stop?.id === b.stop?.id && a.repair === b.repair
}

function usableNow(r: SavedRecord, keys: KeysNow, now: number): boolean {
  return recordCurrent(r, keys) && withinAge(r, now) && encoder.encode(r.data).length <= SAVE_MAX_BYTES
}

// Moves on every key change of the app (null: any app) so a read starts again.
function useKeysSerial(appId: string | null): number {
  const [serial, setSerial] = useState(0)
  useEffect(() => onAppKeysChanged((id) => {
    if (appId === null || id === null || id === appId) {
      setSerial((n) => n + 1)
    }
  }), [appId])
  return serial
}

// Re-renders once a minute: what is too old to open changes with the clock alone.
export function useMinute(): number {
  const subscribe = useCallback((changed: () => void) => {
    const timer = setInterval(changed, 60_000)
    return () => clearInterval(timer)
  }, [])
  const read = () => Math.floor(Date.now() / 60_000)
  return useSyncExternalStore(subscribe, read, read)
}

// The app's saved record as the opening sees it: dropped when the session or the app's keys moved
// while it was read, and given up (`loaded` with null) after 1.5 s.
export function useOfflineRecord(appId: string): { record: SavedRecord | null; loaded: boolean } {
  const session = useSessionSnapshot()
  const serial = useKeysSerial(appId)
  const [state, setState] = useState<{ record: SavedRecord | null; loaded: boolean }>({ record: null, loaded: false })

  useEffect(() => {
    let over = false
    const finish = (record: SavedRecord | null) => {
      if (!over) {
        over = true
        clearTimeout(timer)
        setState({ record, loaded: true })
      }
    }
    const timer = setTimeout(() => finish(null), LOCK_DECISION_MS)
    const token = getToken()
    const userId = getSessionUserId()
    if (token === null || userId === null) {
      finish(null)
      return () => {
        over = true
      }
    }
    void (async () => {
      await ensureSessionHash()
      const before = keysNow(appId)
      const r = await readRecord({ userId, issuer: appsIssuer(), appId }, Date.now())
      const after = keysNow(appId)
      if (r === 'unavailable' || r === null || getToken() !== token || !sameKeys(before, after) || !usableNow(r, after, Date.now())) {
        finish(null)
        return
      }
      finish(r)
    })().catch(() => finish(null))
    return () => {
      over = true
      clearTimeout(timer)
    }
  }, [appId, session.token, session.userId, serial])

  return state
}

// Apps a usable record may open offline that the list's installed entries lack: the launcher shows
// them from the record alone, without any launcher text a restored list carried.
export function useOfflineLaunchers(): AppDto[] {
  const session = useSessionSnapshot()
  const serial = useKeysSerial(null)
  const locked = useLockStore((s) => s.locked)
  const listed = useAppList().data
  useMinute()
  const [records, setRecords] = useState<SavedRecord[]>([])

  useEffect(() => {
    let over = false
    const token = getToken()
    const userId = getSessionUserId()
    if (token === null || userId === null) {
      setRecords([])
      return
    }
    void (async () => {
      await ensureSessionHash()
      const found = await listRecords(userId, appsIssuer(), Date.now())
      if (!over && getToken() === token) {
        setRecords(found === 'unavailable' ? [] : found)
      }
    })().catch(() => undefined)
    return () => {
      over = true
    }
  }, [session.token, session.userId, serial])

  const installed = new Set((listed ?? []).filter((app) => app.isInstalled).map((app) => app.id))
  const now = Date.now()
  return records
    .filter((r) => !installed.has(r.appId) && offlineOpenable(r, { now, locked, keys: keysNow(r.appId) }) && usableNow(r, keysNow(r.appId), now))
    .map(recordAsApp)
}

// The apps the launcher lists, in its order; beside the installed ones, every app a saved record
// can open offline that the list lacks.
export function useLauncherApps(): AppDto[] {
  const listed = useAppList().data
  const fromRecords = useOfflineLaunchers()
  return appsAvailable() ? [...(listed?.filter((app) => app.isInstalled) ?? []), ...fromRecords] : []
}
