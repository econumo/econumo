import { confirmedAt } from './authority'
import { onDrop } from './listState'
import type { FramePin } from './savedFrame'
import { putRecord, type SavedLauncher, type SavedRecord } from './savedStore'

export const SAVE_INTERVAL_MS = 1_000

interface Queued {
  pin: FramePin
  launcher: SavedLauncher
  data: string
  stillMay: () => boolean
  settled: () => Promise<void>
  timer: ReturnType<typeof setTimeout>
}

const queued = new Map<string, Queued>()
// The newest entry of each frame, also while it is being written.
const newest = new Map<string, Queued>()

// A drop takes the right to save away; what was queued before it never becomes eligible again.
onDrop(() => {
  for (const frameId of [...queued.keys()]) {
    cancelQueuedSave(frameId)
  }
})

function recordOf(q: Queued): SavedRecord | null {
  const { pin } = q
  if (pin.keys === null || pin.sessionHash === null || !pin.fields.offline || pin.fields.approval === '') {
    return null
  }
  const now = Date.now()
  const confirmed = confirmedAt(pin.appId, pin.fields.approval)
  return {
    userId: pin.userId,
    issuer: pin.issuer,
    appId: pin.appId,
    origin: pin.fields.origin,
    approval: pin.fields.approval,
    permissions: [...pin.fields.permissions],
    granted: [...pin.fields.granted],
    offline: true,
    session: pin.sessionHash,
    stop: pin.keys.stop.id,
    repair: pin.keys.repair,
    launcher: q.launcher,
    data: q.data,
    savedAt: now,
    confirmedAt: confirmed !== null && confirmed <= now ? confirmed : now,
    suspect: false,
  }
}

// The entry stays queued while it waits, so a newer string replaces it and a drop cancels it. The
// record is built after the wait: the awaited answer may have renewed the confirmation.
async function flush(q: Queued): Promise<void> {
  await q.settled()
  if (queued.get(q.pin.frameId) !== q) {
    return
  }
  queued.delete(q.pin.frameId)
  if ((await put(q)) === 'refused') {
    // An answer may have landed during the write. One more try, unless a newer string came
    // meanwhile, which may be written already; any other reason refuses it again.
    await q.settled()
    if (newest.get(q.pin.frameId) === q) {
      await put(q)
    }
  }
  if (newest.get(q.pin.frameId) === q) {
    newest.delete(q.pin.frameId)
  }
}

async function put(q: Queued): Promise<Awaited<ReturnType<typeof putRecord>>> {
  const row = recordOf(q)
  return row === null ? 'unavailable' : putRecord(row, q.stillMay)
}

// Last wins within the interval. The put waits for `settled`, then rechecks stillMay inside its
// transaction.
export function queueSave(pin: FramePin, launcher: SavedLauncher, data: string, stillMay: () => boolean, settled: () => Promise<void> = () => Promise.resolve()): void {
  if (!pin.fields.offline) {
    return
  }
  const known = queued.get(pin.frameId)
  if (known !== undefined) {
    known.pin = pin
    known.launcher = launcher
    known.data = data
    known.stillMay = stillMay
    known.settled = settled
    return
  }
  const q: Queued = { pin, launcher, data, stillMay, settled, timer: setTimeout(() => void flush(q), SAVE_INTERVAL_MS) }
  queued.set(pin.frameId, q)
  newest.set(pin.frameId, q)
}

export function cancelQueuedSave(frameId: string): void {
  const q = queued.get(frameId)
  if (q !== undefined) {
    clearTimeout(q.timer)
    queued.delete(frameId)
    newest.delete(frameId)
  }
}
