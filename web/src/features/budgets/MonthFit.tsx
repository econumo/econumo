import { useCallback, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { useFitLevel } from '@/hooks/useFitLevel'
import { CELL_FIT_LEVELS, CellFitContext, useColumnWidths } from './cellMoney'

/**
 * The month's table, fitted to its width: each figure column as wide as its widest
 * amount, the names down to `nameFloor`, and past that the figures shorter (whole
 * units, then compact) for the whole table at once. `contentKey` names everything
 * that changes the figures without changing the width.
 */
export function MonthFit({
  contentKey,
  columns,
  nameFloor,
  compactNameFloor,
  children,
}: {
  contentKey: string
  columns: readonly string[]
  nameFloor: string
  compactNameFloor: string
  children: ReactNode
}) {
  const [el, setEl] = useState<HTMLDivElement | null>(null)
  // the columns take their width before the fit pass reads the table's
  useColumnWidths(el, columns)
  const [fit, fitRef] = useFitLevel(CELL_FIT_LEVELS, 0, contentKey)
  const ref = useCallback(
    (node: HTMLDivElement | null) => {
      setEl(node)
      fitRef(node)
    },
    [fitRef],
  )
  const style = { '--name-floor': fit < CELL_FIT_LEVELS - 1 ? nameFloor : compactNameFloor } as CSSProperties
  return (
    <div ref={ref} style={style} className="flex flex-col" data-fit={fit}>
      <CellFitContext.Provider value={fit}>{children}</CellFitContext.Provider>
    </div>
  )
}
