import { createContext, useContext } from 'react'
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
  // every level starts from the amount as the exact one shows it, so two figures that read
  // the same there (999.49999999 and 999.50) stay the same when shortened
  const v = round(amount, digits)
  // only an amount of a thousand or more loses its decimals: below that (a 0.05 BTC row in a
  // budget of billions) whole units would change what the figure says, not just shorten it
  const big = cmp(abs(round(v, 0)), '1000') >= 0
  const shorten = fit >= 1 && big
  const shape = shorten && currency ? { ...currency, fractionDigits: 0 } : currency
  const text = moneyFormat(v, shape, { showCurrency: false, useNativePrecision: false, maxPrecision: shorten ? 0 : digits })
  // in some languages a short form is longer than the whole amount ("1,2 тыс." for 1,234):
  // it is used only where it is shorter
  if (fit >= 2 && big) {
    const short = compactAmount(v, lang)
    if (short.length < text.length) return short
  }
  return text
}

/** a figure's forms for CutAmount: `fmt`'s, then from a thousand up the short ones ("20.9B", "21B") */
export function cutForms(amount: string, lang: string, fmt: (v: string) => string): string[] {
  const full = fmt(amount)
  // the short forms start from the figure as shown (rounded to the currency), so the two agree
  const shown = full.replace(/,/g, '')
  if (!Number.isFinite(Number(shown)) || cmp(abs(round(shown, 0)), '1000') < 0) return [full]
  // each form strictly shorter than the one before it, or it is no step down
  const forms = [full]
  for (const form of [compactAmount(shown, lang), compactAmount(shown, lang, 0)]) {
    if (form.length < forms[forms.length - 1].length) forms.push(form)
  }
  return forms
}

/** the exact amount, for a title, when the table's fit level shows it shorter */
export function useExactTitle() {
  const fit = useContext(CellFitContext)
  const { i18n } = useTranslation()
  return (amount: string, currency: CurrencyDto | undefined) => (fit === 0 ? undefined : cellMoney(amount, currency, 0, i18n.language))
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
 * cell's right, whatever width the cell has now. Every column is read before any
 * is written: one layout for the whole pass.
 */
export function measureColumns(el: HTMLElement, columns: readonly string[]) {
  const range = document.createRange()
  const values = columns.map((col) => {
    let need = 0
    for (const cell of el.querySelectorAll<HTMLElement>(`.${col}`)) {
      if (!cell.firstChild || cell.getClientRects().length === 0) continue
      range.selectNodeContents(cell)
      const content = range.getBoundingClientRect()
      if (content.width === 0) continue
      need = Math.max(need, cell.getBoundingClientRect().right - content.left)
    }
    return need > 0 ? `${Math.ceil(need)}px` : ''
  })
  columns.forEach((col, i) => {
    if (el.style.getPropertyValue(`--${col}`) !== values[i]) el.style.setProperty(`--${col}`, values[i])
  })
}
