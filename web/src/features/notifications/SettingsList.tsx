import type { ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'

export const listClass = 'flex flex-col divide-y divide-border overflow-hidden rounded-lg bg-econumo-card'
export const rowClass = 'flex min-h-13 items-center justify-between gap-4 px-4 py-3'
export const groupClass = 'px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground'
/** a row's label that takes the whole row's height, so tapping anywhere beside the control works */
export const rowLabelClass = '-my-3 flex min-w-0 flex-1 cursor-pointer items-center self-stretch py-3 text-sm'
/** a full-width action inside a list (Send test, Disconnect) */
export const actionRowClass = `${rowClass} w-full text-left text-sm enabled:active:bg-accent/40 disabled:opacity-50`
export const footClass = 'px-1 pt-1 text-xs text-muted-foreground'

export function RowText({ label, hint, hintId }: { label: ReactNode; hint?: ReactNode; hintId?: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <span className="text-sm">{label}</span>
      {hint ? <span id={hintId} className="text-xs text-muted-foreground">{hint}</span> : null}
    </div>
  )
}

/** a row that opens a sheet: label, an optional status line or trailing value, and a chevron */
export function NavRow({ label, hint, value, onClick, testId }: {
  label: ReactNode
  hint?: ReactNode
  value?: ReactNode
  onClick: () => void
  testId?: string
}) {
  return (
    <button type="button" data-testid={testId} className={`${rowClass} w-full text-left hover:bg-accent/40 active:bg-accent/40`} onClick={onClick}>
      <RowText label={label} hint={hint} />
      <span className="flex shrink-0 items-center gap-1 text-sm text-muted-foreground">
        {value}
        <ChevronRight className="size-4" aria-hidden="true" />
      </span>
    </button>
  )
}
