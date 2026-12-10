import { describe, expect, it } from 'vitest'
import { profileColumns } from './columns'
import { EN_US_RECIPE } from '@/lib/numberFormat/recipe'
import { fixtureDeRecipe } from '@/test/fixtures'
import { displaySamples } from './columnLabels'
import { parseCsvText } from './parse'

const first = (csv: string) => profileColumns(parseCsvText(csv))[0]

describe('displaySamples', () => {
  it('shows a ";" list apart, hashtags joined by commas too', () => {
    expect(displaySamples(first('l\n"Mexico2025;#oregon2410"\n'), 'en', EN_US_RECIPE)).toEqual(['Mexico2025 · #oregon2410'])
    expect(displaySamples(first('l\n"#a, #b"\n'), 'en', EN_US_RECIPE)).toEqual(['#a · #b'])
  })

  it('leaves plain text and ordinary commas as written', () => {
    expect(displaySamples(first('l\n"Coffee, large"\nSalary\n'), 'en', EN_US_RECIPE)).toEqual(['Coffee, large', 'Salary'])
  })

  it('writes amounts in the number format, at least two decimals and every digit the file has', () => {
    expect(displaySamples(first('a\n1.2\n0.12345678901234567891\n1234.5\n'), 'en', fixtureDeRecipe)).toEqual(['1,20', '0,12345678901234567891', '1.234,50'])
    expect(displaySamples(first('a\n1.2\n-1234.5\n'), 'de', EN_US_RECIPE)).toEqual(['1.20', '\u22121,234.50'])
  })

  it('does not touch what is uploaded', () => {
    const p = first('l\n"Mexico2025;#oregon2410"\n')
    displaySamples(p, 'en', EN_US_RECIPE)
    expect(p.samples).toEqual(['Mexico2025;#oregon2410'])
  })
})
