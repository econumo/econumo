import { isAxiosError } from 'axios'
import { mintIdempotencyKey } from '@/api/client'
import { getSessionUserId } from '@/lib/storage'

export type Answer<T> =
  | { kind: 'ok'; data: T }
  | { kind: 'replay'; resourceId: string | null }
  | { kind: 'refused'; error: unknown }
  | { kind: 'unsettled'; error: unknown }
  | { kind: 'user_changed' }

export type Outcome = 'replay' | 'refused' | 'unsettled'

// The replay answer carries no string code: status 409 is the whole signal.
// 401, 402 and 429 are refused before the server looks the key up, so like a
// lost answer or a 5xx they say nothing about whether an earlier attempt committed.
export function classify(error: unknown): Outcome {
  if (!isAxiosError(error)) return 'unsettled'
  const status = error.response?.status
  if (status === undefined) return 'unsettled'
  if (status === 409) return 'replay'
  if (status >= 500 || status === 401 || status === 402 || status === 429) return 'unsettled'
  if (status >= 400) return 'refused'
  return 'unsettled'
}

export function replayResourceId(error: unknown): string | null {
  if (!isAxiosError(error)) return null
  const id: unknown = (error.response?.data as { resourceId?: unknown } | undefined)?.resourceId
  return typeof id === 'string' ? id : null
}

// One key for the life of a form. Once an attempt has no settled answer the
// server may still commit it later, so the key is kept for good: a later Save
// under it shows that commit as a replay instead of making a second entity.
export class KeptKey {
  private current = mintIdempotencyKey()
  private keptFlag = false
  private attemptEdits: Set<string> | null = null
  private keptEdits = new Set<string>()
  private boundUser: string | null | undefined = undefined
  private replayNoted = false

  key(): string {
    return this.current
  }

  get kept(): boolean {
    return this.keptFlag
  }

  beginAttempt(): void {
    if (this.boundUser === undefined) this.boundUser = getSessionUserId()
    if (!this.keptFlag) this.attemptEdits = new Set()
  }

  markEdited(field: string): void {
    if (this.keptFlag) this.keptEdits.add(field)
    else this.attemptEdits?.add(field)
  }

  // The fields edited after the first unanswered attempt: only these may differ
  // from what a late-committed attempt carried.
  edited(): ReadonlySet<string> {
    return this.keptEdits
  }

  // Every replay under the key confirms the same committed attempt: true the first time only.
  noteReplay(): boolean {
    if (this.replayNoted) return false
    this.replayNoted = true
    return true
  }

  // A session that no longer belongs to the user of the first attempt must not
  // send under this key, nor apply a replay's result to the form.
  // Strict on purpose: a legacy session bound while its user id was still unknown
  // (null) reads as changed once rememberSessionUser fills it in.
  userChanged(): boolean {
    return this.boundUser !== undefined && getSessionUserId() !== this.boundUser
  }

  settle(outcome: 'ok' | Outcome): void {
    if (this.keptFlag) return
    if (outcome === 'unsettled') {
      this.keptFlag = true
      this.keptEdits = this.attemptEdits ?? new Set()
    } else if (outcome === 'refused') {
      this.current = mintIdempotencyKey()
    }
    this.attemptEdits = null
  }
}

function answerOf<T>(outcome: Outcome, error: unknown): Answer<T> {
  if (outcome === 'replay') return { kind: 'replay', resourceId: replayResourceId(error) }
  return { kind: outcome, error }
}

async function attempt<T>(kk: KeptKey, send: (key: string) => Promise<T>): Promise<Answer<T>> {
  if (kk.userChanged()) return { kind: 'user_changed' }
  kk.beginAttempt()
  try {
    const data = await send(kk.key())
    kk.settle('ok')
    return { kind: 'ok', data }
  } catch (error) {
    const outcome = classify(error)
    kk.settle(outcome)
    return answerOf<T>(outcome, error)
  }
}

// A refusal under a kept key may only mean the earlier attempt landed while
// this one waited on a lock, so it gets one resend under the same key. Unless
// that resend saves or replays, the refusal stands.
export async function sendWithKeptKey<T>(kk: KeptKey, send: (key: string) => Promise<T>): Promise<Answer<T>> {
  const wasKept = kk.kept
  const first = await attempt(kk, send)
  if (first.kind !== 'refused' || !wasKept) return first
  const resend = await attempt(kk, send)
  if (resend.kind === 'ok' || resend.kind === 'replay' || resend.kind === 'user_changed') return resend
  return { kind: 'refused', error: resend.kind === 'refused' ? resend.error : first.error }
}
