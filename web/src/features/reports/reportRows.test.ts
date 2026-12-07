import { findRow, rowDisplayName, rowKey } from './reportRows'

import { spendingRow } from './reportsTestUtils'

const t = (key: string) => key

it('the no-classification bucket is named for the grouping', () => {
  expect(rowDisplayName({ id: 'uncategorized', name: 'Uncategorized', kind: 'payee' }, t)).toBe('reports.spending.no_payee')
  expect(rowDisplayName({ id: 'uncategorized', name: 'Uncategorized', kind: 'tag' }, t)).toBe('reports.spending.no_tag')
  expect(rowDisplayName({ id: 'uncategorized', name: 'Uncategorized', kind: 'category' }, t)).toBe('common.uncategorized')
  expect(rowDisplayName({ id: 'c1', name: 'Food', kind: 'category' }, t)).toBe('Food')
})

it('distinguishes the same category inside and outside a tag, including on old tabs', () => {
  const child = spendingRow('c1', 'Rent', '9')
  const parent = spendingRow('t1', 'Trip', '9', { kind: 'tag', children: [child] })
  const standalone = spendingRow('c1', 'Rent', '38')
  const rows = [standalone, parent]
  expect(findRow(rows, rowKey(child, parent))).toEqual({ row: child, parent })
  expect(findRow(rows, rowKey(standalone))).toEqual({ row: standalone, parent: null })
  expect(findRow(rows, 'c1')).toBeNull()
  expect(findRow([parent], 'c1')).toEqual({ row: child, parent })
  expect(findRow(rows, 'gone')).toBeNull()
})
