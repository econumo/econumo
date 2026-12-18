import { act, render, screen } from '@testing-library/react'
import { FitText } from './FitText'

const SIZES = ['text-2xl', 'text-xl', 'text-lg']
// the text's width at each size, against the box's
let needs: Record<string, number> = {}
let width = 300

const sizeOf = (el: HTMLElement) => SIZES.find((s) => el.classList.contains(s)) ?? ''

const realClient = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')
const realScroll = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollWidth')

beforeEach(() => {
  needs = { 'text-2xl': 200, 'text-xl': 150, 'text-lg': 100 }
  width = 300
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => width })
  Object.defineProperty(HTMLElement.prototype, 'scrollWidth', {
    configurable: true,
    get(this: HTMLElement) {
      return Math.max(width, needs[sizeOf(this)] ?? 0)
    },
  })
})
afterEach(() => {
  if (realClient) Object.defineProperty(HTMLElement.prototype, 'clientWidth', realClient)
  if (realScroll) Object.defineProperty(HTMLElement.prototype, 'scrollWidth', realScroll)
})

const figure = () => screen.getByTestId('figure')

it('keeps the first size while the text fits', () => {
  render(<FitText data-testid="figure" sizes={SIZES} contentKey="a">$1.00</FitText>)
  expect(figure()).toHaveAttribute('data-fit', '0')
  expect(figure().className).toContain('text-2xl')
  expect(figure().className).toContain('min-w-0')
  expect(figure().className).toContain('max-w-full')
})

it('wraps at its words by default: only a word wider than the box steps the size down', () => {
  width = 180
  render(<FitText data-testid="figure" sizes={SIZES} contentKey="a">Rp 4.321.098.765,43 left · return by Dec 2028</FitText>)
  expect(figure()).toHaveAttribute('data-fit', '1')
  expect(figure().className).not.toContain('whitespace-nowrap')
  expect(figure().className).not.toContain('[overflow-wrap:anywhere]')
})

it('nowrap keeps a single figure on one line until the last size', () => {
  render(<FitText data-testid="figure" nowrap sizes={SIZES} contentKey="a">$1.00</FitText>)
  expect(figure().className).toContain('whitespace-nowrap')
})

it('steps the font down while the text overflows', () => {
  width = 180
  render(<FitText data-testid="figure" nowrap sizes={SIZES} contentKey="a">Rp 4.321.098.765,43</FitText>)
  expect(figure()).toHaveAttribute('data-fit', '1')
  expect(figure().className).toContain('text-xl')
  expect(figure().className).toContain('whitespace-nowrap')
  expect(figure().className).not.toContain('text-2xl')
  expect(figure().className).not.toContain('[overflow-wrap:anywhere]')
})

it.each([false, true])('at the last size it may break anywhere instead of overflowing (nowrap %s)', (nowrap) => {
  width = 50
  render(<FitText data-testid="figure" nowrap={nowrap} as="span" sizes={SIZES} contentKey="a">Rp 4.321.098.765,43</FitText>)
  expect(figure().tagName).toBe('SPAN')
  expect(figure()).toHaveAttribute('data-fit', '2')
  expect(figure().className).toContain('text-lg')
  expect(figure().className).toContain('[overflow-wrap:anywhere]')
  expect(figure().className).not.toContain('whitespace-nowrap')
})

it('new content starts again from the first size', () => {
  width = 180
  const { rerender } = render(<FitText data-testid="figure" sizes={SIZES} contentKey="a">wide</FitText>)
  expect(figure()).toHaveAttribute('data-fit', '1')
  needs = { 'text-2xl': 100, 'text-xl': 80, 'text-lg': 60 }
  act(() => rerender(<FitText data-testid="figure" sizes={SIZES} contentKey="b">narrow</FitText>))
  expect(figure()).toHaveAttribute('data-fit', '0')
})
