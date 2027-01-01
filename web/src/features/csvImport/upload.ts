import { isAxiosError } from 'axios'
import { v7 as uuidv7 } from 'uuid'
import { createAccount, getFolderList } from '@/api/account'
import type { WriteOptions } from '@/api/client'
import type { ImportResultDto } from '@/api/transaction'
import { apiErrorMessage } from '@/lib/apiError'
import { buildCsvText, chunkRows } from '@/lib/csv'
import { defaultAccountIcon } from '@/lib/icons'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { AccountIconFor } from '@/features/iconSuggestion/newAccount'
import type { PreparedRow, WizardAnswers, buildUpload } from './prepare'
import type { FolderDto } from '@/api/dto/folder'
import { defaultAccountFolderId } from '@/features/sidebar/sidebarTree'

export const CHUNK_SIZE = 500

export type ImportPoster = (
  file: File,
  mapping: Record<string, string | null>,
  fields: Record<string, string>,
  opts?: WriteOptions,
) => Promise<ImportResultDto>

export interface ImportResult {
  imported: number
  failed: number
  // rows of a chunk the server had already taken when its answer was lost: the replay says the
  // request succeeded, not how many of its rows landed, so they are neither imported nor failed
  unconfirmed?: number
  errors: { message: string; rows: number[] }[]
  failedChunks: number[]
  // the accounts this upload created; during onboarding they join the budget
  createdAccountIds?: string[]
}

type Upload = ReturnType<typeof buildUpload>

// The server's answer to a key it has already seen: the operation landed, the
// response that said so was lost.
function replayOf(error: unknown): { resourceId?: string } | null {
  if (!isAxiosError<{ resourceId?: string }>(error) || error.response?.status !== 409) return null
  return { resourceId: error.response.data?.resourceId || undefined }
}

// One Idempotency-Key per chunk for as long as the upload lives, so "Try the rest
// again" of a chunk the server committed is answered as a replay, not imported twice.
const chunkKeys = new WeakMap<Upload, string[]>()

function chunkKey(upload: Upload, index: number): string {
  const keys = chunkKeys.get(upload) ?? []
  chunkKeys.set(upload, keys)
  keys[index] ??= uuidv7()
  return keys[index]
}

export interface RunChunksOptions {
  /** chunk indices to send; all of them when absent */
  chunks?: number[]
  /** rows the browser already refused; counted as failed with their file rows */
  skipped?: PreparedRow[]
  onProgress?: (done: number, total: number) => void
}

