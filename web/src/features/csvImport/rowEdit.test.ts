import { describe, expect, it } from 'vitest'
import { fixtureCategories, fixtureLabels, fixturePayees, fixtureTags } from '@/test/fixtures'
import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { DraftValues } from '@/features/transactions/rowDraft'
import type { PreparedRow } from './prepare'
import { draftOfRow, mergeRowEdit, proposedNames, type EditLists } from './rowEdit'

const lists: EditLists = {
  categories: fixtureCategories as CategoryDto[],
  payees: fixturePayees as PayeeDto[],
  tags: fixtureTags as TagDto[],
  labels: fixtureLabels as LabelDto[],
}

const row = (over: Partial<PreparedRow> = {}): PreparedRow => ({
  fileRow: 2,
  raw: '',
  status: 'ok',
  reason: null,
  date: '2026-03-04',
  time: '14:05:09',
  amount: '-4.50',
  account: null,
  description: 'Kaffee',
  payee: '',
  category: '',
  tag: '',
  labels: '',
  ...over,
})

const initial: DraftValues = {
  type: 'expense',
  accountId: null,
  date: '2026-03-04 14:05:09',
  amount: '4.50',
  description: 'Kaffee',
  category: { id: 'cat-food' },
  payee: null,
  tag: null,
  labels: [{ id: 'label1' }],
}

describe('draftOfRow', () => {
  it('opens with the row as Check shows it; a name the owner has is picked by id', () => {
    const r = row({ category: 'food', payee: 'Corner Shop', labels: 'health;work', labelRefs: [{ id: 'l9', name: 'Home' }] })
    const draft = draftOfRow(r, { category: 'food', payee: 'Corner Shop', tag: '', labels: ['Home', 'health', 'work'] }, 'u1', lists)
    expect(draft).toEqual({
      type: 'expense',
      accountId: null,
      date: '2026-03-04 14:05:09',
      amount: '4.50',
      description: 'Kaffee',
      category: { id: 'cat-food' },
      payee: { newName: 'Corner Shop' },
      tag: null,
      labels: [{ id: 'l9' }, { id: 'label1' }, { newName: 'work' }],
    })
  })

  it('looks names up in the owner’s lists only, a category within its type', () => {
    const draft = draftOfRow(row({ amount: '3', category: 'Food' }), { category: 'Food', payee: '', tag: '', labels: [] }, 'u1', lists)
    expect(draft).toMatchObject({ type: 'income', category: { newName: 'Food' } })
    expect(draftOfRow(row({ category: 'Food' }), { category: 'Food', payee: '', tag: '', labels: [] }, 'u2', lists).category).toEqual({ newName: 'Food' })
  })
})

describe('mergeRowEdit', () => {
  it('keeps only what changed, over the earlier edit; the same amount or day is no change', () => {
    const same = mergeRowEdit({ description: 'earlier' }, initial, { ...initial, amount: '4.5', date: '2026-03-04 00:00:00' }, lists)
    expect(same).toEqual({ edit: { description: 'earlier' }, changed: false })
    const next = mergeRowEdit({ description: 'earlier' }, initial, { ...initial, date: '2026-03-01 00:00:00', payee: { id: 'p1' }, labels: [] }, lists)
    expect(next).toEqual({ edit: { description: 'earlier', date: '2026-03-01', payee: { id: 'p1', name: 'Grocer' }, labels: [] }, changed: true })
  })

  it('a category keeps the type it was picked for', () => {
    const { edit } = mergeRowEdit(undefined, initial, { ...initial, type: 'income', category: { newName: 'Bonus' } }, lists)
    expect(edit).toEqual({ type: 'income', category: { newName: 'Bonus', kind: 'income' } })
  })

  it('a moved row keeps all four picks as saved; keeping the account again drops the move', () => {
    const moved = mergeRowEdit(undefined, initial, { ...initial, accountId: 'a2' }, lists)
    expect(moved).toEqual({
      edit: { accountId: 'a2', category: { id: 'cat-food', name: 'Food', kind: 'expense' }, payee: null, tag: null, labels: [{ id: 'label1', name: 'health' }] },
      changed: true,
    })
    const back = mergeRowEdit(moved.edit, { ...initial, accountId: 'a2' }, initial, lists)
    expect(back.changed).toBe(true)
    expect(back.edit.accountId).toBeUndefined()
  })
})

it('proposedNames lists what the rows create, by kind for categories, never what goes up by id', () => {
  const rows = [
    row({ fileRow: 2, category: 'Treats', payee: 'Cafe', labels: 'work' }),
    row({ fileRow: 3, amount: '5', category: 'Treats', categoryId: undefined, payee: 'Grocer', payeeId: 'p1', tag: 'trip' }),
    row({ fileRow: 4, status: 'skipped', reason: 'no_date', category: 'Ghost' }),
  ]
  const byRow = new Map([
    [2, { category: 'Treats', payee: 'Cafe', tag: '', labels: ['work'] }],
    [3, { category: 'Treats', payee: 'Grocer', tag: 'trip', labels: [] }],
  ])
  expect(proposedNames(rows, byRow, ';')).toEqual({
    categories: [
      { name: 'Treats', income: false },
      { name: 'Treats', income: true },
    ],
    payees: ['Cafe'],
    tags: ['trip'],
    labels: ['work'],
  })
})
