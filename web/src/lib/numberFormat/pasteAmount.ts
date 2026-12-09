import type { ClipboardEvent } from 'react'
import { AMOUNT_MIME, parseAmountInput, type ParseAmountOptions } from './parseAmountInput'
import type { NumberRecipe } from './recipe'

/** The text a paste carries and whether it is the app's own marked copy. */
export function clipboardAmountText(data: DataTransfer): { text: string; raw: boolean } {
  const marked = data.getData(AMOUNT_MIME)
  return marked !== '' ? { text: marked, raw: true } : { text: data.getData('text/plain'), raw: false }
}

/** An amount input's own paste: the parsed value replaces the selection, a formula
    goes in as text, anything else is refused and leaves the field as it was. */
export function pasteAmount(
  e: ClipboardEvent<HTMLInputElement>,
  recipe: NumberRecipe,
  opts: Omit<ParseAmountOptions, 'raw'>,
  onChange: (value: string) => void,
): void {
  const { text, raw } = clipboardAmountText(e.clipboardData)
  const parsed = parseAmountInput(text, recipe, { ...opts, raw })
  if (parsed.kind === 'formula' || parsed.kind === 'empty') {
    return
  }
  e.preventDefault()
  if (parsed.kind === 'invalid') {
    return
  }
  const input = e.currentTarget
  const current = input.value
  const start = input.selectionStart ?? current.length
  const end = input.selectionEnd ?? current.length
  onChange(current.slice(0, start) + parsed.value + current.slice(end))
}
