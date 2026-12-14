import type { KeyboardEvent } from 'react'

// On a phone the row itself opens the sheet, so it must be reachable without a
// pointer. Keys pressed on a control inside the row (grip, switch) are theirs.
export function rowSheetTrigger(label: string, open: () => void) {
  return {
    role: 'button' as const,
    tabIndex: 0,
    'aria-label': label,
    'aria-haspopup': 'dialog' as const,
    onKeyDown: (e: KeyboardEvent<HTMLElement>) => {
      if (e.target !== e.currentTarget) return
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault()
        open()
      }
    },
  }
}
