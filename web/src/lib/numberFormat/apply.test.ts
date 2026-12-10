import { describe, expect, it } from 'vitest'
import vectors from '../money_vectors.json'
import { applyRecipe, numberParts } from './apply'
import { currencyLabel, type NumberRecipe } from './recipe'

type Vector = {
  name: string
  amount: string
  recipe: NumberRecipe
  symbol: string
  code: string
  decimals: number
  signed: boolean
  want: string
}

describe('applyRecipe vectors', () => {
  it.each(vectors as Vector[])('$name', (v) => {
    expect(applyRecipe(v.amount, v.recipe, currencyLabel(v.symbol, v.code), v.decimals, v.signed)).toBe(v.want)
  })
})

describe('numberParts', () => {
  it('joins back to applyRecipe', () => {
    const v = (vectors as Vector[])[1]
    const label = currencyLabel(v.symbol, v.code)
    const p = numberParts(v.amount, v.recipe, label, v.decimals, v.signed)
    const joined = p.sign + (p.labelFirst ? p.label + p.separator + p.number : p.number + p.separator + p.label)
    expect(joined).toBe(v.want)
  })
})
