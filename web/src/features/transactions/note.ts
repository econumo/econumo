const URL_RE = /https?:\/\/[^\s<>"]+/gi
const MAX_LINK_TEXT = 40
const BRACKETS: Record<string, string> = { ')': '(', ']': '[', '}': '{' }

// Prose punctuation after a link is not part of it; a closing bracket is, when
// the link opened it (`wiki/Mercury_(planet)`). Counts are kept as characters
// are dropped, so a run of brackets stays linear.
function trimTrailing(url: string): string {
  const open: Record<string, number> = { '(': 0, '[': 0, '{': 0 }
  const close: Record<string, number> = { ')': 0, ']': 0, '}': 0 }
  for (const ch of url) {
    if (ch in open) open[ch]++
    else if (ch in close) close[ch]++
  }
  let end = url.length
  while (end > 0) {
    const ch = url[end - 1]
    const opener = BRACKETS[ch]
    if (opener) {
      if (close[ch] <= open[opener]) break
      close[ch]--
    } else if (!'.,;:!?\''.includes(ch)) {
      break
    }
    end--
  }
  return url.slice(0, end)
}

// A decoded control, format (bidi) or whitespace character could break the
// label into a fake second line or reorder it; such a path stays encoded.
const UNSAFE_IN_LABEL = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\s]/u

function decode(text: string): string {
  try {
    const decoded = decodeURI(text)
    return UNSAFE_IN_LABEL.test(decoded) ? text : decoded
  } catch {
    return text
  }
}

// The host comes from the parsed URL and is never cut, so the label always
// names where the link goes (no `amazon.ca@evil.example` userinfo, no IDN
// lookalike: a non-ASCII host shows as its punycode).
export function shortenUrl(url: string): string {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return ''
  }
  const host = parsed.host.replace(/^www\./, '')
  if (!host) return ''
  const path = Array.from(parsed.pathname === '/' ? '' : decode(parsed.pathname.replace(/\/$/, '')))
  const room = Math.max(MAX_LINK_TEXT - host.length, 0)
  return path.length > room ? host + path.slice(0, Math.max(room - 1, 0)).join('') + '…' : host + path.join('')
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

// One paragraph per line; the gap between paragraphs stands in for blank lines,
// so a note typed with blank lines between items does not double the space.
export function noteLines(text: string): string[] {
  return text.split(/\r?\n/).filter((line) => line.trim() !== '')
}

// Matches model.DescriptionMaxRunes on the server, counted the same way: in
// code points, so an emoji is one character, not two UTF-16 units.
export const DESCRIPTION_MAX = 2000
const COUNTER_FROM = 1800

export function clipNote(text: string): string {
  const chars = Array.from(text)
  return chars.length > DESCRIPTION_MAX ? chars.slice(0, DESCRIPTION_MAX).join('') : text
}

export function noteCounter(text: string): string | null {
  const length = Array.from(text).length
  return length >= COUNTER_FROM ? length + ' / ' + DESCRIPTION_MAX : null
}
