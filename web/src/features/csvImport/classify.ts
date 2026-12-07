import type { ClassifyAiSkipped, ClassifyBy, ClassifyRowInputDto, ClassifyRowResultDto, ClassifyRowsRequestDto, ClassifyRowsResultDto } from '@/api/dto/imports'
import { isNegative } from '@/lib/decimal'
import type { ParsedFile } from './parse'
import { classifyKey, isBlankRow, prepareRows, type AiChoices, type PreparedRow, type RowFix, type WizardAnswers } from './prepare'

/** what the import may ask for: rules once the file goes into one account, the AI when the
    user allows it, new names when the user may add to the account owner's lists */
export interface ClassifyOffered {
  rules: boolean
  ai: boolean
  /** payees can be matched by the AI: it needs the server's decision model as well */
  payees: boolean
  create: boolean
}

export interface Classification {
  byKey: Map<string, ClassifyRowResultDto>
  aiSkipped: ClassifyAiSkipped
  aiCapped: number
  canCreate: boolean
}

// the server's limits for one request
export const CLASSIFY_MAX_ROWS = 500
export const CLASSIFY_MAX_BYTES = 512 * 1024
const MAX_TEXT = 500
const MAX_PAYEE = 200
// what a runId takes in the encoded request, filled in per run
const RUN_ID_PLACEHOLDER = '00000000-0000-0000-0000-000000000000'

/** the AI can be asked: it is offered and the file has a merchant text to read, a description or a payee column */
export const aiAvailable = (answers: WizardAnswers, offered: ClassifyOffered) =>
  offered.ai && (answers.description !== null || answers.extras.payee !== null)

/** the user's AI choices as they can be asked: nothing the import does not offer, no category
    question for a file with a category column, nothing new without matching */
export function effectiveAi(answers: WizardAnswers, offered: ClassifyOffered): AiChoices {
  const ai = aiAvailable(answers, offered)
  const categories = ai && answers.extras.category === null && answers.ai.categories
  const payees = ai && offered.payees && answers.ai.payees
  return {
    categories,
    newCategories: categories && offered.create && answers.ai.newCategories,
    payees,
    newPayees: payees && offered.create && answers.ai.newPayees,
  }
}

const runes = (s: string, max: number) => {
  const chars = [...s]
  return chars.length > max ? chars.slice(0, max).join('') : s
}

const encodedSize = (value: unknown) => new TextEncoder().encode(JSON.stringify(value)).length

/** The requests that classify the file's readable rows, keyed by their index among the file's
    rows. Only a row's type and texts go: never its amount or date. [] when no row has text. */
export function classifyChunks(
  file: ParsedFile,
  answers: WizardAnswers,
  fixes: ReadonlyMap<number, RowFix>,
  offered: ClassifyOffered,
): ClassifyRowsRequestDto[] {
  if (!offered.rules || (answers.account?.kind !== 'new' && answers.account?.kind !== 'existing')) return []
  const ai = effectiveAi(answers, offered)
  const indices = file.rows.flatMap((row, i) => (isBlankRow(row) ? [] : [i]))
  const inputs: ClassifyRowInputDto[] = []
  prepareRows(file, answers, fixes).forEach((row, k) => {
    if (row.status !== 'ok' || row.amount === null) return
    const text = runes(row.description, MAX_TEXT)
    // the rules match the payee field on it whatever the AI is asked; the server reads it as merchant text
    const payee = answers.extras.payee !== null && row.payee !== '' ? runes(row.payee, MAX_PAYEE) : null
    if (text === '' && payee === null) return
    inputs.push({ key: classifyKey(indices[k]), type: isNegative(row.amount) ? 'expense' : 'income', text, payee })
  })
  return splitChunks(
    {
      accountId: answers.account.kind === 'existing' ? answers.account.accountId : null,
      runId: '',
      options: { aiCategories: ai.categories, newCategories: ai.newCategories, aiPayees: ai.payees, newPayees: ai.newPayees },
    },
    inputs,
  )
}

/** rows split into requests within the server's per-request limits, all on one base */
export function splitChunks(base: Omit<ClassifyRowsRequestDto, 'rows'>, inputs: ClassifyRowInputDto[]): ClassifyRowsRequestDto[] {
  if (inputs.length === 0) return []
  // the empty rows array's "[]" stands in for the brackets every chunk has
  const baseSize = encodedSize({ ...base, runId: RUN_ID_PLACEHOLDER, rows: [] })
  const chunks: ClassifyRowsRequestDto[] = []
  let rows: ClassifyRowInputDto[] = []
  let size = baseSize
  for (const input of inputs) {
    const rowSize = encodedSize(input)
    const comma = rows.length > 0 ? 1 : 0
    if (rows.length > 0 && (rows.length >= CLASSIFY_MAX_ROWS || size + comma + rowSize > CLASSIFY_MAX_BYTES)) {
      chunks.push({ ...base, rows })
      rows = []
      size = baseSize
    }
    size += (rows.length > 0 ? 1 : 0) + rowSize
    rows.push(input)
  }
  chunks.push({ ...base, rows })
  return chunks
}

const SKIPPED_ORDER: ClassifyAiSkipped[] = ['failed', 'limited', 'off']

/** one classification of a file sent in chunks (added to `earlier`, the answers its run already
    has): the AI counts as skipped for the whole file by the worst reason any chunk gave */
export function mergeClassifications(results: ClassifyRowsResultDto[], earlier?: Classification): Classification {
  const byKey = new Map(earlier?.byKey)
  for (const result of results) for (const row of result.rows) byKey.set(row.key, { ...row, labels: row.labels ?? [] })
  const skipped = [earlier?.aiSkipped, ...results.map((r) => r.aiSkipped)]
  return {
    byKey,
    aiSkipped: SKIPPED_ORDER.find((reason) => skipped.includes(reason)) ?? '',
    aiCapped: results.reduce((sum, r) => sum + r.aiCapped, earlier?.aiCapped ?? 0),
    canCreate: results.every((r) => r.canCreate) && (earlier ? earlier.canCreate : results.length > 0),
  }
}

const countFilled = (rows: PreparedRow[], by: ClassifyBy) =>
  rows.filter((row) => row.status === 'ok' && row.filledBy !== undefined && Object.values(row.filledBy).includes(by)).length

/** how many of the rows that will be imported the rules and the AI filled something in on */
export const filledCounts = (rows: PreparedRow[]) => ({ rules: countFilled(rows, 'rule'), ai: countFilled(rows, 'ai') })

/** a count as the metric carries it */
export function countBucket(n: number): string {
  if (n === 0) return '0'
  if (n < 10) return '1-9'
  if (n < 50) return '10-49'
  if (n < 200) return '50-199'
  return '200+'
}
