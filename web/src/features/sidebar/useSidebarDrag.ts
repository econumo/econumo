import { createContext, useCallback, useContext } from 'react'
import { useDraggable, useDroppable } from '@dnd-kit/core'
import type { DraggableSyntheticListeners } from '@dnd-kit/core'
import type { Id } from '@/api/types'
import type { DropTarget } from './sidebarDrop'

export type SidebarLayout = 'list' | 'grid'

interface Box {
  left: number
  top: number
  right: number
  bottom: number
}

interface RowRect {
  id: Id
  box: Box
}

/** Where a group is on the screen: header and rows together, and each row; a folded group has none. */
export interface GroupRects {
  folderId: Id
  synthetic: boolean
  box: Box
  rows: RowRect[]
}

interface Point {
  x: number
  y: number
}

function distance({ left, top, right, bottom }: Box, { x, y }: Point): number {
  return Math.hypot(Math.max(left - x, 0, x - right), Math.max(top - y, 0, y - bottom))
}

/**
 * What the pointer means: the half of the nearest row, or the folder's end anywhere else in it. A
 * group that is no folder has no places among its rows, so all of it means the group.
 */
export function targetAt(rects: GroupRects[], pointer: Point, layout: SidebarLayout): DropTarget | null {
  const group = rects.find((g) => distance(g.box, pointer) === 0)
  if (!group) {
    return null
  }
  if (group.synthetic) {
    return { kind: 'folder', folderId: group.folderId }
  }
  const { rows, folderId } = group
  const last = rows.at(-1)
  const pastLast = last && (pointer.y > last.box.bottom || (layout === 'grid' && pointer.y >= last.box.top && pointer.x > last.box.right))
  if (pastLast) {
    return { kind: 'folder', folderId, pastLast: true }
  }
  if (!last || pointer.y < rows[0].box.top) {
    return { kind: 'folder', folderId }
  }
  const { id, box } = rows.reduce((best, row) => (distance(row.box, pointer) < distance(best.box, pointer) ? row : best))
  const before = layout === 'grid' ? pointer.x < (box.left + box.right) / 2 : pointer.y < (box.top + box.bottom) / 2
  return { kind: 'row', id, side: before ? 'before' : 'after' }
}

/** Where the held row would land: a line at a row, a lit folder header, or both. */
export interface Mark {
  line: { id: Id; side: 'before' | 'after' } | null
  folderId: Id | null
}

export const folderDropId = (id: Id) => `folder:${id}`

export interface SidebarDragState {
  liftable: ReadonlySet<Id>
  liftedId: Id | null
  mark: Mark | null
}

export const SidebarDragContext = createContext<SidebarDragState>({ liftable: new Set(), liftedId: null, mark: null })

/** One row: `listeners` is undefined while it cannot be lifted, `line` the side where the held row would land. */
export function useSidebarRow(id: Id): {
  ref: (element: HTMLElement | null) => void
  listeners: DraggableSyntheticListeners
  lifted: boolean
  line: 'before' | 'after' | null
} {
  const { liftable, liftedId, mark } = useContext(SidebarDragContext)
  const { listeners, setNodeRef: setDraggable } = useDraggable({ id, disabled: !liftable.has(id) })
  const { setNodeRef: setDroppable } = useDroppable({ id })
  const ref = useCallback((element: HTMLElement | null) => {
    setDraggable(element)
    setDroppable(element)
  }, [setDraggable, setDroppable])
  return { ref, listeners, lifted: liftedId === id, line: mark?.line?.id === id ? mark.line.side : null }
}

/** A whole folder, header and rows; `lit` while the held row would land at its end. */
export function useSidebarFolder(id: Id): { ref: (element: HTMLElement | null) => void; lit: boolean } {
  const { mark } = useContext(SidebarDragContext)
  const { setNodeRef: ref } = useDroppable({ id: folderDropId(id) })
  return { ref, lit: mark?.folderId === id }
}
