import { signedMoney } from './reportFormat'

const money = (a: string) => `${Number(a).toFixed(2)} $`

it('signs a change by the amount as shown', () => {
  expect(signedMoney('12.5', money)).toBe('+12.50 $')
  expect(signedMoney('-12.5', money)).toBe('−12.50 $')
})

it('a change too small to show reads as zero, with no sign', () => {
  expect(signedMoney('-0.004', money)).toBe('0.00 $')
  expect(signedMoney('0', money)).toBe('0.00 $')
})
