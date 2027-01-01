import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { DndContext, DragOverlay, getScrollableAncestors, MouseSensor, TouchSensor, useDraggable, useDroppable, useSensor, useSensors } from '@dnd-kit/core'
import type { Collision, CollisionDetection, DragStartEvent, DraggableSyntheticListeners } from '@dnd-kit/core'
import type { Id } from '@/api/types'
import { HOLD_MS } from '@/features/accounts/HistoryDrag'
import { AppsLiveContext } from '@/features/apps/appsLive'
import { centerRowOnPointer, snapRowToPointer } from '@/lib/dnd'
import { type DropTarget, resolveDrop, type RowMove } from './sidebarDrop'
import type { SidebarGroup, SidebarRow } from './sidebarTree'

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

/** What the pointer means: the half of the nearest row, or the folder's end anywhere else in it. */
export function targetAt(rects: GroupRects[], pointer: Point, layout: SidebarLayout): DropTarget | null {
  const group = rects.find((g) => distance(g.box, pointer) === 0)
  if (!group || group.synthetic) {
    return null
  }
  const { rows, folderId } = group
  const last = rows.at(-1)
  const pastLast = last && (pointer.y > last.box.bottom || (layout === 'grid' && pointer.y >= last.box.top && pointer.x > last.box.right))
  if (!last || pastLast || pointer.y < rows[0].box.top) {
    return { kind: 'folder', folderId }
  }
  const { id, box } = rows.reduce((best, row) => (distance(row.box, pointer) < distance(best.box, pointer) ? row : best))
  const before = layout === 'grid' ? pointer.x < (box.left + box.right) / 2 : pointer.y < (box.top + box.bottom) / 2
  return { kind: 'row', id, side: before ? 'before' : 'after' }
}

type Mark = { kind: 'line'; id: Id; side: 'before' | 'after' } | { kind: 'folder'; id: Id }

// The line stands at the pointer's own half, unless the row lands elsewhere: without app anchors
// an account goes right below the account above it.
function markOf(groups: SidebarGroup[], target: DropTarget, move: RowMove): Mark | null {
  if (target.kind === 'folder') {
    return { kind: 'folder', id: target.folderId }
  }
  const rest = groups.find((g) => g.folder.id === move.folderId)?.rows.filter((r) => r.id !== move.row.id) ?? []
  const above = target.side === 'after' ? target.id : (rest[rest.findIndex((r) => r.id === target.id) - 1]?.id ?? null)
  if (above === move.afterId) {
    return { kind: 'line', id: target.id, side: target.side }
  }
  return move.afterId === null ? { kind: 'line', id: rest[0].id, side: 'before' } : { kind: 'line', id: move.afterId, side: 'after' }
}

function sameTarget(a: DropTarget | null, b: DropTarget | null): boolean {
  if (a?.kind === 'row' && b?.kind === 'row') {
    return a.id === b.id && a.side === b.side
  }
  return a?.kind === 'folder' && b?.kind === 'folder' ? a.folderId === b.folderId : a === b
}

const folderDropId = (id: Id) => `folder:${id}`

function targetOf(collisions: Collision[] | null): DropTarget | null {
  return (collisions?.[0]?.data as { target: DropTarget } | undefined)?.target ?? null
}

interface SidebarDragState {
  liftable: ReadonlySet<Id>
  liftedId: Id | null
  mark: Mark | null
  justDragged: () => boolean
}

const SidebarDragContext = createContext<SidebarDragState>({ liftable: new Set(), liftedId: null, mark: null, justDragged: () => false })

const LONG_PRESS = { activationConstraint: { delay: HOLD_MS, tolerance: 8 } }

// A screen reader moves rows in Settings, so here it hears of no drag.
const silent = () => undefined
const ACCESSIBILITY = { announcements: { onDragStart: silent, onDragOver: silent, onDragEnd: silent, onDragCancel: silent } }

/**
 * Lifts a row of the sidebar by a long press and tells where it would land. Rows stay where they
 * are during a drag: one that changed folder would remount, and a touch drag ends with the element
 * it began on. Goes inside AppsLiveContext: only then may an app be an anchor or show its dot in
 * the copy.
 */
