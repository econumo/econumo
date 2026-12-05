// Builds small .xlsx workbooks in tests, so no binary fixture is committed.

export interface ZipInput {
  name: string
  data: string | Uint8Array<ArrayBuffer>
  method?: 'store' | 'deflate'
  encrypted?: boolean
}

const CRC_TABLE = (() => {
  const table = new Uint32Array(256)
  for (let n = 0; n < 256; n++) {
    let c = n
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    table[n] = c >>> 0
  }
  return table
})()

function crc32(data: Uint8Array): number {
  let c = 0xffffffff
  for (const byte of data) c = CRC_TABLE[(c ^ byte) & 0xff] ^ (c >>> 8)
  return (c ^ 0xffffffff) >>> 0
}

export async function deflateRaw(data: Uint8Array<ArrayBuffer>): Promise<Uint8Array<ArrayBuffer>> {
  const stream = new CompressionStream('deflate-raw')
  const writer = stream.writable.getWriter()
  writer.write(data).catch(() => undefined)
  writer.close().catch(() => undefined)
  const reader = stream.readable.getReader()
  const chunks: Uint8Array[] = []
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    chunks.push(value)
  }
  return concat(chunks)
}

function concat(chunks: Uint8Array[]): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0))
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.length
  }
  return out
}

export async function zipBytes(entries: ZipInput[]): Promise<Uint8Array<ArrayBuffer>> {
  const encoder = new TextEncoder()
  const locals: Uint8Array[] = []
  const centrals: Uint8Array[] = []
  let offset = 0
  for (const entry of entries) {
    const raw = typeof entry.data === 'string' ? encoder.encode(entry.data) : entry.data
    const deflate = (entry.method ?? 'deflate') === 'deflate'
    const body = deflate ? await deflateRaw(raw) : raw
    const name = encoder.encode(entry.name)
    const flags = entry.encrypted ? 1 : 0
    const method = deflate ? 8 : 0
    const crc = crc32(raw)

    const local = new Uint8Array(30 + name.length)
    const lv = new DataView(local.buffer)
    lv.setUint32(0, 0x04034b50, true)
    lv.setUint16(4, 20, true)
    lv.setUint16(6, flags, true)
    lv.setUint16(8, method, true)
    lv.setUint32(14, crc, true)
    lv.setUint32(18, body.length, true)
    lv.setUint32(22, raw.length, true)
    lv.setUint16(26, name.length, true)
    local.set(name, 30)

    const central = new Uint8Array(46 + name.length)
    const cv = new DataView(central.buffer)
    cv.setUint32(0, 0x02014b50, true)
    cv.setUint16(4, 20, true)
    cv.setUint16(6, 20, true)
    cv.setUint16(8, flags, true)
    cv.setUint16(10, method, true)
    cv.setUint32(16, crc, true)
    cv.setUint32(20, body.length, true)
    cv.setUint32(24, raw.length, true)
    cv.setUint16(28, name.length, true)
    cv.setUint32(42, offset, true)
    central.set(name, 46)

    locals.push(local, body)
    centrals.push(central)
    offset += local.length + body.length
  }
  const directory = concat(centrals)
  const end = new Uint8Array(22)
  const ev = new DataView(end.buffer)
  ev.setUint32(0, 0x06054b50, true)
  ev.setUint16(8, entries.length, true)
  ev.setUint16(10, entries.length, true)
  ev.setUint32(12, directory.length, true)
  ev.setUint32(16, offset, true)
  return concat([...locals, directory, end])
}

export type Cell = string | number | boolean | null

export interface WorkbookInput {
  /** the first sheet's rows; strings go through the shared strings table */
  rows?: Cell[][]
  /** raw inner XML of <sheetData>, instead of `rows` */
  sheetData?: string
  /** extra raw <si> items appended to the shared strings */
  sharedStrings?: string[]
  /** numFmtId of each cellXfs entry (index = the cell's s attribute) */
  xfs?: number[]
  numFmts?: { id: number; code: string }[]
  /** the style index given to every number in `rows`, keyed by column */
  columnStyles?: Record<number, number>
  date1904?: boolean
  method?: 'store' | 'deflate'
  /** the first sheet's part, relative to xl/ */
  sheetTarget?: string
  /** more parts, e.g. a second sheet the workbook lists after the first */
  extra?: ZipInput[]
  extraSheets?: { target: string; xml: string }[]
}

