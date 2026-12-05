import { firstRowIsData, profileColumns } from './columns'

export type CsvDelimiter = ',' | ';' | '\t' | '|'

export interface ParsedFile {
  header: string[]
  rows: string[][]
  delimiter: CsvDelimiter
  rawLines: string[]
  // the line of the file each row starts on (header = 1), past blank lines and multi-line cells
  rowLines: number[]
}

export const MAX_FILE_SIZE = 10485760

const DELIMITERS: CsvDelimiter[] = [',', ';', '\t', '|']
const SNIFF_LINES = 20

export interface RawRecord {
  cells: string[]
  raw: string
  line: number
}

// A quote opens a quoted cell only at the start of a cell (`55" TV` keeps its quote);
// `unterminated` reports a quoted cell still open at the end of the text.
function splitRecords(text: string, delimiter: string): { records: RawRecord[]; unterminated: boolean } {
  const records: RawRecord[] = []
  let cells: string[] = []
  let current = ''
  let cellStarted = false
  let inQuotes = false
  let start = 0
  let line = 1
  let startLine = 1

  const endCell = () => {
    cells.push(current)
    current = ''
    cellStarted = false
  }
  const finish = (end: number) => {
    endCell()
    const raw = text.slice(start, end)
    // a line of only delimiters (`;;`) is a blank line too: it must never become the header
    if (cells.some((c) => c.trim() !== '')) {
      records.push({ cells, raw, line: startLine })
    }
    cells = []
  }

  for (let i = 0; i < text.length; i++) {
    const char = text[i]
    if (inQuotes) {
      if (char === '"') {
        if (text[i + 1] === '"') {
          current += '"'
          i++
        } else {
          inQuotes = false
        }
      } else {
        if (char === '\n' || (char === '\r' && text[i + 1] !== '\n')) line++
        current += char
      }
    } else if (char === '"' && !cellStarted) {
      inQuotes = true
      cellStarted = true
    } else if (char === delimiter) {
      endCell()
    } else if (char === '\n' || char === '\r') {
      finish(i)
      if (char === '\r' && text[i + 1] === '\n') i++
      start = i + 1
      line++
      startLine = line
    } else {
      current += char
      cellStarted = true
    }
  }
  if (start < text.length || current !== '' || cells.length > 0) finish(text.length)
  return { records, unterminated: inQuotes }
}

function sniffDelimiter(text: string): CsvDelimiter {
  const lines = text
    .split(/\r?\n/)
    .filter((l) => l.trim() !== '')
    .slice(0, SNIFF_LINES)
  let best: CsvDelimiter = ','
  let bestScore = 0
  let bestCount = 0
  for (const candidate of DELIMITERS) {
    const counts = new Map<number, number>()
    let n = 0
    let inQuotes = false
    let cellStarted = false
    // the quote rule of splitRecords: `55" TV` keeps its quote and the delimiters after it count.
    // A quote after any candidate delimiter opens a cell, so another candidate's quoted text
    // (`;"a, b"`) is not counted as commas; a quoted cell left open runs on into the next line,
    // so a record is counted as a whole
    for (const line of lines) {
      for (let i = 0; i < line.length; i++) {
        const char = line[i]
        if (inQuotes) {
          if (char === '"' && line[i + 1] === '"') i++
          else if (char === '"') inQuotes = false
        } else if (char === '"' && !cellStarted) {
          inQuotes = true
          cellStarted = true
        } else if (char === candidate) {
          n++
          cellStarted = false
        } else if (DELIMITERS.includes(char as CsvDelimiter)) {
          cellStarted = false
        } else {
          cellStarted = true
        }
      }
      if (inQuotes) continue
      if (n > 0) counts.set(n, (counts.get(n) ?? 0) + 1)
      n = 0
      cellStarted = false
    }
    for (const [count, lineCount] of counts) {
      if (lineCount > bestScore || (lineCount === bestScore && count > bestCount)) {
        best = candidate
        bestScore = lineCount
        bestCount = count
      }
    }
  }
  return best
}

function uniqueNames(names: string[]): string[] {
  const used = new Set<string>()
  const seen = new Map<string, number>()
  return names.map((raw, index) => {
    const name = raw.trim() === '' ? `Column ${index + 1}` : raw.trim()
    let n = seen.get(name) ?? 0
    let candidate = name
    do {
      n++
      candidate = n === 1 ? name : `${name} (${n})`
    } while (used.has(candidate))
    seen.set(name, n)
    used.add(candidate)
    return candidate
  })
}

