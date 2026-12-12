import { GripVertical } from 'lucide-react'
import type { SortableHandleProps } from '@/components/SortableList'

// The row of the settings lists (categories, tags, payees, apps): compact
// screens get a taller touch target.
export function listRowClass(compact: boolean, actionable: boolean): string {
  return `flex items-center rounded-md px-1 ${
    compact ? `gap-3 py-3 ${actionable ? 'active:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring' : ''}` : `gap-2 py-1.5 ${actionable ? 'cursor-pointer hover:bg-accent' : ''}`
  }`
}

// Without a handle the grip keeps its place, greyed, so the rows do not shift
// while reordering is unavailable.
export function DragGrip({ label, handle }: { label: string; handle?: SortableHandleProps }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={handle ? undefined : label}
      disabled={handle === undefined}
      className="cursor-grab touch-none text-muted-foreground disabled:cursor-default disabled:opacity-40"
      onClick={(e) => e.stopPropagation()}
      {...(handle?.attributes ?? {})}
      {...(handle?.listeners ?? {})}
    >
      <GripVertical className="size-4" />
    </button>
  )
}
