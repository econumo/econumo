import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { clipNote, DESCRIPTION_MAX, noteCounter, noteLines, shortenUrl, splitNote } from './note'
import { TransactionNote } from './TransactionNote'

describe('shortenUrl', () => {
  it('drops the scheme, www and query', () => {
    expect(shortenUrl('https://www.amazon.ca/dp/B006T0OXBM?ref=fed_share')).toBe('amazon.ca/dp/B006T0OXBM')
  })

  it('cuts a long address', () => {
    const short = shortenUrl('https://example.com/' + 'a'.repeat(80))
    expect(short).toHaveLength(40)
    expect(short.endsWith('…')).toBe(true)
  })
})

describe('splitNote', () => {
  it('keeps the text around links and leaves trailing punctuation out of the link', () => {
    expect(splitNote('Drops https://www.amazon.ca/dp/B09HV6VS38, more')).toEqual([
      { text: 'Drops ' },
      { text: 'amazon.ca/dp/B09HV6VS38', url: 'https://www.amazon.ca/dp/B09HV6VS38' },
      { text: ', more' },
    ])
  })

  it('keeps a closing bracket the link opened', () => {
    expect(splitNote('see https://en.wikipedia.org/wiki/Mercury_(planet).')).toEqual([
      { text: 'see ' },
      { text: 'en.wikipedia.org/wiki/Mercury_(planet)', url: 'https://en.wikipedia.org/wiki/Mercury_(planet)' },
      { text: '.' },
    ])
    expect(splitNote('(https://example.com/a)')[1]).toEqual({ text: 'example.com/a', url: 'https://example.com/a' })
  })

  it('shows a non-Latin path as typed', () => {
    expect(shortenUrl('https://ru.wikipedia.org/wiki/Москва')).toBe('ru.wikipedia.org/wiki/Москва')
  })

  it('names the real host, whole', () => {
    expect(shortenUrl('https://amazon.ca:x@evil.example/dp')).toBe('evil.example/dp')
    expect(shortenUrl('https://пример.рф/')).toBe('xn--e1afmkfd.xn--p1ai')
    const long = 'https://' + 'a'.repeat(50) + '.example/path'
    expect(shortenUrl(long)).toBe('a'.repeat(50) + '.example…')
  })

  it('links an uppercase scheme', () => {
    expect(splitNote('HTTPS://Example.com/a')).toEqual([{ text: 'example.com/a', url: 'HTTPS://Example.com/a' }])
  })

  it('trims a long run of closing brackets quickly', () => {
    const started = performance.now()
    const parts = splitNote('https://a.example/x' + ')'.repeat(50000))
    expect(performance.now() - started).toBeLessThan(1000)
    expect(parts[0]).toEqual({ text: 'a.example/x', url: 'https://a.example/x' })
  })

  it('leaves a bare scheme as text', () => {
    expect(splitNote('see https://.')).toEqual([{ text: 'see https://.' }])
  })

  it('returns plain text unchanged', () => {
    expect(splitNote('line one\nline two')).toEqual([{ text: 'line one\nline two' }])
  })
})

describe('clipNote', () => {
  it('counts an emoji as one character, like the server', () => {
    const emoji = '😀'.repeat(DESCRIPTION_MAX)
    expect(clipNote(emoji)).toBe(emoji)
    expect(Array.from(clipNote(emoji + '😀x'))).toHaveLength(DESCRIPTION_MAX)
    expect(noteCounter(emoji)).toBe(DESCRIPTION_MAX + ' / ' + DESCRIPTION_MAX)
  })
})

describe('link label safety', () => {
  it('keeps a path encoded when it would decode to a line break or bidi mark', () => {
    expect(shortenUrl('https://e.co/%0Aamazon.ca')).toBe('e.co/%0Aamazon.ca')
    expect(shortenUrl('https://e.co/%E2%80%AEgpj')).toBe('e.co/%E2%80%AEgpj')
  })

  it('keeps an apostrophe inside a link and drops a closing quote', () => {
    expect(splitNote("https://en.wikipedia.org/wiki/Harper's_Bazaar")[0].url).toBe(
      "https://en.wikipedia.org/wiki/Harper's_Bazaar",
    )
    expect(splitNote("'https://a.example/x'")[1].url).toBe('https://a.example/x')
  })
})

describe('noteCounter', () => {
  it('appears only near the cap', () => {
    expect(noteCounter('a'.repeat(1799))).toBeNull()
    expect(noteCounter('a'.repeat(1800))).toBe('1800 / ' + DESCRIPTION_MAX)
  })
})

describe('noteLines', () => {
  it('drops blank lines so the paragraph gap is not doubled', () => {
    expect(noteLines('one\n\n  \ntwo\r\nthree')).toEqual(['one', 'two', 'three'])
  })
})

describe('TransactionNote', () => {
  it('keeps line breaks and links to the full address', () => {
    render(<TransactionNote text={'Nose sucker\nhttps://www.amazon.ca/dp/B0HDT5NGY7?ref=x'} />)
    const note = screen.getByTestId('transaction-note')
    expect([...note.querySelectorAll('p')].map((p) => p.textContent)).toEqual(['Nose sucker', 'amazon.ca/dp/B0HDT5NGY7'])
    expect(note.className).toContain('whitespace-pre-wrap')
    const link = screen.getByRole('link', { name: 'amazon.ca/dp/B0HDT5NGY7' })
    expect(link.getAttribute('href')).toBe('https://www.amazon.ca/dp/B0HDT5NGY7?ref=x')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
  })
})
