import { UNCATEGORIZED_ID } from '@/api/dto/budget'
import type { SpendingRowDto } from '@/api/dto/report'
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
  /** set on a tag's child row */
  parent?: { id: Id; kind: string }
  /** kind 'accounts': every transaction touching one of these accounts */
  accountIds?: Id[]
}

export const matches = (value: Id | null, id: Id) => (id === UNCATEGORIZED_ID ? !value : value === id)

// The server names the no-classification bucket "Uncategorized" whatever the
// grouping; the SPA renders the translated label that fits the grouping.
export function rowDisplayName(row: { id: Id; name: string; kind: string }, t: (key: string) => string): string {
  if (row.id !== UNCATEGORIZED_ID) return row.name
  if (row.kind === 'payee') return t('reports.spending.no_payee')
  if (row.kind === 'tag') return t('reports.spending.no_tag')
  return t('common.uncategorized')
}
