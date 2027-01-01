import { pointerWithin } from '@dnd-kit/core'
import type { CollisionDetection } from '@dnd-kit/core'
import type { Id } from '@/api/types'
import { moveToGroup, type RowMove, slotAfter } from '@/features/sidebar/sidebarDrop'
import { LOOSE_APPS_ID, type SidebarGroup, takesRow } from '@/features/sidebar/sidebarTree'

export interface FolderBucket {
  folderId: Id
  /** accounts and apps */
  rowIds: Id[]
}

export function bucketsFromTree(groups: SidebarGroup[]): FolderBucket[] {
  return groups.map((g) => ({ folderId: g.folder.id, rowIds: g.rows.map((r) => r.id) }))
}

// Move a row within/between folder buckets. `overId` is another row's id,
// a folder container id of the form `folder:<id>` (empty-folder drop), or a bare
// folder id (the folder's own sortable registers a droppable too).
export function moveRowInBuckets(buckets: FolderBucket[], activeId: string, overId: string): FolderBucket[] {
  const next = buckets.map((b) => ({ ...b, rowIds: [...b.rowIds] }))
  const source = next.find((b) => b.rowIds.includes(activeId))
  if (!source) {
    return buckets
  }
  let target: FolderBucket | undefined
  let insertAt: number
  const containerId = overId.startsWith('folder:') ? overId.slice('folder:'.length) : overId
  const container = next.find((b) => b.folderId === containerId)
  if (container) {
    target = container
    insertAt = container.rowIds.length
  } else {
    target = next.find((b) => b.rowIds.includes(overId))
    insertAt = target ? target.rowIds.indexOf(overId) : 0
  }
  if (!target) {
    return buckets
  }
  const fromIndex = source.rowIds.indexOf(activeId)
  source.rowIds.splice(fromIndex, 1)
  if (target === source && fromIndex < insertAt) {
    // row removed before the insertion point shifts it left
    insertAt = Math.min(insertAt, target.rowIds.length)
  }
  target.rowIds.splice(insertAt, 0, activeId)
  return next
}

/**
 * Moves a row one place up or down, the end and the start of two folders being two places. By the
 * order, not by distance on the screen: a key press that picks the nearest row or section can land
 * on the row's own folder and move nothing. `takes` tells which buckets may receive it. The apps
 * group is one place, its end.
 */
export function stepRowInBuckets(buckets: FolderBucket[], id: Id, by: -1 | 1, takes: (bucket: FolderBucket) => boolean): FolderBucket[] {
  const from = buckets.findIndex((b) => b.rowIds.includes(id))
  if (from === -1) {
    return buckets
  }
  const rest = buckets[from].rowIds.filter((r) => r !== id)
  let into = from
  let at = buckets[from].rowIds.indexOf(id) + by
  if (buckets[from].folderId === LOOSE_APPS_ID || !takes(buckets[from]) || at < 0 || at > rest.length) {
    do {
      into += by
    } while (buckets[into] && !takes(buckets[into]))
    if (!buckets[into]) {
      return buckets
    }
    at = by === 1 && buckets[into].folderId !== LOOSE_APPS_ID ? 0 : buckets[into].rowIds.length
  }
  return buckets.map((b, i) => {
    const rowIds = i === from ? rest : b.rowIds
    return i === into ? { ...b, rowIds: [...rowIds.slice(0, at), id, ...rowIds.slice(at)] } : { ...b, rowIds }
  })
}

/**
 * The move that leads to the previewed buckets. Null when the row stays where it was, or stands in
 * a group that does not take it. With appAnchors false afterId is the nearest account above.
 */
export function rowMoveFrom(groups: SidebarGroup[], buckets: FolderBucket[], id: Id, appAnchors: boolean): RowMove | null {
  const rows = new Map(groups.flatMap((g) => g.rows).map((r) => [r.id, r]))
  const row = rows.get(id)
  const bucket = buckets.find((b) => b.rowIds.includes(id))
  const into = groups.find((g) => g.folder.id === bucket?.folderId)
  if (!row || !bucket || !into || !takesRow(into, row)) {
    return null
  }
  if (into.synthetic) {
    return moveToGroup(into, row)
  }
  // a row may have gone from the lists during the drag
  const above = bucket.rowIds.slice(0, bucket.rowIds.indexOf(id)).flatMap((rowId) => rows.get(rowId) ?? [])
  const localAfterId = above.findLast((r) => r.kind === 'account')?.id ?? null
  const afterId = appAnchors ? (above.at(-1)?.id ?? null) : localAfterId
  const own = into.rows.indexOf(row)
  if (own !== -1 && slotAfter(into.rows.filter((r) => r !== row), afterId) === own) {
    return null
  }
  return { row, folderId: into.folder.id, afterId, localAfterId }
}

// Collision detection for a row drag. The live preview moves the dragged
// row on every drag-over, which reflows the list, and the droppables are
// re-measured from that new layout. Under closestCenter a folder section (a
// droppable spanning the whole folder, twice: its sortable and its `folder:`
// container) competes with the rows inside it, so a move could make the
// section the closest target, the "end of folder" move then made the row the
// closest again, and the two alternated without the pointer moving until React
// aborted with "Maximum update depth exceeded". Only another row under the
// pointer or a folder with no other row is a target; anything else
// (a folder header, the dragged row's own slot) is no target, so the preview
// holds still. The apps group is the other way round: always the section, never
// its rows, which holds still as well. `buckets` are those that take the row.
export function rowCollisions(buckets: FolderBucket[]): CollisionDetection {
  const rowIds = new Set(buckets.filter((b) => b.folderId !== LOOSE_APPS_ID).flatMap((b) => b.rowIds))
  return (args) => {
    const activeId = String(args.active.id)
    const isOtherRow = (id: string) => id !== activeId && rowIds.has(id)
    const isWholeTarget = (id: string) => {
      if (!id.startsWith('folder:')) {
        return false
      }
      const bucket = buckets.find((b) => b.folderId === id.slice('folder:'.length))
      return bucket !== undefined && (bucket.folderId === LOOSE_APPS_ID || bucket.rowIds.every((a) => a === activeId))
    }
    // keyboard drags carry no pointer: stepRowInBuckets moves the row
    if (!args.pointerCoordinates) {
      return []
    }
    const hits = pointerWithin(args)
    const target = hits.find((c) => isOtherRow(String(c.id))) ?? hits.find((c) => isWholeTarget(String(c.id)))
    return target ? [target] : []
  }
}
