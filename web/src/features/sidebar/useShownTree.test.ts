import { act, renderHook } from '@testing-library/react'
import { accountRow, appRow, folderRow } from '@/test/sidebarRows'
import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { FolderDto } from '@/api/dto/folder'
import type { RowMove } from './sidebarDrop'
import { buildSidebarTree, LOOSE_APPS_ID, type SidebarGroup } from './sidebarTree'
import { useShownTree } from './useShownTree'

const f1 = folderRow({ id: 'f1', name: 'Everyday', position: 0 })
const f2 = folderRow({ id: 'f2', name: 'Tools', position: 1 })
const wallet = accountRow({ id: 'wallet', name: 'Wallet', position: 0, sortKey: 'a0', balance: '12' })
const bank = accountRow({ id: 'bank', name: 'Bank', position: 1, sortKey: 'a2', balance: '30' })
const notes = appRow({ id: 'notes', sortKey: 'a1' })

const tree = (accounts: AccountDto[], apps: AppDto[], folders: FolderDto[] = [f1, f2]) => buildSidebarTree({
  accounts, folders, apps, userCurrency: null, exchange: (_f, _t, amount) => amount,
  names: { accounts: 'General', apps: 'Apps' }, includeEmpty: true, includeHidden: true,
})
const ids = (groups: SidebarGroup[]) => groups.map((g) => [g.folder.id, ...g.rows.map((r) => r.id)])

const move: RowMove = { row: { kind: 'account', id: 'bank', account: bank }, folderId: 'f1', afterId: 'wallet', localAfterId: 'wallet' }

function pendingTree(live: SidebarGroup[], pending: RowMove = move) {
  const view = renderHook(({ groups, moving }) => useShownTree(groups, moving), { initialProps: { groups: live, moving: null as RowMove | null } })
  view.rerender({ groups: live, moving: pending })
  return {
    shown: () => view.result.current,
    update: (groups: SidebarGroup[]) => act(() => view.rerender({ groups, moving: pending })),
    done: (groups: SidebarGroup[]) => act(() => view.rerender({ groups, moving: null })),
  }
}

it('without a move the live tree shows', () => {
  const live = tree([wallet, bank], [notes])
  expect(renderHook(() => useShownTree(live, null)).result.current).toBe(live)
})

it('keeps the dropped arrangement while the keys of other rows change, and shows the live one after', () => {
  const view = pendingTree(tree([wallet, bank], [notes]))
  expect(ids(view.shown())).toEqual([['f1', 'wallet', 'bank', 'notes'], ['f2']])
  // the accounts answer first, with every key rewritten: alone it would put the app in front
  const rewritten = [{ ...wallet, sortKey: 'b0' }, { ...bank, sortKey: 'b1' }]
  view.update(tree(rewritten, [notes]))
  expect(ids(view.shown())).toEqual([['f1', 'wallet', 'bank', 'notes'], ['f2']])
  const live = tree(rewritten, [{ ...notes, sortKey: 'b2' }])
  view.done(live)
  expect(view.shown()).toBe(live)
})

it('shows live content and totals in the kept arrangement', () => {
  const view = pendingTree(tree([wallet, bank], [notes]))
  view.update(tree([{ ...wallet, name: 'Cash', balance: '20' }, bank], [notes], [{ ...f1, name: 'Daily' }, f2]))
  const [group] = view.shown()
  expect(group.folder.name).toBe('Daily')
  expect(group.total).toBe('50')
  expect(group.rows[0]).toMatchObject({ account: { name: 'Cash' } })
})

it('leaves out a row that vanished and shows one that appeared after its neighbour', () => {
  const view = pendingTree(tree([wallet, bank], [notes]))
  const fresh = accountRow({ id: 'fresh', position: 2, sortKey: 'a3' })
  view.update(tree([wallet, bank, fresh], []))
  expect(ids(view.shown())).toEqual([['f1', 'wallet', 'bank', 'fresh'], ['f2']])
  view.update(tree([{ ...fresh, position: 0, sortKey: 'Z' }, wallet, bank], [notes]))
  expect(ids(view.shown())[0]).toEqual(['f1', 'fresh', 'wallet', 'bank', 'notes'])
})

it('shows a row that appeared in a folder that is new as well, before the trailing groups', () => {
  const unplaced = appRow({ id: 'loose', folderId: null, sortKey: '' })
  const view = pendingTree(tree([wallet, bank], [notes, unplaced]))
  const f3 = folderRow({ id: 'f3', position: 2 })
  const fresh = accountRow({ id: 'fresh', folderId: 'f3', position: 2, sortKey: 'a3' })
  view.update(tree([wallet, bank, fresh], [notes, unplaced], [f1, f2, f3]))
  expect(ids(view.shown())).toEqual([['f1', 'wallet', 'bank', 'notes'], ['f2'], ['f3', 'fresh'], ['apps', 'loose']])
})

it('an app dropped on the apps group stays last in it while the lists answer', () => {
  const [first, second] = ['first', 'second'].map((id) => appRow({ id, folderId: null, sortKey: '' }))
  const view = pendingTree(tree([wallet], [notes, first, second]), { row: { kind: 'app', id: 'notes', app: notes }, folderId: LOOSE_APPS_ID, afterId: 'second', localAfterId: null })
  const shown = [['f1', 'wallet'], ['f2'], ['apps', 'first', 'second', 'notes']]
  expect(ids(view.shown())).toEqual(shown)
  // the answer of the move itself, in the app's old place in the list
  view.update(tree([wallet], [{ ...notes, folderId: null, sortKey: '' }, first, second]))
  expect(ids(view.shown())).toEqual(shown)
})

it('a trailing group whose rows all vanished meanwhile goes', () => {
  const view = pendingTree(tree([wallet, bank], [appRow({ id: 'loose', folderId: null, sortKey: '' })]))
  view.update(tree([wallet, bank], []))
  expect(ids(view.shown())).toEqual([['f1', 'wallet', 'bank'], ['f2']])
})

it('a row dragged out of a trailing group does not show there again', () => {
  const unplaced = appRow({ id: 'loose', folderId: null, sortKey: '' })
  const live = tree([wallet, bank], [unplaced])
  const view = pendingTree(live, { row: { kind: 'app', id: 'loose', app: unplaced }, folderId: 'f2', afterId: null, localAfterId: null })
  const shown = [['f1', 'wallet', 'bank'], ['f2', 'loose']]
  expect(ids(view.shown())).toEqual(shown)
  const placed = tree([wallet, bank], [{ ...unplaced, folderId: 'f2', sortKey: 'a4' }])
  view.update(placed)
  expect(ids(view.shown())).toEqual(shown)
  view.done(placed)
  expect(ids(view.shown())).toEqual(shown)
})