// A failed chunk is recorded and the run goes on; the caller retries it with `chunks`.
export async function runChunks(upload: Upload, post: ImportPoster, opts: RunChunksOptions = {}): Promise<ImportResult> {
  const chunks = chunkRows(upload.rows, CHUNK_SIZE)
  const indices = opts.chunks ?? chunks.map((_, i) => i)
  const errorMap = new Map<string, Set<number>>()
  const addError = (message: string, rows: number[]) => {
    const bucket = errorMap.get(message) ?? new Set<number>()
    for (const row of rows) bucket.add(row)
    errorMap.set(message, bucket)
  }

  let imported = 0
  let failed = 0
  let unconfirmed = 0
  const failedChunks: number[] = []

  for (const row of opts.skipped ?? []) {
    failed += 1
    addError(`transactions.import_wizard.skipped.${row.reason ?? 'user_skipped'}`, [row.fileRow])
  }

  for (const [done, i] of indices.entries()) {
    const chunk = chunks[i] ?? []
    // the server numbers rows per chunk file with the header as row 1
    const fileRowOf = (serverRow: number) => upload.fileRows[i * CHUNK_SIZE + (serverRow - 2)]
    const file = new File([buildCsvText(upload.header, chunk)], `chunk_${i}.csv`, { type: 'text/csv' })
    try {
      const result = await post(file, upload.mapping, upload.fields, { idempotencyKey: chunkKey(upload, i) })
      const rowsOfChunk = chunk.map((_, k) => upload.fileRows[i * CHUNK_SIZE + k])
      // An error naming no row refused the whole chunk (an account it may not write into, a
      // bad override): nothing landed, so every row failed. Sending it again is refused again.
      const refusal = Object.entries(result.errors ?? {}).find(([, rows]) => rows.length === 0)
      if (refusal && !(result.imported ?? 0)) {
        failed += chunk.length
        addError(refusal[0], rowsOfChunk)
        opts.onProgress?.(done + 1, indices.length)
        continue
      }
      imported += result.imported ?? 0
      failed += result.skipped ?? 0
      for (const [message, rows] of Object.entries(result.errors ?? {})) {
        addError(
          message,
          rows.flatMap((r) => (r === 0 ? [] : (fileRowOf(r) ?? []))),
        )
      }
    } catch (error) {
      if (replayOf(error)) {
        unconfirmed += chunk.length
        addError(
          'transactions.import_wizard.skipped.unconfirmed',
          chunk.map((_, k) => upload.fileRows[i * CHUNK_SIZE + k]),
        )
      } else {
        failed += chunk.length
        failedChunks.push(i)
        addError(
          `Chunk ${i + 1} failed: ${apiErrorMessage(error)}`,
          chunk.map((_, k) => upload.fileRows[i * CHUNK_SIZE + k]),
        )
      }
    }
    opts.onProgress?.(done + 1, indices.length)
  }

  return {
    imported,
    failed,
    ...(unconfirmed > 0 ? { unconfirmed } : {}),
    errors: [...errorMap.entries()].map(([message, rows]) => ({ message, rows: [...rows].sort((a, b) => a - b) })),
    failedChunks,
  }
}

/** The run after a "Try the rest again" of `chunks`: the retried chunks' rows count
    by what the retry made of them, everything else stays as the first run left it. */
export function mergeRetry(previous: ImportResult, retry: ImportResult, upload: Upload, chunks: number[]): ImportResult {
  const retriedRows = new Set(chunks.flatMap((i) => upload.fileRows.slice(i * CHUNK_SIZE, (i + 1) * CHUNK_SIZE)))
  const errors = new Map<string, Set<number>>()
  const add = (message: string, rows: number[]) => {
    const bucket = errors.get(message) ?? new Set<number>()
    for (const row of rows) bucket.add(row)
    errors.set(message, bucket)
  }
  for (const error of previous.errors) {
    const kept = error.rows.filter((row) => !retriedRows.has(row))
    if (kept.length > 0 || error.rows.length === 0) add(error.message, kept)
  }
  for (const error of retry.errors) add(error.message, error.rows)
  const unconfirmed = (previous.unconfirmed ?? 0) + (retry.unconfirmed ?? 0)
  return {
    imported: previous.imported + retry.imported,
    failed: previous.failed - retriedRows.size + retry.failed,
    ...(unconfirmed > 0 ? { unconfirmed } : {}),
    errors: [...errors.entries()].map(([message, rows]) => ({ message, rows: [...rows].sort((a, b) => a - b) })),
    failedChunks: retry.failedChunks,
    ...(previous.createdAccountIds ? { createdAccountIds: previous.createdAccountIds } : {}),
  }
}

// Distinct prefixes so the single new account never answers for a per-row account named "new".
const NEW_ACCOUNT = 'new'
const PER_ROW = 'row:'

const attemptsByRun = new WeakMap<Map<string, string>, Map<string, string>>()

// the Idempotency-Key of each account's create, by the account asked for
function attemptsOf(created: Map<string, string>) {
  const attempts = attemptsByRun.get(created) ?? new Map<string, string>()
  attemptsByRun.set(created, attempts)
  return attempts
}

