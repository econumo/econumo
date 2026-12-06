const URL_RE = /https?:\/\/[^\s<>"']+/g
const MAX_LINK_TEXT = 40
const BRACKETS: Record<string, string> = { ')': '(', ']': '[', '}': '{' }

function count(text: string, ch: string): number {
  return text.split(ch).length - 1
}

// Prose punctuation after a link is not part of it; a closing bracket is, when
// the link opened it (`wiki/Mercury_(planet)`).
function trimTrailing(url: string): string {
  let end = url.length
  while (end > 0) {
    const ch = url[end - 1]
    const opener = BRACKETS[ch]
    if (opener) {
      const head = url.slice(0, end)
      if (count(head, ch) <= count(head, opener)) break
    } else if (!'.,;:!?'.includes(ch)) {
      break
    }
    end--
  }
  return url.slice(0, end)
}

function decode(text: string): string {
  try {
    return decodeURI(text)
  } catch {
    return text
  }
}

export function shortenUrl(url: string): string {
  const rest = url.replace(/^https?:\/\//i, '')
  const host = rest.split(/[/?#]/, 1)[0].replace(/^www\./i, '')
  let path = ''
  try {
    const { pathname } = new URL(url)
    path = pathname === '/' ? '' : decode(pathname.replace(/\/$/, ''))
  } catch {
    path = rest.slice(rest.split(/[/?#]/, 1)[0].length).split(/[?#]/, 1)[0]
  }
  const text = Array.from(host + path)
  return text.length > MAX_LINK_TEXT ? `${text.slice(0, MAX_LINK_TEXT - 1).join('')}…` : text.join('')
}

export function splitNote(text: string): { text: string; url?: string }[] {
  const parts: { text: string; url?: string }[] = []
  let last = 0
  for (const match of text.matchAll(URL_RE)) {
    const url = trimTrailing(match[0])
    const short = shortenUrl(url)
    if (!short) continue
    const start = match.index
    if (start > last) parts.push({ text: text.slice(last, start) })
    parts.push({ text: short, url })
    last = start + url.length
  }
  if (last < text.length) parts.push({ text: text.slice(last) })
  return parts
}