export function SidebarDragProvider({ groups, layout, canLift, onMove, renderOverlay, children }: {
  groups: SidebarGroup[]
  layout: SidebarLayout
  canLift: (row: SidebarRow) => boolean
  onMove: (move: RowMove) => void
  renderOverlay: (row: SidebarRow) => ReactNode
  children: ReactNode
}) {
  const appAnchors = useContext(AppsLiveContext)
  const sensors = useSensors(useSensor(TouchSensor, LONG_PRESS), useSensor(MouseSensor, LONG_PRESS))
  const [liftedId, setLiftedId] = useState<Id | null>(null)
  const [target, setTarget] = useState<DropTarget | null>(null)
  const scroller = useRef<Element | null>(null)
  const autoScroll = useMemo(() => ({ canScroll: (element: Element) => element === scroller.current }), [])

  // The click may come long after the drag (Escape, then letting go), so the next press ends the
  // wait, not a timer.
  const dragged = useRef(false)
  const justDragged = useCallback(() => dragged.current, [])
  useEffect(() => {
    const onPress = () => {
      dragged.current = false
    }
    window.addEventListener('pointerdown', onPress, true)
    window.addEventListener('keydown', onPress, true)
    return () => {
      window.removeEventListener('pointerdown', onPress, true)
      window.removeEventListener('keydown', onPress, true)
    }
  }, [])

  const rowOf = (id: Id | null) => groups.flatMap((g) => g.rows).find((r) => r.id === id)
  const lifted = rowOf(liftedId)
  const moveTo = (to: DropTarget | null) => (lifted && to ? resolveDrop(groups, lifted.id, to, appAnchors) : null)

  const collisionDetection: CollisionDetection = ({ pointerCoordinates, droppableContainers }) => {
    if (!pointerCoordinates) {
      return []
    }
    const nodes = new Map(droppableContainers.map((c) => [c.id, c.node.current]))
    const rects = groups.flatMap((g): GroupRects[] => {
      const node = nodes.get(folderDropId(g.folder.id))
      const rows = g.rows.flatMap((r) => {
        const row = nodes.get(r.id)
        return row ? [{ id: r.id, box: row.getBoundingClientRect() }] : []
      })
      return node ? [{ folderId: g.folder.id, synthetic: g.synthetic, box: node.getBoundingClientRect(), rows }] : []
    })
    // Rows scrolled out of sight lie under the bars above and below the list: a pointer there
    // means the nearest row in view.
    const view = scroller.current?.getBoundingClientRect()
    const y = view ? Math.min(Math.max(pointerCoordinates.y, view.top), view.bottom) : pointerCoordinates.y
    const found = targetAt(rects, { x: pointerCoordinates.x, y }, layout)
    return found ? [{ id: found.kind === 'row' ? found.id : folderDropId(found.folderId), data: { target: found } }] : []
  }

  const onDragStart = ({ active, activatorEvent }: DragStartEvent) => {
    const row = rowOf(String(active.id))
    if (row && canLift(row)) {
      scroller.current = getScrollableAncestors(activatorEvent.target as Element).find((e) => e !== document.scrollingElement) ?? null
      setLiftedId(row.id)
      navigator.vibrate?.(10)
    }
  }
  const follow = ({ collisions }: { collisions: Collision[] | null }) => {
    const next = targetOf(collisions)
    setTarget((prev) => (sameTarget(prev, next) ? prev : next))
  }
  const finish = () => {
    setLiftedId(null)
    setTarget(null)
    dragged.current = true
  }
  const onDragEnd = ({ collisions }: { collisions: Collision[] | null }) => {
    const move = moveTo(targetOf(collisions))
    finish()
    // the connection may have gone since the lift
    if (move && canLift(move.row)) {
      onMove(move)
    }
  }

  const landing = moveTo(target)
  const mark = target && landing ? markOf(groups, target, landing) : null
  const state: SidebarDragState = {
    liftable: new Set(groups.flatMap((g) => g.rows).filter(canLift).map((r) => r.id)),
    liftedId,
    mark,
    justDragged,
  }

  return (
    <SidebarDragContext value={state}>
      <DndContext
        sensors={sensors}
        collisionDetection={collisionDetection}
        autoScroll={autoScroll}
        accessibility={ACCESSIBILITY}
        onDragStart={onDragStart}
        onDragMove={follow}
        onDragOver={follow}
        onDragEnd={onDragEnd}
        onDragCancel={finish}
      >
        {children}
        {/* over an open app's frame the page would get no mouse events, the release among them */}
        {lifted ? <div aria-hidden="true" className="fixed inset-0 z-50 cursor-grabbing" /> : null}
        <DragOverlay dropAnimation={null} modifiers={[layout === 'grid' ? centerRowOnPointer : snapRowToPointer]}>
          {lifted ? (
            <div aria-hidden="true" inert className={`bg-sidebar shadow-lg ring-1 ring-border ${layout === 'grid' ? 'rounded-2xl' : 'rounded-lg'}`}>
              {renderOverlay(lifted)}
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>
    </SidebarDragContext>
  )
}

/** One row: `listeners` is undefined while it cannot be lifted, `line` the side where the held row would land. */
export function useSidebarRow(id: Id): {
  ref: (element: HTMLElement | null) => void
  listeners: DraggableSyntheticListeners
  lifted: boolean
  line: 'before' | 'after' | null
  /** whether the click now under way ends a drag */
  justDragged: () => boolean
} {
  const { liftable, liftedId, mark, justDragged } = useContext(SidebarDragContext)
  const { listeners, setNodeRef: setDraggable } = useDraggable({ id, disabled: !liftable.has(id) })
  const { setNodeRef: setDroppable } = useDroppable({ id })
  const ref = useCallback((element: HTMLElement | null) => {
    setDraggable(element)
    setDroppable(element)
  }, [setDraggable, setDroppable])
  return { ref, listeners, lifted: liftedId === id, line: mark?.kind === 'line' && mark.id === id ? mark.side : null, justDragged }
}

/** A whole folder, header and rows; `lit` while the held row would land at its end. */
export function useSidebarFolder(id: Id): { ref: (element: HTMLElement | null) => void; lit: boolean } {
  const { mark } = useContext(SidebarDragContext)
  const { setNodeRef: ref } = useDroppable({ id: folderDropId(id) })
  return { ref, lit: mark?.kind === 'folder' && mark.id === id }
}
