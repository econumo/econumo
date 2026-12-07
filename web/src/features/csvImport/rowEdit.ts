import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { DraftOptions, DraftPick, DraftValues } from '@/features/transactions/rowDraft'
import { cmp, isNegative } from '@/lib/decimal'
import type { ResolvedNames } from './ownerLists'
import { splitLabels, type PreparedRow, type RowEdit, type RowEditPick } from './prepare'
import { nameKey } from './wizard'

export interface EditLists {
  categories: CategoryDto[]
  payees: PayeeDto[]
  tags: TagDto[]
  labels: LabelDto[]
}

const kindOf = (row: PreparedRow) => (row.amount !== null && isNegative(row.amount) ? 'expense' : 'income')

/** The row editor's starting values: the row as Check shows it. A name the owner already has is
    picked by its id, so it never reads as a new one; `ownerId` is whose lists the row lands in. */
export function draftOfRow(row: PreparedRow, names: ResolvedNames | undefined, ownerId: string, lists: EditLists): DraftValues {
  const kind = kindOf(row)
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

/** What a save in the row editor makes of the row's edit: the values that differ from what the
    editor opened with, over the row's earlier edit. `changed`: the save changed the row. A row moved
    to another account keeps its category, payee, tag and labels as saved, so no rule or AI answer
    of the import's account fills them again. */
export function mergeRowEdit(prev: RowEdit | undefined, initial: DraftValues, values: DraftValues, lists: EditLists): { edit: RowEdit; changed: boolean } {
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
  if (moved || !samePick(values.category, initial.category)) {
    changed ||= !samePick(values.category, initial.category)
    edit.category = values.category && { ...editPick(values.category, lists.categories), kind: values.type }
  }
  if (moved || !samePick(values.payee, initial.payee)) {
    changed ||= !samePick(values.payee, initial.payee)
    edit.payee = values.payee && editPick(values.payee, lists.payees)
  }
  if (moved || !samePick(values.tag, initial.tag)) {
    changed ||= !samePick(values.tag, initial.tag)
    edit.tag = values.tag && editPick(values.tag, lists.tags)
  }
  if (moved || !sameLabels(values.labels, initial.labels)) {
    changed ||= !sameLabels(values.labels, initial.labels)
    edit.labels = values.labels.map((pick) => editPick(pick, lists.labels))
  }
  return { edit, changed }
}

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
    const income = kindOf(row) === 'income'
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
