import { describe, expect, it } from 'vitest'
import { followColorScheme } from './colorScheme'

function fakeQuery(matches: boolean) {
  const listeners: Array<() => void> = []
  return {
    query: {
      get matches() {
        return matches
      },
      addEventListener: (_: 'change', l: () => void) => listeners.push(l),
    },
    flip(next: boolean) {
      matches = next
      listeners.forEach((l) => l())
    },
  }
}

describe('followColorScheme', () => {
  it('sets the theme class from the system setting and follows its changes', () => {
    const root = document.createElement('html')
    const fake = fakeQuery(true)
    followColorScheme(root, fake.query)
    expect(root.classList.contains('dark')).toBe(true)
    expect(root.classList.contains('light')).toBe(false)
    fake.flip(false)
    expect(root.classList.contains('dark')).toBe(false)
    expect(root.classList.contains('light')).toBe(true)
  })
})
