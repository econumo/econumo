import { useState } from 'react'
import { toast } from 'sonner'
import { toastWriteError } from '@/lib/apiError'
import { normalize } from '@/lib/decimal'
import { KeptKey, sendWithKeptKey } from '@/lib/keptKey'

export type SaveOutcome<R, E> =
  | { kind: 'saved'; result: R | null }
  | { kind: 'reopen'; saved: E }
  | { kind: 'unavailable' }
  | { kind: 'check_failed' }
  | { kind: 'refused'; error: unknown }
  | { kind: 'unsettled'; error: unknown }
  | { kind: 'user_changed' }

export interface SavedLookup<E> {
  /** a read started after the replay answer; undefined = the read succeeded without it */
  find: (id: string) => Promise<E | undefined>
  /** called once the read resolves, so it sees edits made while the request or the read was pending */
  matches: (saved: E) => boolean
  /** a replay showed the save committed: once per key, whatever the form shows next */
  onReplayConfirmed?: () => void
}

export function useKeptKey(): KeptKey {
  return useState(() => new KeptKey())[0]
}

// A replay says an earlier attempt under the key committed, with whatever it
// carried: only a fresh read of that entity can tell whether it is what the
// form says now.
export async function saveUnderKeptKey<R, E>(kk: KeptKey, send: (key: string) => Promise<R>, lookup: SavedLookup<E>): Promise<SaveOutcome<R, E>> {
  const answer = await sendWithKeptKey(kk, send)
  if (answer.kind === 'ok') return { kind: 'saved', result: answer.data }
  if (answer.kind !== 'replay') return answer
  if (answer.resourceId === null) {
    if (kk.userChanged()) return { kind: 'user_changed' }
    if (kk.noteReplay()) lookup.onReplayConfirmed?.()
    return { kind: 'unavailable' }
  }
  let saved: E | undefined
  try {
    saved = await lookup.find(answer.resourceId)
  } catch {
    // the replay alone shows the save committed, whatever the read did
    if (!kk.userChanged() && kk.noteReplay()) lookup.onReplayConfirmed?.()
    return { kind: 'check_failed' }
  }
  if (kk.userChanged()) return { kind: 'user_changed' }
  if (kk.noteReplay()) lookup.onReplayConfirmed?.()
  if (saved === undefined) return { kind: 'unavailable' }
  return lookup.matches(saved) ? { kind: 'saved', result: null } : { kind: 'reopen', saved }
}

const sameValue = (a: unknown, b: unknown): boolean => {
  if (Array.isArray(a) || Array.isArray(b)) {
    const left = [...((a as unknown[] | null | undefined) ?? [])].map(String).sort()
    const right = [...((b as unknown[] | null | undefined) ?? [])].map(String).sort()
    return left.length === right.length && left.every((v, i) => v === right[i])
  }
  return (a ?? null) === (b ?? null)
}

/**
 * Whether the saved entity already holds what the form would send for every
 * field edited after the first unanswered attempt. `sent` is the payload built
 * from the current form; `amounts` names the amount fields with whether their
 * raw text passes the submit validator (an invalid one never matches, even
 * where the evaluator would read a number out of it).
 */
export function matchesOnEdited(
  edited: ReadonlySet<string>,
  sent: object,
  saved: object,
  amounts: Record<string, boolean>,
): boolean {
  const s = sent as Record<string, unknown>
  const v = saved as Record<string, unknown>
  for (const field of edited) {
    if (field in amounts) {
      if (!amounts[field] || normalize(s[field] as string) !== normalize(v[field] as string)) return false
    } else if (!sameValue(s[field], v[field])) {
      return false
    }
  }
  return true
}

/**
 * The edited fields' raw form values, laid over the saved entity's edit form.
 * A type the user picked clears a saved category of the other type, as picking
 * it in the form did.
 */
export function editedOverlay<S extends { type: string; categoryId: string | null }>(
  edited: ReadonlySet<string>,
  form: S,
  saved: { type: string },
): Partial<S> {
  const overlay: Partial<S> = {}
  for (const field of edited) {
    if (field in form) overlay[field as keyof S] = form[field as keyof S]
  }
  if (edited.has('type') && form.type !== saved.type && !edited.has('categoryId')) {
    overlay.categoryId = null as S['categoryId']
  }
  return overlay
}

const openKeys = new WeakMap<object, number>()
let lastOpenKey = 0

// A React key per open: a dialog reopened with new params (a recovered save in
// edit mode) starts from its new initial state instead of keeping the old one.
export function openKey(params: object): number {
  let key = openKeys.get(params)
  if (key === undefined) {
    key = ++lastOpenKey
    openKeys.set(params, key)
  }
  return key
}

export interface OutcomeHandlers<E> {
  saved: () => void
  reopen: (saved: E) => void
  refused: (error: unknown) => void
}

// What a form shows for each outcome; the caller has already checked that the
// form is still the one open.
export function settleSave<R, E>(outcome: SaveOutcome<R, E>, t: (key: string) => string, on: OutcomeHandlers<E>): void {
  switch (outcome.kind) {
    case 'saved':
      on.saved()
      return
    case 'reopen':
      toast(t('common.earlier_save.reopened'))
      on.reopen(outcome.saved)
      return
    case 'unavailable':
      toast.error(t('common.earlier_save.unavailable'))
      return
    case 'check_failed':
      toast.error(t('common.app.error'))
      return
    case 'user_changed':
      toast.error(t('common.earlier_save.other_user'))
      return
    case 'refused':
      on.refused(outcome.error)
      return
    case 'unsettled':
      toastWriteError(outcome.error)
  }
}
