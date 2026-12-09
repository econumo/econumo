import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { pasteAmount } from '@/lib/numberFormat/pasteAmount'
import { limitAmountFromInput } from './limitAmount'
import { UpcomingPaymentsPanel, type UpcomingQuery } from './UpcomingPaymentsPanel'

export type CellMove = 'down' | 'right' | 'left' | 'up' | 'none'

const MOVES: Record<string, CellMove> = { Enter: 'down', ArrowDown: 'down', ArrowUp: 'up', Tab: 'right' }

/** The Plan grid's in-cell editor: it sits in the cell and keeps the grid's keys. */
export function PlanCellInput({
  initial,
  label,
  onCommit,
  onCancel,
  upcoming = null,
  labels = [],
}: {
  initial: string
  label: string
  /** currency labels pasted text may carry */
  labels?: string[]
  /** called only with a valid value; the grid decides whether it changed */
  onCommit: (raw: string, move: CellMove) => void
  onCancel: () => void
  /** set only for a cell that can have money still to come, so other cells fetch nothing */
  upcoming?: UpcomingQuery | null
}) {
  const { t } = useTranslation()
  const recipe = useNumberRecipe()
  const [value, setValue] = useState(initial)
  const [invalid, setInvalid] = useState(false)
  const ref = useRef<HTMLInputElement | null>(null)
  // closing by key already committed or cancelled; the blur that follows must not commit again
  const closed = useRef(false)

  useEffect(() => {
    const el = ref.current
    if (el) {
      el.focus()
      el.setSelectionRange(el.value.length, el.value.length)
    }
  }, [])

  const tryCommit = (move: CellMove): boolean => {
    if (!limitAmountFromInput(value).ok) {
      setInvalid(true)
      return false
    }
    closed.current = true
    onCommit(value, move)
    return true
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    // the grid's own keys (arrows, Enter, Delete, Shift+F2) must not act on the cell underneath
    e.stopPropagation()
    // an IME's Enter/Escape confirms or cancels the composition, not the cell
    if (e.nativeEvent.isComposing) {
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      closed.current = true
      onCancel()
      return
    }
    const move = e.key === 'Tab' && e.shiftKey ? 'left' : MOVES[e.key]
    if (move) {
      e.preventDefault()
      tryCommit(move)
    }
  }

  return (
    <span className="relative block w-full">
      <input
        ref={ref}
        type="text"
        inputMode="decimal"
        autoComplete="off"
        aria-label={label}
        aria-invalid={invalid}
        value={value}
        onChange={(e) => {
          setValue(e.target.value)
          setInvalid(false)
        }}
        onKeyDown={onKeyDown}
        onPaste={(e) =>
          pasteAmount(e, recipe, { allowFormula: true, labels }, (next) => {
            setValue(next)
            setInvalid(false)
          })
        }
        onBlur={() => {
          // switching windows or tabs is not leaving the cell: the browser hands focus
          // back here on return, so a half-typed value stays open rather than written
          if (!document.hasFocus()) {
            return
          }
          // a click elsewhere commits; an invalid value there is dropped rather than
          // leaving an editor open in a cell the user has already left
          if (!closed.current && !tryCommit('none')) {
            closed.current = true
            onCancel()
          }
        }}
        // no box of its own: the cell's selection ring is the editor's only frame, and
        // with no padding the typed figure sits exactly where the read-only plan did
        className="w-full bg-transparent p-0 text-right text-[15px] tabular-nums outline-none"
      />
      {upcoming && !invalid ? (
        // a press here must not blur the input (which commits) or reach the cell; placed and
        // framed like the multi-cell sum hint: 4px under the cell's frame, flush with its right edge
        <div
          className="absolute top-full -right-2 z-30 mt-2.5 w-64 rounded-md border bg-popover px-2.5 py-1.5 text-left text-popover-foreground shadow-md empty:hidden"
          onMouseDown={(e) => e.preventDefault()}
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => e.stopPropagation()}
          onDoubleClick={(e) => e.stopPropagation()}
        >
          <UpcomingPaymentsPanel
            query={upcoming}
            onUse={(amount) => {
              setValue(amount)
              ref.current?.focus()
            }}
          />
        </div>
      ) : null}
      {invalid ? (
        <span role="alert" className="absolute top-full right-0 z-30 mt-0.5 whitespace-nowrap rounded bg-background px-1 text-xs text-expense shadow">
          {t('common.validation.invalid_formula')}
        </span>
      ) : null}
    </span>
  )
}
