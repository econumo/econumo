import { accountRow, appRow, folderRow } from '@/test/sidebarRows'
import { applyRowMove, resolveDrop, type DropTarget } from './sidebarDrop'
import { LOOSE_APPS_ID, type SidebarGroup, type SidebarRow } from './sidebarTree'

const row = (id: string): SidebarRow => (id.startsWith('app') ? { kind: 'app', id, app: appRow({ id }) } : { kind: 'account', id, account: accountRow({ id }) })
const group = (id: string, rowIds: string[], synthetic = false): SidebarGroup => ({
  folder: folderRow({ id }), rows: rowIds.map(row), total: null, currency: null, synthetic,
})

const groups = [group('f1', ['acc-1', 'app-1', 'acc-2']), group('f2', ['app-2', 'acc-3']), group('f3', []), group(LOOSE_APPS_ID, ['app-9'], true)]

const before = (id: string): DropTarget => ({ kind: 'row', id, side: 'before' })
const after = (id: string): DropTarget => ({ kind: 'row', id, side: 'after' })
const into = (folderId: string): DropTarget => ({ kind: 'folder', folderId })

const drop = (activeId: string, target: DropTarget, appAnchors = true) => {
  const move = resolveDrop(groups, activeId, target, appAnchors)
  return move && { id: move.row.id, folderId: move.folderId, afterId: move.afterId, localAfterId: move.localAfterId }
}
const shape = (tree: SidebarGroup[]) => tree.map((g) => [g.folder.id, g.rows.map((r) => r.id)])

describe('resolveDrop', () => {
  it('resolves before and after a row', () => {
    expect(drop('acc-1', after('app-1'))).toEqual({ id: 'acc-1', folderId: 'f1', afterId: 'app-1', localAfterId: null })
    expect(drop('acc-2', before('app-1'))).toEqual({ id: 'acc-2', folderId: 'f1', afterId: 'acc-1', localAfterId: 'acc-1' })
    expect(drop('acc-1', after('acc-2'))).toEqual({ id: 'acc-1', folderId: 'f1', afterId: 'acc-2', localAfterId: 'acc-2' })
  })

  it('before the first row is the front', () => {
    expect(drop('acc-2', before('acc-1'))).toEqual({ id: 'acc-2', folderId: 'f1', afterId: null, localAfterId: null })
  })

  it('resolves into another folder; the local anchor is the nearest account above there', () => {
    expect(drop('acc-1', after('app-2'))).toEqual({ id: 'acc-1', folderId: 'f2', afterId: 'app-2', localAfterId: null })
    expect(drop('acc-3', after('app-1'))).toEqual({ id: 'acc-3', folderId: 'f1', afterId: 'app-1', localAfterId: 'acc-1' })
  })

  it('a folder means its end, an empty one its front', () => {
    expect(drop('acc-1', into('f2'))).toEqual({ id: 'acc-1', folderId: 'f2', afterId: 'acc-3', localAfterId: 'acc-3' })
    expect(drop('acc-1', into('f1'))).toEqual({ id: 'acc-1', folderId: 'f1', afterId: 'acc-2', localAfterId: 'acc-2' })
    expect(drop('acc-1', into('f3'))).toEqual({ id: 'acc-1', folderId: 'f3', afterId: null, localAfterId: null })
  })

  it('the own slot changes nothing', () => {
    expect(drop('app-1', after('app-1'))).toBeNull()
    expect(drop('app-1', after('acc-1'))).toBeNull()
    expect(drop('app-1', before('acc-2'))).toBeNull()
    expect(drop('acc-2', into('f1'))).toBeNull()
  })

  it('a synthetic group takes no drops, but its rows can leave it', () => {
    expect(drop('app-1', after('app-9'))).toBeNull()
    expect(drop('app-1', into(LOOSE_APPS_ID))).toBeNull()
    expect(drop('app-9', before('acc-1'))).toEqual({ id: 'app-9', folderId: 'f1', afterId: null, localAfterId: null })
  })

  it('an unknown row or target is no drop', () => {
    expect(drop('gone', into('f2'))).toBeNull()
    expect(drop('acc-1', after('gone'))).toBeNull()
    expect(drop('acc-1', into('gone'))).toBeNull()
  })

  it('without app anchors the anchor is the nearest account above', () => {
    expect(drop('acc-3', after('app-1'), false)).toEqual({ id: 'acc-3', folderId: 'f1', afterId: 'acc-1', localAfterId: 'acc-1' })
    expect(drop('acc-2', before('app-1'), false)).toEqual({ id: 'acc-2', folderId: 'f1', afterId: 'acc-1', localAfterId: 'acc-1' })
  })

  it('without app anchors a drop that leaves the row where it is changes nothing', () => {
    // no account stands above the slot after app-1, so the server would put acc-1 back in front
    expect(drop('acc-1', after('app-1'), false)).toBeNull()
    // the same anchor as the visible slot, which is its own
    expect(drop('acc-2', after('app-1'), false)).toBeNull()
  })
})

describe('applyRowMove', () => {
  const moveOf = (activeId: string, target: DropTarget, tree = groups) => resolveDrop(tree, activeId, target, true)!

  it('shows the row at its new place', () => {
    expect(shape(applyRowMove(groups, moveOf('acc-1', after('app-2'))))).toEqual([['f1', ['app-1', 'acc-2']], ['f2', ['app-2', 'acc-1', 'acc-3']], ['f3', []], [LOOSE_APPS_ID, ['app-9']]])
    expect(shape(applyRowMove(groups, moveOf('acc-2', before('acc-1'))))[0]).toEqual(['f1', ['acc-2', 'acc-1', 'app-1']])
  })

  it('a trailing group left empty goes', () => {
    expect(shape(applyRowMove(groups, moveOf('app-9', into('f3'))))).toEqual([['f1', ['acc-1', 'app-1', 'acc-2']], ['f2', ['app-2', 'acc-3']], ['f3', ['app-9']]])
  })

  it('leaves a tree that already shows the move as it is', () => {
    const move = moveOf('acc-1', after('app-2'))
    const moved = applyRowMove(groups, move)
    expect(shape(applyRowMove(moved, move))).toEqual(shape(moved))
  })

  it('shows the row as the tree has it now, not as it was lifted', () => {
    const move = moveOf('acc-1', into('f2'))
    const paid = groups.map((g) => ({ ...g, rows: g.rows.map((r): SidebarRow => (r.kind === 'account' && r.id === 'acc-1' ? { ...r, account: { ...r.account, balance: '7' } } : r)) }))
    expect(applyRowMove(paid, move)[1].rows.at(-1)).toMatchObject({ id: 'acc-1', account: { balance: '7' } })
  })

  it('an anchor gone meanwhile appends, as on the server', () => {
    const move = moveOf('acc-1', after('app-2'))
    const without = groups.map((g) => ({ ...g, rows: g.rows.filter((r) => r.id !== 'app-2') }))
    expect(shape(applyRowMove(without, move))[1]).toEqual(['f2', ['acc-3', 'acc-1']])
  })

  it('never loses or revives a row: a folder or row gone meanwhile leaves the tree alone', () => {
    const move = moveOf('acc-1', into('f2'))
    const noFolder = groups.filter((g) => g.folder.id !== 'f2')
    expect(applyRowMove(noFolder, move)).toBe(noFolder)
    const noRow = groups.map((g) => ({ ...g, rows: g.rows.filter((r) => r.id !== 'acc-1') }))
    expect(applyRowMove(noRow, move)).toBe(noRow)
  })
})
