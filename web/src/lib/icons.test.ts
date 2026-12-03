import { expect, it } from 'vitest'
import { availableIcons, defaultAccountIcon, defaultCategoryIcon, defaultEnvelopeIcon, placeholderIcon } from './icons'

it('defaults new categories, envelopes and accounts to the empty-ring placeholder, which the picker offers', () => {
  expect(placeholderIcon).toBe('radio_button_unchecked')
  expect(defaultCategoryIcon).toBe(placeholderIcon)
  expect(defaultEnvelopeIcon).toBe(placeholderIcon)
  expect(defaultAccountIcon).toBe(placeholderIcon)
  expect(availableIcons).toContain(placeholderIcon)
})
