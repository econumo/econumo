export class ZipTooBig extends Error {}
export class ZipUnreadable extends Error {}

export interface ZipEntry {
  name: string
  method: number
  compressedSize: number
  localOffset: number
}

const EOCD = 0x06054b50
const CENTRAL = 0x02014b50
const LOCAL = 0x04034b50
// the end record is 22 bytes and may be followed by a comment of up to 65535 bytes
const EOCD_SEARCH = 22 + 0xffff

export function readZipDirectory(bytes: Uint8Array<ArrayBuffer>): Map<string, ZipEntry> {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  let end = -1
  for (let i = bytes.length - 22; i >= Math.max(0, bytes.length - EOCD_SEARCH); i--) {
    if (view.getUint32(i, true) === EOCD) {
      end = i
      break
    }
  }
  if (end < 0) throw new ZipUnreadable()
  const count = view.getUint16(end + 10, true)
  const size = view.getUint32(end + 12, true)
  let at = view.getUint32(end + 16, true)
  // ZIP64 markers: a workbook under the 10 MB input cap never needs them
  if (count === 0xffff || size === 0xffffffff || at === 0xffffffff || at + size > end) throw new ZipUnreadable()
  const entries = new Map<string, ZipEntry>()
  const names = new TextDecoder()
  for (let n = 0; n < count; n++) {
    if (at + 46 > end || view.getUint32(at, true) !== CENTRAL) throw new ZipUnreadable()
    const flags = view.getUint16(at + 8, true)
    const method = view.getUint16(at + 10, true)
    const compressedSize = view.getUint32(at + 20, true)
    const nameLength = view.getUint16(at + 28, true)
    const extraLength = view.getUint16(at + 30, true)
    const commentLength = view.getUint16(at + 32, true)
    const localOffset = view.getUint32(at + 42, true)
    if (flags & 1) throw new ZipUnreadable()
    const name = names.decode(bytes.subarray(at + 46, at + 46 + nameLength))
    entries.set(name, { name, method, compressedSize, localOffset })
    at += 46 + nameLength + extraLength + commentLength
  }
  return entries
}

// Inflates one entry, counting the bytes it actually yields against `budget.left`: the sizes a
// zip declares are not trusted, so a small file that inflates to gigabytes stops at the cap.
export async function readZipEntry(bytes: Uint8Array<ArrayBuffer>, entry: ZipEntry, budget: { left: number }): Promise<Uint8Array<ArrayBuffer>> {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  const at = entry.localOffset
  if (at + 30 > bytes.length || view.getUint32(at, true) !== LOCAL) throw new ZipUnreadable()
  const start = at + 30 + view.getUint16(at + 26, true) + view.getUint16(at + 28, true)
  if (start + entry.compressedSize > bytes.length) throw new ZipUnreadable()
  const data = bytes.subarray(start, start + entry.compressedSize)
  if (entry.method === 0) {
    if (data.length > budget.left) throw new ZipTooBig()
    budget.left -= data.length
    return data
  }
  if (entry.method !== 8) throw new ZipUnreadable()
  const stream = new DecompressionStream('deflate-raw')
  const writer = stream.writable.getWriter()
  writer.write(data).catch(() => undefined)
  writer.close().catch(() => undefined)
  const reader = stream.readable.getReader()
  const chunks: Uint8Array[] = []
  let total = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      total += value.length
      if (total > budget.left) {
        reader.cancel().catch(() => undefined)
        throw new ZipTooBig()
      }
      chunks.push(value)
    }
  } catch (e) {
    if (e instanceof ZipTooBig) throw e
    throw new ZipUnreadable()
  }
  budget.left -= total
  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.length
  }
  return out
}
