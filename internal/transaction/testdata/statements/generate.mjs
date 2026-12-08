// Renders the synthetic statements of the statement-reading AI eval and their
// expected.json. Every name, number and merchant is invented.
// If require('playwright') does not resolve, point NODE_PATH at a node_modules
// holding it; if chromium.launch() finds no browser, set CHROMIUM_PATH to a
// Chromium executable. Regenerating rewrites the PDFs and the JPEG (their bytes
// change even when the content does not), so commit them only on purpose.
// Run from the repo root: node internal/transaction/testdata/statements/generate.mjs
import { createRequire } from 'node:module'
import { writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const require = createRequire(import.meta.url)
const { chromium } = require('playwright')

const here = dirname(fileURLToPath(import.meta.url))
const out = (name) => join(here, name)

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

function money(n, { dec = '.', group = ',' } = {}) {
  const [i, f] = Math.abs(n).toFixed(2).split('.')
  return i.replace(/\B(?=(\d{3})+(?!\d))/g, group) + dec + f
}

const css = `
  body { font-family: Arial, Helvetica, sans-serif; font-size: 13px; color: #222; margin: 0; padding: 36px 40px; background: #fff; width: 760px; }
  h1 { font-size: 20px; margin: 0 0 4px; }
  .meta { color: #555; margin-bottom: 14px; line-height: 1.5; }
  table { border-collapse: collapse; width: 100%; }
  th { text-align: left; border-bottom: 2px solid #333; padding: 6px 8px; font-size: 12px; }
  td { padding: 6px 8px; border-bottom: 1px solid #ddd; }
  .num { text-align: right; white-space: nowrap; }
  .sum td { font-weight: bold; border-top: 2px solid #333; border-bottom: none; }
  .foot { margin-top: 18px; color: #777; font-size: 11px; }
`

function page(body) {
  return `<!doctype html><html><head><meta charset="utf-8"><style>${css}</style></head><body>${body}</body></html>`
}

// Checking account, English: date, description, withdrawals, deposits, balance.
const textEn = {
  currency: 'USD',
  opening: 2410.55,
  rows: [
    ['2026-03-02', 'MAPLE GROVE GROCERS #204', -86.42],
    ['2026-03-03', 'PAYROLL HARBORLIGHT LTD', 2850.0],
    ['2026-03-05', 'CITY TRANSIT MONTHLY PASS', -64.0],
    ['2026-03-06', 'BLUE HERON INTERNET', -49.99],
    ['2026-03-09', 'ATM WITHDRAWAL 4TH STREET', -200.0],
    ['2026-03-11', 'OAKWOOD PHARMACY', -23.17],
    ['2026-03-14', 'TRANSFER FROM SAVINGS', 500.0],
    ['2026-03-17', 'LUNA BISTRO', -58.3],
    ['2026-03-20', 'SERVICE FEE', -5.0],
    ['2026-03-26', 'RENT MARCH WILLOW APARTMENTS', -1450.0],
  ],
}

function textEnHtml() {
  let bal = textEn.opening
  const body = textEn.rows
    .map(([d, desc, a]) => {
      bal += a
      const [y, m, day] = d.split('-')
      return `<tr><td>${MONTHS[+m - 1]} ${+day}, ${y}</td><td>${desc}</td><td class="num">${a < 0 ? money(a) : ''}</td><td class="num">${a > 0 ? money(a) : ''}</td><td class="num">${money(bal)}</td></tr>`
    })
    .join('')
  return page(`
    <h1>Harborlight Savings Bank</h1>
    <div class="meta">Checking account statement &middot; Account ending 4471<br>Statement period: March 1, 2026 to March 31, 2026<br>Currency: US dollars (USD)<br>Opening balance: ${money(textEn.opening)}</div>
    <table><tr><th>Date</th><th>Description</th><th class="num">Withdrawals</th><th class="num">Deposits</th><th class="num">Balance</th></tr>${body}
    <tr class="sum"><td></td><td>Closing balance</td><td></td><td></td><td class="num">${money(bal)}</td></tr></table>
    <div class="foot">Harborlight Savings Bank, member of the fictional deposit scheme. Page 1 of 1.</div>`)
}

// Russian: DD.MM.YYYY, comma decimal, separate Расход and Приход columns.
const textRu = {
  currency: 'RUB',
  rows: [
    ['2026-04-01', 'ПЯТЁРОЧКА 4512 МОСКВА', -1284.5],
    ['2026-04-02', 'ЗАРПЛАТА ООО РОМАШКА', 85000.0],
    ['2026-04-04', 'АПТЕКА ЗДОРОВЬЕ', -742.0],
    ['2026-04-07', 'МЕТРО ПОПОЛНЕНИЕ КАРТЫ', -1000.0],
    ['2026-04-09', 'КАФЕ ЛИПА', -865.9],
    ['2026-04-12', 'ПЕРЕВОД ОТ ИВАНОВА ПЕТРА', 5000.0],
    ['2026-04-15', 'ОПЛАТА ЖКУ АПРЕЛЬ', -6120.75],
    ['2026-04-18', 'ЛЕНТА ГИПЕРМАРКЕТ', -3490.2],
    ['2026-04-23', 'СНЯТИЕ НАЛИЧНЫХ БАНКОМАТ 7731', -10000.0],
  ],
}

function textRuHtml() {
  const f = (n) => money(n, { dec: ',', group: ' ' })
  const body = textRu.rows
    .map(([d, desc, a]) => {
      const [y, m, day] = d.split('-')
      return `<tr><td>${day}.${m}.${y}</td><td>${desc}</td><td class="num">${a < 0 ? f(a) : ''}</td><td class="num">${a > 0 ? f(a) : ''}</td></tr>`
    })
    .join('')
  return page(`
    <h1>Выписка по счёту</h1>
    <div class="meta">Банк «Северный берег» &middot; Счёт 40817 ... 2290<br>Период: 01.04.2026 – 30.04.2026<br>Валюта счёта: российский рубль (RUB)<br>Входящий остаток: 31 450,00</div>
    <table><tr><th>Дата</th><th>Описание операции</th><th class="num">Расход</th><th class="num">Приход</th></tr>${body}
    <tr class="sum"><td></td><td>Итого оборотов</td><td class="num">${f(textRu.rows.filter((r) => r[2] < 0).reduce((s, r) => s + r[2], 0))}</td><td class="num">${f(90000)}</td></tr></table>
    <div class="foot">Документ сформирован автоматически. Страница 1 из 1.</div>`)
}

// Scanned statement: a single signed Amount column and CAD.
const scanEn = {
  currency: 'CAD',
  rows: [
    ['2026-05-01', 'TIMBER & TIDE COFFEE', -6.45],
    ['2026-05-02', 'NORTHERN LIGHTS HYDRO', -112.8],
    ['2026-05-04', 'DIRECT DEPOSIT - GLACIER SOFTWARE', 3120.0],
    ['2026-05-06', 'FRESHMART #118', -94.27],
    ['2026-05-08', 'E-TRANSFER SENT - M. LAVOIE', -150.0],
    ['2026-05-11', 'PINECREST VETERINARY', -212.0],
    ['2026-05-15', 'REFUND - SPORTS ATTIC', 39.99],
    ['2026-05-19', 'STREAMBOX SUBSCRIPTION', -14.99],
    ['2026-05-27', 'CITY OF HALDEN PROPERTY TAX', -640.0],
  ],
}

function scanEnHtml() {
  const body = scanEn.rows
    .map(([d, desc, a]) => {
      const [y, m, day] = d.split('-')
      return `<tr><td>${m}/${day}/${y}</td><td>${desc}</td><td class="num">${a < 0 ? '-' : ''}${money(a)}</td></tr>`
    })
    .join('')
  return page(`
    <h1>Lakeshore Credit Union</h1>
    <div class="meta">Everyday chequing &middot; Account 7720-3318<br>Statement period 05/01/2026 - 05/31/2026 &middot; All amounts in Canadian dollars (CAD)</div>
    <table><tr><th>Date</th><th>Details</th><th class="num">Amount</th></tr>${body}</table>
    <div class="foot">Lakeshore Credit Union is a fictional institution. Scanned copy.</div>`)
}

// Photo of a statement, slightly rotated, with CR/DR markers and EUR.
const photoEn = {
  currency: 'EUR',
  rows: [
    ['2026-06-02', 'BAKERY ZUR LINDE', -7.8, 'DR'],
    ['2026-06-03', 'SALARY JUNE ALPENBLICK GMBH', 2400.0, 'CR'],
    ['2026-06-05', 'ELECTRICITY STADTWERKE', -86.4, 'DR'],
    ['2026-06-08', 'BOOKSHOP AM MARKT', -32.5, 'DR'],
    ['2026-06-12', 'CASH DEPOSIT BRANCH 12', 300.0, 'CR'],
    ['2026-06-16', 'TRAIN TICKET REGIONAL', -45.0, 'DR'],
    ['2026-06-21', 'GYM MEMBERSHIP FITNOVA', -29.9, 'DR'],
    ['2026-06-28', 'INTEREST CREDITED', 1.37, 'CR'],
  ],
}

function photoEnHtml() {
  const body = photoEn.rows
    .map(([d, desc, a, mark]) => {
      const [y, m, day] = d.split('-')
      return `<tr><td>${day}.${m}.${y}</td><td>${desc}</td><td class="num">${money(a)} ${mark}</td></tr>`
    })
    .join('')
  return page(`
    <h1>Alpenblick Bank</h1>
    <div class="meta">Account statement &middot; IBAN DE00 0000 0000 0000 1234 56<br>Period 01.06.2026 - 30.06.2026 &middot; Currency EUR</div>
    <table><tr><th>Date</th><th>Text</th><th class="num">Amount (CR = credit, DR = debit)</th></tr>${body}</table>`)
}

// Credit card: charges positive, the payment negative, one purchase in USD.
const card = {
  currency: 'EUR',
  foreign: { desc: 'COFFEE ROASTERS NYC', original: 'USD 12.50' },
  rows: [
    ['2026-07-03', 'SUPERMARKT KLEINER', 54.2],
    ['2026-07-05', 'FUEL STATION ROUTE 9', 61.0],
    ['2026-07-07', 'COFFEE ROASTERS NYC', 11.35],
    ['2026-07-09', 'ONLINE SHOP WALDHAUS', 129.99],
    ['2026-07-12', 'PAYMENT - THANK YOU', -300.0],
    ['2026-07-14', 'CINEMA CENTRAL', 24.0],
    ['2026-07-18', 'PHARMACY SONNE', 17.45],
    ['2026-07-21', 'RESTAURANT ZUM ANKER', 68.8],
    ['2026-07-25', 'ANNUAL CARD FEE', 40.0],
    ['2026-07-29', 'HARDWARE STORE BAUHAUS 22', 36.15],
  ],
}

function cardHtml() {
  const body = card.rows
    .map(([d, desc, a]) => {
      const [, m, day] = d.split('-')
      const note = desc === card.foreign.desc ? `<br><span style="color:#777;font-size:11px">${card.foreign.original} @ 0.9080</span>` : ''
      return `<tr><td>${MONTHS[+m - 1]} ${+day}</td><td>${desc}${note}</td><td class="num">${a < 0 ? '-' : ''}${money(a)}</td></tr>`
    })
    .join('')
  const charges = card.rows.filter((r) => r[2] > 0).reduce((s, r) => s + r[2], 0)
  return page(`
    <h1>Meridian Card Services</h1>
    <div class="meta">Credit card statement &middot; Card ending 9054<br>Statement period: July 1, 2026 to July 31, 2026 &middot; Billing currency: euro (EUR)<br>Charges increase the balance owed; payments and credits are shown with a minus sign.</div>
    <table><tr><th>Date</th><th>Merchant</th><th class="num">Amount (EUR)</th></tr>${body}
    <tr class="sum"><td></td><td>Total charges</td><td class="num">${money(charges)}</td></tr></table>
    <div class="foot">Minimum payment due: 25.00 EUR. Meridian Card Services is a fictional issuer.</div>`)
}

const plainEn = {
  currency: 'GBP',
  rows: [
    ['2026-08-01', 'TESCO STORES 3321', -42.18],
    ['2026-08-02', 'SALARY ACME WIDGETS', 2210.0],
    ['2026-08-04', 'TFL TRAVEL CHARGE', -18.4],
    ['2026-08-06', 'COUNCIL TAX', -168.0],
    ['2026-08-10', 'THE RED LION', -31.5],
    ['2026-08-13', 'AMAZON MKTPLACE', -23.99],
    ['2026-08-17', 'TRANSFER FROM J SMITH', 120.0],
    ['2026-08-22', 'BOOTS PHARMACY', -9.75],
    ['2026-08-30', 'DIRECT DEBIT WATER BOARD', -34.0],
  ],
}

function plainEnText() {
  const lines = [
    'Northfield Building Society',
    'Current account statement, August 2026',
    'Account number 00112233, sort code 00-00-00, currency GBP',
    '',
    'Date        Description                     Amount',
    '----------  ------------------------------  ----------',
  ]
  for (const [d, desc, a] of plainEn.rows) {
    const [y, m, day] = d.split('-')
    lines.push(`${day}/${m}/${y}  ${desc.padEnd(30)}  ${(a < 0 ? '-' : '+') + money(a)}`.replace(/\s+$/, ''))
  }
  lines.push('', 'Closing balance: 1,872.74 GBP', '')
  return lines.join('\n')
}

function expectedRows(rows, flip = false) {
  return rows.map((r) => [r[0], (flip ? -r[2] : r[2]).toFixed(2)])
}

const expected = {
  'text_en.pdf': { rows: expectedRows(textEn.rows), currency: textEn.currency },
  'text_ru.pdf': { rows: expectedRows(textRu.rows), currency: textRu.currency },
  'scan_en.pdf': { rows: expectedRows(scanEn.rows), currency: scanEn.currency },
  'photo_en.jpg': { rows: expectedRows(photoEn.rows), currency: photoEn.currency },
  'credit_card_en.pdf': {
    rows: expectedRows(card.rows, true),
    currency: card.currency,
    foreign: { ...expectedRows(card.rows.filter((r) => r[1] === card.foreign.desc), true).map(([date, amount]) => ({ date, amount }))[0], original: card.foreign.original },
  },
  'plain_en.txt': { rows: expectedRows(plainEn.rows), currency: plainEn.currency },
}

const browser = await chromium.launch(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {})
try {
  const ctx = await browser.newContext({ viewport: { width: 840, height: 600 }, deviceScaleFactor: 1.5 })
  const pg = await ctx.newPage()
  const pdfOpts = { format: 'A4', printBackground: true, margin: { top: '0', bottom: '0', left: '0', right: '0' } }

  for (const [name, html] of [
    ['text_en.pdf', textEnHtml()],
    ['text_ru.pdf', textRuHtml()],
    ['credit_card_en.pdf', cardHtml()],
  ]) {
    await pg.setContent(html)
    await pg.pdf({ path: out(name), ...pdfOpts })
  }

  await pg.setContent(scanEnHtml())
  const scanPng = await pg.screenshot({ type: 'png' })
  await pg.setContent(
    page(`<img src="data:image/png;base64,${scanPng.toString('base64')}" style="width:100%;display:block">`).replace('padding: 36px 40px; background: #fff; width: 760px;', 'padding: 0; width: 100%;'),
  )
  await pg.pdf({ path: out('scan_en.pdf'), ...pdfOpts })

  await pg.setContent(photoEnHtml().replace('<body>', '<body style="transform: rotate(1.6deg); transform-origin: 50% 40%; background:#f4f1ea">'))
  await pg.screenshot({ path: out('photo_en.jpg'), type: 'jpeg', quality: 70 })

  writeFileSync(out('plain_en.txt'), plainEnText())
  writeFileSync(out('expected.json'), JSON.stringify(expected, null, 2) + '\n')
} finally {
  await browser.close()
}
