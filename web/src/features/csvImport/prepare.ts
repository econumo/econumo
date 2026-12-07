import type { CategoryType } from '@/api/dto/category'
import type { ClassifyBy, ClassifyEntityDto, ClassifyRefDto, ClassifyRowResultDto } from '@/api/dto/imports'
import { abs, isNegative, isZero } from '@/lib/decimal'
import { signedAmount, type DecimalSeparator } from './amounts'
import type { Classification } from './classify'
import { parseDateCell, type DateOrder, type ParsedDate } from './dates'
import type { ParsedFile } from './parse'

export type Role =
  | 'date'
  | 'amount'
  | 'amountIn'
  | 'amountOut'
  | 'description'
  | 'payee'
  | 'category'
  | 'tag'
  | 'labels'
  | 'account'
  | 'currency'

export type AccountChoice =
  | { kind: 'new'; name: string; currencyId: string }
  | { kind: 'existing'; accountId: string }
  | {
      kind: 'column'
      column: number
      /** the part of the file naming each account's currency; null when the file has none */
      currencyColumn: number | null
      /** new accounts' currency where the file names none this instance has */
      currencyId: string
      /** currencies the user picked for single accounts: lowercased name -> currencyId */
      overrides: Record<string, string>
      /** the currencies fixed for single accounts, by an override or by the file's currency column; every other
          new account takes `currencyId`: lowercased name -> currencyId */
      currencies: Record<string, string>
    }

export interface WizardAnswers {
  account: AccountChoice | null
  date: { column: number | null; order: DateOrder }
  amount: {
    mode: 'single' | 'dual'
    column: number | null
    inColumn: number | null
    outColumn: number | null
    flip: boolean
    sep: DecimalSeparator
  }
  description: number | null
  extras: { payee: number | null; category: number | null; tag: number | null; labels: number | null; labelsSeparator: string }
  ai: AiChoices
}

/** what the user asked the AI for; `payees` with a payee column treats the column as the bank's merchant text */
export interface AiChoices {
  categories: boolean
  newCategories: boolean
  payees: boolean
  newPayees: boolean
}

/** what a file starts with: payees matched, nothing else asked of the AI */
export const INITIAL_AI: AiChoices = { categories: false, newCategories: false, payees: true, newPayees: false }

/** an existing entity of the row owner's (its name kept for Check), or a name the import creates */
export type RowEditPick = { id: string; name: string } | { newName: string }

/** what the user changed on a row in the row editor, only the fields they changed */
export interface RowEdit {
  type?: CategoryType
  /** the row goes to this account instead of the import's */
  accountId?: string
  /** the day, "YYYY-MM-DD"; the row keeps its own time */
  date?: string
  /** a positive decimal; the sign is the type's */
  amount?: string
  description?: string
  /** `kind`: the type the category was picked for */
  category?: (RowEditPick & { kind: CategoryType }) | null
  payee?: RowEditPick | null
  tag?: RowEditPick | null
  labels?: RowEditPick[]
  /** whose lists the edit's ids were picked from: the row's owner when it was saved */
  ownerId?: string
}

/** `importAnyway`: a row a skip rule matched is imported all the same; `skip`: a left-out row the
    user skipped that keeps its edit (plain 'skip' when it has none) */
export type RowFix = { date?: string; amount?: string; importAnyway?: boolean; skip?: true; edit?: RowEdit } | 'skip'

/** the user chose to leave the row out */
export const isSkipFix = (fix: RowFix | undefined) => fix === 'skip' || (fix !== undefined && fix.skip === true)

/** a classification applied to the rows: `ai` are the choices as asked (masked by what is offered);
    `result` is absent while the answer is pending or after it failed, when the rules are unknown */
export interface ClassifyOverlay {
  ai: AiChoices
  result?: Classification
}

export type StepId = 'file' | 'account' | 'date' | 'amount' | 'category' | 'description' | 'payee' | 'extras' | 'preview'

