import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { sheetXml, xlsxFile, zipBytes, deflateRaw, type WorkbookInput } from '@/test/xlsx'
import type { ParsedFile } from './parse'
import { excelNumber, numberFormat, readXlsxFile } from './xlsx'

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

  it('turns date-formatted numbers into YYYY-MM-DD: built-in 14, locale 31 and 57, a custom dd.mm.yyyy; 22 keeps its time', async () => {
    const file = await parsed({
      numFmts: [{ id: 164, code: 'dd.mm.yyyy' }],
      xfs: [0, 14, 164, 22, 31, 57, 32],
      columnStyles: { 0: 1, 1: 2, 2: 3, 3: 4, 4: 5, 5: 6 },
      rows: [
        ['Booked', 'Value date', 'Stamp', 'L31', 'L57', 'L32', 'Amount'],
        [46327, 46328, 46329.75, 46327, 46328, 0.5, 46327],
        [61, 1, 45000.99999999999, 1, 2, 0.25, 12],
      ],
    })
    expect(file.rows).toEqual([
      ['2026-11-01', '2026-11-02', '2026-11-03 18:00', '2026-11-01', '2026-11-02', '12:00', '46327'],
      ['1900-03-01', '1900-01-01', '2023-03-16 00:00', '1900-01-01', '1900-01-02', '06:00', '12'],
    ])
  })

  it('keeps the time of a custom date-time format, with seconds when it shows them', async () => {
    const file = await parsed({
      numFmts: [
        { id: 164, code: 'dd.mm.yyyy hh:mm:ss' },
        { id: 165, code: 'yyyy-mm-dd h:mm' },
      ],
      xfs: [0, 164, 165],
      columnStyles: { 0: 1, 1: 2 },
      rows: [
        ['Booked', 'Valued', 'Amount'],
        [46327.5208449074, 46327.999999, -3],
      ],
    })
    expect(file.rows).toEqual([['2026-11-01 12:30:01', '2026-11-02 00:00', '-3']])
  })

  it('honours the 1904 date system', async () => {
    const file = await parsed({ date1904: true, xfs: [0, 14], columnStyles: { 0: 1 }, rows: [['Date', 'Amount'], [44865, 1]] })
    expect(file.rows).toEqual([['2026-11-01', '1']])
  })

  it('reads t="d" ISO date cells, keeping a time when there is one', async () => {
    const file = await parsed({
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c></row>' +
        '<row r="2"><c r="A2" t="d"><v>2026-11-05T10:30:45</v></c><c r="B2"><v>1</v></c></row>' +
        '<row r="3"><c r="A3" t="d"><v>2026-11-06T08:15</v></c><c r="B3"><v>2</v></c></row>' +
        '<row r="4"><c r="A4" t="d"><v>2026-11-07T00:00:00</v></c><c r="B4"><v>3</v></c></row>' +
        '<row r="5"><c r="A5" t="d"><v>2026-11-08</v></c><c r="B5"><v>4</v></c></row>',
    })
    expect(file.rows).toEqual([
      ['2026-11-05 10:30:45', '1'],
      ['2026-11-06 08:15', '2'],
      ['2026-11-07', '3'],
      ['2026-11-08', '4'],
    ])
  })

  it('a cell with no style of its own takes its row style (customFormat) or its column style', async () => {
    const xml = '<cols><col min="1" max="1" style="1"/></cols><sheetData>' +
      '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c><c r="C1" t="inlineStr"><is><t>Booked</t></is></c></row>' +
      '<row r="2"><c r="A2"><v>46327</v></c><c r="B2"><v>5</v></c><c r="C2" s="1"><v>46328</v></c></row>' +
      '<row r="3" s="1" customFormat="1"><c r="A3" s="0"><v>46327</v></c><c r="B3"><v>46329</v></c></row>' +
      '<row r="4" s="1"><c r="B4"><v>46329</v></c><c r="A4"><v>46330</v></c></row>' +
      '</sheetData>'
    const main = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
    const result = await readXlsxFile(
      new File(
        [
          await zipBytes([
            { name: 'xl/worksheets/sheet1.xml', data: '<worksheet xmlns="' + main + '">' + xml + '</worksheet>' },
            { name: 'xl/styles.xml', data: '<styleSheet xmlns="' + main + '"><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/></cellXfs></styleSheet>' },
          ]),
        ],
        'styles.xlsx',
      ),
    )
    expect(result).toMatchObject({
      rows: [
        ['2026-11-01', '5', '2026-11-02'],
        ['46327', '2026-11-03'],
        ['2026-11-04', '46329'],
      ],
    })
  })

  it('writes numbers as Excel shows them: 15 significant digits, plain decimals, never the display rounding', async () => {
    const file = await parsed({
      numFmts: [{ id: 165, code: '#,##0.00\\ "zł"' }],
      xfs: [0, 2, 165],
      sheetData:
        '<row r="1"><c r="A1" t="inlineStr"><is><t>Amount</t></is></c><c r="B1" t="inlineStr"><is><t>Small</t></is></c><c r="C1" t="inlineStr"><is><t>Big</t></is></c></row>' +
        '<row r="2"><c r="A2" s="1"><v>1234.5678901234</v></c><c r="B2" s="2"><v>9.9999999999999995E-7</v></c><c r="C2"><v>1.5E+3</v></c></row>' +
        '<row r="3"><c r="A3" s="2"><v>-1.25E-2</v></c><c r="B3"><v>59.970000000000006</v></c><c r="C3"><v>-2E0</v></c></row>',
    })
    expect(file.rows).toEqual([
      ['1234.5678901234', '0.000001', '1500'],
      ['-0.0125', '59.97', '-2'],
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

  it('answers too_many_cells when the parts inflate past the cap, whatever size they declare', async () => {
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
    expect(await readXlsxFile(file, { maxInflated: 100_000 })).toEqual({ error: 'too_many_cells' })
  })

  it('answers too_many_cells past the cell cap, counting the gaps inside each row', async () => {
    expect(await read({ rows: [['Date', 'Amount'], ['2026-11-01', 1], ['2026-11-02', 2]] }, { maxCells: 5 })).toEqual({ error: 'too_many_cells' })
    expect(await read({ rows: [['Date', 'Amount'], ['2026-11-01', 1]] }, { maxCells: 4 })).toMatchObject({ rows: [['2026-11-01', '1']] })
    const gaps = '<row r="1"><c r="A1"><v>1</v></c><c r="J1"><v>1</v></c></row><row r="2"><c r="A2"><v>1</v></c><c r="J2"><v>1</v></c></row>'
    expect(await read({ sheetData: gaps }, { maxCells: 19 })).toEqual({ error: 'too_many_cells' })
  })

  it('drops one stray value far to the right: the table keeps its own columns, no error', async () => {
    const head = '<row r="1">' + ['Date', 'Payee', 'Memo', 'Amount'].map((t, i) => `<c r="${'ABCD'[i]}1" t="inlineStr"><is><t>${t}</t></is></c>`).join('') + '</row>'
    const body = Array.from({ length: 80 }, (_, i) => {
      const r = i + 2
      const stray = r === 70 ? '<c r="XFD70"><v>1</v></c>' : ''
      return `<row r="${r}"><c r="A${r}" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B${r}" t="inlineStr"><is><t>Shop</t></is></c><c r="C${r}" t="inlineStr"><is><t>x</t></is></c><c r="D${r}"><v>${i}</v></c>${stray}</row>`
    }).join('')
    const file = await parsed({ sheetData: head + body })
    expect(file.header).toEqual(['Date', 'Payee', 'Memo', 'Amount'])
    expect(file.rows).toHaveLength(80)
    expect(file.rows.every((row) => row.length === 4)).toBe(true)
    expect(file.rows[68]).toEqual(['2026-11-01', 'Shop', 'x', '68'])
  })

  it('keeps a column most data rows fill even when its header cell is empty', async () => {
    const file = await parsed({
      rows: [
        ['Date', 'Amount', null],
        ['2026-11-01', 1, 'Coffee'],
        ['2026-11-02', 2, 'Tea'],
        ['2026-11-03', 3, null],
      ],
    })
    expect(file.header).toEqual(['Date', 'Amount', 'Column 3'])
    expect(file.rows[0]).toEqual(['2026-11-01', '1', 'Coffee'])
  })

  it('keeps a sparse column two or more rows fill, also under a title row', async () => {
    const body = Array.from({ length: 300 }, (_, i) => {
      const r = i + 3
      const credit = i % 25 === 0 ? `<c r="C${r}"><v>${i + 100}</v></c>` : ''
      return `<row r="${r}"><c r="A${r}" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B${r}"><v>${i}</v></c>${credit}</row>`
    }).join('')
    const head = '<row r="1"><c r="A1" t="inlineStr"><is><t>ACME Bank statement</t></is></c></row>' +
      '<row r="2"><c r="A2" t="inlineStr"><is><t>Date</t></is></c><c r="B2" t="inlineStr"><is><t>Debit</t></is></c><c r="C2" t="inlineStr"><is><t>Credit</t></is></c></row>'
    const file = await parsed({ sheetData: head + body })
    expect(file.rows[0]).toEqual(['Date', 'Debit', 'Credit'])
    expect(file.rows[1]).toEqual(['2026-11-01', '0', '100'])
  })

  it('a headerless sheet keeps a column two rows fill and drops one a single row fills', async () => {
    const twice = await parsed({ rows: [['2026-11-01', 'Coffee', -3, null], ['2026-11-02', 'Salary', null, 2500], ['2026-11-03', 'Tea', -2, null], ['2026-11-04', 'Bonus', null, 100]] })
    expect(twice.header).toHaveLength(4)
    expect(twice.rows[1]).toEqual(['2026-11-02', 'Salary', '', '2500'])
    const once = await parsed({ rows: [['2026-11-01', 'Coffee', -3, null], ['2026-11-02', 'Salary', null, 2500], ['2026-11-03', 'Tea', -2, null]] })
    expect(once.header).toHaveLength(3)
  })

  it('refuses the final rectangle past the cell cap: a 16,384-wide header over many rows', async () => {
    const rows = Array.from({ length: 70 }, (_, i) => `<row r="${i + 2}"><c r="A${i + 2}"><v>${i}</v></c></row>`).join('')
    const started = Date.now()
    expect(await read({ sheetData: '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="XFD1"><v>1</v></c></row>' + rows })).toEqual({ error: 'too_many_cells' })
    expect(Date.now() - started).toBeLessThan(2000)
  })

  it('an empty shared-string cell is empty even with no shared strings part', async () => {
    const sheet = '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c><c r="C1" t="s"/></row>' +
      '<row r="2"><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B2"><v>1</v></c><c r="C2" t="s"><v></v></c></row>'
    const result = await readXlsxFile(new File([await zipBytes([{ name: 'xl/worksheets/sheet1.xml', data: sheetXml(sheet) }])], 'x.xlsx'))
    expect(result).toMatchObject({ header: ['Date', 'Amount'], rows: [['2026-11-01', '1']] })
  })

  it('a row is as wide as its farthest cell, whatever order the cells come in', async () => {
    const sheet = '<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Note</t></is></c><c r="C1" t="inlineStr"><is><t>Amount</t></is></c></row>' +
      '<row r="2"><c r="C2"><v>5</v></c><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c></row>' +
      '<row r="3"><c r="C3"><v>6</v></c><c r="A3" t="inlineStr"><is><t>2026-11-02</t></is></c></row>'
    const file = await parsed({ sheetData: sheet })
    expect(file.rows).toEqual([['2026-11-01', '', '5'], ['2026-11-02', '', '6']])
  })

  it('a sheet with one data row keeps every cell', async () => {
    const file = await parsed({ rows: [['Date', 'Amount'], ['2026-11-01', 1, 'note']] })
    expect(file.header).toEqual(['Date', 'Amount', 'Column 3'])
    expect(file.rows).toEqual([['2026-11-01', '1', 'note']])
  })

  it('answers too_many_cells past the text budget, also from one long shared string repeated', async () => {
    const long = 'x'.repeat(1000)
    const sheet = '<row r="1"><c r="A1" t="inlineStr"><is><t>Note</t></is></c></row>' + Array.from({ length: 50 }, (_, i) => `<row r="${i + 2}"><c r="A${i + 2}" t="s"><v>0</v></c></row>`).join('')
    expect(await read({ sharedStrings: [`<si><t>${long}</t></si>`], sheetData: sheet }, { maxChars: 40_000 })).toEqual({ error: 'too_many_cells' })
    expect(await read({ sharedStrings: [`<si><t>${long}</t></si>`], sheetData: sheet }, { maxChars: 60_000 })).toMatchObject({ header: ['Note'] })
  })

  it('a cell with no value is empty whatever its type, never shared string 0', async () => {
    const file = await parsed({
      sharedStrings: ['<si><t>Date</t></si>', '<si><t>Note</t></si>'],
      sheetData:
        '<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="inlineStr"><is><t>Amount</t></is></c></row>' +
        '<row r="2"><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B2" t="s"/><c r="C2"><v>5</v></c></row>' +
        '<row r="3"><c r="A3" t="inlineStr"><is><t>2026-11-02</t></is></c><c r="B3" t="s"><v></v></c><c r="C3" t="b"/></row>' +
        '<row r="4"><c r="A4" t="inlineStr"><is><t>2026-11-03</t></is></c><c r="B4" t="str"/><c r="C4" t="n"><v> </v></c></row>',
    })
    expect(file.rows).toEqual([['2026-11-01', '', '5'], ['2026-11-02'], ['2026-11-03']])
  })

  it('reads the first worksheet, past a chart sheet listed before it', async () => {
    const main = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
    const rel = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
    const result = await readXlsxFile(
      new File(
        [
          await zipBytes([
            { name: 'xl/workbook.xml', data: `<workbook xmlns="${main}" xmlns:r="${rel}"><sheets><sheet name="Chart" sheetId="1" r:id="rId1"/><sheet name="Data" sheetId="2" r:id="rId2"/></sheets></workbook>` },
            {
              name: 'xl/_rels/workbook.xml.rels',
              data: `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="${rel}/chartsheet" Target="chartsheets/sheet1.xml"/><Relationship Id="rId2" Type="${rel}/worksheet" Target="worksheets/data.xml"/></Relationships>`,
            },
            { name: 'xl/chartsheets/sheet1.xml', data: `<chartsheet xmlns="${main}"/>` },
            { name: 'xl/worksheets/sheet1.xml', data: sheetXml('<row r="1"><c r="A1" t="inlineStr"><is><t>Wrong</t></is></c></row><row r="2"><c r="A2"><v>1</v></c></row>') },
            { name: 'xl/worksheets/data.xml', data: sheetXml('<row r="1"><c r="A1" t="inlineStr"><is><t>Date</t></is></c><c r="B1" t="inlineStr"><is><t>Amount</t></is></c></row><row r="2"><c r="A2" t="inlineStr"><is><t>2026-11-01</t></is></c><c r="B2"><v>1</v></c></row>') },
          ]),
        ],
        'chart.xlsx',
      ),
    )
    expect(result).toMatchObject({ header: ['Date', 'Amount'], rows: [['2026-11-01', '1']] })
  })

  it('finds shared strings and styles through the workbook relationships, whatever the part names case', async () => {
    const main = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
    const rel = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
    const result = await readXlsxFile(
      new File(
        [
          await zipBytes([
            { name: 'xl/workbook.xml', data: `<workbook xmlns="${main}" xmlns:r="${rel}"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>` },
            {
              name: 'xl/_rels/workbook.xml.rels',
              data: `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="${rel}/worksheet" Target="worksheets/Sheet1.xml"/><Relationship Id="rId2" Type="${rel}/sharedStrings" Target="Strings.xml"/><Relationship Id="rId3" Type="${rel}/styles" Target="/xl/Look.xml"/></Relationships>`,
            },
            { name: 'xl/worksheets/sheet1.xml', data: sheetXml('<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row><row r="2"><c r="A2" s="1"><v>46327</v></c><c r="B2"><v>2</v></c></row>') },
            { name: 'XL/STRINGS.XML', data: `<sst xmlns="${main}"><si><t>Date</t></si><si><t>Amount</t></si></sst>` },
            { name: 'xl/look.xml', data: `<styleSheet xmlns="${main}"><cellXfs><xf numFmtId="0"/><xf numFmtId="14"/></cellXfs></styleSheet>` },
          ]),
        ],
        'renamed.xlsx',
      ),
    )
    expect(result).toMatchObject({ header: ['Date', 'Amount'], rows: [['2026-11-01', '2']] })
  })

  it('answers unreadable for shared-string cells with no shared strings part', async () => {
    const result = await readXlsxFile(
      new File([await zipBytes([{ name: 'xl/worksheets/sheet1.xml', data: sheetXml('<row r="1"><c r="A1" t="s"><v>0</v></c></row><row r="2"><c r="A2" t="s"><v>1</v></c></row>') }])], 'x.xlsx'),
    )
    expect(result).toEqual({ error: 'unreadable' })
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

describe('a workbook written by openpyxl', () => {
  it('reads dates, amounts without float noise, non-ASCII text and only the first sheet', async () => {
    const bytes = readFileSync(resolve(process.cwd(), 'src/features/csvImport/__fixtures__/openpyxl-statement.xlsx'))
    const result = await readXlsxFile(new File([new Uint8Array(bytes)], 'openpyxl-statement.xlsx'))
    expect(result).toMatchObject({
      header: ['Buchungstag', 'Verwendungszweck', 'Betrag'],
      rows: [
        ['2026-11-03', 'Überweisung Miete', '-850'],
        ['2026-11-14', 'Café Müller', '59.97'],
        ['2026-11-28', 'Gehalt', '2500.5'],
      ],
      rowLines: [2, 3, 4],
    })
  })
})

describe('excelNumber', () => {
  it.each([
    ['59.970000000000006', '59.97'],
    ['59.969999999999999', '59.97'],
    ['-12.340000000000002', '-12.34'],
    ['1234567.891', '1234567.891'],
    ['0.1', '0.1'],
    ['45000', '45000'],
    ['1E-7', '0.0000001'],
    ['1.5E-10', '0.00000000015'],
    ['1E+21', '1000000000000000000000'],
    ['1.2345678901234567E+25', '12345678901234600000000000'],
    ['-0', '0'],
    ['-1E-20', '-0.00000000000000000001'],
  ])('%s -> %s', (stored, shown) => {
    expect(excelNumber(stored)).toBe(shown)
  })
})

describe('time-formatted numbers', () => {
  it('read as HH:MM[:SS] text, built-in and custom; a date with a time keeps its date', async () => {
    const file = await parsed({
      numFmts: [
        { id: 164, code: 'hh:mm' },
        { id: 165, code: '[h]:mm:ss' },
        { id: 166, code: 'dd.mm.yyyy hh:mm' },
      ],
      xfs: [0, 20, 21, 164, 165, 166, 22, 46],
      columnStyles: { 0: 1, 1: 2, 2: 3, 3: 4, 4: 5, 5: 6, 6: 7 },
      rows: [
        ['T20', 'T21', 'Custom', 'Elapsed', 'Stamp', 'B22', 'B46', 'Amount'],
        [0.5, 0.75, 0.6041666666666666, 1.5, 46327.25, 46327.99, 0.0423611111111111, 1],
        [0.999999999, 0.0000116, 0, 0.25, 46328, 46328.5, 2.0208333333333335, 2],
      ],
    })
    expect(file.rows).toEqual([
      ['12:00', '18:00:00', '14:30', '36:00:00', '2026-11-01 06:00', '2026-11-01 23:45', '01:01:00', '1'],
      ['00:00', '00:00:01', '00:00', '06:00:00', '2026-11-02 00:00', '2026-11-02 12:00', '48:30:00', '2'],
    ])
  })
})

describe('numberFormat', () => {
  it('knows the built-in date and time formats', () => {
    for (const id of [14, 15, 16, 17, 27, 28, 29, 30, 31, 36, 50, 51, 52, 53, 54, 57, 58])
      expect(numberFormat(id, undefined), String(id)).toEqual({ kind: 'date', time: null })
    expect(numberFormat(22, undefined)).toEqual({ kind: 'date', time: { seconds: false, elapsed: false } })
    for (const id of [18, 19, 20, 21, 45, 46, 47, 32, 33, 34, 35, 55, 56]) expect(numberFormat(id, undefined)?.kind, String(id)).toBe('time')
    expect(numberFormat(46, undefined)).toEqual({ kind: 'time', seconds: true, elapsed: true })
    expect(numberFormat(20, undefined)).toEqual({ kind: 'time', seconds: false, elapsed: false })
    for (const id of [0, 1, 2, 3, 4, 9, 10, 11, 12, 13, 23, 44, 48, 49]) expect(numberFormat(id, undefined), String(id)).toBeNull()
  })

  it('reads custom formats by their tokens outside quotes, brackets and escapes', () => {
    for (const code of ['dd.mm.yyyy', 'yyyy-mm-dd', 'd/m/yy', 'mmm yy', 'mmmm', '[$-409]mmmm d, yyyy;@'])
      expect(numberFormat(164, code), code).toEqual({ kind: 'date', time: null })
    expect(numberFormat(164, 'dd/mm/yyyy hh:mm')).toEqual({ kind: 'date', time: { seconds: false, elapsed: false } })
    expect(numberFormat(164, 'yyyy-mm-dd hh:mm:ss')).toEqual({ kind: 'date', time: { seconds: true, elapsed: false } })
    expect(numberFormat(164, 'h:mm')).toEqual({ kind: 'time', seconds: false, elapsed: false })
    expect(numberFormat(164, 'mm:ss')).toEqual({ kind: 'time', seconds: true, elapsed: false })
    expect(numberFormat(164, 'hh:mm:ss AM/PM')).toEqual({ kind: 'time', seconds: true, elapsed: false })
    expect(numberFormat(164, '[h]:mm:ss')).toEqual({ kind: 'time', seconds: true, elapsed: true })
    expect(numberFormat(164, '[mm]:ss')).toEqual({ kind: 'time', seconds: true, elapsed: true })
    expect(numberFormat(164, '0.00 "[h]"')).toBeNull()
    for (const code of [
      '#,##0.00\\ "zł"',
      '_-* #,##0.00\\ _D_M_-;\\-* #,##0.00\\ _D_M_-;_-* "-"??\\ _D_M_-;_-@_-',
      '[$zł-415]\\ #,##0.00',
      '#,##0.00 "days"',
      '[Red]-#,##0.00',
      '0.00E+00',
      '@',
      'General',
    ])
      expect(numberFormat(164, code), code).toBeNull()
  })
})