function parse(text: string): { file: ParsedFile; unterminated: boolean } {
  const clean = text.replace(/^\uFEFF/, '')
  const delimiter = sniffDelimiter(clean)
  const { records, unterminated } = splitRecords(clean, delimiter)
  return { file: parsedFromRecords(records, delimiter), unterminated }
}

export function parsedFromRecords(records: RawRecord[], delimiter: CsvDelimiter): ParsedFile {
  if (records.length === 0) return { header: [], rows: [], delimiter, rawLines: [], rowLines: [] }
  const withHeader = fileOf(uniqueNames(records[0].cells), records.slice(1), delimiter)
  // a file with no header row: its first row is a transaction, kept as one under nameless columns
  // (never shown by name: the steps show such a column by its values)
  if (firstRowIsData(profileColumns(withHeader))) {
    return fileOf(uniqueNames(records[0].cells.map(() => '')), records, delimiter)
  }
  return withHeader
}

function fileOf(header: string[], records: RawRecord[], delimiter: CsvDelimiter): ParsedFile {
  return {
    header,
    rows: records.map((r) => r.cells),
    delimiter,
    rawLines: records.map((r) => r.raw),
    rowLines: records.map((r) => r.line),
  }
}

export function parseCsvText(text: string): ParsedFile {
  return parse(text).file
}

const CYRILLIC_LANGUAGES = ['ru', 'uk', 'be', 'bg', 'sr']

// Letters Windows-1251 makes of bytes that Windows-1252 uses for symbols (€ Š Œ Ž š œ ž Ÿ
// £ ¼ ½ ¾ ƒ) and that Russian, Ukrainian and Belarusian never write on their own.
const SYMBOL_LETTERS = /^[ЂЃѓЉЊЌЋЏђљњќћџЈјЅѕ]$/u

// Both readings are scored on the words they make, read as Windows-1251:
// - a word of two or more Cyrillic letters is how Russian or Ukrainian text reads;
// - a Cyrillic letter inside a Latin word ("Müller" -> "Mьller", "Café" -> "Cafй") is an
//   accented Latin letter, and a lone letter from a symbol byte ("12 €" -> "12 Ђ") is a
//   Windows-1252 symbol.
// One-letter Cyrillic words ("и", "в", "і", or a lone "à") count for neither. The browser
// language only breaks a tie.
function legacyEncoding(bytes: Uint8Array): 'windows-1251' | 'windows-1252' {
  let cyrillic = 0
  let latin = 0
  for (const [word] of new TextDecoder('windows-1251').decode(bytes).matchAll(/\p{L}+/gu)) {
    if (!/\p{Script=Cyrillic}/u.test(word)) continue
    if (/[A-Za-z]/.test(word) || SYMBOL_LETTERS.test(word)) latin++
    else if (word.length >= 2) cyrillic++
  }
  if (cyrillic !== latin) return cyrillic > latin ? 'windows-1251' : 'windows-1252'
  const language = (typeof navigator === 'undefined' ? '' : navigator.language).toLowerCase()
  return CYRILLIC_LANGUAGES.some((l) => language.startsWith(l)) ? 'windows-1251' : 'windows-1252'
}

export function decodeBytes(bytes: Uint8Array): string {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    return new TextDecoder(legacyEncoding(bytes)).decode(bytes)
  }
}

export async function readCsvFile(
  file: File,
): Promise<ParsedFile | { error: 'too_big' | 'empty' | 'unreadable' }> {
  if (file.size > MAX_FILE_SIZE) return { error: 'too_big' }
  let text: string
  try {
    text = decodeBytes(new Uint8Array(await file.arrayBuffer()))
  } catch {
    return { error: 'unreadable' }
  }
  if (text.includes('\u0000')) return { error: 'unreadable' }
  // an unclosed quote swallows every row after it into one cell, so nothing below it can be trusted
  const { file: parsed, unterminated } = parse(text)
  if (unterminated) return { error: 'unreadable' }
  if (parsed.header.length === 0 || parsed.rows.length === 0) return { error: 'empty' }
  return parsed
}