export interface PreparedRow {
  // the line of the file the row starts on, header = 1: what the user finds in their editor
  fileRow: number
  raw: string
  status: 'ok' | 'skipped'
  reason: 'no_date' | 'no_amount' | 'no_account' | 'too_many_labels' | 'user_skipped' | 'rule_skipped' | null
  date: string | null
  time: string | null
  amount: string | null
  account: string | null
  description: string
  payee: string
  category: string
  tag: string
  labels: string
  // set by a classification: an existing entity goes up by id, the name above is only shown
  categoryId?: string
  payeeId?: string
  tagId?: string
  /** labels a rule gave a row of a file without a labels column; kept as a list so no name is split */
  labelRefs?: ClassifyRefDto[]
  filledBy?: { category?: ClassifyBy; payee?: ClassifyBy; tag?: 'rule'; labels?: 'rule' }
  /** a skip rule matched the row and the user imports it all the same */
  importedAnyway?: true
  /** the user changed the row in the row editor */
  edited?: true
  /** the account the user moved the row to, instead of the import's */
  accountId?: string
}

/** a row left out the import reports as failed: neither the user nor one of their skip rules chose to leave it out */
export const countsAsFailed = (row: PreparedRow) => row.status === 'skipped' && row.reason !== 'user_skipped' && row.reason !== 'rule_skipped'

/** the payee column holds the bank's merchant text for the rules and the AI, not payee names */
export const payeeIsMerchantText = (answers: WizardAnswers, ai: AiChoices) => answers.extras.payee !== null && ai.payees

const PLAIN_DECIMAL = /^-?\d+(\.\d+)?$/

/** the most labels one transaction holds; the server refuses a row with more */
export const MAX_LABELS = 50

/** a labels cell as the server reads it: split, trimmed, blanks dropped, one per name whatever the letter case */
export function splitLabels(cell: string, separator: string): string[] {
  const seen = new Set<string>()
  const names: string[] = []
  for (const part of cell.split(separator || ';')) {
    const name = part.trim()
    const key = name.toLowerCase()
    if (name === '' || seen.has(key)) continue
    seen.add(key)
    names.push(name)
  }
  return names
}

function cell(row: string[], column: number | null): string {
  return column === null ? '' : (row[column] ?? '').trim()
}

// A typed amount is what the user wants stored: plain decimal, its own sign,
// never flipped or read with the file's separator.
function fixedAmount(value: string | undefined): string | null {
  const s = value?.trim() ?? ''
  return PLAIN_DECIMAL.test(s) ? s : null
}

function fixedDate(value: string | undefined): ParsedDate | null {
  return value ? parseDateCell(value, 'ymd') : null
}

// What the row's own cells give under the current answers, before any typed fix.
function readRow(row: string[], answers: WizardAnswers): { date: ParsedDate | null; amount: string | null; account: string | null } {
  const { amount: am, account } = answers
  const date = answers.date.column === null ? null : parseDateCell(cell(row, answers.date.column), answers.date.order)
  let amount: string | null = null
  if (am.mode === 'single' ? am.column !== null : am.inColumn !== null || am.outColumn !== null) {
    amount = signedAmount(
      { single: cell(row, am.column), inflow: cell(row, am.inColumn), outflow: cell(row, am.outColumn) },
      am.mode,
      am.flip,
      am.sep,
    )
  }
  const accountName = account?.kind === 'column' ? cell(row, account.column) || null : null
  return { date, amount, account: accountName }
}

export const isBlankRow = (row: string[]) => row.every((c) => c.trim() === '')

export const fileRowOf = (file: ParsedFile, index: number) => file.rowLines[index] ?? index + 2

/** the key a row is classified by: its index among the file's rows */
export const classifyKey = (index: number) => String(index)

/** the fixes without the row edits: what the rows read before the user edited any */
export function withoutEdits(fixes: ReadonlyMap<number, RowFix>): ReadonlyMap<number, RowFix> {
  if (![...fixes.values()].some((fix) => fix !== 'skip' && fix.edit)) return fixes
  return new Map(
    [...fixes].flatMap(([fileRow, fix]): [number, RowFix][] => {
      if (fix === 'skip' || !fix.edit) return [[fileRow, fix]]
      const rest = { ...fix }
      delete rest.edit
      return Object.keys(rest).length > 0 ? [[fileRow, rest]] : []
    }),
  )
}

/** the fix with only its parts set, or undefined when nothing of it is left */
export function compactFix(fix: Exclude<RowFix, 'skip'>): RowFix | undefined {
  const next: Exclude<RowFix, 'skip'> = {}
  if (fix.date) next.date = fix.date
  if (fix.amount) next.amount = fix.amount
  if (fix.importAnyway) next.importAnyway = true
  if (fix.skip) next.skip = true
  // an edit holding nothing but the owner it was made under changes nothing
  if (fix.edit && Object.keys(fix.edit).some((key) => key !== 'ownerId')) next.edit = fix.edit
  return Object.keys(next).length > 0 ? next : undefined
}

