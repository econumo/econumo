import { onlineManager, type QueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { getToken } from '@/lib/storage'
import { appOffline } from './appFields'
import {
  accessOf, authorityEpoch, authorityOf, authorityTick, deletionPending, ensureAppKeys, exemptFrame, grantOf, onAppKeysChanged,
  readRepair, readStop, savedStoreOff, STOP_KEY_PREFIX, withdrawStop, type AuthorityFields, type StopValue,
} from './appKeys'
import { applyCodeAnswer, confirmedAt, materializeApproval, onConfirmed, renewConfirmations } from './authority'
import { requestFreshAnswer } from './connectivity'
import { answerState, applicableEntry, lastAppliedAnswer, subscribeAnswers, whenSettled, type ListAnswer } from './listAnswer'
import { dropSerial } from './listState'
import { authorityOfRecord, entryOf, keysNow, matchesEntry, OFFLINE_CONFIRM_MAX_MS, recordCurrent, SAVED_MAX_AGE_MS, withinAge } from './savedEligibility'
import { deleteRecordIf, readRecord, type RecordKey, type SavedLauncher, type SavedRecord } from './savedStore'
import type { CodeAttempt, DeliveryCandidate, Observed } from './savedTypes'
import { cancelQueuedSave, queueSave } from './savedWriter'
import { ensureSessionHash, sessionHashNow } from './sessionHash'
import { holdLockIfAvailable, LOCK_DECISION_MS, type HeldLock } from './webLocks'

export interface FramePin {
  frameId: string
  appId: string
  userId: string
  issuer: string
  token: string
  sessionHash: string | null
  // online: the live entry's authority at mount; offline: the record's
  fields: AuthorityFields
  // null: no session hash, storage full or no locks; saving is off, signing in and withdrawing still work
  keys: { stop: StopValue; repair: string } | null
  emptyApproval: boolean
}

export type RemoveReason = 'stop' | 'absent'

export interface SavedFrameOptions {
  mode: 'online' | 'offline'
  autoReopen: boolean
  launcher: SavedLauncher
  client: QueryClient
  // The frame must go: its authority moved under what it holds, or the app is gone.
  onRemove?: (why: RemoveReason) => void
  onMaterialized?: (approval: string) => void
}

export interface SavedFrame {
  readonly pin: FramePin | null
  readonly writer: boolean
  readonly receivedSaved: boolean
  readonly savedString: boolean
  readonly initialObserved: Observed | null
  readonly observed: Observed | null
  readonly delivered: Observed | null
  readonly approval: string
  // Settles once the read started at mount finished (or gave up), with `observed` as it then is.
  readSettled(): Promise<Observed | null>
  deliver(answer: ListAnswer | null): Promise<DeliveryCandidate | null | 'gone'>
  commitDelivery(c: DeliveryCandidate | null): void
  confirmDeadline(): number
  canSave(): boolean
  canWithdraw(): 'yes' | 'unavailable' | 'no'
  save(data: string): void
  withdraw(): Promise<void>
  noteCode(approval: string, attempt: CodeAttempt): Promise<'post' | 'refuse'>
  codeStillValid(approval: string): boolean
  // The stop key id a launcher text is bound to: the one this frame wrote itself while it is
  // still current (its withdrawal, its materialization), else the pin's.
  launcherStopId(): string | null
  noteCodePosted(approval: string, receivedAt: number): void
  noteAnswer(answer: ListAnswer): void
  noteDrop(): void
  dispose(): void
}

// The lock decision and the row read, each bounded at 1.5 s.
const DELIVERY_ALLOWANCE_MS = 2 * LOCK_DECISION_MS

function isRecord(from: AppDto | SavedRecord): from is SavedRecord {
  return !('isInstalled' in from)
}

export async function pinFrame(
  from: AppDto | SavedRecord,
  ctx: { frameId: string; token: string; userId: string; issuer: string; client: QueryClient },
  attempt: { epoch: number; stillValid(): boolean },
): Promise<FramePin | 'stale'> {
  const base = { frameId: ctx.frameId, userId: ctx.userId, issuer: ctx.issuer, token: ctx.token }
  if (isRecord(from)) {
    // Offline nothing is created: the record's own keys must still be the current ones.
    const stop = readStop(from.appId)
    const repair = readRepair(from.appId)
    const sessionHash = sessionHashNow()
    if (getToken() !== ctx.token || sessionHash === null || stop?.id !== from.stop || repair !== from.repair || sessionHash !== from.session) {
      return 'stale'
    }
    return { ...base, appId: from.appId, sessionHash, fields: authorityOfRecord(from), keys: { stop, repair }, emptyApproval: false }
  }
  const fields = authorityOf(entryOf(from))
  const sessionHash = await ensureSessionHash()
  if (getToken() !== ctx.token || !attempt.stillValid()) {
    return 'stale'
  }
  let keys: FramePin['keys'] = null
  if (sessionHash !== null && !savedStoreOff() && !fields.revoked) {
    const made = await ensureAppKeys(from.id, fields, { token: ctx.token, epoch: attempt.epoch, check: attempt.stillValid })
    if (made === 'stale') {
      return 'stale'
    }
    keys = made === 'unavailable' ? null : made
  }
  if (getToken() !== ctx.token || !attempt.stillValid()) {
    return 'stale'
  }
  return { ...base, appId: from.id, sessionHash, fields, keys, emptyApproval: fields.approval === '' }
}

// The frame that receives a code naming another approval than its own is retired; the answer
// counts as negative evidence whether or not it is posted.
// Just before init is posted: a key moved since the delivery read makes the row no longer this
// frame's. Online the frame opens without it; offline there is nothing to show (the notice).
export function initCheck(c: { appId: string; offline: boolean; delivering: boolean; keys: FramePin['keys'] }): 'ok' | 'saved-null' | 'abort' {
  if (!c.delivering || c.keys === null) {
    return 'ok'
  }
  const moved = readStop(c.appId)?.id !== c.keys.stop.id || readRepair(c.appId) !== c.keys.repair
  if (!moved) {
    return 'ok'
  }
  return c.offline ? 'abort' : 'saved-null'
}

export function codeAnswerRetires(frame: SavedFrame, client: QueryClient, approval: string): boolean {
  const pin = frame.pin
  if (pin === null) {
    return false
  }
  const firstMaterialization = pin.emptyApproval && frame.approval === ''
  applyCodeAnswer(client, pin.appId, approval, { token: pin.token, frameApproval: frame.approval, frameOrigin: pin.fields.origin, firstMaterialization })
  return !firstMaterialization && approval !== frame.approval
}

export function createSavedFrame(pin: FramePin | null, opts: SavedFrameOptions): SavedFrame {
  const { client } = opts
  const online = opts.mode === 'online'
  const appId = pin?.appId ?? ''
  const recordKey: RecordKey | null = pin === null ? null : { userId: pin.userId, issuer: pin.issuer, appId }
  let mounted = true
  let keys = pin?.keys ?? null
  // The stop key this frame wrote itself (its withdrawal, its first code's materialization).
  let ownStop: string | null = null
  let approval = pin?.fields.approval ?? ''
  let pending: string | null = null
  let lock: HeldLock | null = null
  let writerOff = false
  let withdrawn = false
  let readFinished = false
  let readFailed = false
  let usableSeen = false
  let deliveredNothing = false
  let codeDrop: number | null = null
  let initialObserved: Observed | null = null
  let delivered: Observed | null = null
  let receivedSaved = false
  let savedString = false
  let confirmed = pin === null ? null : confirmedAt(appId, approval)

  const offs: Array<() => void> = []

  function carriesPin(r: SavedRecord): boolean {
    return pin !== null && keys !== null && r.origin === pin.fields.origin && r.session === pin.sessionHash && r.stop === keys.stop.id && r.repair === keys.repair
  }

  function usable(r: SavedRecord, now: number): boolean {
    return carriesPin(r) && recordCurrent(r, keysNow(appId)) && withinAge(r, now)
  }

  function keysCurrent(): boolean {
    return keys !== null && readStop(appId)?.id === keys.stop.id && readRepair(appId) === keys.repair
  }

  function retireWriter(): void {
    writerOff = true
    if (pin !== null) {
      cancelQueuedSave(pin.frameId)
    }
    lock?.release()
    lock = null
  }

  function noteRead(r: SavedRecord | null | 'unavailable'): void {
    if (r === 'unavailable') {
      readFailed = true
      return
    }
    readFinished = true
    if (r !== null && usable(r, Date.now())) {
      usableSeen = true
      initialObserved ??= { savedAt: r.savedAt, confirmedAt: r.confirmedAt }
    } else if (r !== null && carriesPin(r)) {
      initialObserved ??= { savedAt: r.savedAt, confirmedAt: r.confirmedAt }
    }
  }

  const savesHere = pin !== null && keys !== null && online && !pin.emptyApproval && !opts.autoReopen
  const lockDecided: Promise<void> = savesHere
    ? holdLockIfAvailable(`econumo-app-save:${appId}`).then((held) => {
      if (!mounted || writerOff || held === null) {
        held?.release()
        return
      }
      lock = held
    })
    : Promise.resolve()

  let mountRead: Promise<void> = Promise.resolve()
  if (recordKey !== null && keys !== null) {
    mountRead = readRecord(recordKey, Date.now()).then(noteRead, () => noteRead('unavailable'))
  } else {
    readFinished = true
  }

  function liveFields(entry: AppDto, own: string): AuthorityFields {
    const f = authorityOf(entryOf(entry))
    // Only a frame opened under '' reads the live '' as the approval its first code named.
    return pin !== null && pin.emptyApproval && f.approval === '' ? { ...f, approval: own } : f
  }

  function effective(): AuthorityFields | null {
    return pin === null ? null : { ...pin.fields, approval: pending ?? approval }
  }

  function liveHolds(own: AuthorityFields): boolean {
    const entry = applicableEntry(lastAppliedAnswer(client), appId)
    return entry !== null && grantOf(liveFields(entry, own.approval)) === grantOf(own)
  }

  // 'pending': only a newer answer that has no results yet stands in the way.
  function saveRight(): 'yes' | 'pending' | 'no' {
    if (!onlineManager.isOnline() || pin === null || keys === null || !mounted || writerOff || withdrawn || lock === null) {
      return 'no'
    }
    if (getToken() !== pin.token || deletionPending(pin.token) || !keysCurrent()) {
      return 'no'
    }
    // A usable row it did not get, also one the mount read finds later: saving would overwrite more than it has.
    if (!readFinished || readFailed || (deliveredNothing && usableSeen) || pin.emptyApproval || !pin.fields.offline) {
      return 'no'
    }
    if (codeDrop === null || codeDrop !== dropSerial()) {
      return 'no'
    }
    const s = answerState(lastAppliedAnswer(client), appId)
    if (s.state === 'pending') {
      return 'pending'
    }
    if (s.state !== 'applicable' || !appOffline(s.entry) || grantOf(authorityOf(entryOf(s.entry))) !== grantOf(pin.fields)) {
      return 'no'
    }
    return 'yes'
  }

  function canSave(): boolean {
    return saveRight() === 'yes'
  }

  // Waits for an answer that says something about the app, until the attempt ends. An
  // 'inconclusive' one proves neither a right nor a loss, and is common on a first open (the open
  // itself writes the stop key while a list is on its way): it asks once for a fresh answer, and
  // an answer refused after that asks for the next one itself. 'absent' retires the frame.
  async function pendingRule(attempt: CodeAttempt): Promise<boolean> {
    let asked = false
    const s = await whenSettled(client, appId, Math.max(0, attempt.deadline - Date.now()), (now) => {
      if (now.state === 'applicable' || now.state === 'absent' || !attempt.stillValid()) {
        return true
      }
      if (now.state === 'inconclusive' && !asked) {
        asked = true
        requestFreshAnswer(client, authorityTick())
      }
      return false
    })
    if (s.state === 'absent') {
      opts.onRemove?.('absent')
      return false
    }
    if (s.state !== 'applicable' || Date.now() >= attempt.deadline) {
      if (!asked) {
        requestFreshAnswer(client, authorityTick())
      }
      return false
    }
    return true
  }

  offs.push(onAppKeysChanged((id, kind) => {
    if (pin === null || (id !== null && id !== appId)) {
      return
    }
    if (kind === 'repair') {
      if (keys !== null && readRepair(appId) !== keys.repair) {
        retireWriter()
      }
      return
    }
    if (keys === null || readStop(appId)?.id === keys.stop.id) {
      return
    }
    retireWriter()
    if ((receivedSaved || savedString) && exemptFrame(appId) !== pin.frameId) {
      opts.onRemove?.('stop')
    }
  }))

  if (pin !== null) {
    offs.push(onConfirmed(appId, (a, at) => {
      if (a === approval && getToken() === pin.token) {
        confirmed = Math.max(confirmed ?? -Infinity, at)
      }
    }))
    offs.push(subscribeAnswers(() => {
      if (!mounted || writerOff) {
        return
      }
      const entry = applicableEntry(lastAppliedAnswer(client), appId)
      // A grant the frame was not opened with never comes back to it: it keeps the lock no longer.
      if (entry !== null && grantOf(authorityOf(entryOf(entry))) !== grantOf(pin.fields) && !pin.emptyApproval) {
        retireWriter()
      }
    }))
  }

  const frame: SavedFrame = {
    get pin() {
      return pin
    },
    get writer() {
      return lock !== null
    },
    get receivedSaved() {
      return receivedSaved
    },
    get savedString() {
      return savedString
    },
    get initialObserved() {
      return initialObserved
    },
    get observed() {
      return delivered ?? initialObserved
    },
    get delivered() {
      return delivered
    },
    get approval() {
      return approval
    },

    readSettled() {
      return mountRead.then(() => frame.observed)
    },

    async deliver() {
      if (pin === null || recordKey === null) {
        return online ? null : 'gone'
      }
      if (online) {
        const s = await whenSettled(client, appId, DELIVERY_ALLOWANCE_MS)
        if (s.state !== 'applicable' || pin.emptyApproval) {
          return null
        }
      }
      await lockDecided
      if (keys === null) {
        return online ? null : 'gone'
      }
      const r = await readRecord(recordKey, Date.now())
      noteRead(r)
      const miss = online ? null : ('gone' as const)
      if (r === 'unavailable' || r === null) {
        return miss
      }
      if (online) {
        // A newer answer may have landed during the read. Taken for a miss, its pending moment
        // would open the app without its row and keep the frame from saving for good.
        const s = await whenSettled(client, appId, LOCK_DECISION_MS)
        if (s.state !== 'applicable' || !matchesEntry(r, s.entry)) {
          return null
        }
      }
      if (!usable(r, Date.now())) {
        return miss
      }
      if (opts.autoReopen) {
        return null
      }
      return { saved: { data: r.data, savedAt: new Date(r.savedAt).toISOString() }, observed: { savedAt: r.savedAt, confirmedAt: r.confirmedAt } }
    },

    commitDelivery(c) {
      if (c === null) {
        deliveredNothing = true
        return
      }
      deliveredNothing = false
      delivered = c.observed
      receivedSaved = true
      confirmed = Math.max(confirmed ?? -Infinity, c.observed.confirmedAt)
    },

    confirmDeadline() {
      const base = confirmed ?? -Infinity
      const age = delivered === null ? Infinity : delivered.savedAt + SAVED_MAX_AGE_MS
      return Math.min(base + OFFLINE_CONFIRM_MAX_MS, age)
    },

    canSave,

    canWithdraw() {
      if (pin === null || getToken() !== pin.token) {
        return 'no'
      }
      let raw: string | null
      try {
        raw = localStorage.getItem(STOP_KEY_PREFIX + appId)
      } catch {
        return 'unavailable'
      }
      const stop = readStop(appId)
      if (stop !== null && accessOf(stop) !== accessOf({ ...pin.fields, approval })) {
        return 'no'
      }
      return (raw !== null && stop === null) || readRepair(appId) === null ? 'unavailable' : 'yes'
    },

    save(data) {
      // The app posts a string once, so one that meets a pending answer is queued, not dropped.
      if (pin === null || keys === null || saveRight() === 'no') {
        return
      }
      const d = dropSerial()
      savedString = true
      queueSave({ ...pin, keys }, opts.launcher, data, () => dropSerial() === d && canSave(), async () => {
        if (saveRight() === 'pending') {
          await whenSettled(client, appId, LOCK_DECISION_MS)
        }
      })
    },

    async withdraw() {
      if (pin === null || recordKey === null || frame.canWithdraw() === 'no') {
        return
      }
      withdrawn = true
      retireWriter()
      const access = accessOf({ ...pin.fields, approval })
      // Checked in the same tick as the removal: the key must still be of this frame's access.
      const stop = readStop(appId)
      if (stop !== null && accessOf(stop) === access) {
        await withdrawStop(appId, pin.frameId, { token: pin.token, epoch: authorityEpoch(appId), check: () => mounted })
        if (exemptFrame(appId) === pin.frameId) {
          ownStop = readStop(appId)?.id ?? ownStop
        }
      }
      // The lock may be waited on for a while: a row a newer session saved meanwhile is not this frame's.
      const ours = (r: SavedRecord) => (pin.sessionHash === null ? getToken() === pin.token : r.session === pin.sessionHash)
      await deleteRecordIf(recordKey, (r) => r.approval === approval && r.origin === pin.fields.origin && ours(r))
    },

    async noteCode(named, attempt) {
      if (pin === null || named === '') {
        return 'refuse'
      }
      if (!(await pendingRule(attempt))) {
        return 'refuse'
      }
      if (named === approval) {
        pending = named
        return 'post'
      }
      if (approval !== '' || !pin.emptyApproval) {
        return 'refuse'
      }
      if (keys !== null) {
        const moved = await materializeApproval(appId, named, pin.fields, pin.token, { deadline: attempt.deadline, stillValid: attempt.stillValid, epoch: attempt.epoch })
        // Noted before the checks below may refuse this code: the next one finds the key 'already' there.
        if (moved === 'moved') {
          ownStop = readStop(appId)?.id ?? ownStop
        }
        if (!(await pendingRule(attempt))) {
          return 'refuse'
        }
        if (moved === 'refused') {
          return 'refuse'
        }
        if (moved === 'unavailable') {
          keys = null
          retireWriter()
        }
      }
      pending = named
      return 'post'
    },

    launcherStopId() {
      if (keys === null) {
        return null
      }
      return ownStop !== null && readStop(appId)?.id === ownStop ? ownStop : keys.stop.id
    },

    codeStillValid(named) {
      const own = effective()
      if (own === null || named === '' || named !== own.approval) {
        return false
      }
      if (keys !== null) {
        const stop = readStop(appId)
        if (stop === null || grantOf(stop) !== grantOf(own)) {
          return false
        }
      }
      return liveHolds(own)
    },

    noteCodePosted(named, receivedAt) {
      if (pin === null) {
        return
      }
      const materialized = approval === '' && named !== ''
      approval = named
      pending = null
      codeDrop = dropSerial()
      confirmed = confirmedAt(appId, approval) ?? confirmed
      void renewConfirmations({ appId, approval: named, token: pin.token, at: receivedAt })
      if (materialized) {
        opts.onMaterialized?.(named)
      }
    },

    noteAnswer(answer) {
      if (pin === null) {
        return
      }
      if (answerState(answer, appId).state === 'absent') {
        retireWriter()
        opts.onRemove?.('absent')
      }
    },

    noteDrop() {
      codeDrop = null
      if (pin !== null) {
        cancelQueuedSave(pin.frameId)
      }
    },

    dispose() {
      if (!mounted) {
        return
      }
      mounted = false
      retireWriter()
      for (const off of offs.splice(0)) {
        off()
      }
    },
  }
  return frame
}
