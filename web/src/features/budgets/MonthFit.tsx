import type { CSSProperties, ReactNode } from 'react'
import { useFitLevel } from '@/hooks/useFitLevel'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { recipeKey } from '@/lib/numberFormat/recipe'
import { CELL_FIT_LEVELS, CellFitContext, measureColumns } from './cellMoney'

/**
 * The month's table, fitted to its width: each figure column as wide as its widest
 * amount, the names down to `nameFloor`, and past that the figures shorter (whole
 * units, then compact) for the whole table at once. `contentKey` names everything
 * that changes the figures without changing the width (the number format is added here).
 */
export function MonthFit({
  contentKey,
  columns,
  nameFloor,
  compactNameFloor,
  isolated = false,
  children,
}: {
  contentKey: string
  columns: readonly string[]
  nameFloor: string
  compactNameFloor: string
  /** inside another MonthFit: its overflow stays its own (the outer fit would shorten too) */
  isolated?: boolean
  children: ReactNode
}) {
  // the columns take their widths right before each fit check reads the table: on new
  // content, a new width and every step of the pass (each step changes the figures)
  const money = useMoneyFormat()
  const [fit, ref] = useFitLevel(CELL_FIT_LEVELS, 0, `${recipeKey(money.recipe)}|${contentKey}`, (el) => measureColumns(el, columns))
  const style = { '--name-floor': fit < CELL_FIT_LEVELS - 1 ? nameFloor : compactNameFloor } as CSSProperties
  return (
    <div ref={ref} style={style} className={`flex flex-col ${isolated ? 'overflow-hidden' : ''}`} data-fit={fit}>
      <CellFitContext.Provider value={fit}>{children}</CellFitContext.Provider>
    </div>
  )
}
