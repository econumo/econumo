import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { DndContext, DragOverlay, getScrollableAncestors, MouseSensor, TouchSensor, useSensor, useSensors } from '@dnd-kit/core'
import type { Collision, CollisionDetection, DragStartEvent } from '@dnd-kit/core'
import type { Id } from '@/api/types'
import { HOLD_MS } from '@/features/accounts/HistoryDrag'
import { AppsLiveContext } from '@/features/apps/appsLive'
import { centerRowOnPointer, snapRowToPointer } from '@/lib/dnd'
import { type DropTarget, resolveDrop, type RowMove } from './sidebarDrop'
import type { SidebarGroup, SidebarRow } from './sidebarTree'
import { folderDropId, type GroupRects, type Mark, SidebarDragContext, type SidebarDragState, type SidebarLayout, targetAt } from './useSidebarDrag'

// The line stands at the pointer's own half, unless the row lands elsewhere: without app anchors
// an account goes right below the account above it. After a folder's last row both marks show, as
// the header of a long folder may be out of view.
function markOf(groups: SidebarGroup[], target: DropTarget, move: RowMove): Mark {
  const folderId = target.kind === 'folder' ? target.folderId : null
  if (target.kind === 'folder' && !target.pastLast) {
    return { line: null, folderId }
  }
  const rest = groups.find((g) => g.folder.id === move.folderId)?.rows.filter((r) => r.id !== move.row.id) ?? []
  if (target.kind === 'row') {
    const above = target.side === 'after' ? target.id : (rest[rest.findIndex((r) => r.id === target.id) - 1]?.id ?? null)
    if (above === move.afterId) {
      return { line: { id: target.id, side: target.side }, folderId }
    }
  }
  return { line: move.afterId === null ? { id: rest[0].id, side: 'before' } : { id: move.afterId, side: 'after' }, folderId }
}

function sameTarget(a: DropTarget | null, b: DropTarget | null): boolean {
  if (a?.kind === 'row' && b?.kind === 'row') {
    return a.id === b.id && a.side === b.side
  }
  return a?.kind === 'folder' && b?.kind === 'folder' ? a.folderId === b.folderId && a.pastLast === b.pastLast : a === b
}

function targetOf(collisions: Collision[] | null): DropTarget | null {
  return (collisions?.[0]?.data as { target: DropTarget } | undefined)?.target ?? null
}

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

  // The click that ends a drag opens nothing. It may come long after the drag (Escape, then
  // letting go), or never, so the next press ends the wait, not a timer. Caught at the window:
  // dnd-kit stops some of these clicks at the document. No key ends the wait, as a held Escape
  // repeats; the clicks of keys and assistive technology have no count and pass.
  const dragged = useRef(false)
  useEffect(() => {
    const onPress = () => {
      dragged.current = false
    }
    const onClick = (event: MouseEvent) => {
      if (dragged.current && event.detail > 0) {
        dragged.current = false
        event.stopPropagation()
      }
    }
    window.addEventListener('pointerdown', onPress, true)
    window.addEventListener('click', onClick, true)
    return () => {
      window.removeEventListener('pointerdown', onPress, true)
      window.removeEventListener('click', onClick, true)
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
        {/* over an open app's frame the page would get no mouse events, the release among them;
            by the id, as the row may vanish from the lists while it is held */}
        {liftedId !== null ? <div aria-hidden="true" data-testid="drag-layer" className="fixed inset-0 z-50 cursor-grabbing" /> : null}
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