export function prepareRows(
  file: ParsedFile,
  answers: WizardAnswers,
  fixes: ReadonlyMap<number, RowFix>,
  classification?: ClassifyOverlay,
): PreparedRow[] {
  const { account, extras } = answers
  const result: PreparedRow[] = []
  const merchantPayee = classification !== undefined && payeeIsMerchantText(answers, classification.ai)

  file.rows.forEach((row, i) => {
    if (isBlankRow(row)) return
    const fileRow = fileRowOf(file, i)
    const fix = fixes.get(fileRow)
    const typed = fix === 'skip' ? undefined : fix

    const own = readRow(row, answers)
    const date = own.date ?? fixedDate(typed?.date)
    const amount = own.amount ?? fixedAmount(typed?.amount)
    const accountName = own.account
    const labels = cell(row, answers.extras.labels)

    let reason: PreparedRow['reason'] = null
    if (date === null) reason = 'no_date'
    else if (amount === null) reason = 'no_amount'
    else if (account?.kind === 'column' && accountName === null) reason = 'no_account'
    else if (labels !== '' && splitLabels(labels, answers.extras.labelsSeparator).length > MAX_LABELS) reason = 'too_many_labels'
    if (reason !== null && isSkipFix(fix)) reason = 'user_skipped'

    const classified = classification?.result?.byKey.get(classifyKey(i))
    if (reason === null && classified?.skip && !typed?.importAnyway) reason = 'rule_skipped'

    const prepared: PreparedRow = {
      fileRow,
      raw: file.rawLines[i] ?? '',
      status: reason === null ? 'ok' : 'skipped',
      reason,
      date: date?.date ?? null,
      time: date?.time ?? null,
      amount,
      account: accountName,
      description: cell(row, answers.description),
      payee: cell(row, answers.extras.payee),
      category: cell(row, answers.extras.category),
      tag: cell(row, answers.extras.tag),
      labels,
    }
    if (reason === null && classified?.skip) prepared.importedAnyway = true
    if (classification) applyClassification(prepared, classified, extras, merchantPayee, classification.result?.canCreate ?? false)
    if (prepared.status === 'ok' && typed?.edit) applyEdit(prepared, typed.edit, extras.labelsSeparator)
    result.push(prepared)
  })
  return result
}

// The classification fills a role the file has no column for. With a column: a payee column
// read as merchant text takes the classification's payee, so a row nothing matched has no payee,
// never the bank's raw text; a payee column read as names takes a rule's payee over its cell; a
// category column takes a rule's category only where its cell is empty.
function applyClassification(row: PreparedRow, classified: ClassifyRowResultDto | undefined, extras: WizardAnswers['extras'], merchantPayee: boolean, canCreate: boolean) {
  const filledBy: NonNullable<PreparedRow['filledBy']> = {}
  const entity = (found: ClassifyEntityDto | null): { name: string; id?: string; by: ClassifyBy } | null => {
    if (!found) return null
    if (found.id) return { name: found.name, id: found.id, by: found.by }
    // a new name only where the caller may add to the owner's lists, whatever a row claims
    return found.isNew && canCreate ? { name: found.name, by: found.by } : null
  }
  const byRule = (found: ClassifyEntityDto | null | undefined) => (found?.by === 'rule' ? entity(found) : null)
  const category = extras.category === null ? entity(classified?.category ?? null) : row.category === '' ? byRule(classified?.category) : null
  if (category) {
    row.category = category.name
    if (category.id) row.categoryId = category.id
    filledBy.category = category.by
  }
  if (extras.payee === null || merchantPayee) {
    const payee = entity(classified?.payee ?? null)
    row.payee = payee?.name ?? ''
    if (payee?.id) row.payeeId = payee.id
    if (payee) filledBy.payee = payee.by
  } else {
    const payee = byRule(classified?.payee)
    if (payee) {
      row.payee = payee.name
      if (payee.id) row.payeeId = payee.id
      filledBy.payee = payee.by
    }
  }
  if (extras.tag === null && classified?.tag) {
    row.tag = classified.tag.name
    row.tagId = classified.tag.id
    filledBy.tag = 'rule'
  }
  const labels = classified?.labels ?? []
  if (extras.labels === null && labels.length > 0) {
    row.labelRefs = labels
    filledBy.labels = 'rule'
  }
  if (Object.keys(filledBy).length > 0) row.filledBy = filledBy
}

