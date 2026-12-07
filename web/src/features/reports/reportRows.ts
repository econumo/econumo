import type { BudgetTransactionsParams } from '@/api/budget'
import type { BudgetMetaDto } from '@/api/dto/budget'
import { UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { ReportRowDto, SpendingRowDto } from '@/api/dto/report'
import type { Id } from '@/api/types'

type RowIdentity = Pick<SpendingRowDto, 'id' | 'kind'>

export function rowKey(row: RowIdentity, parent?: RowIdentity | null): string {
  return JSON.stringify([parent?.kind, parent?.id, row.kind, row.id])
}

export interface Found {
  row: SpendingRowDto
  parent: SpendingRowDto | null
}

export function findRow(rows: SpendingRowDto[], key: string | null): Found | null {
  if (!key) return null
  const legacy: Found[] = []
  for (const row of rows) {
    if (rowKey(row) === key) return { row, parent: null }
    if (row.id === key) legacy.push({ row, parent: null })
    for (const child of row.children) {
      if (rowKey(child, row) === key) return { row: child, parent: row }
      if (child.id === key) legacy.push({ row: child, parent: row })
    }
  }
  // An old tab stored only an ID. Ambiguous history must reopen on the total.
  return legacy.length === 1 ? legacy[0] : null
}

export interface DrillRow {
  id: Id
  kind: string
  name: string
  side: 'expense' | 'income'
  /** set on an envelope's or a tag's child row */
  parent?: { id: Id; kind: string }
  /** kind 'accounts': every transaction touching one of these accounts */
  accountIds?: Id[]
}

export const matches = (value: Id | null, id: Id) => (id === UNCATEGORIZED_ID ? !value : value === id)

// The budget transaction list takes the same selectors the Budget page sends for
// the row; a category listed under a tag is the tag-and-category intersection.
export function budgetSelector(row: DrillRow): Omit<BudgetTransactionsParams, 'budgetId' | 'periodStart'> | null {
  const uncategorized = row.id === UNCATEGORIZED_ID
  const underTag = row.parent?.kind === 'tag' ? { tagId: row.parent.id } : {}
  switch (row.kind) {
    case 'category':
      return { ...(uncategorized ? { uncategorized: true } : { categoryId: row.id }), ...underTag }
    case 'tag':
      return { tagId: row.id }
    case 'envelope':
      return { envelopeId: row.id }
    case 'income_category':
      return uncategorized ? { income: true, uncategorized: true } : { income: true, categoryId: row.id }
    case 'income_envelope':
      return { income: true, envelopeId: row.id }
    case 'savings':
      return { accountId: row.id }
    default:
      return null
  }
}

// The server names the no-classification bucket "Uncategorized" whatever the
// grouping; the SPA renders the translated label that fits the grouping.
export function rowDisplayName(row: { id: Id; name: string; kind: string }, t: (key: string) => string): string {
  if (row.id !== UNCATEGORIZED_ID) return row.name
  if (row.kind === 'payee') return t('reports.spending.no_payee')
  if (row.kind === 'tag') return t('reports.spending.no_tag')
  return t('common.uncategorized')
}

/** A row's name, with its owner's when another member of the budget owns it ("Salary · Sam"). */
export function ownedName(name: string, ownerId: Id | null | undefined, budget?: BudgetMetaDto, viewerId?: string | null): string {
  const owner = budget && ownerId && ownerId !== viewerId && budget.access.find((a) => a.user.id === ownerId)?.user
  return owner ? `${name} · ${owner.name}` : name
}

export function spendingRowName(row: SpendingRowDto, t: (key: string) => string, budget?: BudgetMetaDto, viewerId?: string | null, rawRows?: ReportRowDto[]) {
  const name = rowDisplayName(row, t)
  if (!budget) return name
  // Reports cached before Spending included ownership still carry the Plan's top-level rows.
  return ownedName(name, row.ownerUserId ?? rawRows?.find((r) => r.id === row.id && r.kind === row.kind)?.ownerUserId, budget, viewerId)
}
