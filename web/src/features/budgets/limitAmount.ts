import { evaluateFormula, sanitizeInput, validateFormula } from '@/lib/calculator'
import { tryNormalize } from '@/lib/decimal'
import { clipboardAmountText } from '@/lib/numberFormat/pasteAmount'
import { parseAmountInput } from '@/lib/numberFormat/parseAmountInput'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'

// Unified set-limit amount rule: empty clears the plan, unparseable is rejected;
// otherwise the normalized decimal string (0 included: a plan of 0 is a plan). Plain decimals skip the float
// calculator so large limits keep every digit.
export function limitAmountFromInput(raw: string): { ok: true; amount: string | null } | { ok: false } {
  // an apostrophe is only ever a thousands mark (de-CH, fr-CH)
  const trimmed = raw.trim().replace(/['\u2019]/g, '')
  if (trimmed === '') {
    return { ok: true, amount: null }
  }
  // sanitizeInput drops what it does not know, so "−50" would read 50 and "1,2M" 1.2
  if (/[^0-9+\-*/=.,\s]/.test(trimmed)) {
    return { ok: false }
  }
  const sanitized = sanitizeInput(trimmed)
  if (!validateFormula(sanitized)) {
    return { ok: false }
  }
  const evaluated = /^-?\d+(\.\d+)?$/.test(sanitized) ? tryNormalize(sanitized) : tryNormalize(evaluateFormula(sanitized + '='))
  if (evaluated === null) {
    return { ok: false }
  }
  return { ok: true, amount: evaluated }
}

/** A paste into a plan cell: the amount to write (null clears), undefined when refused. */
export function pastedLimit(data: DataTransfer, recipe: NumberRecipe, labels: string[]): string | null | undefined {
  const { text, raw } = clipboardAmountText(data)
  const parsed = parseAmountInput(text, recipe, { raw, allowFormula: true, labels })
  if (parsed.kind === 'empty') return null
  if (parsed.kind === 'invalid') return undefined
  // committed as typing the same text would be
  const result = limitAmountFromInput(parsed.kind === 'amount' ? parsed.value : parsed.text)
  return result.ok ? result.amount : undefined
}
