import type { Active, ClientRect, DroppableContainer } from '@dnd-kit/core'
import { LOOSE_APPS_ID, type SidebarGroup, type SidebarRow } from '@/features/sidebar/sidebarTree'
import { accountRow, appRow, folderRow } from '@/test/sidebarRows'
import { bucketsFromTree, moveRowInBuckets, rowCollisions, rowMoveFrom, stepRowInBuckets } from './accountOrdering'
import type { FolderBucket } from './accountOrdering'

const account = (id: string): SidebarRow => ({ kind: 'account', id, account: accountRow({ id }) })
const app = (id: string): SidebarRow => ({ kind: 'app', id, app: appRow({ id }) })
const group = (id: string, rows: SidebarRow[], synthetic = false): SidebarGroup => ({ folder: folderRow({ id }), rows, total: null, currency: null, synthetic })

const a1 = account('a1')
const a2 = account('a2')
const a3 = account('a3')
const p1 = app('p1')
const loose = app('loose')
const groups = [group('f1', [a1, p1, a2]), group('f2', [a3]), group('f3', []), group(LOOSE_APPS_ID, [loose], true)]
const buckets = bucketsFromTree(groups)
const rowIds = (moved: FolderBucket[]) => moved.map((b) => b.rowIds)

it('buckets hold the rows of both kinds, as the tree has them', () => {
  expect(buckets).toEqual([
    { folderId: 'f1', rowIds: ['a1', 'p1', 'a2'] },
    { folderId: 'f2', rowIds: ['a3'] },
    { folderId: 'f3', rowIds: [] },
    { folderId: LOOSE_APPS_ID, rowIds: ['loose'] },
  ])
})

it('moves within a folder; an app is the anchor of an account', () => {
  const moved = moveRowInBuckets(buckets, 'a1', 'p1')
  expect(rowIds(moved)[0]).toEqual(['p1', 'a1', 'a2'])
  expect(rowMoveFrom(groups, moved, 'a1', true)).toEqual({ row: a1, folderId: 'f1', afterId: 'p1', localAfterId: null })
})

it('moves across folders onto another row', () => {
  const moved = moveRowInBuckets(buckets, 'p1', 'a3')
  expect(rowIds(moved).slice(0, 2)).toEqual([['a1', 'a2'], ['p1', 'a3']])
  expect(rowMoveFrom(groups, moved, 'p1', true)).toEqual({ row: p1, folderId: 'f2', afterId: null, localAfterId: null })
})

it('the local anchor is the nearest account above, past any app', () => {
  const moved = [{ folderId: 'f1', rowIds: ['a1', 'p1', 'a3', 'a2'] }, { folderId: 'f2', rowIds: [] }]
  expect(rowMoveFrom(groups, moved, 'a3', true)).toEqual({ row: a3, folderId: 'f1', afterId: 'p1', localAfterId: 'a1' })
  expect(rowMoveFrom(groups, moved, 'a3', false)).toEqual({ row: a3, folderId: 'f1', afterId: 'a1', localAfterId: 'a1' })
})

it('drops into an empty folder via the container id, also out of a trailing group', () => {
  const moved = moveRowInBuckets(buckets, 'loose', 'folder:f3')
  expect(rowIds(moved).slice(2)).toEqual([['loose'], []])
  expect(rowMoveFrom(groups, moved, 'loose', true)).toEqual({ row: loose, folderId: 'f3', afterId: null, localAfterId: null })
})

it('drops onto a bare folder id (the folder sortable is a droppable too)', () => {
  expect(rowIds(moveRowInBuckets(buckets, 'a1', 'f2')).slice(0, 2)).toEqual([['p1', 'a2'], ['a3', 'a1']])
})

