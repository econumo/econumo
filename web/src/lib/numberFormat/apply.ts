import { abs, isNegative, isZero, round } from '@/lib/decimal'
import type { NumberRecipe } from './recipe'

const MINUS = '−'
const NBSP = ' '

export function groupDigits(intPart: string, r: NumberRecipe): string {
  if (r.group === '' || intPart.length < 3 + r.minGrouping) return intPart
  const sizes: number[] = r.groupSizes
  const first = sizes[0]
  const rest = sizes[sizes.length - 1]
  const groups: string[] = []
  let end = intPart.length
  let size = first
  while (end > 0) {
    const start = Math.max(end - size, 0)
    groups.unshift(intPart.slice(start, end))
    end = start
    size = rest
  }
  return groups.join(r.group)
}

function separator(label: string, r: NumberRecipe, labelFirst: boolean): string {
  const chars = Array.from(label)
  const edge = labelFirst ? chars[chars.length - 1] : chars[0]
  return /^[\p{L}\p{Nd}]$/u.test(edge) || r.space ? NBSP : ''
}

function assemble(sign: string, number: string, r: NumberRecipe, label: string) {
  const labelFirst = r.symbol === 'before'
  return {
    sign,
    number,
    label,
    separator: label === '' ? '' : separator(label, r, labelFirst),
    labelFirst,
  }
}

export function numberParts(
  amount: string,
  r: NumberRecipe,
  label: string,
  decimals: number,
  signed = false,
): { sign: string; number: string; label: string; separator: string; labelFirst: boolean } {
  const dp = Math.max(decimals, 0)
  const rounded = round(amount, dp)
  const [intPart, frac = ''] = abs(rounded).split('.')
  let number = groupDigits(intPart, r)
  if (dp > 0) number += r.decimal + frac.padEnd(dp, '0')

  let sign = ''
  if (isZero(rounded)) sign = ''
  else if (isNegative(rounded)) sign = MINUS
  else if (signed) sign = '+'
  return assemble(sign, number, r, label)
}

export function applyRecipe(amount: string, r: NumberRecipe, label: string, decimals: number, signed = false): string {
  return joinParts(numberParts(amount, r, label, decimals, signed))
}

function joinParts(p: ReturnType<typeof numberParts>): string {
  return p.sign + (p.labelFirst ? p.label + p.separator + p.number : p.number + p.separator + p.label)
}

// For number text written elsewhere (a short form), placed with applyRecipe's label rule.
export function placeLabel(sign: string, number: string, r: NumberRecipe, label: string): string {
  return joinParts(assemble(sign, number, r, label))
}

// Works on the digit string: @/lib/decimal truncates to 8 places.
export function applyDecimalText(
  text: string,
  r: NumberRecipe,
  label: string,
  minDecimals: number,
  maxDecimals: number,
): string {
  const negative = text.startsWith('-')
  const body = text.replace(/^[-+]/, '')
  const [rawInt, rawFrac = ''] = body.split('.')
  let int = rawInt.replace(/^0+(?=\d)/, '') || '0'
  let frac = rawFrac

  if (frac.length > maxDecimals) {
    const roundUp = frac[maxDecimals] >= '5'
    frac = frac.slice(0, maxDecimals)
    if (roundUp) {
      const digits = (BigInt(int + frac) + 1n).toString().padStart(int.length + frac.length, '0')
      int = digits.slice(0, digits.length - frac.length) || '0'
      frac = digits.slice(digits.length - frac.length)
    }
  }
  frac = frac.replace(/0+$/, '').padEnd(minDecimals, '0')

  const zero = /^0*$/.test(int) && /^0*$/.test(frac)
  const number = groupDigits(int, r) + (frac ? r.decimal + frac : '')
  return joinParts(assemble(negative && !zero ? MINUS : '', number, r, label))
}
