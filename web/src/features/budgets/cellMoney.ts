import { createContext, useContext, useLayoutEffect } from 'react'
import { useTranslation } from 'react-i18next'
import type { CurrencyDto } from '@/api/dto/currency'
import { abs, cmp, round } from '@/lib/decimal'
import { compactAmount, moneyFormat } from '@/lib/money'

/** How the month's figures are written, one level for the whole table: as they
 *  are, in whole units, then short ("371.4B") once even whole ones do not fit. */
export const CELL_FIT_LEVELS = 3
export const CellFitContext = createContext(0)

export function cellMoney(amount: string, currency: CurrencyDto | undefined, fit: number, lang: string): string {
  const digits = currency?.fractionDigits ?? 2
  if (fit >= 2) {
    const v = round(amount, digits)
    // below a thousand the short form is the whole one: keep the familiar digits
    if (cmp(abs(v), '1000') >= 0) return compactAmount(v, lang)
  }
  const shape = fit >= 1 && currency ? { ...currency, fractionDigits: 0 } : currency
  return moneyFormat(amount, shape, { showCurrency: false, useNativePrecision: false, maxPrecision: fit >= 1 ? 0 : digits })
}

/** `fmt`'s amount, or its short form ("20.9B") from a thousand up */
export function shortAmount(amount: string, lang: string, fmt: (v: string) => string): string {
  return cmp(abs(amount), '1000') >= 0 ? compactAmount(amount, lang) : fmt(amount)
}

/** the month's figure formatter, at the table's fit level */
export function useCellMoney() {
  const fit = useContext(CellFitContext)
  const { i18n } = useTranslation()
  return (amount: string, currency: CurrencyDto | undefined) => cellMoney(amount, currency, fit, i18n.language)
}

/**
 * Sizes each figure column (cells marked with its class) to its widest content
 * across the whole table, as a `--<class>` px variable on the table: every line
 * keeps its own flex row, yet their columns still line up. A cell's content sits
 * at its right edge, so the room it needs is from the content's left to the
 * cell's right, whatever width the cell has now.
 */
export function useColumnWidths(el: HTMLElement | null, columns: readonly string[]) {
  useLayoutEffect(() => {
    if (!el) return
    for (const col of columns) {
      let need = 0
      for (const cell of el.querySelectorAll<HTMLElement>(`.${col}`)) {
        if (!cell.firstChild || cell.getClientRects().length === 0) continue
        const range = document.createRange()
        range.selectNodeContents(cell)
        const content = range.getBoundingClientRect()
        if (content.width === 0) continue
        need = Math.max(need, cell.getBoundingClientRect().right - content.left)
      }
      const value = need > 0 ? `${Math.ceil(need)}px` : ''
      if (el.style.getPropertyValue(`--${col}`) !== value) el.style.setProperty(`--${col}`, value)
    }
  })
}