/** the type a signed amount is: a negative one is spending */
export const kindOf = (amount: string | null): CategoryType => (amount !== null && isNegative(amount) ? 'expense' : 'income')

// The user's edit wins over the file, the rules and the AI. A category is kept only while it is
// of the row's final type: the edit's own kind, or the kind the classification was asked for.
function applyEdit(row: PreparedRow, edit: RowEdit, labelsSeparator: string) {
  const before = kindOf(row.amount)
  const filledBy = { ...row.filledBy }
  if (edit.accountId) row.accountId = edit.accountId
  if (edit.date) row.date = edit.date
  if (edit.description !== undefined) row.description = edit.description
  if ((edit.type !== undefined || edit.amount !== undefined) && row.amount !== null) {
    const magnitude = edit.amount ?? abs(row.amount)
    // An amount of 0 has no type: it is stored as income whatever the edit says. The editor refuses a
    // type change at 0, so this is only a row whose cell an answer changed to 0 after it was edited;
    // its category then has to be of the income kind, like any other 0 row's.
    row.amount = (edit.type ?? before) === 'expense' && !isZero(magnitude) ? `-${magnitude}` : magnitude
  }
  const after = kindOf(row.amount)
  const setPick = (pick: RowEditPick | null, set: (name: string, id: string | undefined) => void) => {
    if (pick === null) set('', undefined)
    else if ('id' in pick) set(pick.name, pick.id)
    else set(pick.newName, undefined)
  }
  if (edit.category !== undefined) {
    delete filledBy.category
    setPick(edit.category !== null && edit.category.kind === after ? edit.category : null, (name, id) => {
      row.category = name
      if (id) row.categoryId = id
      else delete row.categoryId
    })
  } else if (after !== before && filledBy.category) {
    delete filledBy.category
    row.category = ''
    delete row.categoryId
  }
  if (edit.payee !== undefined) {
    delete filledBy.payee
    setPick(edit.payee, (name, id) => {
      row.payee = name
      if (id) row.payeeId = id
      else delete row.payeeId
    })
  }
  if (edit.tag !== undefined) {
    delete filledBy.tag
    setPick(edit.tag, (name, id) => {
      row.tag = name
      if (id) row.tagId = id
      else delete row.tagId
    })
  }
  if (edit.labels !== undefined) {
    delete filledBy.labels
    const refs = edit.labels.flatMap((pick) => ('id' in pick ? [{ id: pick.id, name: pick.name }] : []))
    if (refs.length > 0) row.labelRefs = refs
    else delete row.labelRefs
    row.labels = edit.labels.flatMap((pick) => ('newName' in pick ? [pick.newName] : [])).join(labelsSeparator || ';')
  }
  if (Object.keys(filledBy).length > 0) row.filledBy = filledBy
  else delete row.filledBy
  row.edited = true
}

/** The fixes without what the rows now read on their own: a typed value the file's cell
    replaced, or a skip of a row that is readable again. Dropped rather than ignored, so a
    later answer change that breaks the row again does not bring the stale value back.
    Returns `fixes` itself when nothing is stale. */
export function pruneFixes(file: ParsedFile, answers: WizardAnswers, fixes: ReadonlyMap<number, RowFix>): ReadonlyMap<number, RowFix> {
  let pruned: Map<number, RowFix> | null = null
  let indexOf: Map<number, number> | null = null
  for (const [fileRow, fix] of fixes) {
    indexOf ??= new Map(file.rows.map((_, i) => [fileRowOf(file, i), i]))
    const row = file.rows[indexOf.get(fileRow) ?? -1]
    if (!row) continue
    const own = readRow(row, answers)
    const readable = own.date !== null && own.amount !== null && (answers.account?.kind !== 'column' || own.account !== null)
    let kept: RowFix | null = fix
    if (fix === 'skip') {
      if (readable) kept = null
    } else {
      // "Import anyway" is about the row's skip rule, and an edit about the user's values, not its cells: they stay
      const next = { ...fix }
      if (own.date !== null) delete next.date
      if (own.amount !== null) delete next.amount
      if (readable) delete next.skip
      if (next.date !== fix.date || next.amount !== fix.amount || next.skip !== fix.skip) kept = compactFix(next) ?? null
    }
    if (kept === fix) continue
    pruned ??= new Map(fixes)
    if (kept === null) pruned.delete(fileRow)
    else pruned.set(fileRow, kept)
  }
  return pruned ?? fixes
}

