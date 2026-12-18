import { onlineManager, type QueryClient } from '@tanstack/react-query'
import { authorityTick } from './appKeys'

// A leaf under connectivity.ts and listAnswer.ts, which both need the drop serial
// and the mounted views without importing each other.

let serial = 0
let droppedAt = 0
const dropListeners = new Set<() => void>()

export function dropSerial(): number {
  return serial
}

export function lastDropTick(): number {
  return droppedAt
}

export function moveDrop(): void {
  serial += 1
  droppedAt = authorityTick()
  for (const fn of [...dropListeners]) {
    try {
      fn()
    } catch {
      // a listener's failure does not undo the drop
    }
  }
}

export function onDrop(fn: () => void): () => void {
  dropListeners.add(fn)
  return () => {
    dropListeners.delete(fn)
  }
}

onlineManager.subscribe((online) => {
  if (!online) {
    moveDrop()
  }
})
// loaded while already offline: that drop happened before anyone could hear it
if (!onlineManager.isOnline()) {
  moveDrop()
}

const mounted = new WeakMap<QueryClient, Map<string, number>>()

export function mountedAppViews(client: QueryClient): ReadonlySet<string> {
  return new Set(mounted.get(client)?.keys() ?? [])
}

export function mountAppView(client: QueryClient, appId: string): () => void {
  const views = mounted.get(client) ?? new Map<string, number>()
  mounted.set(client, views)
  views.set(appId, (views.get(appId) ?? 0) + 1)
  return () => {
    const left = (views.get(appId) ?? 1) - 1
    if (left <= 0) {
      views.delete(appId)
    } else {
      views.set(appId, left)
    }
  }
}