// `created` survives retries so a second attempt never creates an account twice; each
// account keeps its Idempotency-Key across attempts, so one whose response was lost is
// answered with its id instead of being made again. Keys are by the name and currency
// asked for: a replay answers with the account the FIRST request made, so an
// edited name or currency is a different account and gets a request of its own.
// `names` gives a per-row account its name as the file writes it (the answers key it lowercased)
// and holds only names on rows that will be imported: a name on left-out rows only gets no account.
// `folderId` is the user's default folder: the server picks one only for a user who has none or
// whose folders hold only apps, and refuses a blank one otherwise, so later accounts follow the
// first into its folder. With no folder known once an account exists (its create was replayed, or
// a stale folder list from an earlier attempt), the folders are read back before the next create
// and `folderOf` picks the one the server made.
// `iconFor` suggests each new account's icon, asked before the first create, a few at a time; the account is
// created on the placeholder when there is none.
export async function ensureAccounts(
  answers: WizardAnswers,
  created: Map<string, string>,
  existingNames: Set<string>,
  names?: ReadonlyMap<string, string>,
  folderId: string | null = null,
  iconFor?: AccountIconFor,
  // checked right before each write: true, or the message to fail with
  mayWrite: () => true | string = () => true,
  folderOf: (folders: FolderDto[]) => string | null = (folders) => defaultAccountFolderId(folders, undefined, undefined),
): Promise<{ accountId?: string; createdAccountIds: string[] }> {
  let folder = folderId
  const attempts = attemptsOf(created)
  type Wanted = { slot: string; name: string; currencyId: string }
  const keyOf = (w: Wanted) => JSON.stringify([w.slot, w.name.trim(), w.currencyId])
  const wanted: Wanted[] = []
  const choice = answers.account
  if (choice?.kind === 'new') {
    wanted.push({ slot: NEW_ACCOUNT, name: choice.name, currencyId: choice.currencyId })
  } else if (choice?.kind === 'column') {
    for (const name of names ? names.keys() : Object.keys(choice.currencies)) {
      const key = name.toLowerCase()
      const currencyId = Object.hasOwn(choice.currencies, key) ? choice.currencies[key] : choice.currencyId
      const w = { slot: `${PER_ROW}${key}`, name: names?.get(key) ?? name, currencyId }
      // An account this upload already asked for is settled under its own key first: one whose
      // answer was lost shows among the existing names by now, and only its replay says this upload made it.
      if (existingNames.has(key) && !attempts.has(keyOf(w))) continue
      wanted.push(w)
    }
  }
  // asked before the first create (the suggester limits how many run at once); a failed suggestion is no icon, never a failed import
  const icons = await Promise.all(
    wanted.map((w) => (iconFor && !created.has(keyOf(w)) ? iconFor(w.name, w.currencyId).catch(() => '') : Promise.resolve(''))),
  )
  let accountId: string | undefined
  for (const [i, w] of wanted.entries()) {
    const key = keyOf(w)
    const existing = created.get(key)
    if (existing) {
      accountId = existing
      continue
    }
    const idempotencyKey = attempts.get(key) ?? uuidv7()
    attempts.set(key, idempotencyKey)
    if (folder === null && created.size > 0) folder = folderOf(await getFolderList())
    const allowed = mayWrite()
    if (allowed !== true) throw new Error(allowed)
    let id: string
    try {
      const made = await createAccount(
        { name: w.name, currencyId: w.currencyId, balance: '0', icon: icons[i] || defaultAccountIcon, folderId: folder },
        { idempotencyKey },
      )
      folder = made.item.folderId ?? folder
      id = made.item.id
      if (icons[i]) trackEvent(METRICS.ICON_SUGGESTION_APPLIED, { kind: 'account', source: 'import' })
    } catch (error) {
      const replayed = replayOf(error)?.resourceId
      if (!replayed) throw error
      id = replayed
    }
    created.set(key, id)
    accountId = id
  }
  const createdAccountIds = wanted.flatMap((w) => created.get(keyOf(w)) ?? [])
  return choice?.kind === 'new' ? { accountId, createdAccountIds } : { createdAccountIds }
}
