import { describe, expect, it } from 'vitest'
import { sheetXml, xlsxFile, zipBytes, deflateRaw, type WorkbookInput } from '@/test/xlsx'
import type { ParsedFile } from './parse'
import { isDateFormat, readXlsxFile } from './xlsx'

async function read(input: WorkbookInput, limits?: Parameters<typeof readXlsxFile>[1]) {
  return readXlsxFile(await xlsxFile(input), limits)
}

async function parsed(input: WorkbookInput): Promise<ParsedFile> {
  const result = await read(input)
  if ('error' in result) throw new Error(`expected a table, got ${result.error}`)
  return result
}

describe('readXlsxFile', () => {
  it('reads a bank export like a CSV: header, rows, raw lines and sheet row numbers', async () => {
    const file = await parsed({
      rows: [
        ['Date', 'Description', 'Amount'],
        ['2026-11-01', 'Coffee, large', -3.5],
        ['2026-11-02', 'Salary "Nov"', 2500],
      ],
    })
    expect(file.header).toEqual(['Date', 'Description', 'Amount'])
    expect(file.rows).toEqual([
      ['2026-11-01', 'Coffee, large', '-3.5'],
      ['2026-11-02', 'Salary "Nov"', '2500'],
    ])
    expect(file.delimiter).toBe(',')
    expect(file.rawLines).toEqual(['2026-11-01,"Coffee, large",-3.5', '2026-11-02,"Salary ""Nov""",2500'])
    expect(file.rowLines).toEqual([2, 3])
  })

  it('reads stored (uncompressed) parts too', async () => {
    const file = await parsed({ method: 'store', rows: [['Date', 'Amount'], ['2026-11-01', 1]] })
    expect(file.rows).toEqual([['2026-11-01', '1']])
  })

  it('reads shared rich text, inline strings, formula strings, booleans and errors', async () => {
    const file = await parsed({
      sharedStrings: [
        '<si><t>Name</t></si>',
        '<si><r><t>Cof</t></r><r><rPr><b/></rPr><t xml:space="preserve">fee </t></r><r><t>shop</t></r><rPh><t>ignored</t></rPh></si>',
        '<si><t>Line_x000D_break</t></si>',
      ],
      sheetData:
        '<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="inlineStr"><is><t>Inline</t></is></c><c r="C1" t="str"><f>A1</f><v>Formula</v></c><c r="D1" t="inlineStr"><is><t>Flag</t></is></c><c r="E1" t="inlineStr"><is><t>Err</t></is></c><c r="F1" t="inlineStr"><is><t>Esc</t></is></c></row>' +
        '<row r="2"><c r="A2" t="s"><v>1</v></c><c r="B2" t="inlineStr"><is><r><t>in</t></r><r><t>line</t></r></is></c><c r="C2" t="str"><f>B2</f><v>calc</v></c><c r="D2" t="b"><v>1</v></c><c r="E2" t="e"><v>#DIV/0!</v></c><c r="F2" t="s"><v>2</v></c></row>' +
        '<row r="3"><c r="A3" t="s"><v>1</v></c><c r="B3" t="inlineStr"><is><t>x</t></is></c><c r="C3" t="str"><v>y</v></c><c r="D3" t="b"><v>0</v></c><c r="E3" t="e"><v>#N/A</v></c><c r="F3"><v>4</v></c></row>',
    })
    expect(file.header).toEqual(['Name', 'Inline', 'Formula', 'Flag', 'Err', 'Esc'])
    expect(file.rows[0]).toEqual(['Coffee shop', 'inline', 'calc', 'TRUE', '', 'Line\rbreak'])
    expect(file.rows[1]).toEqual(['Coffee shop', 'x', 'y', 'FALSE', '', '4'])
  })

  it('keeps gaps by cell reference and reads prefixed elements', async () => {
    const file = await parsed({
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="C1" t="inlineStr"><is><t>Amount</t></is></c></row>' +
        '<row r="2"><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="C2"><v>5</v></c></row>' +
        '<row r="3"><c r="C3"><v>7</v></c></row>' +
        '<row><c t="inlineStr"><is><t>2026-11-04</t></is></c><c/><c><v>9</v></c></row>',
    })
    expect(file.header).toEqual(['Date', 'Column 2', 'Amount'])
    expect(file.rows).toEqual([
      ['2026-11-01', '', '5'],
      ['', '', '7'],
      ['2026-11-04', '', '9'],
    ])
    expect(file.rowLines).toEqual([2, 3, 4])
  })

  it('reads a sheet whose elements carry a namespace prefix', async () => {
    const xml = `<x:worksheet xmlns:x="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><x:sheetData><x:row r="1"><x:c r="A1" t="inlineStr"><x:is><x:t>Date</x:t></x:is></x:c><x:c r="B1" t="inlineStr"><x:is><x:t>Amount</x:t></x:is></x:c></x:row><x:row r="2"><x:c r="A2" t="inlineStr"><x:is><x:t>2026-11-01</x:t></x:is></x:c><x:c r="B2"><x:v>3</x:v></x:c></x:row></x:sheetData></x:worksheet>`
    const prefixed = await readXlsxFile(
      new File(
        [
          await zipBytes([
            { name: 'xl/workbook.xml', data: '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets><sheet name="A" sheetId="1"/></sheets></workbook>' },
            { name: 'xl/worksheets/sheet1.xml', data: xml },
          ]),
        ],
        'p.xlsx',
      ),
    )
    expect(prefixed).toMatchObject({ header: ['Date', 'Amount'], rows: [['2026-11-01', '3']] })
  })

  it('turns date-formatted numbers into YYYY-MM-DD: built-in id 14 and a custom dd.mm.yyyy', async () => {
    const file = await parsed({
      numFmts: [{ id: 164, code: 'dd.mm.yyyy' }],
      xfs: [0, 14, 164, 22],
      columnStyles: { 0: 1, 1: 2, 2: 3 },
      rows: [
        ['Booked', 'Value date', 'Time', 'Amount'],
        [46327, 46328, 46329.75, 46327],
        [61, 1, 45000.99999999999, 12],
      ],
    })
    expect(file.rows).toEqual([
      ['2026-11-01', '2026-11-02', '2026-11-03', '46327'],
      ['1900-03-01', '1900-01-01', '2023-03-16', '12'],
    ])
  })

  it('honours the 1904 date system', async () => {
    const file = await parsed({ date1904: true, xfs: [0, 14], columnStyles: { 0: 1 }, rows: [['Date', 'Amount'], [44865, 1]] })
    expect(file.rows).toEqual([['2026-11-01', '1']])
  })

  it('reads t="d" ISO date cells', async () => {
    const file = await parsed({
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c></row>' +
        '<row r="2"><c r="A2" t="d"><v>2026-11-05T10:00:00</v></c><c r="B2"><v>1</v></c></row>',
    })
    expect(file.rows).toEqual([['2026-11-05', '1']])
  })

  it('keeps numbers exact, also in exponent form, never rounded to the display format', async () => {
    const file = await parsed({
      numFmts: [{ id: 165, code: '#,##0.00\\ "zł"' }],
      xfs: [0, 2, 165],
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Amount</t></is></c><c r="B1" t="inlineStr"><is><t>Small</t></is></c><c r="C1" t="inlineStr"><is><t>Big</t></is></c></row>' +
        '<row r="2"><c r="A2" s="1"><v>1234.5678901234</v></c><c r="B2" s="2"><v>9.9999999999999995E-7</v></c><c r="C2"><v>1.5E+3</v></c></row>' +
        '<row r="3"><c r="A3" s="2"><v>-1.25E-2</v></c><c r="B3"><v>59.970000000000006</v></c><c r="C3"><v>-2E0</v></c></row>',
    })
    expect(file.rows).toEqual([
      ['1234.5678901234', '0.00000099999999999999995', '1500'],
      ['-0.0125', '59.970000000000006', '-2'],
    ])
  })

  it('drops empty rows and trims trailing empty columns', async () => {
    const file = await parsed({
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c><c r="D1" t="inlineStr"><is><t> </t></is></c></row>' +
        '<row r="2"/>' +
        '<row r="3"><c r="A3" t="inlineStr"><is><t></t></is></c><c r="E3" t="e"><v>#REF!</v></c></row>' +
        '<row r="5"><c r="A5" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B5"><v>5</v></c><c r="F5" t="inlineStr"><is><t></t></is></c></row>',
    })
    expect(file.header).toEqual(['Date', 'Amount'])
    expect(file.rows).toEqual([['2026-11-01', '5']])
    expect(file.rowLines).toEqual([5])
  })

  it('reads a headerless sheet the way the CSV reader does: the first row is a transaction', async () => {
    const file = await parsed({ rows: [['2026-11-01', 'Coffee', -3.5], ['2026-11-02', 'Tea', -2]] })
    expect(file.header).toEqual(['Column 1', 'Column 2', 'Column 3'])
    expect(file.rows).toEqual([
      ['2026-11-01', 'Coffee', '-3.5'],
      ['2026-11-02', 'Tea', '-2'],
    ])
    expect(file.rowLines).toEqual([1, 2])
  })

  it('reads the first worksheet in workbook order, found through the workbook relationships', async () => {
    const second = sheetXml('<row r="1"><c r="A1" t="inlineStr"><is><t>Wrong</t></is></c><c r="B1" t="inlineStr"><is><t>Sheet</t></is></c></row><row r="2"><c r="A2"><v>1</v></c><c r="B2"><v>2</v></c></row>')
    const rows = [['Date', 'Amount'], ['2026-11-01', 4]]
    const relative = await parsed({ sheetTarget: 'worksheets/data.xml', extraSheets: [{ target: 'worksheets/sheet1.xml', xml: second }], rows })
    expect(relative.header).toEqual(['Date', 'Amount'])
    // an absolute Target names the part from the package root
    const absolute = await parsed({ sheetTarget: '/xl/worksheets/data.xml', extraSheets: [{ target: 'worksheets/sheet1.xml', xml: second }], rows })
    expect(absolute.header).toEqual(['Date', 'Amount'])
  })

  it('falls back to xl/worksheets/sheet1.xml when the workbook has no relationships', async () => {
    const result = await readXlsxFile(
      new File(
        [
          await zipBytes([
            { name: 'xl/worksheets/sheet1.xml', data: sheetXml('<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c></row><row r="2"><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B2"><v>1</v></c></row>') },
          ]),
        ],
        'x.xlsx',
      ),
    )
    expect(result).toMatchObject({ header: ['Date', 'Amount'] })
  })

  it('answers too_big for a file over the input cap', async () => {
    const huge = new File([new Uint8Array(10485761)], 'huge.xlsx')
    expect(await readXlsxFile(huge)).toEqual({ error: 'too_big' })
  })

  it('answers too_big when the parts inflate past the cap, whatever size they declare', async () => {
    const padding = 'x'.repeat(200_000)
    const file = new File(
      [
        await zipBytes([
          { name: 'xl/workbook.xml', data: '<workbook/>' },
          { name: 'xl/worksheets/sheet1.xml', data: sheetXml(`<row r="1"><c r="A1" t="inlineStr"><is><t>${padding}</t></is></c></row>`) },
        ]),
      ],
      'bomb.xlsx',
    )
    expect(await readXlsxFile(file, { maxInflated: 100_000 })).toEqual({ error: 'too_big' })
  })

  it('answers too_big past the cell cap, counting the gaps a far-away cell reference opens', async () => {
    expect(await read({ rows: [['Date', 'Amount'], ['2026-11-01', 1], ['2026-11-02', 2]] }, { maxCells: 5 })).toEqual({ error: 'too_big' })
    const far = '<row r="1"><c r="A1"><v>1</v></c><c r="XFD1"><v>1</v></c></row>' + Array.from({ length: 70 }, (_, i) => `<row r="${i + 2}"><c r="A${i + 2}"><v>1</v></c></row>`).join('')
    expect(await read({ sheetData: far })).toEqual({ error: 'too_big' })
  })

  it('answers unreadable for garbage, an OLE (password-protected) file, an encrypted entry or broken XML', async () => {
    expect(await readXlsxFile(new File(['just some text, not a zip'], 'a.xlsx'))).toEqual({ error: 'unreadable' })
    const ole = new Uint8Array(4096)
    ole.set([0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1])
    expect(await readXlsxFile(new File([ole], 'protected.xlsx'))).toEqual({ error: 'unreadable' })
    const encrypted = await zipBytes([{ name: 'xl/worksheets/sheet1.xml', data: sheetXml(''), encrypted: true }])
    expect(await readXlsxFile(new File([encrypted], 'e.xlsx'))).toEqual({ error: 'unreadable' })
    const broken = await zipBytes([{ name: 'xl/worksheets/sheet1.xml', data: '<worksheet><sheetData><row>' }])
    expect(await readXlsxFile(new File([broken], 'b.xlsx'))).toEqual({ error: 'unreadable' })
    const corrupt = (await deflateRaw(new TextEncoder().encode(sheetXml('<row r="1"/>')))).slice(0, 10)
    const zip = await zipBytes([{ name: 'xl/worksheets/sheet1.xml', data: corrupt, method: 'store' }])
    // the stored bytes are a cut deflate stream, now claimed to be deflated
    new DataView(zip.buffer).setUint16(8, 8, true)
    const at = zip.length - 22 - (46 + 'xl/worksheets/sheet1.xml'.length)
    new DataView(zip.buffer).setUint16(at + 10, 8, true)
    expect(await readXlsxFile(new File([zip], 'c.xlsx'))).toEqual({ error: 'unreadable' })
    expect(await readXlsxFile(new File([await zipBytes([{ name: 'a.txt', data: 'hi' }])], 'n.xlsx'))).toEqual({ error: 'unreadable' })
  })

  it('answers empty for a sheet with no rows or only a header', async () => {
    expect(await read({ sheetData: '' })).toEqual({ error: 'empty' })
    expect(await read({ sheetData: '<row r="1"/><row r="2"><c r="A2" t="inlineStr"><is><t> </t></is></c></row>' })).toEqual({ error: 'empty' })
    expect(await read({ rows: [['Date', 'Amount']] })).toEqual({ error: 'empty' })
  })
})

