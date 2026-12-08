import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { DraftOptions, DraftPick, DraftValues } from '@/features/transactions/rowDraft'
import { cmp } from '@/lib/decimal'
import type { ResolvedNames } from './ownerLists'
import { compactFix, kindOf, splitLabels, type PreparedRow, type RowEdit, type RowEditPick, type RowFix } from './prepare'
import { nameKey } from './wizard'

export interface EditLists {
  categories: CategoryDto[]
  payees: PayeeDto[]
  tags: TagDto[]
  labels: LabelDto[]
}

/** The row editor's starting values: the row as Check shows it. A name the owner already has is
    picked by its id, so it never reads as a new one; `ownerId` is whose lists the row lands in. */
export function draftOfRow(row: PreparedRow, names: ResolvedNames | undefined, ownerId: string, lists: EditLists): DraftValues {
  const kind = kindOf(row.amount)
  const pick = (name: string, id: string | undefined, items: { id: string; name: string; ownerUserId: string }[]): DraftPick | null => {
    if (name === '') return null
    if (id) return { id }
    const found = items.find((item) => item.ownerUserId === ownerId && nameKey(item.name) === nameKey(name))
    return found ? { id: found.id } : { newName: name }
  }
  return {
    type: kind,
    accountId: row.accountId ?? null,
    date: `${row.date ?? ''} ${row.time ?? '00:00:00'}`,
    // the magnitude as the row shows it: "5.50" stays "5.50"
    amount: (row.amount ?? '0').replace(/^-/, ''),
    description: row.description,
    category: pick(names?.category ?? '', row.categoryId, lists.categories.filter((c) => c.type === kind)),
    payee: pick(names?.payee ?? '', row.payeeId, lists.payees),
    tag: pick(names?.tag ?? '', row.tagId, lists.tags),
    labels: (names?.labels ?? []).flatMap((name) => {
      const ref = row.labelRefs?.find((r) => nameKey(r.name) === nameKey(name))
      const found = ref ? { id: ref.id } : pick(name, undefined, lists.labels)
      return found ? [found] : []
    }),
  }
}

const samePick = (a: DraftPick | null, b: DraftPick | null) => JSON.stringify(a) === JSON.stringify(b)
const pickKey = (p: DraftPick) => ('id' in p ? `id:${p.id}` : `new:${nameKey(p.newName)}`)
const sameLabels = (a: DraftPick[], b: DraftPick[]) => JSON.stringify(a.map(pickKey).sort()) === JSON.stringify(b.map(pickKey).sort())
const day = (date: string) => date.slice(0, 10)

function editPick(pick: DraftPick, items: { id: string; name: string }[]): RowEditPick {
  return 'id' in pick ? { id: pick.id, name: items.find((item) => item.id === pick.id)?.name ?? '' } : { newName: pick.newName }
}

export interface MergeContext {
  lists: EditLists
  /** the row as it reads without its edit: a field saved back to it is no longer edited */
  base: DraftValues
  labelsSeparator: string
  /** whose lists the saved ids come from: the owner of the account the row lands in */
  ownerId: string
}

const PICK_FIELDS = ['category', 'payee', 'tag', 'labels'] as const

const asDraftPick = (pick: RowEditPick | null): DraftPick | null => (pick === null ? null : 'id' in pick ? { id: pick.id } : { newName: pick.newName })

// a typed label name holding the labels separator would be split by the server: it goes as its parts
function splitPendingLabels(labels: DraftPick[], separator: string): DraftPick[] {
  const seen = new Set<string>()
  return labels.flatMap((pick) => {
    const parts: DraftPick[] = 'id' in pick ? [pick] : splitLabels(pick.newName, separator).map((newName) => ({ newName }))
    return parts.filter((part) => {
      const key = pickKey(part)
      if (seen.has(key)) return false
      seen.add(key)
      return true
    })
  })
}

/** What a save in the row editor makes of the row's edit: the values that differ from what the
    editor opened with, over the row's earlier edit, less any field now back at the row's own value.
    `changed`: the save changed the row. A row moved to another account keeps its category, payee,
    tag and labels as saved, so no rule or AI answer of the import's account fills them again; moved
    back, the ones it left empty are let go, so they fill in again. */
