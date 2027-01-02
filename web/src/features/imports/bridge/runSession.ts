import axios from 'axios'
import * as importsApi from '@/api/imports'
import type { BridgeErrorCode, BridgeQuestionDto, CallBridgeResultDto, EBridgeProvider, ImportCredentialKeyDto } from '@/api/dto/imports'
import { parseUtcDateTime } from '@/lib/datetime'
import { KeyLockedError, openConnection } from '@/lib/importCrypto'
import { sealAnswers, toBase64Url } from './answers'
import { sessionMarks } from './sessionMarks'
import { withSourceLock } from './sourceLock'

// A bridge that answers "still waiting" at once is not asked in a tight loop.
const ASK_AGAIN_MS = 2_000
// Another device's sync ends long before this, or it hangs.
const BUSY_LIMIT_MS = 3 * 60_000

export type BridgeAnswers = Record<string, string>

export interface SessionOptions {
  sourceId: string
  connectionId: string
  provider: EBridgeProvider
  /** the user's key, which this device has unlocked */
  key: ImportCredentialKeyDto
  /** as start-bridge-connection gave it; every answer brings the current one */
  answerKey?: string
  /** false: nobody is there to answer */
  interactive: boolean
  /** left out to connect: accounts only */
  period?: { startDate: string; endDate: string }
  /** leave a source alone that another tab, dialog or device is busy with */
  skipIfBusy?: boolean
  /** ms: leave a source alone that any device has synced since */
  unlessSyncedSince?: number
}

export interface SessionHandlers {
  onAsk?: (question: BridgeQuestionDto) => Promise<BridgeAnswers>
  /** a text to show while the bank or the user's phone is busy; called once per text */
  onWait?: (question: BridgeQuestionDto) => void
  /** the user closed the dialog */
  signal?: AbortSignal
}

export type BridgeResult =
  | { kind: 'accounts'; answer: CallBridgeResultDto }
  | { kind: 'error'; error: BridgeErrorCode; retryAfter: number }
  | { kind: 'cancelled' }
  /** signed out, disconnected or a new passphrase, here or on another device */
  | { kind: 'ended' }
  | { kind: 'busy' }
  /** synced a moment ago, `at` in ms */
  | { kind: 'recent'; at: number }
  /** this device cannot open the connection: it needs the passphrase */
  | { kind: 'locked' }

export function isWaiting(q: BridgeQuestionDto): boolean {
  return q.fields.length === 0 && !q.ok && !q.link?.returns
}

const randomId = () => toBase64Url(crypto.getRandomValues(new Uint8Array(24)))

const ABORTED = Symbol('aborted')

function untilAborted<T>(work: Promise<T>, signal?: AbortSignal): Promise<T | typeof ABORTED> {
  if (!signal) {
    return work
  }
  return new Promise((resolve, reject) => {
    const stop = () => resolve(ABORTED)
    if (signal.aborted) {
      stop()
    }
    signal.addEventListener('abort', stop, { once: true })
    work.then(resolve, reject).finally(() => signal.removeEventListener('abort', stop))
  })
}

/** Runs one connect or one sync from its first request to the accounts or an error. Throws when
 *  a request failed; the same call within five minutes then goes on where it stopped. */
export async function runSession(options: SessionOptions, handlers: SessionHandlers): Promise<BridgeResult> {
  const done = await withSourceLock(`bridge:${options.sourceId}`, { signal: handlers.signal, skipIfBusy: options.skipIfBusy }, () => run(options, handlers))
  if (done.ran) {
    return done.value
  }
  return { kind: options.skipIfBusy ? 'busy' : 'cancelled' }
}

interface Stored {
  connection: string | null
  revision: number
  lastRunAt: number
}

/** The connection all devices share. It is opened here and kept nowhere. */
async function readStored({ sourceId, connectionId, key }: SessionOptions): Promise<Stored | null> {
  const stored = await importsApi.getBridgeConnection(sourceId)
  if (stored.connectionId !== connectionId) {
    return null
  }
  return {
    connection: stored.ciphertext ? await openConnection(stored.ciphertext, connectionId, key) : null,
    revision: stored.revision,
    lastRunAt: stored.lastRunAt ? parseUtcDateTime(stored.lastRunAt).getTime() : 0,
  }
}

