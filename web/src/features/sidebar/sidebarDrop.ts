import type { Id } from '@/api/types'
import { type SidebarGroup, type SidebarRow, takesRow } from './sidebarTree'

export type DropTarget =
  | { kind: 'row'; id: Id; side: 'before' | 'after' }
  /** the folder's end; pastLast: pointed at by the space after its last row, not by its header */
  | { kind: 'folder'; folderId: Id; pastLast?: true }

export interface RowMove {
  row: SidebarRow
  /** LOOSE_APPS_ID = out of every folder, back to the apps group */
  folderId: Id
  /** the row it lands after; null = the folder's first. The server is told the same, but none for the apps group */
  afterId: Id | null
  /** the nearest account above it in the folder: an app's id means nothing in the cached account list */
  localAfterId: Id | null
}

export function slotAfter(rows: SidebarRow[], afterId: Id | null): number {
  if (afterId === null) {
    return 0
  }
  const at = rows.findIndex((r) => r.id === afterId)
  // the server appends after an anchor that is gone
  return at === -1 ? rows.length : at + 1
}

/**
 * The move of a folder's app back to the apps group. That group has an order of its own, so there
 * is one place in it, last until the lists are fetched again. Null for a row that is there already.
 */
export function moveToGroup(group: SidebarGroup, row: SidebarRow): RowMove | null {
  if (group.rows.some((r) => r.id === row.id)) {
    return null
  }
  return { row, folderId: group.folder.id, afterId: group.rows.at(-1)?.id ?? null, localAfterId: null }
}

/** null: nothing changes, or the target does not take the row. With appAnchors false afterId is the nearest account above. */
export function resolveDrop(groups: SidebarGroup[], activeId: Id, target: DropTarget, appAnchors: boolean): RowMove | null {
  const source = groups.find((g) => g.rows.some((r) => r.id === activeId))
  const row = source?.rows.find((r) => r.id === activeId)
  const into = groups.find((g) => (target.kind === 'folder' ? g.folder.id === target.folderId : g.rows.some((r) => r.id === target.id)))
  if (!source || !row || !into || !takesRow(into, row) || (target.kind === 'row' && target.id === activeId)) {
    return null
  }
  if (into.synthetic) {
    return moveToGroup(into, row)
  }

  const rest = into.rows.filter((r) => r.id !== activeId)
  const slot = target.kind === 'folder' ? rest.length : rest.findIndex((r) => r.id === target.id) + (target.side === 'after' ? 1 : 0)
  const localAfterId = rest.slice(0, slot).findLast((r) => r.kind === 'account')?.id ?? null
  const afterId = appAnchors ? (rest[slot - 1]?.id ?? null) : localAfterId

  // Without app anchors the row may land above the slot it was dropped on, back on its own.
  const own = into === source ? source.rows.indexOf(row) : -1
  if (slot === own || slotAfter(rest, afterId) === own) {
    return null
  }
  return { row, folderId: into.folder.id, afterId, localAfterId }
}

/**
 * The tree with the row at its new place. Applied over lists that change while the move is under
 * way, so the row is taken as the tree has it now, and a row or folder gone meanwhile leaves the
 * tree as it is.
 */
export function applyRowMove(groups: SidebarGroup[], move: RowMove): SidebarGroup[] {
  const row = groups.flatMap((g) => g.rows).find((r) => r.id === move.row.id)
  if (!row || !groups.some((g) => g.folder.id === move.folderId)) {
    return groups
  }
  return groups
    .map((g) => {
      const rows = g.rows.filter((r) => r.id !== row.id)
      if (g.folder.id === move.folderId) {
        rows.splice(slotAfter(rows, move.afterId), 0, row)
      }
      return { ...g, rows }
    })
    .filter((g) => !g.synthetic || g.rows.length > 0)
}
