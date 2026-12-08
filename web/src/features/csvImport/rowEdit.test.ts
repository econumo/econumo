import { describe, expect, it } from 'vitest'
import { fixtureCategories, fixtureLabels, fixturePayees, fixtureTags } from '@/test/fixtures'
import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import type { DraftValues } from '@/features/transactions/rowDraft'
import { compactFix, type PreparedRow, type RowFix } from './prepare'
import { draftOfRow, mergeRowEdit, proposedNames, reownEdits, type EditLists } from './rowEdit'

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
  // the row before any edit: a Food expense of 4.50 on 4 March
  const base: DraftValues = { ...initial, payee: null, labels: [{ id: 'label1' }] }
  const ctx = { lists, base, labelsSeparator: ';', ownerId: 'u1' }

  it('keeps only what changed, over the earlier edit; the same amount or day is no change', () => {
    const same = mergeRowEdit({ description: 'earlier' }, { ...initial, description: 'earlier' }, { ...initial, description: 'earlier', amount: '4.5', date: '2026-03-04 00:00:00' }, ctx)
    expect(same).toEqual({ edit: { description: 'earlier', ownerId: 'u1' }, changed: false })
    const next = mergeRowEdit({ description: 'earlier' }, { ...initial, description: 'earlier' }, { ...initial, description: 'earlier', date: '2026-03-01 00:00:00', payee: { id: 'p1' }, labels: [] }, ctx)
    expect(next).toEqual({ edit: { description: 'earlier', date: '2026-03-01', payee: { id: 'p1', name: 'Grocer' }, labels: [], ownerId: 'u1' }, changed: true })
  })

  it('a field set back to the row’s own value is no longer edited', () => {
    const edited = { ...initial, description: 'Latte', category: { newName: 'Treats' } }
    const back = mergeRowEdit({ description: 'Latte', category: { newName: 'Treats', kind: 'expense' } }, edited, initial, ctx)
    expect(back).toEqual({ edit: { ownerId: 'u1' }, changed: true })
    expect(compactFix({ edit: back.edit })).toBeUndefined()
  })

  it('a category keeps the type it was picked for', () => {
    const { edit } = mergeRowEdit(undefined, initial, { ...initial, type: 'income', category: { newName: 'Bonus' } }, ctx)
    expect(edit).toEqual({ type: 'income', category: { newName: 'Bonus', kind: 'income' }, ownerId: 'u1' })
  })

  it('a typed label name holding the separator goes as its parts, once each', () => {
    const { edit } = mergeRowEdit(undefined, initial, { ...initial, labels: [{ id: 'label1' }, { newName: 'work; trip ;work' }, { newName: 'Trip' }] }, ctx)
    expect(edit.labels).toEqual([{ id: 'label1', name: 'health' }, { newName: 'work' }, { newName: 'trip' }])
  })

  it('a moved row keeps all four picks as saved; moved back, the ones left empty go and the user’s picks stay', () => {
    const moved = mergeRowEdit(undefined, initial, { ...initial, accountId: 'a2' }, { ...ctx, ownerId: 'u2' })
    expect(moved).toEqual({
      edit: { accountId: 'a2', category: { id: 'cat-food', name: 'Food', kind: 'expense' }, payee: null, tag: null, labels: [{ id: 'label1', name: 'health' }], ownerId: 'u2' },
      changed: true,
    })
    const atMove = { ...initial, accountId: 'a2', category: { newName: 'Treats' }, payee: null, tag: null, labels: [] }
    const prev = mergeRowEdit(undefined, initial, atMove, { ...ctx, ownerId: 'u2' }).edit
    const back = mergeRowEdit(prev, atMove, { ...atMove, accountId: null }, ctx)
    expect(back.changed).toBe(true)
    expect(back.edit).toEqual({ category: { newName: 'Treats', kind: 'expense' }, ownerId: 'u1' })
  })
})

describe('reownEdits', () => {
  const fixes = new Map<number, RowFix>([
    [2, { edit: { description: 'x', category: { id: 'cat-food', name: 'Food', kind: 'expense' }, payee: { newName: 'Cafe' }, labels: [{ id: 'label1', name: 'health' }, { newName: 'work' }], ownerId: 'u1' } }],
    [3, { edit: { tag: { id: 'tag1', name: 'vacation' }, ownerId: 'u1' } }],
    [4, { edit: { accountId: 'a2', category: { id: 'c9', name: 'Rent', kind: 'expense' }, ownerId: 'u2' } }],
  ])

  it('carries the picks of an owner the row no longer has over by name; a moved row keeps everything', () => {
    const next = reownEdits(fixes, () => 'u2')
    expect(next.get(2)).toEqual({
      edit: {
        description: 'x',
        category: { newName: 'Food', kind: 'expense' },
        payee: { newName: 'Cafe' },
        labels: [{ newName: 'health' }, { newName: 'work' }],
        ownerId: 'u2',
      },
    })
    expect(next.get(3)).toEqual({ edit: { tag: { newName: 'vacation' }, ownerId: 'u2' } })
    expect(next.get(4)).toBe(fixes.get(4))
  })

  it('returns the same map under the same owner', () => {
    expect(reownEdits(fixes, () => 'u1')).toBe(fixes)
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
