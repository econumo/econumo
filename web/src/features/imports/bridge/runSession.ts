import * as importsApi from '@/api/imports'
import type { BridgeErrorCode, BridgeQuestionDto, CallBridgeResultDto, EBridgeProvider } from '@/api/dto/imports'
import { sealAnswers, toBase64Url } from './answers'
import { connectionStore, type StoredConnection } from './connectionStore'
import { withSourceLock } from './sourceLock'

// A bridge keeps a finished session's answer this long: within it the same
// request is answered again instead of starting another sign-in at the bank.
const JOIN_WINDOW_MS = 5 * 60_000
// A bridge that answers "still waiting" at once is not asked in a tight loop.
const ASK_AGAIN_MS = 2_000

export type BridgeAnswers = Record<string, string>

export interface SessionOptions {
  sourceId: string
  connectionId: string
  provider: EBridgeProvider
  /** as start-bridge-connection gave it; every answer brings the current one */
  answerKey?: string
  /** false: nobody is there to answer */
  interactive: boolean
  /** left out to connect: accounts only */
  period?: { startDate: string; endDate: string }
  /** leave a source alone that another tab or dialog is busy with */
  skipIfBusy?: boolean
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
  /** signed out or disconnected while it ran: nothing was kept */
  | { kind: 'ended' }
  | { kind: 'busy' }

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

async function begin(options: SessionOptions): Promise<StoredConnection & { session: { id: string; key: string; at: number } }> {
  const { sourceId, connectionId, period, interactive } = options
  const now = Date.now()
  const key = period ? `sync ${period.startDate} ${period.endDate} ${interactive}` : 'connect'
  const stored = await connectionStore.get(sourceId)
  const kept = stored?.connectionId === connectionId ? stored : null
  const last = kept?.session
  const joins = last !== undefined && last.key === key && now >= last.at && now - last.at < JOIN_WINDOW_MS
  const record = {
    connectionId,
    // a sign-in that starts from nothing may be of another bank login
    loginId: kept && (joins || kept.connection !== null) ? kept.loginId : randomId(),
    connection: kept?.connection ?? null,
    session: { id: joins ? last.id : randomId(), key, at: now },
  }
  await connectionStore.begin(sourceId, record)
  return record
}

async function run(options: SessionOptions, { onAsk, onWait, signal }: SessionHandlers): Promise<BridgeResult> {
  const { sourceId, connectionId, period, interactive } = options
  const service = options.provider.split(':')[2]
  const { session, ...record } = await begin(options)
  let answerKey = options.answerKey ?? ''
  let reply: { ask?: string; answers?: BridgeAnswers; answersSealed?: string } = {}
  let shown = ''

  const finish = () => connectionStore.put(sourceId, record)
  const close = async (): Promise<BridgeResult> => {
    await finish()
    await importsApi.cancelBridgeSession({ sourceId, connectionId, session: session.id }).catch(() => undefined)
    return { kind: 'cancelled' }
  }

  for (;;) {
    const sentAt = Date.now()
    const answer = await importsApi.callBridge({
      sourceId, connectionId, loginId: record.loginId, session: session.id, connection: record.connection || null,
      balancesOnly: !period, ...period, interactive, ...reply,
    })
    record.connection = answer.connection || record.connection
    answerKey = answer.answerKey || answerKey

    if (answer.kind === 'accounts') {
      record.connection ??= ''
      return (await finish()) ? { kind: 'accounts', answer } : { kind: 'ended' }
    }
    if (answer.kind === 'error' || !answer.ask) {
      const error = answer.error || 'try_later'
      if (error === 'sign_in_again') {
        await connectionStore.remove(sourceId)
      } else if (answer.noAnswer) {
        // the bridge may still have this session: a new one could send a second code
        await connectionStore.put(sourceId, { ...record, session: { ...session, at: Date.now() } })
      } else {
        await finish()
      }
      return { kind: 'error', error, retryAfter: answer.retryAfter }
    }
    if (!(await connectionStore.put(sourceId, { ...record, session: { ...session, at: Date.now() } }))) {
      return { kind: 'ended' }
    }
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
      if (rest > 0 && (await untilAborted(new Promise((r) => { setTimeout(r, rest) }), signal)) === ABORTED) {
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
      reply.answersSealed = await sealAnswers(answerKey, { service, connectionId, session: session.id, ask: question.id }, answers)
    } else {
      reply.answers = answers
    }
  }
}
