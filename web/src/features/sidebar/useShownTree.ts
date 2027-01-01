import { useState } from 'react'
import { applyRowMove, type RowMove } from './sidebarDrop'
import type { SidebarGroup } from './sidebarTree'

/**
 * The arrangement of `frozen` with the content of `live`: rows that vanished are left out, and
 * rows and folders that appeared stand after the neighbour they follow in the live tree.
 */
function inArrangement(frozen: SidebarGroup[], live: SidebarGroup[]): SidebarGroup[] {
  const liveGroups = new Map(live.map((g) => [g.folder.id, g]))
  const liveRows = new Map(live.flatMap((g) => g.rows).map((r) => [r.id, r]))
  const placed = new Set(frozen.flatMap((g) => g.rows).map((r) => r.id))
  const shown = frozen.map((g) => ({ ...(liveGroups.get(g.folder.id) ?? g), rows: g.rows.flatMap((r) => liveRows.get(r.id) ?? []) }))

  live.forEach((group, groupAt) => {
    let into = shown.find((g) => g.folder.id === group.folder.id)
    if (!into) {
      // the trailing group a row was just dragged out of is no new one
      if (group.synthetic && group.rows.every((r) => placed.has(r.id))) {
        return
      }
      into = { ...group, rows: [] }
      const before = new Set(live.slice(0, groupAt).map((g) => g.folder.id))
      shown.splice(shown.findLastIndex((g) => before.has(g.folder.id)) + 1, 0, into)
    }
    const { rows } = into
    group.rows.forEach((row, rowAt) => {
      if (!placed.has(row.id)) {
        const above = new Set(group.rows.slice(0, rowAt).map((r) => r.id))
        rows.splice(rows.findLastIndex((r) => above.has(r.id)) + 1, 0, row)
      }
    })
  })
  return shown.filter((g) => !g.synthetic || g.rows.length > 0)
}

/**
 * The tree to show. While a move is pending that is the arrangement of the drop: the server may
 * rewrite other rows' keys, and the live lists, fetched one after the other, would shift rows in
 * between. Takes the tree with its empty and hidden folders, which the move may lead to.
 */
export function useShownTree(live: SidebarGroup[], pending: RowMove | null): SidebarGroup[] {
  const [drop, setDrop] = useState<{ move: RowMove; groups: SidebarGroup[] } | null>(null)
  let current = drop
  if ((drop?.move ?? null) !== pending) {
    current = pending && { move: pending, groups: applyRowMove(live, pending) }
    setDrop(current)
  }
  return current ? inArrangement(current.groups, live) : live
}