it('the apps group takes an app of a folder at its end, no account and none of its own', () => {
  const moved = moveRowInBuckets(buckets, 'p1', `folder:${LOOSE_APPS_ID}`)
  expect(rowIds(moved)).toEqual([['a1', 'a2'], ['a3'], [], ['loose', 'p1']])
  expect(rowMoveFrom(groups, moved, 'p1', true)).toEqual({ row: p1, folderId: LOOSE_APPS_ID, afterId: 'loose', localAfterId: null })
  expect(rowMoveFrom(groups, moveRowInBuckets(buckets, 'a1', 'loose'), 'a1', true)).toBeNull()
  const two = [...groups.slice(0, 3), group(LOOSE_APPS_ID, [loose, app('loose-2')], true)]
  expect(rowMoveFrom(two, moveRowInBuckets(bucketsFromTree(two), 'loose', `folder:${LOOSE_APPS_ID}`), 'loose', true)).toBeNull()
})

it('a row that lands where it was makes no move, app anchors or not', () => {
  for (const id of ['a1', 'p1', 'a2', 'a3']) {
    expect(rowMoveFrom(groups, buckets, id, true)).toBeNull()
  }
  // above or below the app, the account stays below a1
  const swapped = [{ folderId: 'f1', rowIds: ['p1', 'a1', 'a2'] }]
  expect(rowMoveFrom(groups, swapped, 'a1', false)).toBeNull()
  expect(rowMoveFrom(groups, swapped, 'a1', true)).not.toBeNull()
})

it('rows and folders gone from the lists during the drag are no row, anchor or target', () => {
  expect(rowMoveFrom(groups, buckets, 'ghost', true)).toBeNull()
  expect(rowMoveFrom(groups, [{ folderId: 'f2', rowIds: ['ghost', 'a1', 'a3'] }], 'a1', true)).toMatchObject({ folderId: 'f2', afterId: null })
  expect(rowMoveFrom(groups, [{ folderId: 'gone', rowIds: ['a1'] }], 'a1', true)).toBeNull()
})

describe('stepRowInBuckets', () => {
  const folders = new Set(['f1', 'f2', 'f3'])
  const step = (from: FolderBucket[], id: string, by: -1 | 1, closed: string[] = []) =>
    stepRowInBuckets(from, id, by, (b) => folders.has(b.folderId) && (b.rowIds.length === 0 || !closed.includes(b.folderId)))

  it('takes every place once on the way down, and the same ones back up', () => {
    const places = [
      [['a1', 'p1', 'a2'], ['a3'], [], ['loose']],
      [['p1', 'a1', 'a2'], ['a3'], [], ['loose']],
      [['p1', 'a2', 'a1'], ['a3'], [], ['loose']],
      [['p1', 'a2'], ['a1', 'a3'], [], ['loose']],
      [['p1', 'a2'], ['a3', 'a1'], [], ['loose']],
      [['p1', 'a2'], ['a3'], ['a1'], ['loose']],
      // no place below the last folder
      [['p1', 'a2'], ['a3'], ['a1'], ['loose']],
    ]
    let at = buckets
    for (const place of places.slice(1)) {
      at = step(at, 'a1', 1)
      expect(rowIds(at)).toEqual(place)
    }
    for (const place of places.slice(0, 5).reverse()) {
      at = step(at, 'a1', -1)
      expect(rowIds(at)).toEqual(place)
    }
    expect(rowIds(step(at, 'a1', -1))).toEqual(places[0])
  })

  it('goes past a folder that shows no rows', () => {
    expect(rowIds(step(buckets, 'a2', 1, ['f2']))).toEqual([['a1', 'p1'], ['a3'], ['a2'], ['loose']])
  })

  it('the apps group is one place: its end, left by one press up', () => {
    const wide = [...buckets.slice(0, 3), { folderId: LOOSE_APPS_ID, rowIds: ['loose', 'loose-2'] }]
    const into = stepRowInBuckets(wide, 'p1', 1, (b) => b.folderId === LOOSE_APPS_ID)
    expect(rowIds(into)).toEqual([['a1', 'a2'], ['a3'], [], ['loose', 'loose-2', 'p1']])
    expect(rowIds(stepRowInBuckets(into, 'p1', 1, () => true))).toEqual(rowIds(into))
    expect(rowIds(stepRowInBuckets(into, 'p1', -1, () => true))).toEqual([['a1', 'a2'], ['a3'], ['p1'], ['loose', 'loose-2']])
    expect(rowIds(stepRowInBuckets(wide, 'loose-2', -1, () => true))).toEqual([['a1', 'p1', 'a2'], ['a3'], ['loose-2'], ['loose']])
  })

  it('leaves a trailing group for the last folder', () => {
    expect(rowIds(step(buckets, 'loose', -1))).toEqual([['a1', 'p1', 'a2'], ['a3'], ['loose'], []])
    expect(rowIds(step(buckets, 'loose', 1))).toEqual(rowIds(buckets))
  })
})

