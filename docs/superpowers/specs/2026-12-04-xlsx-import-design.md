# Excel (.xlsx) import

## Why

Banks often offer statements as Excel exports. Today the import wizard needs CSV (or, with
AI on, a PDF/photo/text statement read by AI). An `.xlsx` is already a table, so it can be
read in the browser without AI and work for everyone, AI on or off, online or offline.
Agreed with the product owner on 2026-12-04 as the follow-up to statement import
(`2026-12-01-statement-file-import-design.md`); `.xls` and `.docx` are out of scope.

## Goals

- A user picks or drops an `.xlsx` in the import wizard (Settings → Data, Getting started)
  and lands in the same steps as for a CSV, with the same preview.
- No AI, no server change, no new dependency.

## Non-goals

- Legacy `.xls` (binary BIFF), `.xlsm`/`.xlsb`, `.ods`, Word documents.
- Choosing a sheet: the first worksheet in workbook order is read.
- Formulas are not evaluated: the cached value Excel stored is used.
- Merged cells, rich formatting, hidden rows/columns: ignored (values only).

## Anti-goals

- Anything sent to a server before the user presses Import, beyond what a CSV already sends
  (the column guess's first row, with its existing notice).
- A value shown differently from the sheet in a way that changes money or dates (a date read
  as a serial number, an amount rounded).

## Approach (chosen)

Parse the workbook in the browser into the same `ParsedFile` (`csvImport/parse.ts`) the CSV
path builds, then continue exactly as for a CSV (guessing, column-guess AI call when
allowed, steps, upload). The upload already rebuilds a CSV from rows
(`buildCsvText`), so the server sees what it sees for a CSV.

Alternatives considered: a library (SheetJS: the npm package is stale and the maintained
build ships from its own CDN; others are large) — rejected for size and supply chain; send
the file to the AI path — rejected, Excel needs no AI and would exclude AI-off users.

## How it works

- **Reading the zip:** an `.xlsx` is a ZIP. Read the central directory, locate entries by
  name, inflate with the browser's `DecompressionStream('deflate-raw')` (stored entries
  copied). Caps: 10 MiB input (`MAX_FILE_SIZE`), 64 MiB total inflated, 1,000,000 cells;
  over a cap → `too_big`. Encrypted or malformed → `unreadable`.
- **Finding the sheet:** `xl/workbook.xml` (first `<sheet>`), its relationship in
  `xl/_rels/workbook.xml.rels` → the worksheet part (fall back to `xl/worksheets/sheet1.xml`).
- **Cells:** shared strings (`xl/sharedStrings.xml`, rich-text runs concatenated), inline
  strings, `t="str"` formula strings, booleans (`TRUE`/`FALSE`), errors (empty), numbers.
  Position from the cell reference (`B7`), so gaps stay gaps.
- **Dates:** a number whose style (`xl/styles.xml` `cellXfs` → `numFmtId`) is a date format
  — built-in ids 14–17 and 22 (date and time), or a custom format containing day/year tokens,
  or month tokens with no hour or second beside them, outside quotes/brackets — becomes
  `YYYY-MM-DD` (time dropped), honouring the 1904 date system (`workbookPr date1904`). The
  wizard detects ISO dates already.
- **Times:** a time-only format (built-in 18–21 and 45–47, or a custom format with hour or
  second tokens and no day/year: `m` next to `h` or `s` is minutes) is written as text,
  `HH:MM` or `HH:MM:SS` when the format shows seconds, so such a column is never read as
  dates; an elapsed format (`[h]:mm:ss`) counts hours past 24.
- **Numbers:** written as Excel displays the stored value: 15 significant digits
  (`Number(v.toPrecision(15))`), as a plain decimal with a dot and never an exponent. This
  drops a computed amount's float noise (`59.970000000000006` → `59.97`) exactly as the sheet
  shows it, while the display format (e.g. two decimals) is not applied, so amounts are never
  rounded to it.
- **Rows:** XML parsed with `DOMParser`. Fully empty rows are dropped; trailing empty columns
  trimmed; the first non-empty row is the header (the wizard's existing headerless-file
  logic still applies). `rawLines[i]` is the row as one CSV record (like
  `statementToParsed`), `rowLines[i]` the sheet row number.
- **Routing:** `routeFile` gains `'xlsx'` (`.xlsx` name, or MIME
  `application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`). The picker's accept
  list always includes `.xlsx`; the onboarding drop target accepts it; hints mention Excel.
  An `.xls` keeps today's answer (not accepted).
- **Analytics:** `appTransactionImportXlsxRead` when a workbook is read into rows.
- **i18n:** new/changed hint strings in all 11 catalogues.
- **Regression plan:** an Excel item (bank export with dates and amounts, a date-formatted
  column, a headerless sheet, an `.xls` refused, offline works).

## Left to the builder

Exact hint wording; file layout (`csvImport/xlsx.ts` + tests); test fixtures built in the
tests (a tiny zip writer in the test file is fine) rather than committed binaries, or one
small committed workbook if simpler.