describe('isDateFormat', () => {
  it('knows the built-in date formats', () => {
    for (const id of [14, 15, 16, 17, 18, 19, 20, 21, 22, 45, 46, 47]) expect(isDateFormat(id, undefined)).toBe(true)
    for (const id of [0, 1, 2, 3, 4, 9, 10, 11, 12, 13, 23, 44, 48, 49]) expect(isDateFormat(id, undefined)).toBe(false)
  })

  it('reads custom formats by their day, month and year tokens outside quotes, brackets and escapes', () => {
    for (const code of ['dd.mm.yyyy', 'yyyy-mm-dd', 'd/m/yy', 'mmm yy', '[$-409]mmmm d, yyyy;@', 'dd/mm/yyyy hh:mm']) expect(isDateFormat(164, code), code).toBe(true)
    for (const code of [
      '#,##0.00\\ "zł"',
      '_-* #,##0.00\\ _D_M_-;\\-* #,##0.00\\ _D_M_-;_-* "-"??\\ _D_M_-;_-@_-',
      '[$zł-415]\\ #,##0.00',
      '#,##0.00 "days"',
      '[Red]-#,##0.00',
      '[h]:mm:ss',
      'mm:ss',
      'h:mm',
      '0.00E+00',
      '@',
      'General',
    ])
      expect(isDateFormat(164, code), code).toBe(false)
  })
})