describe('rowCollisions', () => {
  // Layout of a phone list: folder f1 holds a1, a2; folder f2 holds a3; f3 is
  // empty. Every folder section registers two droppables covering the whole
  // section (its sortable, bare id, and its `folder:` container).
  const rect = (top: number, height: number): ClientRect => ({ top, bottom: top + height, left: 0, right: 300, width: 300, height })
  const layout: Record<string, ClientRect> = {
    f1: rect(0, 100), 'folder:f1': rect(0, 100), a1: rect(30, 30), a2: rect(60, 30),
    f2: rect(110, 70), 'folder:f2': rect(110, 70), a3: rect(140, 30),
    f3: rect(190, 40), 'folder:f3': rect(190, 40),
    'folder:apps': rect(240, 70), p9: rect(270, 30),
  }
  const buckets: FolderBucket[] = [
    { folderId: 'f1', rowIds: ['a1', 'a2'] },
    { folderId: 'f2', rowIds: ['a3'] },
    { folderId: 'f3', rowIds: [] },
  ]
  const collide = (activeId: string, pointer: { x: number; y: number } | null, current = buckets) =>
    rowCollisions(current)({
      active: { id: activeId } as Active,
      collisionRect: rect((pointer?.y ?? layout[activeId].top) - 15, 30),
      droppableRects: new Map(Object.entries(layout)),
      droppableContainers: Object.keys(layout).map((id) => ({ id }) as DroppableContainer),
      pointerCoordinates: pointer,
    }).map((c) => c.id)

  it('picks the other account row under the pointer, not the folder sections around it', () => {
    expect(collide('a1', { x: 10, y: 150 })).toEqual(['a3'])
  })

  it('never reports a folder that still holds other accounts, so a drop cannot flip to "end of folder"', () => {
    // pointer on f2's header: neither the bare folder nor its container is a target
    expect(collide('a1', { x: 10, y: 120 })).toEqual([])
    // pointer on the dragged row's own slot: stay put
    expect(collide('a1', { x: 10, y: 40 })).toEqual([])
  })

  it('still targets an empty folder through its container', () => {
    expect(collide('a1', { x: 10, y: 210 })).toEqual(['folder:f3'])
  })

  it('treats a folder holding only the dragged account as empty', () => {
    expect(collide('a3', { x: 10, y: 120 })).toEqual(['folder:f2'])
  })

  it('has no target without a pointer: keys step the row themselves', () => {
    expect(collide('a1', null)).toEqual([])
  })

  it('a group left out takes no drops', () => {
    expect(collide('a1', { x: 10, y: 150 }, [buckets[0], buckets[2]])).toEqual([])
    expect(collide('a1', { x: 10, y: 250 })).toEqual([])
    expect(collide('a1', { x: 10, y: 285 })).toEqual([])
  })

  it('the apps group is a target as a whole, also over its rows and the held one there', () => {
    const withApps = [...buckets, { folderId: LOOSE_APPS_ID, rowIds: ['p9'] }]
    for (const y of [250, 285]) {
      expect(collide('a1', { x: 10, y }, withApps)).toEqual(['folder:apps'])
      expect(collide('p9', { x: 10, y }, withApps)).toEqual(['folder:apps'])
    }
  })
})