async function run(options: SessionOptions, handlers: SessionHandlers): Promise<BridgeResult> {
  try {
    return await walk(options, handlers)
  } catch (err) {
    if (err instanceof KeyLockedError) {
      return { kind: 'locked' }
    }
    // the refusal does not say why
    if (axios.isAxiosError(err) && err.response?.status === 400) {
      const now = await importsApi.getBridgeConnection(options.sourceId).catch(() => null)
      if (now && now.connectionId !== options.connectionId) {
        sessionMarks.remove(options.sourceId)
        return { kind: 'ended' }
      }
    }
    throw err
  }
}

async function walk(options: SessionOptions, { onAsk, onWait, signal }: SessionHandlers): Promise<BridgeResult> {
  const { sourceId, connectionId, provider, period, interactive, skipIfBusy, unlessSyncedSince } = options
  const service = provider.split(':')[2]
  let stored = await readStored(options)
  if (!stored) {
    return { kind: 'ended' }
  }
  if (unlessSyncedSince !== undefined && stored.lastRunAt > unlessSyncedSince && stored.lastRunAt <= Date.now()) {
    return { kind: 'recent', at: stored.lastRunAt }
  }
  const key = period ? `sync ${period.startDate} ${period.endDate} ${interactive}` : 'connect'
  const last = sessionMarks.get(sourceId)
  const session = last?.key === key && last.connectionId === connectionId ? last.id : randomId()
  const mark = () => sessionMarks.put(sourceId, { id: session, provider, connectionId, key, at: Date.now() })
  mark()
  let answerKey = options.answerKey ?? ''
  let reply: { ask?: string; answers?: BridgeAnswers; answersSealed?: string } = {}
  let shown = ''
  let outdated = false
  const startedAt = Date.now()

  const pause = (ms: number) => untilAborted(new Promise((r) => { setTimeout(r, ms) }), signal)
  const close = async (): Promise<BridgeResult> => {
    sessionMarks.remove(sourceId)
    await importsApi.cancelBridgeSession({ sourceId, connectionId, session }).catch(() => undefined)
    return { kind: 'cancelled' }
  }

  for (;;) {
    const sentAt = Date.now()
    const answer: CallBridgeResultDto = await importsApi.callBridge({
      sourceId, connectionId, revision: stored.revision, session, connection: stored.connection,
      balancesOnly: !period, ...period, interactive, ...reply,
    })
    if (answer.error === 'busy' || answer.error === 'outdated') {
      // the bridge has not heard of this session yet
      if (answer.error === 'busy') {
        if (skipIfBusy) {
          sessionMarks.remove(sourceId)
          return { kind: 'busy' }
        }
        if (Date.now() - startedAt > BUSY_LIMIT_MS) {
          sessionMarks.remove(sourceId)
          return { kind: 'error', error: 'try_later', retryAfter: 0 }
        }
        if (signal?.aborted || (await pause(Math.max(1, answer.retryAfter) * 1000)) === ABORTED) {
          sessionMarks.remove(sourceId)
          return { kind: 'cancelled' }
        }
      } else if (outdated) {
        return { kind: 'error', error: 'try_later', retryAfter: 0 }
      } else {
        outdated = true
      }
      stored = await readStored(options)
      if (!stored) {
        sessionMarks.remove(sourceId)
        return { kind: 'ended' }
      }
      continue
    }
    if (answer.connection) {
      stored = { ...stored, connection: answer.connection, revision: answer.revision }
    }
    answerKey = answer.answerKey || answerKey

    if (answer.kind === 'accounts') {
      sessionMarks.remove(sourceId)
      return { kind: 'accounts', answer }
    }
    if (answer.kind === 'error' || !answer.ask) {
      if (answer.noAnswer) {
        // the bridge may still have this session: a new one could send a second code
        mark()
      } else {
        sessionMarks.remove(sourceId)
      }
      return { kind: 'error', error: answer.error || 'try_later', retryAfter: answer.retryAfter }
    }
    mark()
    // Only here, with no request on its way: a delayed first request could
    // otherwise start a sign-in after its own cancel.
    if (signal?.aborted) {
      return close()
    }
    const question = answer.ask
    reply = { ask: question.id }
    if (isWaiting(question)) {
      if (question.id !== shown) {
        shown = question.id
        onWait?.(question)
      }
      const rest = ASK_AGAIN_MS - (Date.now() - sentAt)
      if (rest > 0 && (await pause(rest)) === ABORTED) {
        return close()
      }
      continue
    }
    if (!onAsk) {
      return close()
    }
    const answers = await untilAborted(onAsk(question), signal)
    if (answers === ABORTED) {
      return close()
    }
    if (answerKey) {
      reply.answersSealed = await sealAnswers(answerKey, { service, connectionId, session, ask: question.id }, answers)
    } else {
      reply.answers = answers
    }
  }
}