const esc = (s: string) => s.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')

function colName(index: number): string {
  let name = ''
  for (let n = index + 1; n > 0; n = Math.floor((n - 1) / 26)) name = String.fromCharCode(65 + ((n - 1) % 26)) + name
  return name
}

export function sheetXml(sheetData: string): string {
  return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>${sheetData}</sheetData></worksheet>`
}

export async function xlsxBytes(input: WorkbookInput): Promise<Uint8Array<ArrayBuffer>> {
  const shared: string[] = []
  let sheetData = input.sheetData ?? ''
  if (input.rows) {
    sheetData = input.rows
      .map((row, r) => {
        const cells = row
          .map((cell, c) => {
            const ref = `${colName(c)}${r + 1}`
            if (cell === null) return ''
            if (typeof cell === 'boolean') return `<c r="${ref}" t="b"><v>${cell ? 1 : 0}</v></c>`
            if (typeof cell === 'number') {
              const style = input.columnStyles?.[c]
              return `<c r="${ref}"${style === undefined ? '' : ` s="${style}"`}><v>${cell}</v></c>`
            }
            shared.push(`<si><t xml:space="preserve">${esc(cell)}</t></si>`)
            return `<c r="${ref}" t="s"><v>${shared.length - 1}</v></c>`
          })
          .join('')
        return `<row r="${r + 1}">${cells}</row>`
      })
      .join('')
  }
  const allShared = [...shared, ...(input.sharedStrings ?? [])]
  const main = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
  const rel = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
  const sheetTarget = input.sheetTarget ?? 'worksheets/sheet1.xml'
  const sheets = [{ target: sheetTarget, xml: sheetXml(sheetData) }, ...(input.extraSheets ?? [])]
  const workbook = `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="${main}" xmlns:r="${rel}">${input.date1904 ? '<workbookPr date1904="1"/>' : '<workbookPr/>'}<sheets>${sheets
    .map((_, i) => `<sheet name="Sheet${i + 1}" sheetId="${i + 1}" r:id="rIdS${i + 1}"/>`)
    .join('')}</sheets></workbook>`
  // relationships listed in reverse so the first sheet is found by id, not by position
  const rels = `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">${sheets
    .map((s, i) => `<Relationship Id="rIdS${i + 1}" Type="${rel}/worksheet" Target="${s.target}"/>`)
    .reverse()
    .join('')}<Relationship Id="rIdX" Type="${rel}/styles" Target="styles.xml"/></Relationships>`
  const numFmts = input.numFmts?.length
    ? `<numFmts count="${input.numFmts.length}">${input.numFmts.map((f) => `<numFmt numFmtId="${f.id}" formatCode="${esc(f.code).replaceAll('"', '&quot;')}"/>`).join('')}</numFmts>`
    : ''
  const styles = `<?xml version="1.0" encoding="UTF-8"?><styleSheet xmlns="${main}">${numFmts}<cellXfs>${(input.xfs ?? [0])
    .map((id) => `<xf numFmtId="${id}" fontId="0" fillId="0" borderId="0" xfId="0"/>`)
    .join('')}</cellXfs></styleSheet>`
  const method = input.method
  const parts: ZipInput[] = [
    { name: '[Content_Types].xml', data: '<?xml version="1.0"?><Types/>', method },
    { name: 'xl/workbook.xml', data: workbook, method },
    { name: 'xl/_rels/workbook.xml.rels', data: rels, method },
    { name: 'xl/styles.xml', data: styles, method },
    ...sheets.map((s) => ({ name: s.target.startsWith('/') ? s.target.slice(1) : `xl/${s.target}`, data: s.xml, method })),
    ...(input.extra ?? []),
  ]
  if (allShared.length > 0) {
    parts.push({ name: 'xl/sharedStrings.xml', data: `<?xml version="1.0"?><sst xmlns="${main}">${allShared.join('')}</sst>`, method })
  }
  return zipBytes(parts)
}

export const XLSX_TYPE = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'

export async function xlsxFile(input: WorkbookInput, name = 'statement.xlsx', type = XLSX_TYPE): Promise<File> {
  return new File([await xlsxBytes(input)], name, { type })
}