export function mergeRowEdit(prev: RowEdit | undefined, initial: DraftValues, saved: DraftValues, ctx: MergeContext): { edit: RowEdit; changed: boolean } {
  const { lists, base } = ctx
  const values = { ...saved, labels: splitPendingLabels(saved.labels, ctx.labelsSeparator) }
  const edit: RowEdit = { ...prev }
  let changed = false
  if (values.type !== initial.type) {
    edit.type = values.type
    changed = true
  }
  if (cmp(values.amount, initial.amount) !== 0) {
    edit.amount = values.amount
    changed = true
  }
  // picking a day sets the time to midnight: only another day is a change, and the row keeps its time
  if (day(values.date) !== day(initial.date)) {
    edit.date = day(values.date)
    changed = true
  }
  if (values.description !== initial.description) {
    edit.description = values.description
    changed = true
  }
  if (values.accountId !== initial.accountId) {
    if (values.accountId === null) delete edit.accountId
    else edit.accountId = values.accountId
    changed = true
  }
  const moved = values.accountId !== null
  const sameCategory = samePick(values.category, initial.category)
  const samePayee = samePick(values.payee, initial.payee)
  const sameTag = samePick(values.tag, initial.tag)
  const sameLabelSet = sameLabels(values.labels, initial.labels)
  if (moved || !sameCategory) edit.category = values.category && { ...editPick(values.category, lists.categories), kind: values.type }
  if (moved || !samePayee) edit.payee = values.payee && editPick(values.payee, lists.payees)
  if (moved || !sameTag) edit.tag = values.tag && editPick(values.tag, lists.tags)
  if (moved || !sameLabelSet) edit.labels = values.labels.map((pick) => editPick(pick, lists.labels))
  changed ||= !sameCategory || !samePayee || !sameTag || !sameLabelSet

  if (!moved && prev?.accountId) {
    const untouched = { category: sameCategory, payee: samePayee, tag: sameTag, labels: sameLabelSet }
    for (const field of PICK_FIELDS) {
      const value = edit[field]
      const empty = value === null || (Array.isArray(value) && value.length === 0)
      if (untouched[field] && empty) delete edit[field]
    }
  }

  if (edit.type === base.type) delete edit.type
  if (edit.amount !== undefined && cmp(edit.amount, base.amount) === 0) delete edit.amount
  if (edit.date === day(base.date)) delete edit.date
  if (edit.description === base.description) delete edit.description
  // a moved row's picks stay whatever they are: they replace the import account's answers
  if (!moved) {
    if (edit.category !== undefined && samePick(asDraftPick(edit.category), base.category)) delete edit.category
    if (edit.payee !== undefined && samePick(asDraftPick(edit.payee), base.payee)) delete edit.payee
    if (edit.tag !== undefined && samePick(asDraftPick(edit.tag), base.tag)) delete edit.tag
    if (edit.labels !== undefined && sameLabels(edit.labels.map((pick) => asDraftPick(pick) as DraftPick), base.labels)) delete edit.labels
  }
  edit.ownerId = ctx.ownerId
  return { edit, changed }
}

/** The fixes with every edit's existing entries turned into names where the row's owner is no
    longer the one they were picked from (the Account answer changed): ids of one owner's lists mean
    nothing in another's, so the user's choice carries over by name, found or created in the new
    owner's lists as the create right allows. A moved row keeps its account and its picks. Returns
    `fixes` itself when nothing changes. */
export function reownEdits(fixes: ReadonlyMap<number, RowFix>, ownerOf: (fileRow: number) => string | undefined): ReadonlyMap<number, RowFix> {
  let next: Map<number, RowFix> | null = null
  for (const [fileRow, fix] of fixes) {
    if (fix === 'skip' || !fix.edit || fix.edit.accountId || fix.edit.ownerId === undefined) continue
    const owner = ownerOf(fileRow)
    if (owner === undefined || owner === fix.edit.ownerId) continue
    const edit: RowEdit = { ...fix.edit, ownerId: owner }
    const byName = (pick: RowEditPick): RowEditPick | null => ('id' in pick ? (pick.name.trim() === '' ? null : { newName: pick.name }) : pick)
    if (edit.category) {
      const pick = byName(edit.category)
      if (pick) edit.category = { ...pick, kind: edit.category.kind }
      else delete edit.category
    }
    for (const field of ['payee', 'tag'] as const) {
      const value = edit[field]
      if (!value) continue
      const pick = byName(value)
      if (pick) edit[field] = pick
      else delete edit[field]
    }
    if (edit.labels) edit.labels = edit.labels.flatMap((pick) => byName(pick) ?? [])
    next ??= new Map(fixes)
    const compact = compactFix({ ...fix, edit })
    if (compact === undefined) next.delete(fileRow)
    else next.set(fileRow, compact)
  }
  return next ?? fixes
}

/** the row's names as its cells and the classification give them, before the import resolves them */
export const ownNames = (row: PreparedRow, labelsSeparator: string): ResolvedNames => ({
  category: row.category,
  payee: row.payee,
  tag: row.tag,
  labels: [...(row.labelRefs ?? []).map((ref) => ref.name), ...splitLabels(row.labels, labelsSeparator)],
})

/** the names the import creates, offered in the editor's pickers: what Check shows on the rows without an id */
export function proposedNames(rows: PreparedRow[], byRow: ReadonlyMap<number, ResolvedNames>, labelsSeparator: string): DraftOptions['proposed'] {
  const seen = new Set<string>()
  const proposed: DraftOptions['proposed'] = { categories: [], payees: [], tags: [], labels: [] }
  const add = (key: string, push: () => void) => {
    if (seen.has(key)) return
    seen.add(key)
    push()
  }
  for (const row of rows) {
    const names = byRow.get(row.fileRow)
    if (row.status !== 'ok' || !names) continue
    const income = kindOf(row.amount) === 'income'
    if (names.category !== '' && !row.categoryId) add(`c:${income}:${nameKey(names.category)}`, () => proposed.categories.push({ name: names.category, income }))
    if (names.payee !== '' && !row.payeeId) add(`p:${nameKey(names.payee)}`, () => proposed.payees.push(names.payee))
    if (names.tag !== '' && !row.tagId) add(`t:${nameKey(names.tag)}`, () => proposed.tags.push(names.tag))
    const fileLabels = new Set(splitLabels(row.labels, labelsSeparator).map(nameKey))
    for (const label of names.labels) {
      if (fileLabels.has(nameKey(label))) add(`l:${nameKey(label)}`, () => proposed.labels.push(label))
    }
  }
  return proposed
}