export function summarize(rows: PreparedRow[]): {
  total: number
  skipped: number
  byReason: Record<string, number>
  firstDate: string | null
  lastDate: string | null
} {
  const byReason: Record<string, number> = {}
  let skipped = 0
  let firstDate: string | null = null
  let lastDate: string | null = null

  for (const row of rows) {
    if (row.status === 'skipped') {
      skipped++
      if (row.reason) byReason[row.reason] = (byReason[row.reason] ?? 0) + 1
      continue
    }
    if (row.date !== null) {
      if (firstDate === null || row.date < firstDate) firstDate = row.date
      if (lastDate === null || row.date > lastDate) lastDate = row.date
    }
  }

  return {
    total: rows.length,
    skipped,
    byReason,
    firstDate,
    lastDate,
  }
}

type UploadColumn =
  | 'date'
  | 'amount'
  | 'account'
  | 'description'
  | 'payee'
  | 'category'
  | 'tag'
  | 'labels'
  | 'categoryId'
  | 'payeeId'
  | 'tagId'
  | 'labelIds'
  | 'accountId'

// An existing category, payee, tag or label goes up by id; the name columns carry the file's own
// names and the new names the import creates. Rows a skip rule left out are not sent.
export function buildUpload(
  rows: PreparedRow[],
  answers: WizardAnswers,
): { header: string[]; rows: string[][]; fileRows: number[]; mapping: Record<string, string | null>; fields: Record<string, string> } {
  const { extras } = answers
  const ok = rows.filter((row) => row.status === 'ok')
  const named = (pick: (row: PreparedRow) => boolean) => ok.some(pick)
  const mapped: Record<UploadColumn, boolean> = {
    date: true,
    amount: true,
    account: answers.account?.kind === 'column',
    description: answers.description !== null || named((row) => row.description !== ''),
    payee: extras.payee !== null || named((row) => row.payee !== '' && !row.payeeId),
    category: extras.category !== null || named((row) => row.category !== '' && !row.categoryId),
    tag: extras.tag !== null || named((row) => row.tag !== '' && !row.tagId),
    labels: extras.labels !== null || named((row) => row.labels !== ''),
    categoryId: named((row) => !!row.categoryId),
    payeeId: named((row) => !!row.payeeId),
    tagId: named((row) => !!row.tagId),
    labelIds: named((row) => (row.labelRefs?.length ?? 0) > 0),
    // only a row the user moved names its account; every other row keeps the import's destination
    accountId: named((row) => !!row.accountId),
  }
  const header = (Object.keys(mapped) as UploadColumn[]).filter((column) => mapped[column])

  const value = (row: PreparedRow, column: UploadColumn): string => {
    switch (column) {
      case 'date':
        return row.time ? `${row.date} ${row.time}` : (row.date ?? '')
      case 'category':
        return row.categoryId ? '' : row.category
      case 'payee':
        return row.payeeId ? '' : row.payee
      case 'tag':
        return row.tagId ? '' : row.tag
      case 'categoryId':
      case 'payeeId':
      case 'tagId':
      case 'accountId':
        return row[column] ?? ''
      case 'labelIds':
        return (row.labelRefs ?? []).map((label) => label.id).join(',')
      default:
        return row[column] ?? ''
    }
  }

  const mappedOrNull = (column: UploadColumn) => (mapped[column] ? column : null)
  const mapping: Record<string, string | null> = {
    account: mappedOrNull('account'),
    date: 'date',
    amount: 'amount',
    amountInflow: null,
    amountOutflow: null,
    category: mappedOrNull('category'),
    description: mappedOrNull('description'),
    payee: mappedOrNull('payee'),
    tag: mappedOrNull('tag'),
    labels: mappedOrNull('labels'),
  }
  for (const column of ['categoryId', 'payeeId', 'tagId', 'labelIds', 'accountId'] as const) if (mapped[column]) mapping[column] = column

  const fields: Record<string, string> = {}
  if (answers.account?.kind === 'existing') fields.accountId = answers.account.accountId
  fields.labelsSeparator = extras.labelsSeparator || ';'

  return {
    header,
    rows: ok.map((row) => header.map((column) => value(row, column))),
    fileRows: ok.map((row) => row.fileRow),
    mapping,
    fields,
  }
}
