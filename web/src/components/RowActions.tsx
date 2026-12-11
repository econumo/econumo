import { useRef } from 'react'
import { MoreVertical } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'

// A row's actions in the settings lists: a 3-dots menu on desktop, a sheet
// opened by tapping the row on a phone.
export interface RowAction {
  label: string
  destructive?: boolean
  disabled?: boolean
  /** tooltip, e.g. why a disabled action is unavailable */
  title?: string
  onSelect: () => void
}

export function RowActionsMenu({ label, open, onOpenChange, actions }: {
  label: string
  open: boolean
  onOpenChange: (open: boolean) => void
  actions: RowAction[]
}) {
  return (
    <DropdownMenu open={open} onOpenChange={onOpenChange}>
      <DropdownMenuTrigger asChild>
        <Button type="button" variant="ghost" size="icon" aria-label={label} onClick={(e) => e.stopPropagation()}>
          <MoreVertical className="size-4" />
        </Button>
      </DropdownMenuTrigger>
      {/* portaled content still bubbles React clicks to the row — don't reopen the menu */}
      <DropdownMenuContent align="end" onClick={(e) => e.stopPropagation()}>
        {actions.map((action) => (
          <DropdownMenuItem
            key={action.label}
            variant={action.destructive ? 'destructive' : undefined}
            disabled={action.disabled}
            title={action.title}
            onSelect={action.onSelect}
          >
            {action.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// Open while `actions` is set. The last row's title and actions stay through
// the closing animation, so the sheet does not empty as it slides away.
export function RowActionsSheet({ title, actions, onClose }: { title: string; actions: RowAction[] | null; onClose: () => void }) {
  const last = useRef<{ title: string; actions: RowAction[] }>({ title, actions: [] })
  if (actions !== null) {
    last.current = { title, actions }
  }
  return (
    <ResponsiveDialog open={actions !== null} onOpenChange={(open) => !open && onClose()} title={last.current.title}>
      <div className="flex flex-col gap-2 [&_button]:h-11">
        {last.current.actions.map((action) => (
          <Button
            key={action.label}
            type="button"
            variant="outline"
            disabled={action.disabled}
            title={action.title}
            className={action.destructive ? 'text-destructive hover:text-destructive' : undefined}
            onClick={() => {
              action.onSelect()
              onClose()
            }}
          >
            {action.label}
          </Button>
        ))}
      </div>
    </ResponsiveDialog>
  )
}
